package crawler

import (
	"fmt"
	"log/slog"
	"net/url"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html"

	"backlink-domain-hunter/internal/models"
)

// socialRootDomains is the exact social ignore list from docs/04 §2.4,
// compared at eTLD+1 level. It applies only when cfg.ExcludeSocial is true.
var socialRootDomains = map[string]struct{}{
	"facebook.com":  {},
	"fb.com":        {},
	"youtube.com":   {},
	"youtu.be":      {},
	"x.com":         {},
	"twitter.com":   {},
	"instagram.com": {},
	"tiktok.com":    {},
	"line.me":       {},
	"lin.ee":        {},
	"linkedin.com":  {},
	"pinterest.com": {},
}

var boilerplateParts = map[string]struct{}{
	"header":     {},
	"footer":     {},
	"sidebar":    {},
	"widget":     {},
	"menu":       {},
	"navbar":     {},
	"breadcrumb": {},
	"comment":    {},
}

var contentPartPairs = [][2]string{
	{"entry", "content"},
	{"post", "content"},
	{"article", "body"},
}

func classifyPlacementAttr(value string) (boilerplate, content bool) {
	for _, token := range strings.Fields(strings.ToLower(value)) {
		parts := strings.Split(token, "-")
		elementorWidget := len(parts) >= 2 && parts[0] == "elementor" && parts[1] == "widget"
		if token == "content" {
			content = true
		}
		for i, part := range parts {
			if part == "prose" {
				content = true
			}
			if !(elementorWidget && part == "widget") {
				if _, ok := boilerplateParts[part]; ok {
					boilerplate = true
				}
			}
			if i+1 < len(parts) {
				for _, pair := range contentPartPairs {
					if parts[i] == pair[0] && parts[i+1] == pair[1] {
						content = true
					}
				}
			}
		}
	}
	return boilerplate, content
}

const (
	maxAnchorRunes  = 150
	maxContextRunes = 200
	noAnchorText    = "[Image/No Anchor]"
)

// ExtractedLink is one classified <a href> found on a page. URL is absolute
// (resolved against <base href> when present); Host is the lowercase target
// hostname without port; RootDomain is its eTLD+1.
type ExtractedLink struct {
	URL         string
	Host        string
	RootDomain  string
	AnchorText  string
	Placement   models.LinkPlacement
	LinkType    string // "dofollow" | "nofollow"
	Rel         string // raw rel attribute, trimmed
	Internal    bool   // target eTLD+1 == source eTLD+1
	ContextText string
}

// ExtractResult partitions the links of a page the way docs/04 §2.4
// specifies: same-eTLD+1 links are internal (crawl queue), the rest are
// outbound (checker queue), minus ignored social/custom hosts.
type ExtractResult struct {
	Internal []ExtractedLink
	Outbound []ExtractedLink
}

func ignoreHostRoot(entry string) (string, error) {
	s := strings.TrimSpace(entry)
	if s == "" {
		return "", fmt.Errorf("crawler: empty ignore host")
	}
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil && u.Host != "" {
			s = u.Host
		}
	} else if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	return ExtractRootDomain(s)
}

// ExtractLinks parses html with goquery and extracts every a[href],
// resolving relative URLs against <base href> (itself resolved against
// sourceURL) or sourceURL. Non-http(s) targets, empty hrefs and targets
// whose eTLD+1 cannot be derived are skipped. Outbound links whose eTLD+1 is
// in cfg.CustomIgnoreHosts (always) or in the social list (when
// cfg.ExcludeSocial) are dropped. Pure function: no network, no state.
func ExtractLinks(html string, sourceURL string, cfg models.ScanConfig) (ExtractResult, error) {
	var res ExtractResult

	src, err := url.Parse(strings.TrimSpace(sourceURL))
	if err != nil {
		return res, fmt.Errorf("crawler: parse source URL %q: %w", sourceURL, err)
	}
	if src.Scheme != "http" && src.Scheme != "https" {
		return res, fmt.Errorf("crawler: unsupported source scheme %q in %q", src.Scheme, sourceURL)
	}
	sourceRoot, err := ExtractRootDomain(src.Hostname())
	if err != nil {
		return res, fmt.Errorf("crawler: source root domain of %q: %w", sourceURL, err)
	}

	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return res, fmt.Errorf("crawler: parse HTML of %q: %w", sourceURL, err)
	}

	// <base href> overrides the resolution base; the first one wins and a
	// relative base is itself resolved against the source URL.
	base := src
	if href, ok := doc.Find("base[href]").First().Attr("href"); ok {
		if href = strings.TrimSpace(href); href != "" {
			if bu, err := url.Parse(href); err == nil {
				base = src.ResolveReference(bu)
			}
		}
	}

	// Custom ignore hosts are normalized to eTLD+1 so "www.google.com"
	// ignores every subdomain of google.com.
	ignored := make(map[string]struct{}, len(cfg.CustomIgnoreHosts))
	for _, h := range cfg.CustomIgnoreHosts {
		root, err := ignoreHostRoot(h)
		if err != nil {
			slog.Warn("crawler: skip invalid ignore host", "entry", h, "error", err)
			continue
		}
		ignored[root] = struct{}{}
	}

	doc.Find("a[href]").Each(func(_ int, a *goquery.Selection) {
		href, _ := a.Attr("href")
		if href = strings.TrimSpace(href); href == "" {
			return
		}
		ref, err := url.Parse(href)
		if err != nil {
			return // unparseable href: skip this link, keep the page
		}
		abs := base.ResolveReference(ref)
		if abs.Scheme != "http" && abs.Scheme != "https" {
			return
		}
		abs.Host = strings.ToLower(abs.Host) // canonical host for dedup; port kept
		host := strings.ToLower(abs.Hostname())
		root, err := ExtractRootDomain(host)
		if err != nil {
			return // cannot derive eTLD+1: cannot classify, skip
		}
		rel, _ := a.Attr("rel")
		link := ExtractedLink{
			URL:         abs.String(),
			Host:        host,
			RootDomain:  root,
			AnchorText:  ExtractAnchorText(a),
			Placement:   ClassifyPlacement(a),
			LinkType:    ClassifyLinkType(rel),
			Rel:         strings.TrimSpace(rel),
			Internal:    root == sourceRoot,
			ContextText: ExtractContextText(a),
		}
		if link.Internal {
			res.Internal = append(res.Internal, link)
			return
		}
		if _, ok := ignored[root]; ok {
			return
		}
		if cfg.ExcludeSocial {
			if _, ok := socialRootDomains[root]; ok {
				return
			}
		}
		res.Outbound = append(res.Outbound, link)
	})
	return res, nil
}

