package crawler

import (
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"

	"backlink-domain-hunter/internal/models"
)

// wantLink is the expected shape of one outbound link in TestExtractor.
type wantLink struct {
	url       string
	root      string
	anchor    string
	placement models.LinkPlacement
	linkType  string
	rel       string
}

// socialLinksHTML builds one link per social host from docs/04 §2.4 (in
// www-subdomain form to exercise eTLD+1 matching) plus one non-social link.
func socialLinksHTML() string {
	hosts := []string{
		"facebook.com", "fb.com", "youtube.com", "youtu.be",
		"x.com", "twitter.com", "instagram.com", "tiktok.com",
		"line.me", "lin.ee", "linkedin.com", "pinterest.com",
	}
	var b strings.Builder
	for _, h := range hosts {
		b.WriteString(`<a href="https://www.` + h + `/page">` + h + `</a>`)
	}
	b.WriteString(`<a href="https://other.co.th/keep">keep</a>`)
	return b.String()
}

// TestExtractor covers the exact docs/06 §2.1 cases (article→CONTENT,
// footer→BOILERPLATE, rel="noopener sponsored"→nofollow, img alt→anchor)
// plus base href, relative resolution, scheme skipping, social on/off and
// customIgnoreHosts eTLD+1 matching. All fixtures are offline HTML strings.
func TestExtractor(t *testing.T) {
	cases := []struct {
		name         string
		html         string
		sourceURL    string // defaults to https://example.co.th/
		cfg          models.ScanConfig
		wantInternal []string
		wantOutbound []wantLink
		check        func(*testing.T, ExtractResult) // overrides want lists when set
		wantErr      bool
	}{
		{
			name: "article link is CONTENT (docs/06)",
			html: `<article><p><a href="https://other.co.th/post">Read more</a></p></article>`,
			wantOutbound: []wantLink{
				{url: "https://other.co.th/post", root: "other.co.th", anchor: "Read more", placement: models.PlacementContent, linkType: "dofollow"},
			},
		},
		{
			name: "footer link is BOILERPLATE (docs/06)",
			html: `<footer><a href="https://other.co.th/about">About</a></footer>`,
			wantOutbound: []wantLink{
				{url: "https://other.co.th/about", root: "other.co.th", anchor: "About", placement: models.PlacementBoilerplate, linkType: "dofollow"},
			},
		},
		{
			name: "rel noopener sponsored is nofollow (docs/06)",
			html: `<a href="https://other.co.th/x" rel="noopener sponsored">Ad</a>`,
			wantOutbound: []wantLink{
				{url: "https://other.co.th/x", root: "other.co.th", anchor: "Ad", placement: models.PlacementUnknown, linkType: "nofollow", rel: "noopener sponsored"},
			},
		},
		{
			name: "img alt becomes anchor (docs/06)",
			html: `<a href="https://other.co.th/x"><img alt="Banner Logo"></a>`,
			wantOutbound: []wantLink{
				{url: "https://other.co.th/x", root: "other.co.th", anchor: "Banner Logo", placement: models.PlacementUnknown, linkType: "dofollow"},
			},
		},
		{
			name:         "same eTLD+1 subdomains are internal",
			html:         `<a href="https://shop.example.co.th/item">Shop</a>`,
			sourceURL:    "https://blog.example.co.th/post",
			wantInternal: []string{"https://shop.example.co.th/item"},
		},
		{
			name: "different eTLD+1 under .co.th is outbound",
			html: `<a href="https://other.co.th/">Other</a>`,
			wantOutbound: []wantLink{
				{url: "https://other.co.th/", root: "other.co.th", anchor: "Other", placement: models.PlacementUnknown, linkType: "dofollow"},
			},
		},
		{
			name:         "relative URLs resolved against source",
			html:         `<a href="/about">A</a><a href="sub/x">B</a><a href="../up">C</a><a href="?q=1">D</a>`,
			sourceURL:    "https://example.co.th/dir/page",
			wantInternal: []string{"https://example.co.th/about", "https://example.co.th/dir/sub/x", "https://example.co.th/up", "https://example.co.th/dir/page?q=1"},
		},
		{
			name:         "absolute base href used for resolution",
			html:         `<base href="https://cdn.example.co.th/assets/"><a href="page.html">P</a>`,
			wantInternal: []string{"https://cdn.example.co.th/assets/page.html"},
		},
		{
			name:         "relative base href resolved against source",
			html:         `<base href="/static/"><a href="doc.html">D</a>`,
			sourceURL:    "https://example.co.th/dir/page",
			wantInternal: []string{"https://example.co.th/static/doc.html"},
		},
		{
			name: "base href does not alter absolute hrefs",
			html: `<base href="https://cdn.example.co.th/"><a href="https://other.co.th/x">X</a>`,
			wantOutbound: []wantLink{
				{url: "https://other.co.th/x", root: "other.co.th", anchor: "X", placement: models.PlacementUnknown, linkType: "dofollow"},
			},
		},
		{
			name: "non-http(s) schemes skipped",
			html: `<a href="mailto:user@example.com">mail</a><a href="javascript:void(0)">js</a><a href="tel:+6612345678">tel</a><a href="ftp://other.co.th/file">ftp</a><a href="data:text/html,hi">data</a><a href="https://other.co.th/ok">ok</a>`,
			wantOutbound: []wantLink{
				{url: "https://other.co.th/ok", root: "other.co.th", anchor: "ok", placement: models.PlacementUnknown, linkType: "dofollow"},
			},
		},
		{
			name: "empty and whitespace hrefs skipped",
			html: `<a href="">x</a><a href="   ">y</a>`,
		},
		{
			name: "social filtered when ExcludeSocial on",
			html: socialLinksHTML(),
			cfg:  models.ScanConfig{ExcludeSocial: true},
			wantOutbound: []wantLink{
				{url: "https://other.co.th/keep", root: "other.co.th", anchor: "keep", placement: models.PlacementUnknown, linkType: "dofollow"},
			},
		},
		{
			name: "social kept when ExcludeSocial off",
			html: socialLinksHTML(),
			cfg:  models.ScanConfig{ExcludeSocial: false},
			check: func(t *testing.T, res ExtractResult) {
				if len(res.Outbound) != 13 {
					t.Fatalf("ExcludeSocial=false: got %d outbound links, want 13 (12 social + 1 other)", len(res.Outbound))
				}
				if len(res.Internal) != 0 {
					t.Fatalf("got %d internal links, want 0", len(res.Internal))
				}
			},
		},
		{
			name: "customIgnoreHosts matched at eTLD+1 (www.google.com -> google.com)",
			html: `<a href="https://mail.google.com/mail">mail</a><a href="https://google.com/">g</a><a href="https://www.google.com/search">s</a><a href="https://other.co.th/ok">ok</a>`,
			cfg:  models.ScanConfig{CustomIgnoreHosts: []string{"www.google.com"}},
			wantOutbound: []wantLink{
				{url: "https://other.co.th/ok", root: "other.co.th", anchor: "ok", placement: models.PlacementUnknown, linkType: "dofollow"},
			},
		},
		{
			name: "custom ignore and social filter combine",
			html: `<a href="https://google.com/">g</a><a href="https://www.facebook.com/p">fb</a><a href="https://other.co.th/ok">ok</a>`,
			cfg:  models.ScanConfig{ExcludeSocial: true, CustomIgnoreHosts: []string{"www.google.com"}},
			wantOutbound: []wantLink{
				{url: "https://other.co.th/ok", root: "other.co.th", anchor: "ok", placement: models.PlacementUnknown, linkType: "dofollow"},
			},
		},
		{
			name: "custom ignore apex entry covers subdomains",
			html: `<a href="https://www.blocked.com/x">b</a><a href="https://other.co.th/ok">ok</a>`,
			cfg:  models.ScanConfig{CustomIgnoreHosts: []string{"blocked.com"}},
			wantOutbound: []wantLink{
				{url: "https://other.co.th/ok", root: "other.co.th", anchor: "ok", placement: models.PlacementUnknown, linkType: "dofollow"},
			},
		},
		{
			name:         "custom ignore does not drop internal links",
			html:         `<a href="https://shop.example.co.th/x">s</a>`,
			cfg:          models.ScanConfig{CustomIgnoreHosts: []string{"example.co.th"}},
			wantInternal: []string{"https://shop.example.co.th/x"},
		},
		{
			name: "nav header aside are BOILERPLATE",
			html: `<nav><a href="https://other.co.th/n">n</a></nav><header><a href="https://other.co.th/h">h</a></header><aside><a href="https://other.co.th/a">a</a></aside>`,
			wantOutbound: []wantLink{
				{url: "https://other.co.th/n", root: "other.co.th", anchor: "n", placement: models.PlacementBoilerplate, linkType: "dofollow"},
				{url: "https://other.co.th/h", root: "other.co.th", anchor: "h", placement: models.PlacementBoilerplate, linkType: "dofollow"},
				{url: "https://other.co.th/a", root: "other.co.th", anchor: "a", placement: models.PlacementBoilerplate, linkType: "dofollow"},
			},
		},
		{
			name: "main is CONTENT",
			html: `<main><a href="https://other.co.th/m">m</a></main>`,
			wantOutbound: []wantLink{
				{url: "https://other.co.th/m", root: "other.co.th", anchor: "m", placement: models.PlacementContent, linkType: "dofollow"},
			},
		},
		{
			name: "class and id regex classification",
			html: `<div id="sidebar"><a href="https://other.co.th/1">1</a></div>` +
				`<div class="entry-content"><a href="https://other.co.th/2">2</a></div>` +
				`<div class="widget"><a href="https://other.co.th/3">3</a></div>` +
				`<div class="post-content"><a href="https://other.co.th/4">4</a></div>` +
				`<div id="breadcrumb"><a href="https://other.co.th/5">5</a></div>` +
				`<div class="prose"><a href="https://other.co.th/6">6</a></div>` +
				`<div><a href="https://other.co.th/7">7</a></div>`,
			wantOutbound: []wantLink{
				{url: "https://other.co.th/1", root: "other.co.th", anchor: "1", placement: models.PlacementBoilerplate, linkType: "dofollow"},
				{url: "https://other.co.th/2", root: "other.co.th", anchor: "2", placement: models.PlacementContent, linkType: "dofollow"},
				{url: "https://other.co.th/3", root: "other.co.th", anchor: "3", placement: models.PlacementBoilerplate, linkType: "dofollow"},
				{url: "https://other.co.th/4", root: "other.co.th", anchor: "4", placement: models.PlacementContent, linkType: "dofollow"},
				{url: "https://other.co.th/5", root: "other.co.th", anchor: "5", placement: models.PlacementBoilerplate, linkType: "dofollow"},
				{url: "https://other.co.th/6", root: "other.co.th", anchor: "6", placement: models.PlacementContent, linkType: "dofollow"},
				{url: "https://other.co.th/7", root: "other.co.th", anchor: "7", placement: models.PlacementUnknown, linkType: "dofollow"},
			},
		},
		{
			name: "boilerplate ancestor wins over content ancestor",
			html: `<div id="sidebar"><article><a href="https://other.co.th/x">x</a></article></div>`,
			wantOutbound: []wantLink{
				{url: "https://other.co.th/x", root: "other.co.th", anchor: "x", placement: models.PlacementBoilerplate, linkType: "dofollow"},
			},
		},
		{
			name: "anchor fallbacks aria-label title and placeholder",
			html: `<a href="https://other.co.th/1" aria-label="Label"><img></a>` +
				`<a href="https://other.co.th/2" title="Title"></a>` +
				`<a href="https://other.co.th/3"></a>` +
				`<a href="https://other.co.th/4">   <img alt="  "></a>`,
			wantOutbound: []wantLink{
				{url: "https://other.co.th/1", root: "other.co.th", anchor: "Label", placement: models.PlacementUnknown, linkType: "dofollow"},
				{url: "https://other.co.th/2", root: "other.co.th", anchor: "Title", placement: models.PlacementUnknown, linkType: "dofollow"},
				{url: "https://other.co.th/3", root: "other.co.th", anchor: "[Image/No Anchor]", placement: models.PlacementUnknown, linkType: "dofollow"},
				{url: "https://other.co.th/4", root: "other.co.th", anchor: "[Image/No Anchor]", placement: models.PlacementUnknown, linkType: "dofollow"},
			},
		},
		{
			name: "rel ugc and nofollow map to nofollow, noopener stays dofollow",
			html: `<a href="https://other.co.th/1" rel="ugc">1</a><a href="https://other.co.th/2" rel="nofollow">2</a><a href="https://other.co.th/3" rel="noopener noreferrer">3</a>`,
			wantOutbound: []wantLink{
				{url: "https://other.co.th/1", root: "other.co.th", anchor: "1", placement: models.PlacementUnknown, linkType: "nofollow", rel: "ugc"},
				{url: "https://other.co.th/2", root: "other.co.th", anchor: "2", placement: models.PlacementUnknown, linkType: "nofollow", rel: "nofollow"},
				{url: "https://other.co.th/3", root: "other.co.th", anchor: "3", placement: models.PlacementUnknown, linkType: "dofollow", rel: "noopener noreferrer"},
			},
		},
		{
			name: "anchor capped at 150 runes (Thai)",
			html: `<a href="https://other.co.th/x">` + strings.Repeat("ก", 200) + `</a>`,
			wantOutbound: []wantLink{
				{url: "https://other.co.th/x", root: "other.co.th", anchor: strings.Repeat("ก", 150), placement: models.PlacementUnknown, linkType: "dofollow"},
			},
		},
		{
			name:      "non-http source URL rejected",
			html:      `<a href="https://other.co.th/x">x</a>`,
			sourceURL: "ftp://example.co.th/",
			wantErr:   true,
		},
		{
			name:      "source without derivable root rejected",
			html:      `<a href="https://other.co.th/x">x</a>`,
			sourceURL: "https://localhost/",
			wantErr:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			source := tc.sourceURL
			if source == "" {
				source = "https://example.co.th/"
			}
			res, err := ExtractLinks(tc.html, source, tc.cfg)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ExtractLinks(%q) = %+v, want error", source, res)
				}
				return
			}
			if err != nil {
				t.Fatalf("ExtractLinks unexpected error: %v", err)
			}
			if tc.check != nil {
				tc.check(t, res)
				return
			}
			if len(res.Internal) != len(tc.wantInternal) {
				t.Fatalf("internal count = %d, want %d (%+v)", len(res.Internal), len(tc.wantInternal), res.Internal)
			}
			for i, want := range tc.wantInternal {
				if res.Internal[i].URL != want {
					t.Errorf("internal[%d].URL = %q, want %q", i, res.Internal[i].URL, want)
				}
				if !res.Internal[i].Internal {
					t.Errorf("internal[%d].Internal = false, want true", i)
				}
			}
			if len(res.Outbound) != len(tc.wantOutbound) {
				t.Fatalf("outbound count = %d, want %d (%+v)", len(res.Outbound), len(tc.wantOutbound), res.Outbound)
			}
			for i, want := range tc.wantOutbound {
				got := res.Outbound[i]
				if got.Internal {
					t.Errorf("outbound[%d].Internal = true, want false", i)
				}
				if got.URL != want.url {
					t.Errorf("outbound[%d].URL = %q, want %q", i, got.URL, want.url)
				}
				if got.RootDomain != want.root {
					t.Errorf("outbound[%d].RootDomain = %q, want %q", i, got.RootDomain, want.root)
				}
				if got.AnchorText != want.anchor {
					t.Errorf("outbound[%d].AnchorText = %q, want %q", i, got.AnchorText, want.anchor)
				}
				if got.Placement != want.placement {
					t.Errorf("outbound[%d].Placement = %q, want %q", i, got.Placement, want.placement)
				}
				if got.LinkType != want.linkType {
					t.Errorf("outbound[%d].LinkType = %q, want %q", i, got.LinkType, want.linkType)
				}
				if got.Rel != want.rel {
					t.Errorf("outbound[%d].Rel = %q, want %q", i, got.Rel, want.rel)
				}
			}
		})
	}
}

