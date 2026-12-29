package codec

import (
	"encoding/binary"
	"fmt"
)

// decompressPalmDOC 解压 PalmDOC（LZ77 变体），严格校验回溯距离与输出上限。
func decompressPalmDOC(data []byte, maxOutput int) ([]byte, error) {
	out := make([]byte, 0, minInt(len(data)*2, maxOutput))
	appendChecked := func(bs ...byte) error {
		if len(out)+len(bs) > maxOutput {
			return fmt.Errorf("PalmDOC output exceeds limit %d", maxOutput)
		}
		out = append(out, bs...)
		return nil
	}
	for i := 0; i < len(data); {
		b := data[i]
		i++
		switch {
		case b == 0x00 || (b >= 0x09 && b <= 0x7F):
			if err := appendChecked(b); err != nil {
				return nil, err
			}
		case b >= 0x01 && b <= 0x08:
			n := int(b)
			if i+n > len(data) {
				return nil, fmt.Errorf("PalmDOC truncated literal run")
			}
			if len(out)+n > maxOutput {
				return nil, fmt.Errorf("PalmDOC output exceeds limit %d", maxOutput)
			}
			out = append(out, data[i:i+n]...)
			i += n
		case b >= 0x80 && b <= 0xBF:
			if i >= len(data) {
				return nil, fmt.Errorf("PalmDOC truncated back-reference")
			}
			pair := uint16(b)<<8 | uint16(data[i])
			i++
			dist := int(pair>>3) & 0x7FF
			length := int(pair&7) + 3
			if dist == 0 || dist > len(out) {
				return nil, fmt.Errorf("PalmDOC invalid back-reference distance %d (output %d)", dist, len(out))
			}
			if len(out)+length > maxOutput {
				return nil, fmt.Errorf("PalmDOC output exceeds limit %d", maxOutput)
			}
			for k := 0; k < length; k++ {
				out = append(out, out[len(out)-dist])
			}
		default: // 0xC0..0xFF: space + (b ^ 0x80)
			if len(out)+2 > maxOutput {
				return nil, fmt.Errorf("PalmDOC output exceeds limit %d", maxOutput)
			}
			out = append(out, ' ', b^0x80)
		}
	}
	return out, nil
}

// trailingEntriesSize 计算 MOBI 文本记录末尾的 trailing entries 大小。
func trailingEntriesSize(data []byte, extraFlags uint16) int {
	if extraFlags == 0 || len(data) == 0 {
		return 0
	}
	num := 0
	flags := extraFlags >> 1
	for bit := 0; flags != 0 && bit < 16; bit++ {
		if flags&1 != 0 {
			remaining := len(data) - num
			if remaining <= 0 {
				return 0
			}
			n, ok := trailingEntryLen(data[:remaining])
			if !ok || n <= 0 || n > remaining {
				return 0
			}
			num += n
		}
		flags >>= 1
	}
	if extraFlags&1 != 0 {
		off := len(data) - num - 1
		if off < 0 {
			return 0
		}
		num += int(data[off]&0x03) + 1
	}
	if num > len(data) {
		return 0
	}
	return num
}

// trailingEntryLen 从记录末尾反向解析变长整数长度。
func trailingEntryLen(data []byte) (int, bool) {
	if len(data) == 0 {
		return 0, false
	}
	bitpos := 0
	result := 0
	psize := len(data)
	for {
		if psize <= 0 || bitpos >= 28 {
			return 0, false
		}
		v := data[psize-1]
		result |= int(v&0x7F) << uint(bitpos)
		bitpos += 7
		psize--
		if v&0x80 != 0 || bitpos >= 28 || psize == 0 {
			return result, true
		}
	}
}

type huffEntry struct {
	codeLen  int
	terminal bool
	maxCode  uint64
}

type huffPhrase struct {
	data     []byte
	terminal bool
}

type huffDecoder struct {
	dict1      [256]huffEntry
	minCode    [33]uint64
	maxCode    [33]uint64
	dictionary []huffPhrase
}

const (
	huffMaxDictionary = 1 << 20
	huffMaxDepth      = 64
)

func loadHuffRecord(huff []byte) (*huffDecoder, error) {
	if len(huff) < 16 || string(huff[:4]) != "HUFF" {
		return nil, fmt.Errorf("invalid HUFF header")
	}
	off1 := int(be32(huff[8:12]))
	off2 := int(be32(huff[12:16]))
	if off1 < 0 || off2 < 0 || off1+256*4 > len(huff) || off2+64*4 > len(huff) {
		return nil, fmt.Errorf("HUFF offsets out of range")
	}
	d := &huffDecoder{}
	for i := 0; i < 256; i++ {
		v := binary.BigEndian.Uint32(huff[off1+i*4 : off1+i*4+4])
		codeLen := int(v & 0x1F)
		terminal := v&0x80 != 0
		m := uint64(v >> 8)
		if codeLen == 0 || codeLen > 32 {
			return nil, fmt.Errorf("invalid HUFF code length %d", codeLen)
		}
		if codeLen <= 8 && !terminal {
			return nil, fmt.Errorf("HUFF short code must be terminal")
		}
		maxCode := ((m + 1) << uint(32-codeLen)) - 1
		d.dict1[i] = huffEntry{codeLen: codeLen, terminal: terminal, maxCode: maxCode}
	}
	for cl := 1; cl <= 32; cl++ {
		base := off2 + (cl-1)*8
		minVal := binary.BigEndian.Uint32(huff[base : base+4])
		maxVal := binary.BigEndian.Uint32(huff[base+4 : base+8])
		d.minCode[cl] = uint64(minVal) << uint(32-cl)
		d.maxCode[cl] = ((uint64(maxVal) + 1) << uint(32-cl)) - 1
	}
	return d, nil
}

