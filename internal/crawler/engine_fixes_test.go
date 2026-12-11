package crawler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"backlink-domain-hunter/internal/models"
	"backlink-domain-hunter/internal/storage"
)

func TestEngineFinalURLExtractionBase(t *testing.T) {
	var mu sync.Mutex
	hits := map[string]int{}
	mux := http.NewServeMux()
	record := func(path string) {
		mu.Lock()
		hits[path]++
		mu.Unlock()
	}
	mux.HandleFunc("/start", func(w http.ResponseWriter, r *http.Request) {
		record("/start")
		http.Redirect(w, r, "/th/page", http.StatusMovedPermanently)
	})
	mux.HandleFunc("/th/page", func(w http.ResponseWriter, r *http.Request) {
		record("/th/page")
		fmt.Fprint(w, `<html><body><a href="child">child</a></body></html>`)
	})
	mux.HandleFunc("/th/child", func(w http.ResponseWriter, r *http.Request) {
		record("/th/child")
		fmt.Fprint(w, `<html><body><a href="https://target.example/x">x</a></body></html>`)
	})
	mux.HandleFunc("/child", func(w http.ResponseWriter, r *http.Request) {
		record("/child")
		fmt.Fprint(w, `<html><body><a href="https://wrong.example/y">y</a></body></html>`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	store := newEngineStore(t)
	cfg := engineTestCfg(srv.URL + "/start")
	cfg.UseSitemap = false
	ctx := context.Background()
	jobID, err := store.CreateJob(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	var links []models.OutboundLink
	eng := NewEngine(store, nil, WithSleeper(noopSleeper),
		WithOnLinks(func(_ context.Context, batch []models.OutboundLink) error {
			links = append(links, batch...)
			return nil
		}))
	if err := eng.Run(ctx, jobID, cfg); err != nil {
		t.Fatal(err)
	}
	foundTarget := false
	for _, l := range links {
		if l.TargetURL == "https://target.example/x" {
			foundTarget = true
			if l.SourceURL != srv.URL+"/th/child" {
				t.Fatalf("source URL = %q, want the final-URL child %q", l.SourceURL, srv.URL+"/th/child")
			}
		}
		if l.TargetRootDomain == "wrong.example" {
			t.Fatalf("relative href resolved against the pre-redirect URL: %+v", l)
		}
	}
	if !foundTarget {
		t.Fatalf("relative href did not resolve under /th/; links = %+v", links)
	}
	mu.Lock()
	defer mu.Unlock()
	if hits["/th/child"] != 1 || hits["/child"] != 0 {
		t.Fatalf("extraction base wrong: /th/child hits=%d /child hits=%d", hits["/th/child"], hits["/child"])
	}
}

func TestEngineProgressCarriesLinkCounters(t *testing.T) {
	site := newEngineSite()
	site.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<html><body><a href="https://target.example/a">a</a><a href="https://target.example/b">b</a></body></html>`)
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
	var payloads []models.ProgressPayload
	eng := NewEngine(store, nil, WithSleeper(noopSleeper),
		WithOnLinks(func(ctx context.Context, batch []models.OutboundLink) error {
			if err := store.UpsertOutboundLinks(ctx, batch); err != nil {
				return err
			}
			return store.UpdateLinkCounts(ctx, jobID)
		}),
		WithOnProgress(func(p models.ProgressPayload) { payloads = append(payloads, p) }))
	if err := eng.Run(ctx, jobID, cfg); err != nil {
		t.Fatal(err)
	}
	sawCounters := false
	for _, p := range payloads {
		if p.TotalOutbound >= 2 {
			sawCounters = true
		}
	}
	if !sawCounters {
		t.Fatalf("no progress payload carried live link counters; payloads = %+v", payloads)
	}
}

func TestEngineMaxPagesCountsSuccessfulScansOnly(t *testing.T) {
	site := newEngineSite()
	site.mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "Sitemap: http://%s/sitemap.xml\n", r.Host)
	})
	site.mux.HandleFunc("/sitemap.xml", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, urlsetXML("http://"+r.Host+"/bad", "http://"+r.Host+"/ok1", "http://"+r.Host+"/ok2"))
	})
	site.mux.HandleFunc("/bad", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	})
	site.mux.HandleFunc("/ok1", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html><body>ok1</body></html>")
	})
	site.mux.HandleFunc("/ok2", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html><body>ok2</body></html>")
	})
	srv := httptest.NewServer(site)
	defer srv.Close()
	store := newEngineStore(t)
	cfg := engineTestCfg(srv.URL + "/bad")
	cfg.MaxPagesPerSite = 2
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
	if job.PagesScanned != 2 {
		t.Fatalf("pages scanned = %d, want 2 successful (failed page must not consume the cap)", job.PagesScanned)
	}
	if site.hit("/ok1") != 1 || site.hit("/ok2") != 1 {
		t.Fatalf("successful pages not both scanned: ok1=%d ok2=%d", site.hit("/ok1"), site.hit("/ok2"))
	}
}

func TestEngineResumeSweepsPendingLinks(t *testing.T) {
	site := newEngineSite()
	site.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html><body>leaf</body></html>")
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
	pending := models.OutboundLink{
		JobID: jobID, SourceURL: srv.URL + "/", TargetHost: "target.example",
		TargetRootDomain: "target.example", TargetURL: "https://target.example/pending",
		Status: models.StatusPending, DomainAvailability: models.AvailUnchecked,
	}
	if err := store.UpsertOutboundLinks(ctx, []models.OutboundLink{pending}); err != nil {
		t.Fatal(err)
	}
	if err := store.EnqueueURLs(ctx, jobID, []storage.QueueItem{{URL: srv.URL + "/", Depth: 0}}); err != nil {
		t.Fatal(err)
	}
	var swept []models.OutboundLink
	eng := NewEngine(store, nil, WithSleeper(noopSleeper),
		WithOnLinks(func(_ context.Context, batch []models.OutboundLink) error {
			swept = append(swept, batch...)
			return nil
		}))
	if err := eng.Run(ctx, jobID, cfg); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, l := range swept {
		if l.TargetURL == "https://target.example/pending" {
			found = true
		}
	}
	if !found {
		t.Fatalf("resume did not sweep the PENDING row through the checker; swept = %+v", swept)
	}
}

type blockingRenderer struct{}

func (blockingRenderer) Render(ctx context.Context, rawURL string, _ models.ScanConfig) (PageResult, error) {
	<-ctx.Done()
	return PageResult{}, ctx.Err()
}

func TestEngineHostGateReleasesOnCancel(t *testing.T) {
	site := newEngineSite()
	site.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<html><body><a href="/a">a</a><a href="/b">b</a></body></html>`)
	})
	srv := httptest.NewServer(site)
	defer srv.Close()
	store := newEngineStore(t)
	cfg := engineTestCfg(srv.URL + "/")
	cfg.UseSitemap = false
	cfg.CrawlWorkers = 2
	cfg.Mode = models.CrawlModeJS
	ctx := context.Background()
	jobID, err := store.CreateJob(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	eng := NewEngine(store, blockingRenderer{}, WithSleeper(noopSleeper))
	done := make(chan error, 1)
	go func() { done <- eng.Run(runCtx, jobID, cfg) }()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run err = %v, want context.Canceled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Run hung after cancel; per-host gate did not release waiters")
	}
}

func TestEnginePopErrorDoesNotComplete(t *testing.T) {
	store := newEngineStore(t)
	ctx := context.Background()
	jobID, err := store.CreateJob(ctx, models.ScanConfig{SeedURLs: []string{"https://example.com/"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnqueueURLs(ctx, jobID, []storage.QueueItem{{URL: "https://example.com/", Depth: 0}}); err != nil {
		t.Fatal(err)
	}
	eng := NewEngine(store, nil, WithSleeper(noopSleeper))
	eng.popFn = func(ctx context.Context, jobID int64) (storage.QueueEntry, bool, error) {
		return storage.QueueEntry{}, false, errors.New("simulated db failure")
	}
	err = eng.Run(ctx, jobID, models.ScanConfig{SeedURLs: []string{"https://example.com/"}})
	if err == nil {
		t.Fatal("persistent pop error with live ctx must fail the run, not complete it")
	}
	job, gerr := store.GetJob(ctx, jobID)
	if gerr != nil {
		t.Fatal(gerr)
	}
	if job.Status == models.JobCompleted {
		t.Fatalf("job marked COMPLETED despite pop failure: %q", job.Status)
	}
}

func TestNormalizeCrawlURLStripsDefaultPortAndTrailingDot(t *testing.T) {
	cases := []struct{ in, want string }{
		{"https://example.com.:443/path", "https://example.com/path"},
		{"http://example.com:80/path", "http://example.com/path"},
		{"https://example.com:8443/path", "https://example.com:8443/path"},
		{"https://example.com./path", "https://example.com/path"},
	}
	for _, tc := range cases {
		got, err := NormalizeCrawlURL(tc.in)
		if err != nil {
			t.Fatalf("NormalizeCrawlURL(%q): %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("NormalizeCrawlURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestExtractLinksTolerantIgnoreHosts(t *testing.T) {
	html := `<html><body>
<a href="https://www.google.com/a">g</a>
<a href="https://keep.example/b">k</a>
</body></html>`
	cfg := models.ScanConfig{CustomIgnoreHosts: []string{"https://www.google.com/search?q=x", "not a host", "keep.example:443"}}
	res, err := ExtractLinks(html, "https://seed.example.com/", cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range res.Outbound {
		if l.RootDomain == "google.com" {
			t.Fatalf("scheme/path ignore host entry not normalized: %+v", l)
		}
		if l.RootDomain == "keep.example" {
			t.Fatalf("port-suffixed ignore host entry not normalized: %+v", l)
		}
	}
	if len(res.Outbound) != 0 {
		t.Fatalf("outbound = %+v, want all ignored", res.Outbound)
	}
}
