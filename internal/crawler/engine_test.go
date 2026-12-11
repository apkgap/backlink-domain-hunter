package crawler

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"backlink-domain-hunter/internal/models"
	"backlink-domain-hunter/internal/storage"
)

func newEngineStore(t *testing.T) *storage.Store {
	t.Helper()
	s, err := storage.Open(filepath.Join(t.TempDir(), "engine.db"),
		storage.WithBatchSize(1), storage.WithFlushInterval(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func noopSleeper(ctx context.Context, _ time.Duration) error {
	return ctx.Err()
}

type recordingSleeper struct {
	mu     sync.Mutex
	delays []time.Duration
}

func (s *recordingSleeper) sleep(ctx context.Context, d time.Duration) error {
	s.mu.Lock()
	s.delays = append(s.delays, d)
	s.mu.Unlock()
	return ctx.Err()
}

func (s *recordingSleeper) snapshot() []time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]time.Duration(nil), s.delays...)
}

type fakeRenderer struct {
	mu    sync.Mutex
	calls []string
	html  string
	err   error
}

func (r *fakeRenderer) Render(ctx context.Context, rawURL string, _ models.ScanConfig) (PageResult, error) {
	r.mu.Lock()
	r.calls = append(r.calls, rawURL)
	r.mu.Unlock()
	if r.err != nil {
		return PageResult{}, r.err
	}
	return PageResult{HTML: r.html, FinalURL: rawURL}, nil
}

func (r *fakeRenderer) rendered() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.calls...)
}

type engineSite struct {
	mu          sync.Mutex
	hits        map[string]int
	hostHits    map[string]int
	inflight    map[string]int
	maxInflight map[string]int
	delay       time.Duration
	mux         *http.ServeMux
}

func newEngineSite() *engineSite {
	return &engineSite{
		hits:        make(map[string]int),
		hostHits:    make(map[string]int),
		inflight:    make(map[string]int),
		maxInflight: make(map[string]int),
		mux:         http.NewServeMux(),
	}
}

func (s *engineSite) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.hits[r.URL.Path]++
	s.hostHits[r.Host]++
	s.inflight[r.Host]++
	if s.inflight[r.Host] > s.maxInflight[r.Host] {
		s.maxInflight[r.Host] = s.inflight[r.Host]
	}
	s.mu.Unlock()
	if s.delay > 0 {
		time.Sleep(s.delay)
	}
	s.mux.ServeHTTP(w, r)
	s.mu.Lock()
	s.inflight[r.Host]--
	s.mu.Unlock()
}

func (s *engineSite) hit(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[path]
}

func (s *engineSite) hostHitCount(host string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hostHits[host]
}

func (s *engineSite) maxConcurrent(host string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.maxInflight[host]
}

func (s *engineSite) pageHits(prefix string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	total := 0
	for p, n := range s.hits {
		if strings.HasPrefix(p, prefix) {
			total += n
		}
	}
	return total
}

func addSitemapPages(site *engineSite, n int) {
	site.mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "User-agent: *\nSitemap: http://%s/sitemap.xml\n", r.Host)
	})
	site.mux.HandleFunc("/sitemap.xml", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		var urls []string
		for i := 1; i <= n; i++ {
			urls = append(urls, fmt.Sprintf("http://%s/page/%d", r.Host, i))
		}
		fmt.Fprint(w, urlsetXML(urls...))
	})
	for i := 1; i <= n; i++ {
		num := i
		site.mux.HandleFunc(fmt.Sprintf("/page/%d", i), func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `<html><body><article><a href="https://target.example/x%d">out %d</a></article></body></html>`, num, num)
		})
	}
}

func engineTestCfg(seed string) models.ScanConfig {
	return models.ScanConfig{
		SeedURLs:        []string{seed},
		Mode:            models.CrawlModeFast,
		CrawlWorkers:    1,
		MaxPagesPerSite: 100,
		MinDelayMs:      500,
		MaxDelayMs:      1200,
		UseSitemap:      true,
	}
}