// ClassifyPlacement walks the ancestor elements of a link (docs/04 §2.4):
// any <header>/<footer>/<nav>/<aside> ancestor or boilerplate class/id match
// yields BOILERPLATE; otherwise any <article>/<main> ancestor or content
// class/id match yields CONTENT; otherwise UNKNOWN. Boilerplate wins over
// content when both match (e.g. an <article> inside a sidebar widget).
func ClassifyPlacement(a *goquery.Selection) models.LinkPlacement {
	boilerplate, content := false, false
	a.Parents().Each(func(_ int, p *goquery.Selection) {
		if n := p.Get(0); n != nil && n.Type == html.ElementNode {
			switch n.Data {
			case "header", "footer", "nav", "aside":
				boilerplate = true
			case "article", "main":
				content = true
			}
		}
		class, _ := p.Attr("class")
		id, _ := p.Attr("id")
		classBoiler, classContent := classifyPlacementAttr(class)
		idBoiler, idContent := classifyPlacementAttr(id)
		boilerplate = boilerplate || classBoiler || idBoiler
		content = content || classContent || idContent
	})
	switch {
	case boilerplate:
		return models.PlacementBoilerplate
	case content:
		return models.PlacementContent
	default:
		return models.PlacementUnknown
	}
}

// ClassifyLinkType maps a rel attribute to "nofollow" when it contains
// nofollow, sponsored or ugc (case-insensitive, token-wise), else "dofollow"
// (docs/04 §2.4).
func ClassifyLinkType(rel string) string {
	for _, tok := range strings.Fields(strings.ToLower(rel)) {
		switch tok {
		case "nofollow", "sponsored", "ugc":
			return "nofollow"
		}
	}
	return "dofollow"
}

// ExtractAnchorText returns the trimmed link text; when empty it falls back
// to the first non-empty img[alt], then aria-label, then title, then
// "[Image/No Anchor]". The result is capped at 150 characters (runes, so
// Thai text is never cut mid-codepoint) per docs/04 §2.4.
func ExtractAnchorText(a *goquery.Selection) string {
	text := strings.TrimSpace(a.Text())
	if text == "" {
		a.Find("img[alt]").EachWithBreak(func(_ int, img *goquery.Selection) bool {
			if alt, ok := img.Attr("alt"); ok {
				if alt = strings.TrimSpace(alt); alt != "" {
					text = alt
					return false
				}
			}
			return true
		})
	}
	if text == "" {
		if v, ok := a.Attr("aria-label"); ok {
			text = strings.TrimSpace(v)
		}
	}
	if text == "" {
		if v, ok := a.Attr("title"); ok {
			text = strings.TrimSpace(v)
		}
	}
	if text == "" {
		text = noAnchorText
	}
	if r := []rune(text); len(r) > maxAnchorRunes {
		text = string(r[:maxAnchorRunes])
	}
	return text
}

func ExtractContextText(a *goquery.Selection) string {
	var blockText string
	a.Parents().EachWithBreak(func(_ int, p *goquery.Selection) bool {
		n := p.Get(0)
		if n == nil || n.Type != html.ElementNode {
			return true
		}
		switch n.Data {
		case "p", "li", "td", "div":
			if txt := strings.TrimSpace(p.Text()); txt != "" {
				blockText = txt
				return false
			}
		}
		return true
	})
	if blockText == "" {
		return ""
	}
	return trimContextText(blockText, maxContextRunes)
}

func trimContextText(text string, max int) string {
	text = strings.Join(strings.Fields(text), " ")
	r := []rune(text)
	if len(r) <= max {
		return text
	}
	cut := string(r[:max])
	if i := strings.LastIndex(cut, " "); i > 0 {
		cut = cut[:i]
	}
	return strings.TrimSpace(cut)
}
