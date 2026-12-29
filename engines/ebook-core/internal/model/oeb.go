// Package model 定义 OEB 中间表示与书库数据模型（无 IO、无业务逻辑）。
//
// 字段与 docs/ebook_contract.md 第 3 节保持一致。Phase 1 起由各格式解码器
// 产出 Book，再由存储层写入 SQLite 与 metadata.opf。
package model

// Book 是统一 OEB 中间表示。
type Book struct {
	Metadata     Metadata       `json:"metadata"`
	Manifest     []ManifestItem `json:"manifest"`
	Spine        []SpineItem    `json:"spine"`
	TOC          []TOCNode      `json:"toc"`
	Guide        []GuideRef     `json:"guide"`
	Resources    []Resource     `json:"resources"`
	SourceFormat string         `json:"source_format"`
	Cover        *Cover         `json:"cover"`

	// Chapters、CoverData 与 ResourceData 仅用于引擎内部传递，不进入 OEBBook JSON。
	Chapters     []Chapter                  `json:"-"`
	CoverData    []byte                     `json:"-"`
	ResourceData map[string]ResourcePayload `json:"-"`
}

// ResourcePayload 是编码/解包阶段携带的资源字节。
type ResourcePayload struct {
	Data      []byte
	MediaType string
}

// Chapter 是解码阶段产出的章节内容（供入库、全文索引与阅读器读取）。
type Chapter struct {
	ID      string
	Title   string
	Href    string
	CFIBase string
	HTML    string
	Text    string
}

// Metadata 是书目元数据。
type Metadata struct {
	Title       string            `json:"title"`
	TitleSort   string            `json:"title_sort,omitempty"`
	Authors     []Author          `json:"authors"`
	Publisher   string            `json:"publisher,omitempty"`
	Pubdate     string            `json:"pubdate,omitempty"`
	Language    string            `json:"language,omitempty"`
	ISBN        string            `json:"isbn,omitempty"`
	Tags        []string          `json:"tags"`
	Series      *Series           `json:"series"`
	Rating      int               `json:"rating"`
	Identifiers map[string]string `json:"identifiers"`
	Comments    string            `json:"comments,omitempty"`
	Custom      map[string]any    `json:"custom"`
}

// Author 是作者及其排序名。
type Author struct {
	Name string `json:"name"`
	Sort string `json:"sort,omitempty"`
}

// Series 是系列名与序号。
type Series struct {
	Name  string  `json:"name"`
	Index float64 `json:"index"`
}

// ManifestItem 描述一个 EPUB/OEB 资源条目。
type ManifestItem struct {
	ID         string   `json:"id"`
	Href       string   `json:"href"`
	MediaType  string   `json:"media_type"`
	Properties []string `json:"properties"`
}

// SpineItem 描述阅读顺序中的一项。
type SpineItem struct {
	IDRef  string `json:"idref"`
	Linear bool   `json:"linear"`
}

// TOCNode 是目录树节点。
type TOCNode struct {
	ID       string    `json:"id,omitempty"`
	Title    string    `json:"title"`
	Href     string    `json:"href"`
	Children []TOCNode `json:"children"`
}

// GuideRef 是语义定位引用（封面、目录、正文起点等）。
type GuideRef struct {
	Type  string `json:"type"`
	Title string `json:"title"`
	Href  string `json:"href"`
}

// Resource 是资源清单项。
type Resource struct {
	Href      string `json:"href"`
	MediaType string `json:"media_type"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
}

// Cover 是封面信息。
type Cover struct {
	Href      string `json:"href"`
	MediaType string `json:"media_type"`
}
