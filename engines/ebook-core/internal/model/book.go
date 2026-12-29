package model

// FormatFile 是书目录下某个格式文件的元信息。
type FormatFile struct {
	Format  string `json:"format"`
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256"`
	AddedAt string `json:"added_at"`
}

// BookSummary 是书架/列表/搜索结果中的书目摘要。
type BookSummary struct {
	ID           int64    `json:"id"`
	Title        string   `json:"title"`
	TitleSort    string   `json:"title_sort"`
	Authors      []string `json:"authors"`
	AuthorSort   string   `json:"author_sort"`
	Tags         []string `json:"tags"`
	Series       *Series  `json:"series"`
	Publisher    string   `json:"publisher"`
	Pubdate      string   `json:"pubdate"`
	Language     string   `json:"language"`
	ISBN         string   `json:"isbn"`
	Rating       int      `json:"rating"`
	Formats      []string `json:"formats"`
	HasCover     bool     `json:"has_cover"`
	Path         string   `json:"path"`
	Timestamp    string   `json:"timestamp"`
	LastModified string   `json:"last_modified"`
	UUID         string   `json:"uuid"`
}

// BookDetail 是完整书目详情。
type BookDetail struct {
	BookSummary
	Identifiers map[string]string `json:"identifiers"`
	Comments    string            `json:"comments"`
	Custom      map[string]any    `json:"custom"`
	FormatFiles []FormatFile      `json:"format_files"`
	CoverFile   string            `json:"cover_file"`
}

// ChapterDoc 是阅读器章节响应（docs/ebook_contract.md §3.4）。
type ChapterDoc struct {
	BookID        int64   `json:"book_id"`
	Format        string  `json:"format"`
	ChapterID     string  `json:"chapter_id"`
	Title         string  `json:"title"`
	Href          string  `json:"href"`
	CFIBase       string  `json:"cfi_base"`
	Content       string  `json:"content"`
	Text          string  `json:"text"`
	CharCount     int     `json:"char_count"`
	PrevChapterID *string `json:"prev_chapter_id"`
	NextChapterID *string `json:"next_chapter_id"`
}

// ChapterRef 是 manifest 响应中的章节摘要。
type ChapterRef struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Href    string `json:"href"`
	CFIBase string `json:"cfi_base"`
}

// ManifestResponse 是 CLI manifest 命令的响应数据。
type ManifestResponse struct {
	BookID    int64        `json:"book_id"`
	Format    string       `json:"format"`
	Spine     []SpineItem  `json:"spine"`
	TOC       []TOCNode    `json:"toc"`
	Resources []Resource   `json:"resources"`
	Chapters  []ChapterRef `json:"chapters"`
}

// ParseCoverInfo 是 parse 命令返回的封面元信息。
type ParseCoverInfo struct {
	MediaType string `json:"media_type"`
	Bytes     int    `json:"bytes"`
}

// ScrapeCandidate 是元数据刮削候选（Phase 2 使用）。
type ScrapeCandidate struct {
	Provider  string   `json:"provider"`
	Title     string   `json:"title"`
	Authors   []string `json:"authors"`
	Publisher string   `json:"publisher"`
	Pubdate   string   `json:"pubdate"`
	ISBN      string   `json:"isbn"`
	Tags      []string `json:"tags"`
	Language  string   `json:"language"`
	Rating    int      `json:"rating"`
	CoverURL  string   `json:"cover_url"`
	SourceURL string   `json:"source_url"`
	Score     float64  `json:"score"`
}

// NormalizeCollections 返回集合字段均已初始化为非 nil 的 Book 副本。
// 仅用于修正 nil slice/map，避免 JSON 中出现 null；不修改入参。
func NormalizeCollections(b Book) Book {
	if b.Metadata.Authors == nil {
		b.Metadata.Authors = []Author{}
	}
	if b.Metadata.Tags == nil {
		b.Metadata.Tags = []string{}
	}
	if b.Metadata.Identifiers == nil {
		b.Metadata.Identifiers = map[string]string{}
	}
	if b.Metadata.Custom == nil {
		b.Metadata.Custom = map[string]any{}
	}
	if b.Manifest == nil {
		b.Manifest = []ManifestItem{}
	}
	for i := range b.Manifest {
		if b.Manifest[i].Properties == nil {
			b.Manifest[i].Properties = []string{}
		}
	}
	if b.Spine == nil {
		b.Spine = []SpineItem{}
	}
	if b.Guide == nil {
		b.Guide = []GuideRef{}
	}
	if b.Resources == nil {
		b.Resources = []Resource{}
	}
	if b.TOC == nil {
		b.TOC = []TOCNode{}
	} else {
		b.TOC = normalizeTOC(b.TOC)
	}
	if b.Chapters == nil {
		b.Chapters = []Chapter{}
	}
	if b.ResourceData == nil {
		b.ResourceData = map[string]ResourcePayload{}
	}
	return b
}

func normalizeTOC(nodes []TOCNode) []TOCNode {
	out := make([]TOCNode, len(nodes))
	for i, n := range nodes {
		if n.Children == nil {
			n.Children = []TOCNode{}
		} else {
			n.Children = normalizeTOC(n.Children)
		}
		out[i] = n
	}
	return out
}
