package codec

import (
	"encoding/binary"
	"strings"

	"golang.org/x/text/encoding/charmap"

	"ariadne/ebook-core/internal/apperr"
	"ariadne/ebook-core/internal/model"
	"ariadne/ebook-core/internal/textnorm"
)

type exthRecord struct {
	Type uint32
	Data []byte
}

type mobiHeader struct {
	Compression  uint16
	TextLength   uint32
	TextRecords  uint16
	RecordSize   uint16
	Encryption   uint16
	HasMOBI      bool
	HeaderLength uint32
	MobiType     uint32
	Codepage     uint32
	UniqueID     uint32
	FileVersion  uint32
	FullName     string
	Locale       uint32
	FirstImage   uint32
	HuffOffset   uint32
	HuffCount    uint32
	ExthFlags    uint32
	ExtraFlags   uint16
	EXTH         []exthRecord
}

func be16(b []byte) uint16 { return binary.BigEndian.Uint16(b) }
func be32(b []byte) uint32 { return binary.BigEndian.Uint32(b) }

func getU32(raw []byte, off int) (uint32, bool) {
	if off < 0 || off+4 > len(raw) {
		return 0, false
	}
	return binary.BigEndian.Uint32(raw[off : off+4]), true
}

func decodeMOBIBytes(data []byte, codepage uint32) string {
	var out string
	if codepage == 65001 {
		out = strings.ToValidUTF8(string(data), "\uFFFD")
	} else {
		if decoded, err := charmap.Windows1252.NewDecoder().Bytes(data); err == nil {
			out = string(decoded)
		} else {
			out = strings.ToValidUTF8(string(data), "\uFFFD")
		}
	}
	out = strings.TrimRight(out, "\x00")
	return strings.TrimSpace(out)
}