// TestExtractLinksHostAndPort pins Host (lowercase, port-free) versus URL
// (absolute, port preserved).
func TestExtractLinksHostAndPort(t *testing.T) {
	res, err := ExtractLinks(
		`<a href="https://Other.co.th:8443/x">X</a>`,
		"https://example.co.th/",
		models.ScanConfig{},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Outbound) != 1 {
		t.Fatalf("outbound count = %d, want 1", len(res.Outbound))
	}
	got := res.Outbound[0]
	if got.Host != "other.co.th" {
		t.Errorf("Host = %q, want other.co.th", got.Host)
	}
	if got.URL != "https://other.co.th:8443/x" {
		t.Errorf("URL = %q, want https://other.co.th:8443/x", got.URL)
	}
	if got.RootDomain != "other.co.th" {
		t.Errorf("RootDomain = %q, want other.co.th", got.RootDomain)
	}
}

func TestClassifyLinkType(t *testing.T) {
	cases := []struct {
		rel  string
		want string
	}{
		{"", "dofollow"},
		{"noopener", "dofollow"},
		{"noopener noreferrer", "dofollow"},
		{"nofollow", "nofollow"},
		{"sponsored", "nofollow"},
		{"ugc", "nofollow"},
		{"noopener sponsored", "nofollow"},
		{"NOFOLLOW", "nofollow"},
		{"  nofollow   ugc  ", "nofollow"},
		{"nofollownoopener", "dofollow"}, // token-wise match, not substring
	}
	for _, tc := range cases {
		t.Run(tc.rel, func(t *testing.T) {
			if got := ClassifyLinkType(tc.rel); got != tc.want {
				t.Fatalf("ClassifyLinkType(%q) = %q, want %q", tc.rel, got, tc.want)
			}
		})
	}
}

