package crawler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"

	"backlink-domain-hunter/internal/httpx"
	"backlink-domain-hunter/internal/models"
	"backlink-domain-hunter/internal/storage"
)

type PageResult struct {
	HTML       string
	FinalURL   string
	StatusCode int
}

type PageRenderer interface {
	Render(ctx context.Context, rawURL string, cfg models.ScanConfig) (PageResult, error)
}

var _ PageRenderer = (*FastFetcher)(nil)

var ErrWAFBlocked = errors.New("crawler: BLOCKED_WAF")

func isWAFCode(code int) bool {
	return code == http.StatusForbidden || code == http.StatusTooManyRequests || code == http.StatusServiceUnavailable
}

const (
	defaultMaxPagesPerSite = 100
	defaultFastWorkers     = 5
	defaultJSWorkers       = 2
	defaultMinDelayMs      = models.DefaultMinDelayMs
	defaultMaxDelayMs      = models.DefaultMaxDelayMs
	hybridLinkThreshold    = 5
	popMaxRetries          = 3
)

type EngineOption func(*Engine)

func WithOnLinks(fn func(ctx context.Context, links []models.OutboundLink) error) EngineOption {
	return func(e *Engine) {
		if fn != nil {
			e.onLinks = fn
		}
	}
}

func WithOnProgress(fn func(models.ProgressPayload)) EngineOption {
	return func(e *Engine) {
		if fn != nil {
			e.onProgress = fn
		}
	}
}

func WithSleeper(fn func(ctx context.Context, d time.Duration) error) EngineOption {
	return func(e *Engine) {
		if fn != nil {
			e.sleep = fn
		}
	}
}

func WithClock(now func() time.Time) EngineOption {
	return func(e *Engine) {
		if now != nil {
			e.now = now
		}
	}
}

func WithHTTPClient(c *http.Client) EngineOption {
	return func(e *Engine) {
		if c != nil {
			e.httpClient = c
		}
	}
}

type Engine struct {
	store      *storage.Store
	renderer   PageRenderer
	onLinks    func(ctx context.Context, links []models.OutboundLink) error
	onProgress func(models.ProgressPayload)
	sleep      func(ctx context.Context, d time.Duration) error
	now        func() time.Time
	httpClient *http.Client
	fast       *FastFetcher
	discoverer *SitemapDiscoverer
	popFn      func(ctx context.Context, jobID int64) (storage.QueueEntry, bool, error)
}

func NewEngine(store *storage.Store, renderer PageRenderer, opts ...EngineOption) *Engine {
	e := &Engine{
		store:      store,
		renderer:   renderer,
		sleep:      engineSleep,
		now:        time.Now,
		httpClient: &http.Client{Transport: httpx.NewChromeTransport()},
	}
	for _, fn := range opts {
		fn(e)
	}
	e.fast = NewFastFetcher(WithFetcherHTTPClient(e.httpClient))
	e.discoverer = NewSitemapDiscoverer(e.httpClient)
	e.popFn = store.PopNextURL
	return e
}