func parseEXTHRecords(raw []byte, start int) []exthRecord {
	if start < 0 || start+12 > len(raw) {
		return nil
	}
	if string(raw[start:start+4]) != "EXTH" {
		return nil
	}
	length := int64(be32(raw[start+4 : start+8]))
	count := int(be32(raw[start+8 : start+12]))
	if length < 12 {
		return nil
	}
	end := int64(start) + length
	if end > int64(len(raw)) {
		end = int64(len(raw))
	}
	pos := start + 12
	records := make([]exthRecord, 0, minInt(count, 64))
	for i := 0; i < count && int64(pos+8) <= end; i++ {
		typ := be32(raw[pos : pos+4])
		size := int64(be32(raw[pos+4 : pos+8]))
		if size < 8 || int64(pos)+size > end {
			break
		}
		data := raw[pos+8 : pos+int(size)]
		records = append(records, exthRecord{Type: typ, Data: data})
		pos += int(size)
	}
	return records
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// parseMobiRecord0 解析 PalmDOC + MOBI 头 + EXTH。
func parseMobiRecord0(raw []byte, pdbName string) (*mobiHeader, error) {
	if len(raw) < 16 {
		return nil, apperr.ParseFailed("MOBI PalmDOC header truncated", map[string]any{"length": len(raw)})
	}
	h := &mobiHeader{
		Compression: be16(raw[0:2]),
		TextLength:  be32(raw[4:8]),
		TextRecords: be16(raw[8:10]),
		RecordSize:  be16(raw[10:12]),
		Encryption:  be16(raw[12:14]),
		Codepage:    1252,
		FullName:    strings.TrimSpace(pdbName),
	}
	if len(raw) >= 20 && string(raw[16:20]) == "MOBI" {
		h.HasMOBI = true
		if len(raw) < 24 {
			return nil, apperr.ParseFailed("MOBI header truncated", nil)
		}
		h.HeaderLength = be32(raw[20:24])
		if h.HeaderLength < 0x18 || h.HeaderLength > 4096 || int64(16)+int64(h.HeaderLength) > int64(len(raw)) {
			return nil, apperr.ParseFailed("MOBI header length out of range", map[string]any{"header_length": h.HeaderLength, "record_length": len(raw)})
		}
		h.MobiType, _ = getU32(raw, 24)
		h.Codepage, _ = getU32(raw, 28)
		if h.Codepage == 0 {
			h.Codepage = 1252
		}
		h.UniqueID, _ = getU32(raw, 32)
		h.FileVersion, _ = getU32(raw, 36)
		fullOff, _ := getU32(raw, 0x54)
		fullLen, _ := getU32(raw, 0x58)
		if fullLen > 0 {
			if int64(fullOff)+int64(fullLen) > int64(len(raw)) {
				return nil, apperr.ParseFailed("MOBI full name out of range", map[string]any{
					"offset": fullOff, "length": fullLen, "record_length": len(raw),
				})
			}
			h.FullName = decodeMOBIBytes(raw[fullOff:fullOff+fullLen], h.Codepage)
		}
		h.Locale, _ = getU32(raw, 0x5C)
		h.FirstImage, _ = getU32(raw, 0x6C)
		h.HuffOffset, _ = getU32(raw, 0x70)
		h.HuffCount, _ = getU32(raw, 0x74)
		h.ExthFlags, _ = getU32(raw, 0x80)
		if h.HeaderLength >= 0xE4 && len(raw) >= 0xF4 {
			h.ExtraFlags = be16(raw[0xF2:0xF4])
		}
		if h.ExthFlags&0x40 != 0 {
			h.EXTH = parseEXTHRecords(raw, 16+int(h.HeaderLength))
		}
	}
	if strings.TrimSpace(h.FullName) == "" {
		h.FullName = strings.TrimSpace(pdbName)
	}
	return h, nil
}

type mobiEXTHMeta struct {
	Meta        model.Metadata
	CoverOffset int32
	HasCover    bool
	KF8Header   *uint32
}

func decodeTrimmed(data []byte, codepage uint32) string {
	return strings.TrimSpace(decodeMOBIBytes(data, codepage))
}

func metadataFromHeader(h *mobiHeader) mobiEXTHMeta {
	meta := model.Metadata{
		Title:       strings.TrimSpace(h.FullName),
		Authors:     []model.Author{},
		Tags:        []string{},
		Identifiers: map[string]string{},
		Custom:      map[string]any{},
	}
	res := mobiEXTHMeta{Meta: meta, CoverOffset: -1}
	var tags []string
	for _, rec := range h.EXTH {
		switch rec.Type {
		case 100: // author
			name := decodeTrimmed(rec.Data, h.Codepage)
			if name != "" {
				res.Meta.Authors = append(res.Meta.Authors, model.Author{Name: name})
			}
		case 101: // publisher
			res.Meta.Publisher = decodeTrimmed(rec.Data, h.Codepage)
		case 103: // description
			desc := decodeTrimmed(rec.Data, h.Codepage)
			if strings.ContainsAny(desc, "<>") {
				res.Meta.Comments = TextFromHTMLFragment(desc)
			} else {
				res.Meta.Comments = desc
			}
		case 104: // ISBN
			raw := decodeTrimmed(rec.Data, h.Codepage)
			if isbn, ok := textnorm.NormalizeISBN(raw); ok {
				res.Meta.ISBN = isbn
				res.Meta.Identifiers["isbn"] = isbn
			}
		case 105: // subjects
			for _, part := range strings.Split(decodeTrimmed(rec.Data, h.Codepage), ";") {
				if v := strings.TrimSpace(part); v != "" {
					tags = append(tags, v)
				}
			}
		case 106: // publication date
			raw := decodeTrimmed(rec.Data, h.Codepage)
			if iso, ok := textnorm.NormalizeDate(raw); ok {
				res.Meta.Pubdate = iso
			}
		case 112: // dc:source
			raw := decodeTrimmed(rec.Data, h.Codepage)
			low := strings.ToLower(raw)
			if strings.HasPrefix(low, "urn:isbn:") {
				if isbn, ok := textnorm.NormalizeISBN(raw); ok && res.Meta.ISBN == "" {
					res.Meta.ISBN = isbn
					res.Meta.Identifiers["isbn"] = isbn
				}
			}
		case 113: // ASIN
			if v := decodeTrimmed(rec.Data, h.Codepage); v != "" {
				res.Meta.Identifiers["mobi-asin"] = v
			}
		case 201: // cover offset (0-based from first image record)
			if len(rec.Data) >= 4 {
				v := int32(be32(rec.Data[:4]))
				if v >= 0 {
					res.CoverOffset = v
					res.HasCover = true
				}
			}
		case 503: // updated title
			if t := decodeTrimmed(rec.Data, h.Codepage); t != "" {
				res.Meta.Title = t
			}
		case 524: // language
			if l := decodeTrimmed(rec.Data, h.Codepage); l != "" {
				res.Meta.Language = textnorm.NormalizeLanguage(l)
			}
		case 121: // KF8 boundary record index
			if len(rec.Data) >= 4 {
				v := be32(rec.Data[:4])
				if v != nullIndex && v > 0 {
					vv := v
					res.KF8Header = &vv
				}
			}
		}
	}
	res.Meta.Tags = textnorm.NormalizeTags(tags)
	if res.Meta.ISBN == "" {
		if isbn, ok := res.Meta.Identifiers["isbn"]; ok {
			res.Meta.ISBN = isbn
		}
	}
	if res.Meta.Language == "" {
		res.Meta.Language = languageFromLocale(h.Locale)
	}
	return res
}

func languageFromLocale(locale uint32) string {
	langID := locale & 0xFF
	switch langID {
	case 0x09:
		return "en"
	case 0x04:
		return "zh"
	case 0x11:
		return "ja"
	case 0x12:
		return "ko"
	case 0x0C:
		return "fr"
	case 0x07:
		return "de"
	case 0x0A:
		return "es"
	case 0x16:
		return "ar"
	default:
		return ""
	}
}
