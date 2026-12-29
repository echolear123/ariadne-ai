// Package textnorm 提供书库使用的纯函数文本规范化工具（无 IO）。
package textnorm

import (
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

const (
	maxSegmentRunes = 80
	isoLayout       = "2006-01-02T15:04:05Z"
)

var dirIDRe = regexp.MustCompile(`\((\d+)\)$`)

// NormalizeFormat 归一化格式名（大写、去前导点），并处理常见别名。
func NormalizeFormat(ext string) string {
	s := strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(ext), ".")))
	switch s {
	case "MARKDOWN":
		return "MD"
	case "TEXT":
		return "TXT"
	case "AZW":
		return "AZW3"
	default:
		return s
	}
}

// collapseWhitespace 做 NFKC 归一化并折叠连续空白。
func collapseWhitespace(s string) string {
	s = norm.NFKC.String(s)
	var b strings.Builder
	b.Grow(len(s))
	space := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if b.Len() > 0 {
				space = true
			}
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		b.WriteRune(r)
	}
	return b.String()
}

// SanitizeSegment 清洗目录/文件名片段：NFKC、去控制字符、替换非法字符、截断、空值回退 unknown。
func SanitizeSegment(s string, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = maxSegmentRunes
	}
	s = norm.NFKC.String(s)
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if !lastSpace && b.Len() > 0 {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		if r == 0 || unicode.IsControl(r) {
			continue
		}
		lastSpace = false
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	out = strings.TrimRight(out, ". ")
	out = strings.TrimSpace(out)
	rs := []rune(out)
	if len(rs) > maxRunes {
		rs = rs[:maxRunes]
	}
	out = strings.TrimSpace(strings.TrimRight(string(rs), ". "))
	if out == "" {
		return "unknown"
	}
	return out
}

// TitleSort 生成标题排序键：去首尾标点、去前导英文冠词、转小写、折叠空白。
func TitleSort(title string) string {
	s := collapseWhitespace(title)
	s = strings.TrimFunc(s, func(r rune) bool {
		return unicode.IsPunct(r) || unicode.IsSymbol(r) || unicode.IsSpace(r)
	})
	s = strings.TrimSpace(s)
	lower := strings.ToLower(s)
	for _, article := range []string{"the ", "a ", "an "} {
		if strings.HasPrefix(lower, article) {
			rest := strings.TrimSpace(s[len(article):])
			if rest != "" {
				s = rest
			}
			break
		}
	}
	return strings.ToLower(strings.TrimSpace(s))
}

// AuthorSort 生成作者排序键：规范化空白与逗号形态（中文原名保留）。
func AuthorSort(name string) string {
	s := collapseWhitespace(name)
	if i := strings.Index(s, ","); i >= 0 {
		last := strings.TrimSpace(s[:i])
		first := strings.TrimSpace(s[i+1:])
		if last != "" && first != "" {
			return last + ", " + first
		}
	}
	return s
}

// CombineAuthorSort 按作者顺序用 " & " 拼接排序名。
func CombineAuthorSort(authors []string) string {
	parts := make([]string, 0, len(authors))
	for _, a := range authors {
		if s := AuthorSort(a); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " & ")
}

// NormalizeNames 清洗名称列表（去空白、去重、保序、返回非 nil）。
func NormalizeNames(names []string) []string {
	out := make([]string, 0, len(names))
	seen := map[string]bool{}
	for _, n := range names {
		v := collapseWhitespace(n)
		if v == "" {
			continue
		}
		key := strings.ToLower(v)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, v)
	}
	return out
}

// NormalizeTags 清洗标签列表（保序去重，大小写不敏感）。
func NormalizeTags(tags []string) []string {
	return NormalizeNames(tags)
}