func TestExtractAnchorText(t *testing.T) {
	cases := []struct {
		name string
		html string
		want string
	}{
		{"text trimmed", `<a>  Hello  </a>`, "Hello"},
		{"img alt fallback", `<a><img alt="Banner Logo"></a>`, "Banner Logo"},
		{"first non-empty alt wins", `<a><img alt=""><img alt="Second"></a>`, "Second"},
		{"aria-label fallback", `<a aria-label="Label"><img></a>`, "Label"},
		{"title fallback", `<a title="Title"></a>`, "Title"},
		{"text beats attributes", `<a title="T">Text<img alt="A"></a>`, "Text"},
		{"alt beats aria-label", `<a aria-label="L"><img alt="A"></a>`, "A"},
		{"aria-label beats title", `<a aria-label="L" title="T"></a>`, "L"},
		{"placeholder when nothing", `<a></a>`, "[Image/No Anchor]"},
		{"whitespace text falls back", `<a>   </a>`, "[Image/No Anchor]"},
		{"ascii capped at 150", `<a>` + strings.Repeat("x", 200) + `</a>`, strings.Repeat("x", 150)},
		{"thai capped at 150 runes", `<a>` + strings.Repeat("ก", 200) + `</a>`, strings.Repeat("ก", 150)},
		{"exactly 150 kept", `<a>` + strings.Repeat("y", 150) + `</a>`, strings.Repeat("y", 150)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := goquery.NewDocumentFromReader(strings.NewReader(tc.html))
			if err != nil {
				t.Fatal(err)
			}
			if got := ExtractAnchorText(doc.Find("a").First()); got != tc.want {
				t.Fatalf("ExtractAnchorText(%q) = %q, want %q", tc.html, got, tc.want)
			}
		})
	}
}

