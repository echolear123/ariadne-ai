package codec

import "testing"

func TestRenderMarkdown(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "heading paragraph and inline",
			in:   "# Title\n\nHello **bold** and *em* with `code`.",
			want: "<h1>Title</h1>\n<p>Hello <strong>bold</strong> and <em>em</em> with <code>code</code>.</p>\n",
		},
		{
			name: "list and code fence",
			in:   "- one\n- two\n\n```go\nfmt.Println(1 < 2)\n```\n",
			want: "<ul>\n<li>one</li>\n<li>two</li>\n</ul>\n<pre><code>fmt.Println(1 &lt; 2)</code></pre>\n",
		},
		{
			name: "link safety and html escape",
			in:   "[ok](https://example.com) [bad](javascript:alert) <script>x</script>",
			want: "<p><a href=\"https://example.com\" rel=\"noopener noreferrer\">ok</a> <a href=\"#\" rel=\"noopener noreferrer\">bad</a> &lt;script&gt;x&lt;/script&gt;</p>\n",
		},
		{
			name: "ordered list and quote",
			in:   "1. first\n2. second\n\n> quoted text",
			want: "<ol>\n<li>first</li>\n<li>second</li>\n</ol>\n<blockquote><p>quoted text</p></blockquote>\n",
		},
		{
			name: "hr and heading levels",
			in:   "### Sub\n---\ntext",
			want: "<h3>Sub</h3>\n<hr/>\n<p>text</p>\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RenderMarkdown(tc.in); got != tc.want {
				t.Fatalf("RenderMarkdown(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