func TestEngineResumeAfterPause(t *testing.T) {
	site := newEngineSite()
	addSitemapPages(site, 30)
	srv := httptest.NewServer(site)
	defer srv.Close()
	store := newEngineStore(t)
	cfg := engineTestCfg(srv.URL + "/page/1")
	ctx := context.Background()
	jobID, err := store.CreateJob(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var once sync.Once
	eng := NewEngine(store, nil,
		WithSleeper(noopSleeper),
		WithOnProgress(func(p models.ProgressPayload) {
			if p.Stage == "CRAWLING" && p.PagesScanned >= 10 {
				once.Do(cancel)
			}
		}))
	err = eng.Run(runCtx, jobID, cfg)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("first Run err = %v, want context.Canceled", err)
	}
	for i := 1; i <= 10; i++ {
		if got := site.hit(fmt.Sprintf("/page/%d", i)); got != 1 {
			t.Fatalf("page %d hits after pause = %d, want 1", i, got)
		}
	}
	for i := 11; i <= 30; i++ {
		if got := site.hit(fmt.Sprintf("/page/%d", i)); got != 0 {
			t.Fatalf("page %d scanned before pause (hits %d)", i, got)
		}
	}
	remaining, err := store.QueueRemaining(ctx, jobID)
	if err != nil {
		t.Fatal(err)
	}
	if remaining != 20 {
		t.Fatalf("queue remaining after pause = %d, want 20", remaining)
	}
	job, err := store.GetJob(ctx, jobID)
	if err != nil {
		t.Fatal(err)
	}
	if job.Status != models.JobRunning {
		t.Fatalf("status after pause = %s, want RUNNING", job.Status)
	}
	if job.PagesScanned != 10 {
		t.Fatalf("pages scanned after pause = %d, want 10", job.PagesScanned)
	}

	eng2 := NewEngine(store, nil, WithSleeper(noopSleeper))
	if err := eng2.Run(ctx, jobID, cfg); err != nil {
		t.Fatalf("resume Run: %v", err)
	}
	for i := 1; i <= 30; i++ {
		if got := site.hit(fmt.Sprintf("/page/%d", i)); got != 1 {
			t.Fatalf("page %d total hits = %d, want exactly 1 (no re-scan)", i, got)
		}
	}
	if site.hit("/robots.txt") != 1 || site.hit("/sitemap.xml") != 1 {
		t.Fatalf("discovery re-ran on resume: robots=%d sitemap=%d", site.hit("/robots.txt"), site.hit("/sitemap.xml"))
	}
	job, err = store.GetJob(ctx, jobID)
	if err != nil {
		t.Fatal(err)
	}
	if job.Status != models.JobCompleted {
		t.Fatalf("status after resume = %s, want COMPLETED", job.Status)
	}
	if job.PagesScanned != 30 {
		t.Fatalf("pages scanned after resume = %d, want 30", job.PagesScanned)
	}
	remaining, err = store.QueueRemaining(ctx, jobID)
	if err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatalf("queue remaining after resume = %d, want 0", remaining)
	}
}

