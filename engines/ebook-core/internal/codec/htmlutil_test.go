package codec

import "testing"

func TestSanitizeHTMLFragment(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "removes script and event handlers",
			in:   `<p onclick="x()">Hi<script>alert(1)</script></p>`,
			want: `<p>Hi</p>`,
		},
		{
			name: "removes javascript urls",
			in:   `<a href="javascript:alert(1)">x</a><img src="javascript:x">`,
			want: `<a>x</a><img/>`,
		},
		{
			name: "keeps safe links and images",
			in:   `<a href="https://example.com">ok</a><img src="images/a.png" alt="a">`,
			want: `<a href="https://example.com">ok</a><img src="images/a.png" alt="a"/>`,
		},
		{
			name: "removes iframe and form",
			in:   `<iframe src="x"></iframe><form><input value="v"></form><p>keep</p>`,
			want: `<p>keep</p>`,
		},
		{
			name: "removes dangerous style",
			in:   `<p style="background:url(javascript:x)">x</p><p style="color:red">y</p>`,
			want: `<p>x</p><p style="color:red">y</p>`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SanitizeHTMLFragment(tc.in); got != tc.want {
				t.Fatalf("SanitizeHTMLFragment(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestTextFromHTMLFragment(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{name: "paragraphs", in: `<h1>Title</h1><p>First   line</p><p>Second<br>line</p>`, want: "Title\nFirst line\nSecond\nline"},
		{name: "ignores script", in: `<p>a</p><script>b</script>`, want: "a"},
		{name: "inline concat", in: `<p>Hello <b>bold</b> world</p>`, want: "Hello bold world"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := TextFromHTMLFragment(tc.in); got != tc.want {
				t.Fatalf("TextFromHTMLFragment(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestExtractXHTMLBody(t *testing.T) {
	doc := []byte(`<?xml version="1.0"?><html xmlns="http://www.w3.org/1999/xhtml"><head><title>T</title><style>.x{}</style></head><body><h1>Chapter One</h1><p>Hello <script>bad()</script>world.</p></body></html>`)
	res := ExtractXHTMLBody(doc)
	if res.Heading != "Chapter One" {
		t.Fatalf("Heading = %q", res.Heading)
	}
	if res.HTML != `<h1>Chapter One</h1><p>Hello world.</p>` {
		t.Fatalf("HTML = %q", res.HTML)
	}
	if res.Text != "Chapter One\nHello world." {
		t.Fatalf("Text = %q", res.Text)
	}
}

func TestRewriteResourceRefs(t *testing.T) {
	allowed := map[string]bool{"images/pic.png": true, "text/other.xhtml": true}
	fragment := `<p><img src="../images/pic.png" alt="p"><img src="https://example.com/a.png"><img src="missing.png"><a href="../images/pic.png">x</a></p>`
	got := RewriteResourceRefs(fragment, "text/ch1.xhtml", 12, "EPUB", allowed)
	want := `<p><img src="/api/library/books/12/resources/images/pic.png?format=EPUB" alt="p"/><img src="https://example.com/a.png"/><img src="missing.png"/><a href="../images/pic.png">x</a></p>`
	if got != want {
		t.Fatalf("RewriteResourceRefs = %q, want %q", got, want)
	}
}

func TestRewriteResourceURLBlocksTraversal(t *testing.T) {
	allowed := map[string]bool{"../secret": true, "images/ok.png": true}
	if _, ok := rewriteResourceURL("../../secret", "text", 1, "EPUB", allowed); ok {
		t.Fatalf("path traversal must be rejected")
	}
	if got, ok := rewriteResourceURL("../images/ok.png", "text", 1, "EPUB", allowed); !ok || got != "/api/library/books/1/resources/images/ok.png?format=EPUB" {
		t.Fatalf("rewrite ok = (%q,%v)", got, ok)
	}
}