func (d *huffDecoder) loadCDICRecord(cdic []byte) error {
	if len(cdic) < 16 || string(cdic[:4]) != "CDIC" {
		return fmt.Errorf("invalid CDIC header")
	}
	phrases := int64(be32(cdic[8:12]))
	bits := uint32(be32(cdic[12:16]))
	if bits > 20 || phrases > huffMaxDictionary*2 {
		return fmt.Errorf("CDIC dictionary parameters out of range")
	}
	remaining := phrases - int64(len(d.dictionary))
	if remaining <= 0 {
		return nil
	}
	n := int64(1) << bits
	if remaining < n {
		n = remaining
	}
	if n <= 0 || n > huffMaxDictionary || int64(16)+n*2 > int64(len(cdic)) {
		return fmt.Errorf("CDIC offsets table out of range")
	}
	for i := int64(0); i < n; i++ {
		off := int(binary.BigEndian.Uint16(cdic[16+i*2 : 16+i*2+2]))
		pos := 16 + off
		if pos < 16 || pos+2 > len(cdic) {
			return fmt.Errorf("CDIC entry offset out of range")
		}
		blen := binary.BigEndian.Uint16(cdic[pos : pos+2])
		length := int(blen & 0x7FFF)
		terminal := blen&0x8000 != 0
		start := pos + 2
		end := start + length
		if end > len(cdic) {
			return fmt.Errorf("CDIC entry data out of range")
		}
		data := make([]byte, length)
		copy(data, cdic[start:end])
		d.dictionary = append(d.dictionary, huffPhrase{data: data, terminal: terminal})
	}
	return nil
}

// unpack 解压 HUFF/CDIC 压缩记录。
func (d *huffDecoder) unpack(data []byte, maxOutput int) ([]byte, error) {
	return d.unpackBytes(data, 0, maxOutput)
}

func (d *huffDecoder) unpackBytes(data []byte, depth, maxOutput int) ([]byte, error) {
	if depth > huffMaxDepth {
		return nil, fmt.Errorf("HUFF recursion depth exceeded")
	}
	if len(data) == 0 {
		return []byte{}, nil
	}
	if maxOutput <= 0 {
		return nil, fmt.Errorf("HUFF output exceeds limit")
	}
	padded := make([]byte, len(data)+8)
	copy(padded, data)
	bitsLeft := len(data) * 8
	pos := 0
	x := binary.BigEndian.Uint64(padded[0:8])
	n := 32
	out := make([]byte, 0, minInt(len(data)*2, maxOutput))
	for {
		if n <= 0 {
			pos += 4
			if pos+8 > len(padded) {
				return nil, fmt.Errorf("HUFF bitstream overrun")
			}
			x = binary.BigEndian.Uint64(padded[pos : pos+8])
			n += 32
		}
		code := uint32((x >> uint(n)) & 0xFFFFFFFF)
		entry := d.dict1[code>>24]
		codeLen := entry.codeLen
		maxCode := entry.maxCode
		if !entry.terminal {
			for codeLen <= 32 && uint64(code) < d.minCode[codeLen] {
				codeLen++
			}
			if codeLen > 32 {
				return nil, fmt.Errorf("HUFF code length out of range")
			}
			maxCode = d.maxCode[codeLen]
		}
		if codeLen <= 0 || codeLen > 32 {
			return nil, fmt.Errorf("HUFF invalid code length")
		}
		n -= codeLen
		bitsLeft -= codeLen
		if bitsLeft < 0 {
			break
		}
		if uint64(code) > maxCode {
			return nil, fmt.Errorf("HUFF code outside range")
		}
		r := (maxCode - uint64(code)) >> uint(32-codeLen)
		if r >= uint64(len(d.dictionary)) {
			return nil, fmt.Errorf("HUFF phrase index %d out of range", r)
		}
		phrase := d.dictionary[int(r)]
		var piece []byte
		if phrase.terminal {
			piece = phrase.data
		} else {
			if len(out) >= maxOutput {
				return nil, fmt.Errorf("HUFF output exceeds limit")
			}
			sub, err := d.unpackBytes(phrase.data, depth+1, maxOutput-len(out))
			if err != nil {
				return nil, err
			}
			piece = sub
			d.dictionary[int(r)] = huffPhrase{data: piece, terminal: true}
		}
		if len(out)+len(piece) > maxOutput {
			return nil, fmt.Errorf("HUFF output exceeds limit")
		}
		out = append(out, piece...)
	}
	return out, nil
}
