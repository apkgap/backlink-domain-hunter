package crawler

import (
	"strings"
	"testing"

	"backlink-domain-hunter/internal/models"
)

func outboundContext(t *testing.T, html string) string {
	t.Helper()
	res, err := ExtractLinks(html, "https://source.com/post", models.ScanConfig{})
	if err != nil {
		t.Fatalf("ExtractLinks: %v", err)
	}
	if len(res.Outbound) != 1 {
		t.Fatalf("outbound = %d, want 1", len(res.Outbound))
	}
	return res.Outbound[0].ContextText
}

func TestExtractContextTextBlockParents(t *testing.T) {
	cases := []struct {
		name string
		html string
		want string
	}{
		{"p", `<p>Why they linked: <a href="https://target.com/x">ref</a> is useful.</p>`, "Why they linked: ref is useful."},
		{"li", `<ul><li>See <a href="https://target.com/x">ref</a> for details.</li></ul>`, "See ref for details."},
		{"td", `<table><tr><td>Cell text <a href="https://target.com/x">ref</a> here.</td></tr></table>`, "Cell text ref here."},
		{"div", `<div>Block text <a href="https://target.com/x">ref</a> end.</div>`, "Block text ref end."},
		{"nearest_p_wins_over_div", `<div>outer<div><p>inner <a href="https://target.com/x">ref</a> text</p></div></div>`, "inner ref text"},
		{"no_block_parent_empty", `<body><a href="https://target.com/x">ref</a></body>`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := outboundContext(t, tc.html)
			if got != tc.want {
				t.Fatalf("ContextText = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestExtractContextTextNormalizesWhitespace(t *testing.T) {
	html := "<p>line one\n\t  <a href=\"https://target.com/x\">ref</a>   line two</p>"
	got := outboundContext(t, html)
	if got != "line one ref line two" {
		t.Fatalf("ContextText = %q, want collapsed whitespace", got)
	}
}

func TestExtractContextTextTrimsAtWordBoundary(t *testing.T) {
	long := strings.Repeat("word ", 80)
	html := "<p>" + long + "<a href=\"https://target.com/x\">ref</a></p>"
	got := outboundContext(t, html)
	r := []rune(got)
	if len(r) > 200 {
		t.Fatalf("ContextText length = %d runes, want <= 200", len(r))
	}
	if len(r) == 0 {
		t.Fatal("ContextText empty, want trimmed prefix")
	}
	if strings.HasSuffix(got, "wor") || strings.HasSuffix(got, "wo") || strings.HasSuffix(got, "w") {
		t.Fatalf("ContextText %q cut mid-word", got)
	}
	normalized := strings.Join(strings.Fields(long+"ref"), " ")
	if !strings.HasPrefix(normalized, got) {
		t.Fatalf("ContextText %q is not a prefix of the normalized block text", got)
	}
}
