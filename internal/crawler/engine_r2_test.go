package crawler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"backlink-domain-hunter/internal/models"
	"backlink-domain-hunter/internal/storage"
)

func TestNeedsJSRenderAmendmentC(t *testing.T) {
	navLinks := strings.Repeat(`<a href="https://nav.example/n">n</a>`, 6)
	cases := []struct {
		name string
		html string
		want bool
	}{
		{"next_few_links", `<div id="__next"><a href="https://x.example/a">a</a></div>`, true},
		{"nuxt_nav_excluded_main_counted", `<div id="__nuxt"><nav>` + navLinks + `</nav><main><a href="https://x.example/1">1</a><a href="https://x.example/2">2</a></main></div>`, true},
		{"hash_skeleton", `<div id="__next">` + strings.Repeat(`<a href="#">s</a>`, 6) + `</div>`, true},
		{"gatsby_container", `<div id="___gatsby"><a href="https://x.example/a">a</a></div>`, true},
		{"app_container", `<div id="app"><a href="https://x.example/a">a</a></div>`, true},
		{"main_full_no_render", `<div id="__next"><main>` + strings.Repeat(`<a href="https://x.example/m">m</a>`, 5) + `</main></div>`, false},
		{"empty_main_nav_excluded", `<div id="__next"><nav>` + navLinks + `</nav><main></main></div>`, true},
		{"empty_href_excluded", `<div id="__next"><a href="">x</a><a href="   ">y</a></div>`, true},
		{"javascript_excluded", `<div id="__next"><a href="javascript:void(0)">x</a></div>`, true},
		{"no_container", `<div><a href="https://x.example/a">a</a></div>`, false},
		{"full_page_five_no_render", `<div id="__next">` + strings.Repeat(`<a href="https://x.example/f">f</a>`, 5) + `</div>`, false},
		{"article_scope_footer_excluded", `<div id="root"><article><a href="https://x.example/a">a</a><a href="https://x.example/b">b</a></article><footer>` + strings.Repeat(`<a href="https://x.example/z">z</a>`, 6) + `</footer></div>`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := needsJSRender(tc.html); got != tc.want {
				t.Fatalf("needsJSRender(%s) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

func TestEngineHybridAmendmentCRenders(t *testing.T) {
	navLinks := strings.Repeat(`<a href="https://nav.example/n">n</a>`, 6)
	nuxtHTML := `<html><body><div id="__nuxt"><nav>` + navLinks + `</nav><main><a href="https://target.example/1">1</a><a href="https://target.example/2">2</a></main></div></body></html>`
	skeletonHTML := `<html><body><div id="__next">` + strings.Repeat(`<a href="#">s</a>`, 6) + `</div></body></html>`
	mux := http.NewServeMux()
	mux.HandleFunc("/nuxt", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, nuxtHTML) })
	mux.HandleFunc("/skeleton", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, skeletonHTML) })
	srv := httptest.NewServer(mux)
	defer srv.Close()

	store := newEngineStore(t)
	cfg := engineTestCfg(srv.URL + "/nuxt")
	cfg.Mode = models.CrawlModeHybrid
	cfg.UseSitemap = false
	cfg.MinDelayMs = 0
	cfg.MaxDelayMs = 0
	ctx := context.Background()
	jobID, err := store.CreateJob(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnqueueURLs(ctx, jobID, []storage.QueueItem{
		{URL: srv.URL + "/nuxt", Depth: 0},
		{URL: srv.URL + "/skeleton", Depth: 0},
	}); err != nil {
		t.Fatal(err)
	}
	renderer := &fakeRenderer{html: `<html><body><a href="https://rendered.example/r">r</a></body></html>`}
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
	if len(calls) != 2 {
		t.Fatalf("renderer calls = %v, want both /nuxt and /skeleton", calls)
	}
	seen := map[string]bool{}
	for _, c := range calls {
		seen[c] = true
	}
	if !seen[srv.URL+"/nuxt"] || !seen[srv.URL+"/skeleton"] {
		t.Fatalf("renderer calls = %v, want /nuxt and /skeleton", calls)
	}
	if len(links) == 0 {
		t.Fatal("no links extracted from rendered pages")
	}
	for _, l := range links {
		if l.TargetRootDomain != "rendered.example" {
			t.Fatalf("hybrid page used fast HTML links: %+v", l)
		}
	}
}

func wafStatusServer(t *testing.T, code int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(code)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func hybridRun(cfg models.ScanConfig) *crawlRun {
	return &crawlRun{cfg: cfg, gates: make(map[string]chan struct{})}
}

func TestEngineHybridWAFFallbackRendersOnce(t *testing.T) {
	srv := wafStatusServer(t, http.StatusForbidden)
	store := newEngineStore(t)
	renderer := &fakeRenderer{html: `<html><body><a href="https://rendered.example/ok">ok</a></body></html>`}
	eng := NewEngine(store, renderer, WithHTTPClient(srv.Client()), WithSleeper(noopSleeper))
	rs := hybridRun(models.ScanConfig{Mode: models.CrawlModeHybrid})
	res, err := eng.fetchPage(context.Background(), rs, srv.URL+"/waf")
	if err != nil {
		t.Fatalf("fetchPage: %v", err)
	}
	if res.HTML != renderer.html {
		t.Fatalf("html = %q, want the rendered HTML (rod bypassed the WAF)", res.HTML)
	}
	if calls := renderer.rendered(); len(calls) != 1 {
		t.Fatalf("renderer calls = %d, want exactly 1 fallback attempt", len(calls))
	}
}

func TestEngineHybridWAFStillChallengeBlocked(t *testing.T) {
	for _, code := range []int{http.StatusForbidden, http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		t.Run(fmt.Sprintf("code_%d", code), func(t *testing.T) {
			srv := wafStatusServer(t, code)
			store := newEngineStore(t)
			renderer := &fakeRenderer{err: errors.New("crawler: render: WAF challenge detected")}
			eng := NewEngine(store, renderer, WithHTTPClient(srv.Client()), WithSleeper(noopSleeper))
			rs := hybridRun(models.ScanConfig{Mode: models.CrawlModeHybrid})
			res, err := eng.fetchPage(context.Background(), rs, srv.URL+"/waf")
			if !errors.Is(err, ErrWAFBlocked) {
				t.Fatalf("err = %v, want ErrWAFBlocked", err)
			}
			if !strings.Contains(err.Error(), "BLOCKED_WAF") {
				t.Fatalf("err = %v, want BLOCKED_WAF classification", err)
			}
			if res.StatusCode != code {
				t.Fatalf("StatusCode = %d, want %d", res.StatusCode, code)
			}
			if calls := renderer.rendered(); len(calls) != 1 {
				t.Fatalf("renderer calls = %d, want exactly 1 fallback attempt", len(calls))
			}
		})
	}
}

func TestEngineHybridWAFChallengeHTMLBlocked(t *testing.T) {
	srv := wafStatusServer(t, http.StatusForbidden)
	store := newEngineStore(t)
	renderer := &fakeRenderer{html: `<html><head><script>cf-chl-bypass</script></head><body>challenge</body></html>`}
	eng := NewEngine(store, renderer, WithHTTPClient(srv.Client()), WithSleeper(noopSleeper))
	rs := hybridRun(models.ScanConfig{Mode: models.CrawlModeHybrid})
	res, err := eng.fetchPage(context.Background(), rs, srv.URL+"/waf")
	if !errors.Is(err, ErrWAFBlocked) {
		t.Fatalf("err = %v, want ErrWAFBlocked (challenge HTML after render)", err)
	}
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("StatusCode = %d, want 403", res.StatusCode)
	}
}

func TestEngineHybridNonWAFErrorNoFallback(t *testing.T) {
	srv := wafStatusServer(t, http.StatusNotFound)
	store := newEngineStore(t)
	renderer := &fakeRenderer{html: `<html><body>ok</body></html>`}
	eng := NewEngine(store, renderer, WithHTTPClient(srv.Client()), WithSleeper(noopSleeper))
	rs := hybridRun(models.ScanConfig{Mode: models.CrawlModeHybrid})
	_, err := eng.fetchPage(context.Background(), rs, srv.URL+"/missing")
	if err == nil {
		t.Fatal("expected an error for a 404 fast fetch")
	}
	if errors.Is(err, ErrWAFBlocked) {
		t.Fatal("a 404 must not be classified BLOCKED_WAF")
	}
	if calls := renderer.rendered(); len(calls) != 0 {
		t.Fatalf("renderer called %d times for a non-WAF error, want 0", len(calls))
	}
}

func TestEngineHybridWAFNoRendererPlainError(t *testing.T) {
	srv := wafStatusServer(t, http.StatusForbidden)
	store := newEngineStore(t)
	eng := NewEngine(store, nil, WithHTTPClient(srv.Client()), WithSleeper(noopSleeper))
	rs := hybridRun(models.ScanConfig{Mode: models.CrawlModeHybrid})
	_, err := eng.fetchPage(context.Background(), rs, srv.URL+"/waf")
	if err == nil {
		t.Fatal("expected an error for a 403 fast fetch without a renderer")
	}
	if errors.Is(err, ErrWAFBlocked) {
		t.Fatal("without a renderer the WAF fallback must not run")
	}
}

func TestFastFetcherCarriesStatusCode(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html><body>ok</body></html>")
	}))
	defer ok.Close()
	f := NewFastFetcher(WithFetcherHTTPClient(ok.Client()))
	res, err := f.Render(context.Background(), ok.URL, models.ScanConfig{})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("StatusCode = %d, want 200", res.StatusCode)
	}

	blocked := wafStatusServer(t, http.StatusForbidden)
	res2, err2 := f.Render(context.Background(), blocked.URL, models.ScanConfig{})
	if err2 == nil {
		t.Fatal("expected an error for a 403 fetch")
	}
	if res2.StatusCode != http.StatusForbidden {
		t.Fatalf("StatusCode = %d, want 403 on the error path", res2.StatusCode)
	}
}