func engineSleep(ctx context.Context, d time.Duration) error {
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

type crawlRun struct {
	jobID      int64
	cfg        models.ScanConfig
	mu         sync.Mutex
	cond       *sync.Cond
	inFlight   int
	discovered int
	scanned    int
	processed  map[string]int
	seen       map[string]struct{}
	gates      map[string]chan struct{}

	totalOutbound   int
	broken404Count  int
	deadDomainCount int
	availableCount  int
}

func normalizeScanConfig(cfg models.ScanConfig) models.ScanConfig {
	if cfg.Mode == "" {
		cfg.Mode = models.CrawlModeHybrid
	}
	if cfg.MaxPagesPerSite <= 0 {
		cfg.MaxPagesPerSite = defaultMaxPagesPerSite
	}
	if cfg.CrawlWorkers <= 0 {
		if cfg.Mode == models.CrawlModeJS {
			cfg.CrawlWorkers = defaultJSWorkers
		} else {
			cfg.CrawlWorkers = defaultFastWorkers
		}
	}
	if cfg.MinDelayMs <= 0 {
		cfg.MinDelayMs = defaultMinDelayMs
	}
	if cfg.MaxDelayMs <= 0 {
		cfg.MaxDelayMs = defaultMaxDelayMs
	}
	if cfg.MaxDelayMs < cfg.MinDelayMs {
		cfg.MaxDelayMs = cfg.MinDelayMs
	}
	return cfg
}

func (e *Engine) Run(ctx context.Context, jobID int64, cfg models.ScanConfig) error {
	cfg = normalizeScanConfig(cfg)
	job, err := e.store.GetJob(ctx, jobID)
	if err != nil {
		return err
	}
	rs := &crawlRun{
		jobID:      jobID,
		cfg:        cfg,
		discovered: job.PagesDiscovered,
		scanned:    job.PagesScanned,
		processed:  make(map[string]int),
		seen:       make(map[string]struct{}),
		gates:      make(map[string]chan struct{}),
	}
	rs.cond = sync.NewCond(&rs.mu)

	rs.mu.Lock()
	err = e.persistStatsLocked(ctx, rs, models.JobRunning)
	e.emitProgressLocked(ctx, rs, "", "DISCOVERY", models.JobRunning)
	rs.mu.Unlock()
	if err != nil {
		return err
	}

	remaining, err := e.store.QueueRemaining(ctx, jobID)
	if err != nil {
		return err
	}
	if rs.discovered < remaining+rs.scanned {
		rs.discovered = remaining + rs.scanned
	}
	if remaining == 0 && job.PagesDiscovered == 0 {
		if len(cfg.SeedURLs) == 0 {
			return errors.New("crawler: no seed URLs and empty crawl queue")
		}
		if err := e.seedQueue(ctx, rs); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}

	rs.mu.Lock()
	err = e.persistStatsLocked(ctx, rs, models.JobRunning)
	e.emitProgressLocked(ctx, rs, "", "DISCOVERY", models.JobRunning)
	rs.mu.Unlock()
	if err != nil {
		return err
	}

	if err := e.crawl(ctx, rs); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	e.sweepPending(ctx, rs)
	if ctx.Err() != nil {
		return ctx.Err()
	}

	rs.mu.Lock()
	err = e.persistStatsLocked(ctx, rs, models.JobCompleted)
	e.emitProgressLocked(ctx, rs, "", "DONE", models.JobCompleted)
	rs.mu.Unlock()
	return err
}

func (e *Engine) sweepPending(ctx context.Context, rs *crawlRun) {
	if e.onLinks == nil {
		return
	}
	seen := make(map[int64]bool)
	for {
		if ctx.Err() != nil {
			return
		}
		page, err := e.store.QueryLinks(ctx, models.LinkFilter{
			JobID: rs.jobID, Status: string(models.StatusPending),
			PageSize: 100, SortBy: "scanned_at", SortDir: "asc",
		})
		if err != nil {
			slog.Warn("crawler: sweep pending query failed", "job", rs.jobID, "error", err)
			return
		}
		var batch []models.OutboundLink
		for _, l := range page.Items {
			if !seen[l.ID] {
				seen[l.ID] = true
				batch = append(batch, l)
			}
		}
		if len(batch) == 0 {
			return
		}
		if err := e.onLinks(ctx, batch); err != nil {
			if ctx.Err() == nil {
				slog.Warn("crawler: sweep pending callback failed", "job", rs.jobID, "error", err)
			}
			return
		}
	}
}

func (e *Engine) seedQueue(ctx context.Context, rs *crawlRun) error {
	var fresh []storage.QueueItem
	for _, seed := range rs.cfg.SeedURLs {
		if err := ctx.Err(); err != nil {
			return err
		}
		seed = strings.TrimSpace(seed)
		if seed == "" {
			continue
		}
		if !strings.Contains(seed, "://") {
			seed = "https://" + seed
		}
		normSeed, err := NormalizeCrawlURL(seed)
		if err != nil {
			slog.Warn("crawler: skip invalid seed", "seed", seed, "error", err)
			continue
		}
		root, err := rootOfURL(normSeed)
		if err != nil {
			slog.Warn("crawler: skip seed without root domain", "seed", normSeed, "error", err)
			continue
		}
		var items []storage.QueueItem
		if rs.cfg.UseSitemap {
			urls, derr := e.discoverer.Discover(ctx, normSeed, rs.cfg.MaxPagesPerSite*3)
			if derr != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				slog.Warn("crawler: sitemap discovery failed", "seed", normSeed, "error", derr)
			} else if len(urls) > 0 {
				slog.Info("sitemap found", "seed", normSeed, "urls", len(urls))
			}
			for _, raw := range urls {
				n, nerr := NormalizeCrawlURL(raw)
				if nerr != nil {
					continue
				}
				r, rerr := rootOfURL(n)
				if rerr != nil || r != root {
					continue
				}
				items = append(items, storage.QueueItem{URL: n, Depth: 0})
			}
		}
		if len(items) == 0 {
			items = append(items, storage.QueueItem{URL: normSeed, Depth: 0})
		}
		for _, it := range items {
			if _, dup := rs.seen[it.URL]; dup {
				continue
			}
			rs.seen[it.URL] = struct{}{}
			fresh = append(fresh, it)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(fresh) == 0 {
		return nil
	}
	if err := e.store.EnqueueURLs(ctx, rs.jobID, fresh); err != nil {
		return fmt.Errorf("crawler: seed queue: %w", err)
	}
	rs.mu.Lock()
	rs.discovered += len(fresh)
	rs.mu.Unlock()
	return nil
}

func rootOfURL(rawURL string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	return ExtractRootDomain(u.Hostname())
}

func (e *Engine) crawl(ctx context.Context, rs *crawlRun) error {
	workCh := make(chan storage.QueueEntry)
	var wg sync.WaitGroup
	var popErr error
	for i := 0; i < rs.cfg.CrawlWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for entry := range workCh {
				scanned := e.processEntry(ctx, rs, entry)
				if !scanned && ctx.Err() != nil {
					e.requeueURL(context.WithoutCancel(ctx), rs.jobID, entry.URL)
				}
				rs.mu.Lock()
				rs.inFlight--
				if rs.inFlight == 0 {
					rs.cond.Broadcast()
				}
				rs.mu.Unlock()
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(workCh)
		stop := context.AfterFunc(ctx, func() {
			rs.mu.Lock()
			rs.cond.Broadcast()
			rs.mu.Unlock()
		})
		defer stop()
		claim := func() (storage.QueueEntry, bool, bool) {
			for attempt := 0; ; attempt++ {
				entry, ok, err := e.popFn(context.WithoutCancel(ctx), rs.jobID)
				if err == nil {
					if ctx.Err() != nil {
						if ok {
							e.requeueURL(context.WithoutCancel(ctx), rs.jobID, entry.URL)
						}
						return storage.QueueEntry{}, false, false
					}
					return entry, ok, true
				}
				if ctx.Err() != nil {
					return storage.QueueEntry{}, false, false
				}
				slog.Warn("crawler: pop queue failed", "job", rs.jobID, "error", err, "attempt", attempt+1)
				if attempt >= popMaxRetries {
					popErr = fmt.Errorf("crawler: pop queue failed after %d attempts: %w", attempt+1, err)
					return storage.QueueEntry{}, false, false
				}
				if serr := e.sleep(ctx, time.Duration(50*(attempt+1))*time.Millisecond); serr != nil {
					return storage.QueueEntry{}, false, false
				}
			}
		}
		for ctx.Err() == nil {
			entry, ok, proceed := claim()
			if !proceed {
				return
			}
			if !ok {
				rs.mu.Lock()
				for rs.inFlight > 0 && ctx.Err() == nil {
					rs.cond.Wait()
				}
				rs.mu.Unlock()
				if ctx.Err() != nil {
					return
				}
				entry, ok, proceed = claim()
				if !proceed || !ok {
					return
				}
			}
			rs.mu.Lock()
			rs.inFlight++
			rs.mu.Unlock()
			select {
			case workCh <- entry:
			case <-ctx.Done():
				e.requeueURL(context.WithoutCancel(ctx), rs.jobID, entry.URL)
				rs.mu.Lock()
				rs.inFlight--
				rs.cond.Broadcast()
				rs.mu.Unlock()
				return
			}
		}
	}()
	wg.Wait()
	return popErr
}

func (e *Engine) processEntry(ctx context.Context, rs *crawlRun, entry storage.QueueEntry) bool {
	if ctx.Err() != nil {
		return false
	}
	root, err := rootOfURL(entry.URL)
	if err != nil {
		slog.Warn("crawler: bad queued URL", "url", entry.URL, "error", err)
		e.markFailed(ctx, rs.jobID, entry.URL)
		return false
	}
	rs.mu.Lock()
	if rs.processed[root] >= rs.cfg.MaxPagesPerSite {
		rs.mu.Unlock()
		return false
	}
	rs.processed[root]++
	rs.seen[entry.URL] = struct{}{}
	rs.mu.Unlock()
	releaseSlot := func() {
		rs.mu.Lock()
		rs.processed[root]--
		rs.mu.Unlock()
	}

	page, err := e.fetchPage(ctx, rs, entry.URL)
	if err != nil {
		releaseSlot()
		if ctx.Err() != nil {
			return false
		}
		if errors.Is(err, ErrWAFBlocked) {
			slog.Warn("crawler: page blocked by WAF", "url", entry.URL, "status", models.StatusBlockedWAF, "error", err)
		} else {
			slog.Warn("crawler: fetch failed", "url", entry.URL, "error", err)
		}
		e.markFailed(ctx, rs.jobID, entry.URL)
		return false
	}
	html := page.HTML
	if int64(len(html)) > defaultFetchBodyLimit {
		html = html[:defaultFetchBodyLimit]
		slog.Warn("crawler: page HTML truncated at cap", "url", entry.URL, "limit", defaultFetchBodyLimit)
	}
	base := page.FinalURL
	if base == "" {
		base = entry.URL
	}
	res, err := ExtractLinks(html, base, rs.cfg)
	if err != nil {
		releaseSlot()
		if ctx.Err() != nil {
			return false
		}
		slog.Warn("crawler: extract failed", "url", entry.URL, "error", err)
		e.markFailed(ctx, rs.jobID, entry.URL)
		return false
	}
	rs.mu.Lock()
	rs.scanned++
	rs.mu.Unlock()

	if len(res.Outbound) > 0 && e.onLinks != nil {
		links := make([]models.OutboundLink, 0, len(res.Outbound))
		scannedAt := e.now().UTC().Format(time.RFC3339Nano)
		for _, l := range res.Outbound {
			links = append(links, models.OutboundLink{
				JobID:              rs.jobID,
				ScannedAt:          scannedAt,
				SourceRootDomain:   root,
				SourceURL:          entry.URL,
				TargetHost:         l.Host,
				TargetRootDomain:   l.RootDomain,
				TargetURL:          l.URL,
				AnchorText:         l.AnchorText,
				Placement:          l.Placement,
				LinkType:           l.LinkType,
				Rel:                l.Rel,
				ContextText:        l.ContextText,
				Status:             models.StatusPending,
				DomainAvailability: models.AvailUnchecked,
			})
		}
		if err := e.onLinks(ctx, links); err != nil {
			if ctx.Err() != nil {
				return false
			}
			slog.Warn("crawler: onLinks callback failed", "url", entry.URL, "error", err)
		}
	}

	rs.mu.Lock()
	var items []storage.QueueItem
	if rs.processed[root] < rs.cfg.MaxPagesPerSite {
		for _, l := range res.Internal {
			n, nerr := NormalizeCrawlURL(l.URL)
			if nerr != nil {
				continue
			}
			if _, dup := rs.seen[n]; dup {
				continue
			}
			rs.seen[n] = struct{}{}
			rs.discovered++
			items = append(items, storage.QueueItem{URL: n, Depth: entry.Depth + 1})
		}
	}
	rs.mu.Unlock()
	if len(items) > 0 {
		if err := e.store.EnqueueURLs(ctx, rs.jobID, items); err != nil {
			if ctx.Err() == nil {
				slog.Warn("crawler: enqueue internal links failed", "url", entry.URL, "error", err)
			}
		}
	}
	e.reportPage(ctx, rs, entry.URL)
	return true
}

func (e *Engine) fetchPage(ctx context.Context, rs *crawlRun, rawURL string) (PageResult, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return PageResult{}, fmt.Errorf("crawler: parse page URL %q: %w", rawURL, err)
	}
	host := strings.ToLower(u.Host)
	rs.mu.Lock()
	gate := rs.gates[host]
	if gate == nil {
		gate = make(chan struct{}, 1)
		rs.gates[host] = gate
	}
	rs.mu.Unlock()

	select {
	case gate <- struct{}{}:
	case <-ctx.Done():
		return PageResult{}, ctx.Err()
	}
	defer func() { <-gate }()

	if err := e.sleep(ctx, e.jitterDelay(rs.cfg)); err != nil {
		return PageResult{}, err
	}
	switch rs.cfg.Mode {
	case models.CrawlModeJS:
		if e.renderer == nil {
			return PageResult{}, errors.New("crawler: JS_RENDER mode requires a PageRenderer")
		}
		return e.renderer.Render(ctx, rawURL, rs.cfg)
	case models.CrawlModeHybrid:
		res, err := e.fast.Render(ctx, rawURL, rs.cfg)
		challenged := isWAFCode(res.StatusCode) || isWAFChallenge("", res.HTML)
		if challenged && e.renderer != nil {
			rendered, rerr := e.renderer.Render(ctx, rawURL, rs.cfg)
			if rerr == nil && !isWAFChallenge("", rendered.HTML) {
				return rendered, nil
			}
			if ctx.Err() != nil {
				return PageResult{}, ctx.Err()
			}
			return PageResult{StatusCode: res.StatusCode}, fmt.Errorf("%w: fast fetch %d and render still challenged (render err: %v)", ErrWAFBlocked, res.StatusCode, rerr)
		}
		if err != nil {
			return PageResult{}, err
		}
		if challenged {
			return PageResult{StatusCode: res.StatusCode}, fmt.Errorf("%w: challenge body at HTTP %d", ErrWAFBlocked, res.StatusCode)
		}
		if e.renderer != nil && needsJSRender(res.HTML) {
			rendered, rerr := e.renderer.Render(ctx, rawURL, rs.cfg)
			if rerr == nil {
				return rendered, nil
			}
			if ctx.Err() != nil {
				return PageResult{}, rerr
			}
			slog.Warn("crawler: hybrid render failed, using fast HTML", "url", rawURL, "error", rerr)
		}
		return res, nil
	default:
		res, err := e.fast.Render(ctx, rawURL, rs.cfg)
		if isWAFCode(res.StatusCode) || isWAFChallenge("", res.HTML) {
			if err != nil {
				return PageResult{StatusCode: res.StatusCode}, fmt.Errorf("%w: %v", ErrWAFBlocked, err)
			}
			return PageResult{StatusCode: res.StatusCode}, fmt.Errorf("%w: challenge body at HTTP %d", ErrWAFBlocked, res.StatusCode)
		}
		return res, err
	}
}

func (e *Engine) jitterDelay(cfg models.ScanConfig) time.Duration {
	span := cfg.MaxDelayMs - cfg.MinDelayMs + 1
	return time.Duration(cfg.MinDelayMs+rand.IntN(span)) * time.Millisecond
}

const spaContainerSelector = "div#__next, div#root, div#__nuxt, div#___gatsby, div#app"

func needsJSRender(html string) bool {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return false
	}
	if doc.Find(spaContainerSelector).Length() == 0 {
		return false
	}
	hasContent := doc.Find("main, article").Length() > 0
	count := 0
	doc.Find("a[href]").Each(func(_ int, a *goquery.Selection) {
		if hasContent && a.Closest("main, article").Length() == 0 {
			return
		}
		href, _ := a.Attr("href")
		href = strings.TrimSpace(href)
		if href == "" || href == "#" || strings.HasPrefix(strings.ToLower(href), "javascript:") {
			return
		}
		count++
	})
	return count < hybridLinkThreshold
}

