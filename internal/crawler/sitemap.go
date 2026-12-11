package crawler

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"backlink-domain-hunter/internal/httpx"
	"backlink-domain-hunter/internal/models"
)

const (
	sitemapRequestTimeout = 8 * time.Second
	maxSitemapDepth       = 3
	maxSitemapDocs        = 100
	robotsBodyLimit       = 1 << 20
	sitemapBodyLimit      = 8 << 20
	defaultSitemapURLCap  = 300
)

type SitemapDiscoverer struct {
	client *http.Client
}

func NewSitemapDiscoverer(client *http.Client) *SitemapDiscoverer {
	if client == nil {
		client = &http.Client{Transport: httpx.NewChromeTransport()}
	}
	return &SitemapDiscoverer{client: client}
}

func (d *SitemapDiscoverer) Discover(ctx context.Context, seedURL string, maxURLs int) ([]string, error) {
	u, err := url.Parse(strings.TrimSpace(seedURL))
	if err != nil {
		return nil, fmt.Errorf("crawler: parse seed URL %q: %w", seedURL, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("crawler: unsupported seed scheme %q in %q", u.Scheme, seedURL)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("crawler: missing host in seed %q", seedURL)
	}
	if maxURLs <= 0 {
		maxURLs = defaultSitemapURLCap
	}
	origin := u.Scheme + "://" + u.Host

	type docRef struct {
		url   string
		depth int
	}
	var queue []docRef
	prefetched := make(map[string][]byte)

	if body, ok := d.fetch(ctx, origin+"/robots.txt", robotsBodyLimit); ok {
		for _, sm := range parseRobotsSitemaps(string(body)) {
			ref, err := url.Parse(sm)
			if err != nil {
				continue
			}
			queue = append(queue, docRef{url: u.ResolveReference(ref).String(), depth: 1})
		}
	}
	if len(queue) == 0 {
		for _, fallback := range []string{origin + "/sitemap.xml", origin + "/sitemap_index.xml"} {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			body, ok := d.fetch(ctx, fallback, sitemapBodyLimit)
			if !ok {
				continue
			}
			if _, _, err := parseSitemapXML(body); err != nil {
				continue
			}
			queue = append(queue, docRef{url: fallback, depth: 1})
			prefetched[fallback] = body
			break
		}
	}

	visited := make(map[string]bool)
	seenPage := make(map[string]bool)
	var pages []string
	docs := 0
	for len(queue) > 0 && len(pages) < maxURLs {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		doc := queue[0]
		queue = queue[1:]
		if visited[doc.url] {
			continue
		}
		visited[doc.url] = true
		docs++
		if docs > maxSitemapDocs {
			break
		}
		body, ok := prefetched[doc.url]
		if !ok {
			body, ok = d.fetch(ctx, doc.url, sitemapBodyLimit)
		}
		if !ok {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue
		}
		body, ok = gunzipIfNeeded(body)
		if !ok {
			continue
		}
		pageLocs, childLocs, err := parseSitemapXML(body)
		if err != nil {
			slog.Debug("crawler: skip unparseable sitemap", "url", doc.url, "error", err)
			continue
		}
		for _, p := range pageLocs {
			if len(pages) >= maxURLs {
				break
			}
			if !seenPage[p] {
				seenPage[p] = true
				pages = append(pages, p)
			}
		}
		if doc.depth < maxSitemapDepth {
			for _, c := range childLocs {
				if !visited[c] {
					queue = append(queue, docRef{url: c, depth: doc.depth + 1})
				}
			}
		}
	}
	return pages, nil
}

func (d *SitemapDiscoverer) fetch(ctx context.Context, rawURL string, limit int64) ([]byte, bool) {
	ctx, cancel := context.WithTimeout(ctx, sitemapRequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, false
	}
	models.ApplyBrowserHeaders(req.Header)
	resp, err := d.client.Do(req)
	if err != nil {
		slog.Debug("crawler: sitemap fetch failed", "url", rawURL, "error", err)
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		slog.Debug("crawler: sitemap read failed", "url", rawURL, "error", err)
		return nil, false
	}
	return body, true
}

func parseRobotsSitemaps(body string) []string {
	var out []string
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		field, value, ok := strings.Cut(line, ":")
		if !ok || !strings.EqualFold(strings.TrimSpace(field), "sitemap") {
			continue
		}
		if value = strings.TrimSpace(value); value != "" {
			out = append(out, value)
		}
	}
	return out
}

func gunzipIfNeeded(body []byte) ([]byte, bool) {
	if len(body) < 2 || body[0] != 0x1f || body[1] != 0x8b {
		return body, true
	}
	zr, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		return nil, false
	}
	defer zr.Close()
	out, err := io.ReadAll(io.LimitReader(zr, sitemapBodyLimit))
	if err != nil {
		return nil, false
	}
	return out, true
}

func parseSitemapXML(data []byte) (pages []string, children []string, err error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	kind := ""
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("crawler: parse sitemap XML: %w", err)
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch start.Name.Local {
		case "urlset":
			if kind == "" {
				kind = "urlset"
			}
		case "sitemapindex":
			if kind == "" {
				kind = "sitemapindex"
			}
		case "loc":
			var loc string
			if err := dec.DecodeElement(&loc, &start); err != nil {
				return nil, nil, fmt.Errorf("crawler: decode sitemap loc: %w", err)
			}
			loc = strings.TrimSpace(loc)
			if loc == "" {
				continue
			}
			if kind == "sitemapindex" {
				children = append(children, loc)
			} else {
				pages = append(pages, loc)
			}
		}
	}
	if kind == "" {
		return nil, nil, fmt.Errorf("crawler: not a urlset or sitemapindex document")
	}
	return pages, children, nil
}