func TestClassifyPlacementTokenizeAmendmentB(t *testing.T) {
	cases := []struct {
		name string
		attr string
		want models.LinkPlacement
	}{
		{"elementor_widget_text_editor_unknown", `class="elementor-widget-text-editor"`, models.PlacementUnknown},
		{"elementor_widget_nav_menu_boilerplate", `class="elementor-widget-nav-menu"`, models.PlacementBoilerplate},
		{"align_content_center_unknown", `class="align-content-center"`, models.PlacementUnknown},
		{"bare_content_token_content", `class="content"`, models.PlacementContent},
		{"wp_block_post_content_content", `class="wp-block-post-content"`, models.PlacementContent},
		{"prose_slate_content", `class="prose-slate"`, models.PlacementContent},
		{"bare_elementor_widget_unknown", `class="elementor-widget"`, models.PlacementUnknown},
		{"content_wrapper_unknown", `class="content-wrapper"`, models.PlacementUnknown},
		{"non_consecutive_post_content_unknown", `class="post-foo-content"`, models.PlacementUnknown},
		{"uppercase_entry_content_content", `class="ENTRY-CONTENT"`, models.PlacementContent},
		{"article_body_content", `class="article-body"`, models.PlacementContent},
		{"elementor_widget_sidebar_boilerplate", `class="elementor-widget-sidebar"`, models.PlacementBoilerplate},
		{"id_sidebar_boilerplate", `id="sidebar"`, models.PlacementBoilerplate},
		{"id_entry_content_content", `id="entry-content"`, models.PlacementContent},
		{"multi_class_boilerplate_wins", `class="entry-content sidebar"`, models.PlacementBoilerplate},
		{"multi_class_content_and_unknown", `class="prose align-content-center"`, models.PlacementContent},
		{"nav_menu_boilerplate", `class="nav-menu"`, models.PlacementBoilerplate},
		{"widget_area_boilerplate", `class="widget-area"`, models.PlacementBoilerplate},
		{"plain_div_unknown", `class="wrapper"`, models.PlacementUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			html := `<div ` + tc.attr + `><a href="https://other.co.th/x">x</a></div>`
			res, err := ExtractLinks(html, "https://example.co.th/", models.ScanConfig{})
			if err != nil {
				t.Fatalf("ExtractLinks: %v", err)
			}
			if len(res.Outbound) != 1 {
				t.Fatalf("outbound count = %d, want 1", len(res.Outbound))
			}
			if got := res.Outbound[0].Placement; got != tc.want {
				t.Fatalf("%s: placement = %q, want %q", tc.attr, got, tc.want)
			}
		})
	}
}