func (e *Engine) reportPage(ctx context.Context, rs *crawlRun, currentURL string) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	persistCtx := context.WithoutCancel(ctx)
	if err := e.persistStatsLocked(persistCtx, rs, models.JobRunning); err != nil {
		slog.Warn("crawler: persist page stats failed", "job", rs.jobID, "error", err)
	}
	e.emitProgressLocked(persistCtx, rs, currentURL, "CRAWLING", models.JobRunning)
}

func (e *Engine) persistStatsLocked(ctx context.Context, rs *crawlRun, status models.JobStatus) error {
	if err := e.store.UpdatePageStats(ctx, rs.jobID, rs.discovered, rs.scanned, status); err != nil {
		return err
	}
	job, err := e.store.GetJob(ctx, rs.jobID)
	if err != nil {
		return err
	}
	rs.totalOutbound = job.TotalOutbound
	rs.broken404Count = job.Broken404Count
	rs.deadDomainCount = job.DeadDomainCount
	rs.availableCount = job.AvailableCount
	return nil
}

func (e *Engine) emitProgressLocked(ctx context.Context, rs *crawlRun, currentURL, stage string, status models.JobStatus) {
	if e.onProgress == nil {
		return
	}
	remaining, err := e.store.QueueRemaining(ctx, rs.jobID)
	if err != nil {
		remaining = 0
		if ctx.Err() == nil {
			slog.Warn("crawler: count queue failed", "job", rs.jobID, "error", err)
		}
	}
	e.onProgress(models.ProgressPayload{
		JobID:           rs.jobID,
		Status:          status,
		CurrentURL:      currentURL,
		Stage:           stage,
		PagesDiscovered: rs.discovered,
		PagesScanned:    rs.scanned,
		QueueRemaining:  remaining,
		TotalOutbound:   rs.totalOutbound,
		Broken404Count:  rs.broken404Count,
		DeadDomainCount: rs.deadDomainCount,
		AvailableCount:  rs.availableCount,
	})
}

func (e *Engine) markFailed(ctx context.Context, jobID int64, rawURL string) {
	if ctx.Err() != nil {
		return
	}
	if err := e.store.MarkURLState(ctx, jobID, rawURL, storage.QueueFailed); err != nil {
		slog.Warn("crawler: mark url failed", "url", rawURL, "error", err)
	}
}

func (e *Engine) requeueURL(ctx context.Context, jobID int64, rawURL string) {
	if err := e.store.MarkURLState(ctx, jobID, rawURL, storage.QueueQueued); err != nil {
		slog.Warn("crawler: requeue cancelled url failed", "url", rawURL, "error", err)
	}
}