func TestEngineJitterBoundsAndPerHostDelays(t *testing.T) {
	siteA := newEngineSite()
	siteA.delay = 2 * time.Millisecond
	addSitemapPages(siteA, 3)
	srvA := httptest.NewServer(siteA)
	defer srvA.Close()
	siteB := newEngineSite()
	siteB.delay = 2 * time.Millisecond
	addSitemapPages(siteB, 3)
	srvB := httptest.NewServer(siteB)
	defer srvB.Close()

	store := newEngineStore(t)
	cfg := engineTestCfg(srvA.URL + "/page/1")
	cfg.SeedURLs = []string{srvA.URL + "/page/1", srvB.URL + "/page/1"}
	cfg.CrawlWorkers = 4
	cfg.MinDelayMs = 0
	cfg.MaxDelayMs = 0
	ctx := context.Background()
	jobID, err := store.CreateJob(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	sleeper := &recordingSleeper{}
	eng := NewEngine(store, nil, WithSleeper(sleeper.sleep))
	if err := eng.Run(ctx, jobID, cfg); err != nil {
		t.Fatal(err)
	}
	delays := sleeper.snapshot()
	if len(delays) != 6 {
		t.Fatalf("delay count = %d, want one per fetched page (6)", len(delays))
	}
	for _, d := range delays {
		if d < 800*time.Millisecond || d > 2500*time.Millisecond {
			t.Fatalf("jitter %v outside default bounds [800ms,2500ms]", d)
		}
	}
	hostA := strings.TrimPrefix(srvA.URL, "http://")
	hostB := strings.TrimPrefix(srvB.URL, "http://")
	if got := siteA.maxConcurrent(hostA); got != 1 {
		t.Fatalf("max concurrent requests to host A = %d, want 1 (per-host limiter)", got)
	}
	if got := siteB.maxConcurrent(hostB); got != 1 {
		t.Fatalf("max concurrent requests to host B = %d, want 1 (per-host limiter)", got)
	}
	if siteA.pageHits("/page/") != 3 || siteB.pageHits("/page/") != 3 {
		t.Fatalf("page hits A=%d B=%d, want 3 each", siteA.pageHits("/page/"), siteB.pageHits("/page/"))
	}
}

func TestEngineJitterCustomBounds(t *testing.T) {
	site := newEngineSite()
	addSitemapPages(site, 4)
	srv := httptest.NewServer(site)
	defer srv.Close()
	store := newEngineStore(t)
	cfg := engineTestCfg(srv.URL + "/page/1")
	cfg.MinDelayMs = 100
	cfg.MaxDelayMs = 200
	ctx := context.Background()
	jobID, err := store.CreateJob(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	sleeper := &recordingSleeper{}
	eng := NewEngine(store, nil, WithSleeper(sleeper.sleep))
	if err := eng.Run(ctx, jobID, cfg); err != nil {
		t.Fatal(err)
	}
	delays := sleeper.snapshot()
	if len(delays) != 4 {
		t.Fatalf("delay count = %d, want 4", len(delays))
	}
	for _, d := range delays {
		if d < 100*time.Millisecond || d > 200*time.Millisecond {
			t.Fatalf("jitter %v outside custom bounds [100ms,200ms]", d)
		}
	}
}

func hybridSite(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	pages := []struct {
		path string
		html string
	}{
		{"/spa", `<html><body><div id="__next"><a href="https://target.example/a">a</a><a href="https://target.example/b">b</a></div></body></html>`},
		{"/full", `<html><body><div id="__next"><a href="https://target.example/1">1</a><a href="https://target.example/2">2</a><a href="https://target.example/3">3</a><a href="https://target.example/4">4</a><a href="https://target.example/5">5</a><a href="https://target.example/6">6</a></div></body></html>`},
		{"/plain", `<html><body><div><a href="https://target.example/c">c</a><a href="https://target.example/d">d</a></div></body></html>`},
		{"/rootdiv", `<html><body><div id="root"><a href="https://target.example/e">e</a></div></body></html>`},
	}
	mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "Sitemap: http://%s/sitemap.xml\n", r.Host)
	})
	mux.HandleFunc("/sitemap.xml", func(w http.ResponseWriter, r *http.Request) {
		var urls []string
		for _, p := range pages {
			urls = append(urls, "http://"+r.Host+p.path)
		}
		fmt.Fprint(w, urlsetXML(urls...))
	})
	for _, p := range pages {
		html := p.html
		mux.HandleFunc(p.path, func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, html)
		})
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestEngineHybridHookB21(t *testing.T) {
	srv := hybridSite(t)
	store := newEngineStore(t)
	cfg := engineTestCfg(srv.URL + "/spa")
	cfg.Mode = models.CrawlModeHybrid
	ctx := context.Background()
	jobID, err := store.CreateJob(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	renderer := &fakeRenderer{html: `<html><body><div id="__next"><a href="https://rendered.example/r1">r1</a><a href="https://rendered.example/r2">r2</a><a href="https://rendered.example/r3">r3</a><a href="https://rendered.example/r4">r4</a><a href="https://rendered.example/r5">r5</a><a href="https://rendered.example/r6">r6</a></div></body></html>`}
	var mu sync.Mutex
	var links []models.OutboundLink
	eng := NewEngine(store, renderer,
		WithSleeper(noopSleeper),
		WithOnLinks(func(_ context.Context, batch []models.OutboundLink) error {
			mu.Lock()
			links = append(links, batch...)
			mu.Unlock()
			return nil
		}))
	if err := eng.Run(ctx, jobID, cfg); err != nil {
		t.Fatal(err)
	}
	calls := renderer.rendered()
	want := []string{srv.URL + "/spa", srv.URL + "/rootdiv"}
	if len(calls) != len(want) {
		t.Fatalf("renderer calls = %v, want %v", calls, want)
	}
	for i := range want {
		if calls[i] != want[i] {
			t.Fatalf("renderer calls = %v, want %v", calls, want)
		}
	}
	bySource := make(map[string][]string)
	for _, l := range links {
		bySource[l.SourceURL] = append(bySource[l.SourceURL], l.TargetRootDomain)
	}
	for _, src := range []string{srv.URL + "/spa", srv.URL + "/rootdiv"} {
		for _, root := range bySource[src] {
			if root != "rendered.example" {
				t.Fatalf("hybrid page %s used fast HTML links: %v", src, bySource[src])
			}
		}
	}
	for _, src := range []string{srv.URL + "/full", srv.URL + "/plain"} {
		for _, root := range bySource[src] {
			if root != "target.example" {
				t.Fatalf("non-trigger page %s links = %v", src, bySource[src])
			}
		}
	}
	job, err := store.GetJob(ctx, jobID)
	if err != nil {
		t.Fatal(err)
	}
	if job.PagesScanned != 4 {
		t.Fatalf("pages scanned = %d, want 4", job.PagesScanned)
	}
}

func TestEngineHybridRendererErrorFallsBackToFastHTML(t *testing.T) {
	srv := hybridSite(t)
	store := newEngineStore(t)
	cfg := engineTestCfg(srv.URL + "/spa")
	cfg.Mode = models.CrawlModeHybrid
	ctx := context.Background()
	jobID, err := store.CreateJob(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	renderer := &fakeRenderer{err: errors.New("no browser")}
	var mu sync.Mutex
	var links []models.OutboundLink
	eng := NewEngine(store, renderer,
		WithSleeper(noopSleeper),
		WithOnLinks(func(_ context.Context, batch []models.OutboundLink) error {
			mu.Lock()
			links = append(links, batch...)
			mu.Unlock()
			return nil
		}))
	if err := eng.Run(ctx, jobID, cfg); err != nil {
		t.Fatal(err)
	}
	if len(renderer.rendered()) != 2 {
		t.Fatalf("renderer calls = %v, want 2 trigger attempts", renderer.rendered())
	}
	if len(links) == 0 {
		t.Fatal("fast HTML links must survive a renderer failure")
	}
	for _, l := range links {
		if l.TargetRootDomain != "target.example" {
			t.Fatalf("unexpected link root %q", l.TargetRootDomain)
		}
	}
	job, err := store.GetJob(ctx, jobID)
	if err != nil {
		t.Fatal(err)
	}
	if job.PagesScanned != 4 {
		t.Fatalf("pages scanned = %d, want 4", job.PagesScanned)
	}
}

func TestEngineFastModeNeverRenders(t *testing.T) {
	srv := hybridSite(t)
	store := newEngineStore(t)
	cfg := engineTestCfg(srv.URL + "/spa")
	ctx := context.Background()
	jobID, err := store.CreateJob(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	renderer := &fakeRenderer{html: "<html></html>"}
	eng := NewEngine(store, renderer, WithSleeper(noopSleeper))
	if err := eng.Run(ctx, jobID, cfg); err != nil {
		t.Fatal(err)
	}
	if len(renderer.rendered()) != 0 {
		t.Fatalf("FAST_HTTP called renderer: %v", renderer.rendered())
	}
}

func TestEngineJSModeUsesRendererOnly(t *testing.T) {
	srv := hybridSite(t)
	store := newEngineStore(t)
	cfg := engineTestCfg(srv.URL + "/spa")
	cfg.Mode = models.CrawlModeJS
	ctx := context.Background()
	jobID, err := store.CreateJob(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	renderer := &fakeRenderer{html: `<html><body><a href="https://rendered.example/j">j</a></body></html>`}
	eng := NewEngine(store, renderer, WithSleeper(noopSleeper))
	if err := eng.Run(ctx, jobID, cfg); err != nil {
		t.Fatal(err)
	}
	if len(renderer.rendered()) != 4 {
		t.Fatalf("JS_RENDER renderer calls = %d, want 4", len(renderer.rendered()))
	}
}

func TestEngineSitemapCapAndPageCap(t *testing.T) {
	site := newEngineSite()
	addSitemapPages(site, 30)
	srv := httptest.NewServer(site)
	defer srv.Close()
	store := newEngineStore(t)
	cfg := engineTestCfg(srv.URL + "/page/1")
	cfg.MaxPagesPerSite = 5
	ctx := context.Background()
	jobID, err := store.CreateJob(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(store, nil, WithSleeper(noopSleeper))
	if err := eng.Run(ctx, jobID, cfg); err != nil {
		t.Fatal(err)
	}
	job, err := store.GetJob(ctx, jobID)
	if err != nil {
		t.Fatal(err)
	}
	if job.PagesDiscovered != 15 {
		t.Fatalf("pages discovered = %d, want sitemap cap 5*3=15", job.PagesDiscovered)
	}
	if job.PagesScanned != 5 {
		t.Fatalf("pages scanned = %d, want MaxPagesPerSite 5", job.PagesScanned)
	}
	if got := site.pageHits("/page/"); got != 5 {
		t.Fatalf("page fetches = %d, want 5", got)
	}
	remaining, err := store.QueueRemaining(ctx, jobID)
	if err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatalf("queue remaining = %d, want 0 (cap-skipped URLs are consumed as VISITED)", remaining)
	}
	if job.Status != models.JobCompleted {
		t.Fatalf("status = %s, want COMPLETED", job.Status)
	}
}

func TestEnginePerRootDomainCap(t *testing.T) {
	site := newEngineSite()
	hosts := map[string]bool{"site-a.test": true, "site-b.test": true}
	site.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if !hosts[r.Host] {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path != "/" {
			fmt.Fprint(w, "<html><body>leaf</body></html>")
			return
		}
		var b strings.Builder
		b.WriteString("<html><body>")
		for i := 1; i <= 5; i++ {
			fmt.Fprintf(&b, `<a href="/p%d">p%d</a>`, i, i)
		}
		b.WriteString("</body></html>")
		fmt.Fprint(w, b.String())
	})
	srv := httptest.NewServer(site)
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, dialAddr string) (net.Conn, error) {
			host, _, err := net.SplitHostPort(dialAddr)
			if err != nil {
				return nil, err
			}
			var d net.Dialer
			if hosts[host] {
				return d.DialContext(ctx, network, addr)
			}
			return d.DialContext(ctx, network, dialAddr)
		},
	}}
	store := newEngineStore(t)
	cfg := models.ScanConfig{
		SeedURLs:        []string{"http://site-a.test/", "http://site-b.test/"},
		Mode:            models.CrawlModeFast,
		CrawlWorkers:    2,
		MaxPagesPerSite: 2,
		UseSitemap:      false,
	}
	ctx := context.Background()
	jobID, err := store.CreateJob(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(store, nil, WithSleeper(noopSleeper), WithHTTPClient(client))
	if err := eng.Run(ctx, jobID, cfg); err != nil {
		t.Fatal(err)
	}
	if got := site.hostHitCount("site-a.test"); got != 2 {
		t.Fatalf("site-a.test fetches = %d, want 2 (per-root cap)", got)
	}
	if got := site.hostHitCount("site-b.test"); got != 2 {
		t.Fatalf("site-b.test fetches = %d, want 2 (per-root cap)", got)
	}
	job, err := store.GetJob(ctx, jobID)
	if err != nil {
		t.Fatal(err)
	}
	if job.PagesScanned != 4 {
		t.Fatalf("pages scanned = %d, want 2 per root domain (4 total)", job.PagesScanned)
	}
}

func TestEngineCancelStopsPromptlyWithoutLeaks(t *testing.T) {
	before := runtime.NumGoroutine()
	site := newEngineSite()
	site.delay = 30 * time.Millisecond
	addSitemapPages(site, 30)
	srv := httptest.NewServer(site)
	defer srv.Close()
	store := newEngineStore(t)
	cfg := engineTestCfg(srv.URL + "/page/1")
	cfg.CrawlWorkers = 5
	ctx := context.Background()
	jobID, err := store.CreateJob(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	time.AfterFunc(60*time.Millisecond, cancel)
	eng := NewEngine(store, nil, WithSleeper(noopSleeper))
	done := make(chan error, 1)
	go func() { done <- eng.Run(runCtx, jobID, cfg) }()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run err = %v, want context.Canceled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not return within 3s of cancellation (goroutine leak)")
	}
	cancel()
	time.Sleep(100 * time.Millisecond)
	if after := runtime.NumGoroutine(); after > before+12 {
		t.Fatalf("goroutines grew from %d to %d after cancelled Run", before, after)
	}
	if err := eng.Run(ctx, jobID, cfg); err != nil {
		t.Fatalf("engine must be reusable after cancellation: %v", err)
	}
	job, err := store.GetJob(ctx, jobID)
	if err != nil {
		t.Fatal(err)
	}
	if job.Status != models.JobCompleted || job.PagesScanned != 30 {
		t.Fatalf("after rerun: status=%s scanned=%d, want COMPLETED/30", job.Status, job.PagesScanned)
	}
}

func TestEngineFailedURLNotRescanned(t *testing.T) {
	site := newEngineSite()
	site.mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "Sitemap: http://%s/sitemap.xml\n", r.Host)
	})
	site.mux.HandleFunc("/sitemap.xml", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, urlsetXML("http://"+r.Host+"/ok", "http://"+r.Host+"/bad", "http://"+r.Host+"/ok2"))
	})
	site.mux.HandleFunc("/ok", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html><body>ok</body></html>")
	})
	site.mux.HandleFunc("/ok2", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html><body>ok2</body></html>")
	})
	site.mux.HandleFunc("/bad", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	})
	srv := httptest.NewServer(site)
	defer srv.Close()
	store := newEngineStore(t)
	cfg := engineTestCfg(srv.URL + "/ok")
	ctx := context.Background()
	jobID, err := store.CreateJob(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(store, nil, WithSleeper(noopSleeper))
	if err := eng.Run(ctx, jobID, cfg); err != nil {
		t.Fatal(err)
	}
	if site.hit("/bad") != 1 {
		t.Fatalf("bad page hits = %d, want 1", site.hit("/bad"))
	}
	job, err := store.GetJob(ctx, jobID)
	if err != nil {
		t.Fatal(err)
	}
	if job.PagesScanned != 2 {
		t.Fatalf("pages scanned = %d, want 2 (failed page excluded)", job.PagesScanned)
	}
	if err := eng.Run(ctx, jobID, cfg); err != nil {
		t.Fatal(err)
	}
	if site.hit("/bad") != 1 || site.hit("/ok") != 1 || site.hit("/ok2") != 1 {
		t.Fatalf("second Run re-fetched pages: bad=%d ok=%d ok2=%d", site.hit("/bad"), site.hit("/ok"), site.hit("/ok2"))
	}
}

