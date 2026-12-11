package crawler

// JS renderer for the crawl engine (docs/04-backend-go-spec.md §2.3,
// docs/02 risks #4 and #5, docs/00-build-plan.md M5).
//
// RodRenderer implements the crawl engine's PageRenderer contract by method
// set (structural typing — the interface itself is declared by the engine):
//
//	Render(ctx context.Context, rawURL string, cfg models.ScanConfig) (html string, err error)

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/go-rod/rod/lib/proto"

	"backlink-domain-hunter/internal/models"
)

const (
	renderNavigateTimeout = 20 * time.Second       // step 1: Navigate cap
	renderIdleWindow      = 500 * time.Millisecond // step 3: least idle time
	renderIdleCap         = 5 * time.Second        // step 3: max wait
	renderScrollWait      = 600 * time.Millisecond // step 5: lazy-load settle
	renderTotalTimeout    = 30 * time.Second
	renderWaitLoadCap     = 10 * time.Second
	renderHTMLCap         = 10 * time.Second
	maxScrollPasses       = 5
)

// blockedResourceTypes are failed outright; document/script/xhr/fetch (and
// everything else) stay enabled so Next.js hydration still works.
var blockedResourceTypes = []proto.NetworkResourceType{
	proto.NetworkResourceTypeImage,
	proto.NetworkResourceTypeMedia,
	proto.NetworkResourceTypeFont,
	proto.NetworkResourceTypeStylesheet,
}

// trackerDomains are blocked on every resource type, apex and subdomains.
var trackerDomains = []string{
	"google-analytics.com",
	"googletagmanager.com",
	"facebook.net",
}

// shouldBlockRequest is the hijack rule table: block Image/Media/Font/
// Stylesheet anywhere, and block tracker domains (host == domain or a true
// subdomain of it) on any resource type. Pure function, tested offline.
func shouldBlockRequest(resourceType proto.NetworkResourceType, rawURL string) bool {
	for _, blocked := range blockedResourceTypes {
		if resourceType == blocked {
			return true
		}
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, domain := range trackerDomains {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}

// hijackHandler fails blocked requests with BlockedByClient and explicitly
// continues everything else (a rod handler that does nothing would fulfill
// the request with an empty 200 body).
func hijackHandler(h hijackedRequest) {
	if shouldBlockRequest(h.ResourceType(), h.URL()) {
		h.FailRequest(proto.NetworkErrorReasonBlockedByClient)
		return
	}
	h.ContinueRequest()
}

// installHijackRules registers one catch-all handler: empty pattern and empty
// resource type match every request (CDP wildcard semantics), and the rule
// table above decides block vs continue.
func installHijackRules(router hijackRouter) error {
	return router.Add("", "", hijackHandler)
}

// RodRenderer renders JS-heavy pages through the session's BrowserManager.
// Create one per scan session with NewRodRenderer and share it across the
// session's crawl workers; the manager keeps a single browser and caps
// concurrent tabs.
type RodRenderer struct {
	manager *BrowserManager
	// sleep is injectable so offline tests do not wait real time (docs/00 B22).
	sleep        func(ctx context.Context, d time.Duration) error
	totalTimeout time.Duration
}

// NewRodRenderer wires a renderer to its session's browser manager.
func NewRodRenderer(manager *BrowserManager) *RodRenderer {
	return &RodRenderer{manager: manager, sleep: rendererSleep, totalTimeout: renderTotalTimeout}
}

func (r *RodRenderer) Render(ctx context.Context, rawURL string, cfg models.ScanConfig) (PageResult, error) {
	if err := ctx.Err(); err != nil {
		return PageResult{}, err
	}
	if rawURL == "" {
		return PageResult{}, errors.New("crawler: render: empty URL")
	}
	total := r.totalTimeout
	if total <= 0 {
		total = renderTotalTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, total)
	defer cancel()

	tab, err := r.manager.acquireTab(ctx)
	if err != nil {
		return PageResult{}, fmt.Errorf("crawler: render %s: %w", rawURL, err)
	}
	defer r.manager.releaseTab(tab)

	page := tab.Context(ctx)

	router := page.HijackRequests()
	if err := installHijackRules(router); err != nil {
		return PageResult{}, fmt.Errorf("crawler: render %s: hijack setup: %w", rawURL, err)
	}
	go router.Run()
	defer func() {
		if err := router.Stop(); err != nil {
			slog.Debug("crawler: stop hijack router", "url", rawURL, "error", err)
		}
	}()

	if err := page.Timeout(renderNavigateTimeout).Navigate(rawURL); err != nil {
		return PageResult{}, fmt.Errorf("crawler: render %s: navigate: %w", rawURL, err)
	}
	if err := page.Timeout(renderWaitLoadCap).WaitLoad(); err != nil {
		return PageResult{}, fmt.Errorf("crawler: render %s: wait load: %w", rawURL, err)
	}
	page.Timeout(renderIdleCap).WaitRequestIdle(renderIdleWindow, nil, nil)()
	if err := r.sleep(ctx, time.Duration(cfg.JSRenderWaitMs)*time.Millisecond); err != nil {
		return PageResult{}, fmt.Errorf("crawler: render %s: %w", rawURL, err)
	}
	if cfg.AutoScroll {
		prevHeight := -1
		for pass := 0; pass < maxScrollPasses; pass++ {
			if err := page.Eval(`() => window.scrollTo(0, document.body.scrollHeight)`); err != nil {
				return PageResult{}, fmt.Errorf("crawler: render %s: auto scroll: %w", rawURL, err)
			}
			if err := r.sleep(ctx, renderScrollWait); err != nil {
				return PageResult{}, fmt.Errorf("crawler: render %s: %w", rawURL, err)
			}
			height, err := page.EvalInt(`() => document.body.scrollHeight`)
			if err != nil {
				return PageResult{}, fmt.Errorf("crawler: render %s: scroll height: %w", rawURL, err)
			}
			if height == prevHeight {
				break
			}
			prevHeight = height
		}
	}
	html, err := page.Timeout(renderHTMLCap).HTML()
	if err != nil {
		return PageResult{}, fmt.Errorf("crawler: render %s: html: %w", rawURL, err)
	}
	info, err := page.Info()
	if err != nil {
		return PageResult{}, fmt.Errorf("crawler: render %s: info: %w", rawURL, err)
	}
	if isWAFChallenge(info.Title, html) {
		return PageResult{}, fmt.Errorf("crawler: render %s: WAF challenge detected", rawURL)
	}
	finalURL := info.URL
	if finalURL == "" {
		finalURL = rawURL
	}
	return PageResult{HTML: html, FinalURL: finalURL}, nil
}

var wafTitleMarkers = []string{
	"just a moment",
	"attention required",
	"checking your browser",
	"verify you are human",
	"access denied",
	"ddos protection",
}

var wafHTMLMarkers = []string{
	"just a moment",
	"checking your browser",
	"cf-chl-",
	"challenge-platform",
	"cf-mitigated",
}

func isWAFChallenge(title, html string) bool {
	lt := strings.ToLower(title)
	for _, m := range wafTitleMarkers {
		if strings.Contains(lt, m) {
			return true
		}
	}
	head := html
	if len(head) > 4096 {
		head = head[:4096]
	}
	lh := strings.ToLower(head)
	for _, m := range wafHTMLMarkers {
		if strings.Contains(lh, m) {
			return true
		}
	}
	return false
}

// rendererSleep waits d unless ctx finishes first.
func rendererSleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
