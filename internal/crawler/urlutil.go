// Package crawler implements the crawl pipeline: URL normalization, link
// extraction, discovery, fetching and the crawl engine. This file holds the
// pure URL/domain utilities (docs/04-backend-go-spec.md §2.1, plan B17/B20).
package crawler

import (
	"fmt"
	"net"
	"net/url"
	"path"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// maxCrawlURLLen caps the normalized URL length to prevent infinite-trap URLs
// (docs/04 §2.1). The check applies to the final normalized URL, i.e. after
// fragment/tracking stripping, so a long marketing URL that cleans up to a
// short page URL is still crawlable.
const maxCrawlURLLen = 250

// trackingParams is the FULL strip list from docs/04 §2.1 (binding decision
// B17); the shortened list in the prompts is not a reducible scope. Keys are
// matched case-insensitively.
var trackingParams = map[string]struct{}{
	"utm_source":   {},
	"utm_medium":   {},
	"utm_campaign": {},
	"utm_term":     {},
	"utm_content":  {},
	"fbclid":       {},
	"gclid":        {},
	"mc_cid":       {},
	"mc_eid":       {},
	"ref":          {},
}

// nonPageExtensions are file extensions that are never crawlable pages
// (docs/04 §2.1), matched case-insensitively on the URL path.
var nonPageExtensions = map[string]struct{}{
	"jpg":   {},
	"jpeg":  {},
	"png":   {},
	"gif":   {},
	"webp":  {},
	"svg":   {},
	"ico":   {},
	"pdf":   {},
	"zip":   {},
	"rar":   {},
	"mp4":   {},
	"mp3":   {},
	"css":   {},
	"js":    {},
	"woff2": {},
}

// ExtractRootDomain returns the registrable domain (eTLD+1) of host, e.g.
// "blog.example.co.th" -> "example.co.th". It lowercases the host, strips any
// port, and passes IP addresses through unchanged. It never strips "www."
// naively: publicsuffix.EffectiveTLDPlusOne handles multi-label public
// suffixes such as .co.th / .ac.th / .or.th / .com.au correctly (risk #1).
func ExtractRootDomain(host string) (string, error) {
	host = strings.ToLower(strings.TrimSpace(host))
	host = strings.TrimSuffix(host, ".") // tolerate a trailing DNS dot
	if host == "" {
		return "", fmt.Errorf("crawler: empty host")
	}
	// Strip the port when present ("example.com:443", "[::1]:8080").
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	} else if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1] // bare bracketed IPv6, e.g. "[::1]"
	}
	if net.ParseIP(host) != nil {
		return host, nil // IP passthrough (already lowercased)
	}
	root, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil {
		return "", fmt.Errorf("crawler: root domain of %q: %w", host, err)
	}
	return root, nil
}

// NormalizeCrawlURL canonicalizes an absolute http(s) page URL before it is
// queued (docs/04 §2.1, risk #10): drops the fragment, strips the full B17
// tracking-parameter list, sorts the remaining query parameters
// alphabetically, lowercases scheme/host, rejects non-page file extensions
// and rejects normalized URLs longer than 250 characters.
func NormalizeCrawlURL(rawURL string) (string, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return "", fmt.Errorf("crawler: empty URL")
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", fmt.Errorf("crawler: parse URL %q: %w", rawURL, err)
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("crawler: unsupported scheme %q in %q", u.Scheme, rawURL)
	}
	if u.Host == "" {
		return "", fmt.Errorf("crawler: missing host in %q", rawURL)
	}
	u.Host = strings.ToLower(u.Host)
	host := u.Host
	port := ""
	if h, p, err := net.SplitHostPort(host); err == nil {
		host, port = h, p
	}
	host = strings.TrimSuffix(host, ".")
	if (u.Scheme == "http" && port == "80") || (u.Scheme == "https" && port == "443") {
		port = ""
	}
	if port != "" {
		u.Host = net.JoinHostPort(host, port)
	} else {
		u.Host = host
	}

	// Drop the fragment.
	u.Fragment = ""
	u.RawFragment = ""

	// Strip tracking parameters, then let Encode sort the rest by key.
	q := u.Query()
	for key := range q {
		if _, ok := trackingParams[strings.ToLower(key)]; ok {
			delete(q, key)
		}
	}
	u.RawQuery = q.Encode()

	// Reject non-page file extensions.
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(u.Path), "."))
	if _, ok := nonPageExtensions[ext]; ok {
		return "", fmt.Errorf("crawler: non-page extension %q in %q", ext, rawURL)
	}

	out := u.String()
	if len(out) > maxCrawlURLLen {
		return "", fmt.Errorf("crawler: URL longer than %d characters (%d): %q", maxCrawlURLLen, len(out), out)
	}
	return out, nil
}
