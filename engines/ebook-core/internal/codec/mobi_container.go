package codec

import (
	"bytes"
	"encoding/binary"
	"io"
	"strings"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/plugin"
)

const (
	maxMOBIRecordBytes    = 32 << 20 // 单记录上限 32 MiB
	maxMOBITextTotal      = 64 << 20 // 解压文本上限 64 MiB
	maxMOBIResourcesTotal = 64 << 20 // 图片资源总上限 64 MiB
	nullIndex             = uint32(0xFFFFFFFF)
)

type palmDB struct {
	src     plugin.Source
	size    int64
	name    string
	offsets []int64
	ends    []int64
}

func readSourceAt(src plugin.Source, buf []byte, off int64) error {
	if off < 0 || off+int64(len(buf)) > src.Size() {
		return apperr.ParseFailed("read out of bounds", map[string]any{"offset": off, "length": len(buf), "size": src.Size()})
	}
	sr := io.NewSectionReader(src, off, int64(len(buf)))
	if _, err := io.ReadFull(sr, buf); err != nil {
		return apperr.ParseFailed("failed to read source", map[string]any{"offset": off, "error": err.Error()})
	}
	return nil
}

// openPalmDB 解析 PalmDB 容器头与记录偏移表，严格校验所有偏移边界。
func openPalmDB(src plugin.Source) (*palmDB, error) {
	size := src.Size()
	if size < 78 {
		return nil, apperr.ParseFailed("PalmDB header truncated", map[string]any{"size": size})
	}
	header := make([]byte, 78)
	if err := readSourceAt(src, header, 0); err != nil {
		return nil, err
	}
	// Topaz / KFX / 其他非 PalmDB 格式明确拒绝
	if bytes.HasPrefix(header, []byte("TPZ")) {
		return nil, apperr.UnsupportedFormat("Amazon Topaz format is not supported", map[string]any{"path": src.Name()})
	}
	if bytes.HasPrefix(header, []byte{0xEA, 'D', 'R', 'M', 'I', 'O', 'N', 0xEE}) {
		return nil, apperr.UnsupportedFormat("Amazon KFX format is not supported", map[string]any{"path": src.Name()})
	}
	ident := strings.ToUpper(string(header[60:68]))
	if ident != "BOOKMOBI" && ident != "TEXTREAD" {
		return nil, apperr.ParseFailed("unknown PalmDB book type", map[string]any{"ident": ident})
	}
	numRecords := int(binary.BigEndian.Uint16(header[76:78]))
	if numRecords <= 0 {
		return nil, apperr.ParseFailed("PalmDB has no records", nil)
	}
	tableLen := 78 + numRecords*8
	if int64(tableLen) > size {
		return nil, apperr.ParseFailed("PalmDB record table truncated", map[string]any{"num_records": numRecords})
	}
	table := make([]byte, numRecords*8)
	if err := readSourceAt(src, table, 78); err != nil {
		return nil, err
	}
	offsets := make([]int64, numRecords)
	for i := 0; i < numRecords; i++ {
		off := int64(binary.BigEndian.Uint32(table[i*8 : i*8+4]))
		if off < int64(tableLen) || off > size {
			return nil, apperr.ParseFailed("PalmDB record offset out of range", map[string]any{
				"index": i, "offset": off, "table_end": tableLen, "size": size,
			})
		}
		if i > 0 && off < offsets[i-1] {
			return nil, apperr.ParseFailed("PalmDB record offsets are not monotonic", map[string]any{
				"index": i, "offset": off, "previous": offsets[i-1],
			})
		}
		offsets[i] = off
	}
	ends := make([]int64, numRecords)
	for i := 0; i < numRecords; i++ {
		end := size
		if i+1 < numRecords {
			end = offsets[i+1]
		}
		if end < offsets[i] {
			return nil, apperr.ParseFailed("PalmDB record range invalid", map[string]any{"index": i})
		}
		ends[i] = end
	}
	if ends[0] <= offsets[0] {
		return nil, apperr.ParseFailed("PalmDB record 0 is empty", nil)
	}
	name := strings.TrimRight(string(header[:32]), "\x00")
	return &palmDB{
		src:     src,
		size:    size,
		name:    strings.TrimSpace(name),
		offsets: offsets,
		ends:    ends,
	}, nil
}

func (p *palmDB) count() int { return len(p.offsets) }

func (p *palmDB) recordLen(i int) (int64, error) {
	if i < 0 || i >= len(p.offsets) {
		return 0, apperr.ParseFailed("record index out of range", map[string]any{"index": i, "count": len(p.offsets)})
	}
	return p.ends[i] - p.offsets[i], nil
}

func (p *palmDB) readRecord(i int) ([]byte, error) {
	if i < 0 || i >= len(p.offsets) {
		return nil, apperr.ParseFailed("record index out of range", map[string]any{"index": i, "count": len(p.offsets)})
	}
	n := p.ends[i] - p.offsets[i]
	if n > maxMOBIRecordBytes {
		return nil, apperr.ParseFailed("record exceeds size limit", map[string]any{"index": i, "size": n, "limit": maxMOBIRecordBytes})
	}
	if n == 0 {
		return []byte{}, nil
	}
	data := make([]byte, int(n))
	if err := readSourceAt(p.src, data, p.offsets[i]); err != nil {
		return nil, err
	}
	return data, nil
}

func (p *palmDB) readRecordPrefix(i, n int) ([]byte, error) {
	if i < 0 || i >= len(p.offsets) {
		return nil, apperr.ParseFailed("record index out of range", map[string]any{"index": i, "count": len(p.offsets)})
	}
	avail := p.ends[i] - p.offsets[i]
	want := int64(n)
	if want > avail {
		want = avail
	}
	if want <= 0 {
		return []byte{}, nil
	}
	buf := make([]byte, int(want))
	if err := readSourceAt(p.src, buf, p.offsets[i]); err != nil {
		return nil, err
	}
	return buf, nil
}