func TestEngineProgressStages(t *testing.T) {
	site := newEngineSite()
	addSitemapPages(site, 3)
	srv := httptest.NewServer(site)
	defer srv.Close()
	store := newEngineStore(t)
	cfg := engineTestCfg(srv.URL + "/page/1")
	ctx := context.Background()
	jobID, err := store.CreateJob(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	var payloads []models.ProgressPayload
	eng := NewEngine(store, nil,
		WithSleeper(noopSleeper),
		WithOnProgress(func(p models.ProgressPayload) { payloads = append(payloads, p) }))
	if err := eng.Run(ctx, jobID, cfg); err != nil {
		t.Fatal(err)
	}
	if len(payloads) < 3 {
		t.Fatalf("payload count = %d, want at least discovery+crawling+done", len(payloads))
	}
	if payloads[0].Stage != "DISCOVERY" || payloads[0].Status != models.JobRunning {
		t.Fatalf("first payload = %+v", payloads[0])
	}
	last := payloads[len(payloads)-1]
	if last.Stage != "DONE" || last.Status != models.JobCompleted || last.PagesScanned != 3 {
		t.Fatalf("last payload = %+v", last)
	}
	prevScanned, prevRemaining := 0, 1<<30
	sawCrawling := false
	for _, p := range payloads {
		if p.JobID != jobID {
			t.Fatalf("payload jobID = %d, want %d", p.JobID, jobID)
		}
		if p.Stage != "CRAWLING" {
			continue
		}
		sawCrawling = true
		if p.CurrentURL == "" {
			t.Fatal("CRAWLING payload missing currentURL")
		}
		if p.PagesScanned < prevScanned {
			t.Fatalf("pagesScanned went backwards: %d then %d", prevScanned, p.PagesScanned)
		}
		if p.QueueRemaining > prevRemaining {
			t.Fatalf("queueRemaining went upwards: %d then %d", prevRemaining, p.QueueRemaining)
		}
		prevScanned, prevRemaining = p.PagesScanned, p.QueueRemaining
	}
	if !sawCrawling {
		t.Fatal("no CRAWLING payloads emitted")
	}
}

func TestEngineOnLinksFieldsAndDedup(t *testing.T) {
	site := newEngineSite()
	site.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<html><body>
<article><a href="https://target.example/a" rel="nofollow sponsored">Anchor A</a></article>
<footer><a href="https://other.example/b">Anchor B</a></footer>
<a href="/next?utm_source=x#frag">next</a>
<a href="/next">next again</a>
</body></html>`)
	})
	site.mux.HandleFunc("/next", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html><body>next page</body></html>")
	})
	srv := httptest.NewServer(site)
	defer srv.Close()
	store := newEngineStore(t)
	cfg := engineTestCfg(srv.URL + "/")
	cfg.UseSitemap = false
	ctx := context.Background()
	jobID, err := store.CreateJob(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var links []models.OutboundLink
	fixed := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	eng := NewEngine(store, nil,
		WithSleeper(noopSleeper),
		WithClock(func() time.Time { return fixed }),
		WithOnLinks(func(_ context.Context, batch []models.OutboundLink) error {
			mu.Lock()
			links = append(links, batch...)
			mu.Unlock()
			return nil
		}))
	if err := eng.Run(ctx, jobID, cfg); err != nil {
		t.Fatal(err)
	}
	if len(links) != 2 {
		t.Fatalf("outbound links = %d, want 2", len(links))
	}
	var a *models.OutboundLink
	for i := range links {
		if links[i].TargetURL == "https://target.example/a" {
			a = &links[i]
		}
	}
	if a == nil {
		t.Fatal("target.example link missing")
	}
	if a.JobID != jobID || a.SourceURL != srv.URL+"/" || a.SourceRootDomain != "127.0.0.1" {
		t.Fatalf("source fields wrong: %+v", a)
	}
	if a.TargetHost != "target.example" || a.TargetRootDomain != "target.example" {
		t.Fatalf("target fields wrong: %+v", a)
	}
	if a.Placement != models.PlacementContent || a.LinkType != "nofollow" {
		t.Fatalf("classification wrong: %+v", a)
	}
	if a.Status != models.StatusPending || a.DomainAvailability != models.AvailUnchecked {
		t.Fatalf("initial status wrong: %+v", a)
	}
	if a.ScannedAt != fixed.Format(time.RFC3339Nano) {
		t.Fatalf("scannedAt = %q, want injected clock", a.ScannedAt)
	}
	if site.hit("/next") != 1 {
		t.Fatalf("/next hits = %d, want 1 (normalized dedup)", site.hit("/next"))
	}
	job, err := store.GetJob(ctx, jobID)
	if err != nil {
		t.Fatal(err)
	}
	if job.PagesScanned != 2 {
		t.Fatalf("pages scanned = %d, want 2", job.PagesScanned)
	}
}

func TestEngineSeedFallbackWithoutSitemap(t *testing.T) {
	site := newEngineSite()
	site.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<html><body><a href="/c1">c1</a><a href="/c2">c2</a></body></html>`)
	})
	site.mux.HandleFunc("/c1", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html><body>c1</body></html>")
	})
	site.mux.HandleFunc("/c2", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html><body>c2</body></html>")
	})
	srv := httptest.NewServer(site)
	defer srv.Close()
	store := newEngineStore(t)
	cfg := engineTestCfg(srv.URL + "/")
	ctx := context.Background()
	jobID, err := store.CreateJob(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(store, nil, WithSleeper(noopSleeper))
	if err := eng.Run(ctx, jobID, cfg); err != nil {
		t.Fatal(err)
	}
	if site.hit("/robots.txt") != 1 || site.hit("/sitemap.xml") != 1 || site.hit("/sitemap_index.xml") != 1 {
		t.Fatalf("discovery probes: robots=%d sitemap=%d index=%d",
			site.hit("/robots.txt"), site.hit("/sitemap.xml"), site.hit("/sitemap_index.xml"))
	}
	job, err := store.GetJob(ctx, jobID)
	if err != nil {
		t.Fatal(err)
	}
	if job.PagesScanned != 3 {
		t.Fatalf("pages scanned = %d, want seed + 2 children", job.PagesScanned)
	}
}