// NormalizeLanguage 归一化语言码（小写、去地区子标签、常见三字母码折叠）。
func NormalizeLanguage(code string) string {
	s := strings.ToLower(strings.TrimSpace(code))
	s = strings.ReplaceAll(s, "_", "-")
	if s == "" {
		return ""
	}
	if i := strings.Index(s, "-"); i > 0 {
		s = s[:i]
	}
	switch s {
	case "zho", "chi", "zh", "cmn":
		return "zh"
	case "eng", "en":
		return "en"
	case "jpn", "ja":
		return "ja"
	case "kor", "ko":
		return "ko"
	case "fra", "fre", "fr":
		return "fr"
	case "deu", "ger", "de":
		return "de"
	case "spa", "es":
		return "es"
	case "rus", "ru":
		return "ru"
	case "por", "pt":
		return "pt"
	case "ita", "it":
		return "it"
	case "nld", "dut", "nl":
		return "nl"
	case "ara", "ar":
		return "ar"
	case "und":
		return "und"
	default:
		return s
	}
}

func isbnDigits(raw string) string {
	s := strings.TrimSpace(raw)
	lower := strings.ToLower(s)
	for _, prefix := range []string{"urn:isbn:", "isbn:", "isbn-13:", "isbn-10:"} {
		if strings.HasPrefix(lower, prefix) {
			s = s[len(prefix):]
			break
		}
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == 'x' || r == 'X':
			b.WriteRune('X')
		}
	}
	return b.String()
}

func validISBN10(s string) bool {
	if len(s) != 10 {
		return false
	}
	sum := 0
	for i := 0; i < 10; i++ {
		c := s[i]
		var d int
		if i == 9 && c == 'X' {
			d = 10
		} else if c >= '0' && c <= '9' {
			d = int(c - '0')
		} else {
			return false
		}
		sum += (10 - i) * d
	}
	return sum%11 == 0
}

func validISBN13(s string) bool {
	if len(s) != 13 {
		return false
	}
	if !(strings.HasPrefix(s, "978") || strings.HasPrefix(s, "979")) {
		return false
	}
	sum := 0
	for i := 0; i < 13; i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return false
		}
		d := int(c - '0')
		if i%2 == 1 {
			d *= 3
		}
		sum += d
	}
	return sum%10 == 0
}

// NormalizeISBN 归一化并校验 ISBN-10/ISBN-13（忽略连字符/空格与 urn:isbn: 前缀）。
func NormalizeISBN(raw string) (string, bool) {
	s := isbnDigits(raw)
	if validISBN13(s) {
		return s, true
	}
	if validISBN10(s) {
		return s, true
	}
	return "", false
}

var isbnCandidateRe = regexp.MustCompile(`(?i)[0-9][0-9Xx\-\s]{8,22}[0-9Xx]`)

// ExtractISBN 从文本中提取第一个合法 ISBN。
func ExtractISBN(text string) string {
	for _, cand := range isbnCandidateRe.FindAllString(text, -1) {
		if s, ok := NormalizeISBN(cand); ok {
			return s
		}
	}
	return ""
}

// NormalizeDate 归一化日期为 ISO-8601 UTC（秒精度）。
func NormalizeDate(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC().Format(isoLayout), true
		}
	}
	for _, layout := range []string{"2006-01-02", "2006-01", "2006"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC().Format(isoLayout), true
		}
	}
	return "", false
}

// NowISO 返回 UTC 秒精度时间戳。
func NowISO(t time.Time) string {
	return t.UTC().Format(isoLayout)
}

// BookRelPath 生成相对 library/books/ 的书目录路径（POSIX）。
func BookRelPath(authorSort, titleSort string, id int64) string {
	authorDir := SanitizeSegment(authorSort, maxSegmentRunes)
	titleDir := fmt.Sprintf("%s (%d)", SanitizeSegment(titleSort, maxSegmentRunes), id)
	return path.Join(authorDir, titleDir)
}

// FileNameForTitle 生成书目录内的格式文件名。
func FileNameForTitle(titleSort, format string) string {
	ext := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(format), "."))
	return SanitizeSegment(titleSort, maxSegmentRunes) + "." + ext
}

// ParseDirID 解析目录名末尾的 " (<id>)"。
func ParseDirID(dir string) (int64, bool) {
	m := dirIDRe.FindStringSubmatch(strings.TrimSpace(dir))
	if len(m) != 2 {
		return 0, false
	}
	id, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

// FileNameStem 返回去掉最后扩展名的文件名。
func FileNameStem(name string) string {
	base := path.Base(strings.ReplaceAll(name, "\\", "/"))
	ext := path.Ext(base)
	if ext == "" || ext == base {
		return base
	}
	return strings.TrimSuffix(base, ext)
}