func TestEngineNoSeedsEmptyQueue(t *testing.T) {
	store := newEngineStore(t)
	ctx := context.Background()
	jobID, err := store.CreateJob(ctx, models.ScanConfig{SeedURLs: []string{"https://example.com/"}})
	if err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(store, nil, WithSleeper(noopSleeper))
	if err := eng.Run(ctx, jobID, models.ScanConfig{}); err == nil {
		t.Fatal("expected error for empty seeds and empty queue")
	}
}

func TestEngineCancelDuringClaimCommitResumesLeakedURL(t *testing.T) {
	store, err := storage.Open(filepath.Join(t.TempDir(), "claim.db"),
		storage.WithBatchSize(1000), storage.WithFlushInterval(300*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })

	site := newEngineSite()
	var cancelRun context.CancelFunc
	var once sync.Once
	site.mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "Sitemap: http://%s/sitemap.xml\n", r.Host)
	})
	site.mux.HandleFunc("/sitemap.xml", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, urlsetXML("http://"+r.Host+"/page/1", "http://"+r.Host+"/page/2"))
	})
	site.mux.HandleFunc("/page/1", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(120 * time.Millisecond)
		once.Do(func() { cancelRun() })
		fmt.Fprint(w, "<html><body>one</body></html>")
	})
	site.mux.HandleFunc("/page/2", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html><body>two</body></html>")
	})
	srv := httptest.NewServer(site)
	defer srv.Close()

	cfg := engineTestCfg(srv.URL + "/page/1")
	ctx := context.Background()
	jobID, err := store.CreateJob(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cancelRun = cancel
	eng := NewEngine(store, nil, WithSleeper(noopSleeper))
	done := make(chan error, 1)
	go func() { done <- eng.Run(runCtx, jobID, cfg) }()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("first Run err = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return within 5s of cancellation")
	}
	if got := site.hit("/page/2"); got != 0 {
		t.Fatalf("page 2 fetched %d times before pause, want 0", got)
	}

	eng2 := NewEngine(store, nil, WithSleeper(noopSleeper))
	if err := eng2.Run(ctx, jobID, cfg); err != nil {
		t.Fatalf("resume Run: %v", err)
	}
	job, err := store.GetJob(ctx, jobID)
	if err != nil {
		t.Fatal(err)
	}
	if job.Status != models.JobCompleted {
		t.Fatalf("status after resume = %s, want COMPLETED", job.Status)
	}
	if job.PagesScanned != 2 {
		t.Fatalf("pages scanned after resume = %d, want 2 (claimed URL must not leak)", job.PagesScanned)
	}
	if got := site.hit("/page/2"); got != 1 {
		t.Fatalf("page 2 total hits = %d, want exactly 1 (resume scans the claimed URL once)", got)
	}
	remaining, err := store.QueueRemaining(ctx, jobID)
	if err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatalf("queue remaining after resume = %d, want 0", remaining)
	}
}
