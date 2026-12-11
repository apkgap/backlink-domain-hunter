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
)

func challengeBodyServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestIsWAFChallengeBodyMarkers(t *testing.T) {
	cases := []struct {
		name string
		html string
		want bool
	}{
		{"just_a_moment", `<html><head><title>Just a moment...</title></head><body>please wait</body></html>`, true},
		{"checking_browser", `<html><body>Checking your browser before accessing</body></html>`, true},
		{"cf_chl", `<html><body><script>cf-chl-bypass</script></body></html>`, true},
		{"cf_mitigated", `<html><body>cf-mitigated: challenge</body></html>`, true},
		{"challenge_platform", `<html><body>/cdn-cgi/challenge-platform/scripts</body></html>`, true},
		{"normal_page", `<html><body><article>hello</article></body></html>`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isWAFChallenge("", tc.html); got != tc.want {
				t.Fatalf("isWAFChallenge(%s) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

func TestNormalizeScanConfigDefaultModeHybrid(t *testing.T) {
	cfg := normalizeScanConfig(models.ScanConfig{})
	if cfg.Mode != models.CrawlModeHybrid {
		t.Fatalf("default mode = %q, want HYBRID", cfg.Mode)
	}
	if cfg.MinDelayMs != 800 || cfg.MaxDelayMs != 2500 {
		t.Fatalf("default delays = %d/%d, want 800/2500", cfg.MinDelayMs, cfg.MaxDelayMs)
	}
}

func TestEngineHybridChallenge200RendersOnce(t *testing.T) {
	srv := challengeBodyServer(t, `<html><head><title>Just a moment...</title></head><body>cf-chl-</body></html>`)
	store := newEngineStore(t)
	renderer := &fakeRenderer{html: `<html><body><a href="https://rendered.example/ok">ok</a></body></html>`}
	eng := NewEngine(store, renderer, WithHTTPClient(srv.Client()), WithSleeper(noopSleeper))
	rs := hybridRun(models.ScanConfig{Mode: models.CrawlModeHybrid})
	res, err := eng.fetchPage(context.Background(), rs, srv.URL+"/challenge")
	if err != nil {
		t.Fatalf("fetchPage: %v", err)
	}
	if res.HTML != renderer.html {
		t.Fatalf("html = %q, want the rendered HTML", res.HTML)
	}
	if calls := renderer.rendered(); len(calls) != 1 {
		t.Fatalf("renderer calls = %d, want exactly 1 for a challenged 200", len(calls))
	}
}

func TestEngineHybridChallenge200StillBlocked(t *testing.T) {
	srv := challengeBodyServer(t, `<html><body>Just a moment... cf-chl-</body></html>`)
	store := newEngineStore(t)
	renderer := &fakeRenderer{html: `<html><body>Checking your browser</body></html>`}
	eng := NewEngine(store, renderer, WithHTTPClient(srv.Client()), WithSleeper(noopSleeper))
	rs := hybridRun(models.ScanConfig{Mode: models.CrawlModeHybrid})
	res, err := eng.fetchPage(context.Background(), rs, srv.URL+"/challenge")
	if !errors.Is(err, ErrWAFBlocked) {
		t.Fatalf("err = %v, want ErrWAFBlocked after a still-challenged render", err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("StatusCode = %d, want 200", res.StatusCode)
	}
	if calls := renderer.rendered(); len(calls) != 1 {
		t.Fatalf("renderer calls = %d, want exactly 1", len(calls))
	}
}

func TestEngineFastMode403LabelsBlockedWAF(t *testing.T) {
	srv := wafStatusServer(t, http.StatusForbidden)
	store := newEngineStore(t)
	renderer := &fakeRenderer{html: "<html></html>"}
	eng := NewEngine(store, renderer, WithHTTPClient(srv.Client()), WithSleeper(noopSleeper))
	rs := hybridRun(models.ScanConfig{Mode: models.CrawlModeFast})
	res, err := eng.fetchPage(context.Background(), rs, srv.URL+"/waf")
	if !errors.Is(err, ErrWAFBlocked) {
		t.Fatalf("err = %v, want ErrWAFBlocked", err)
	}
	if !strings.Contains(err.Error(), "BLOCKED_WAF") {
		t.Fatalf("err = %v, want BLOCKED_WAF classification", err)
	}
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("StatusCode = %d, want 403", res.StatusCode)
	}
	if calls := renderer.rendered(); len(calls) != 0 {
		t.Fatalf("FAST mode rendered %d times, want 0", len(calls))
	}
}

func TestEngineFastModeChallenge200LabelsBlockedWAF(t *testing.T) {
	srv := challengeBodyServer(t, `<html><body>Just a moment...</body></html>`)
	store := newEngineStore(t)
	renderer := &fakeRenderer{html: "<html></html>"}
	eng := NewEngine(store, renderer, WithHTTPClient(srv.Client()), WithSleeper(noopSleeper))
	rs := hybridRun(models.ScanConfig{Mode: models.CrawlModeFast})
	_, err := eng.fetchPage(context.Background(), rs, srv.URL+"/challenge")
	if !errors.Is(err, ErrWAFBlocked) {
		t.Fatalf("err = %v, want ErrWAFBlocked for a challenged 200 in FAST mode", err)
	}
	if calls := renderer.rendered(); len(calls) != 0 {
		t.Fatalf("FAST mode rendered %d times, want 0", len(calls))
	}
}

func TestEngineHybridNonChallenge200NeverRenders(t *testing.T) {
	body := `<html><body><article><a href="https://target.example/x">x</a></article></body></html>`
	srv := challengeBodyServer(t, body)
	store := newEngineStore(t)
	renderer := &fakeRenderer{html: "<html></html>"}
	eng := NewEngine(store, renderer, WithHTTPClient(srv.Client()), WithSleeper(noopSleeper))
	rs := hybridRun(models.ScanConfig{Mode: models.CrawlModeHybrid})
	res, err := eng.fetchPage(context.Background(), rs, srv.URL+"/plain")
	if err != nil {
		t.Fatalf("fetchPage: %v", err)
	}
	if res.HTML != body {
		t.Fatalf("html = %q, want the fast body %q", res.HTML, body)
	}
	if calls := renderer.rendered(); len(calls) != 0 {
		t.Fatalf("renderer calls = %d, want 0 for a non-challenge 200", len(calls))
	}
}

func TestEngineDefaultModeHybridRendersChallenge(t *testing.T) {
	srv := challengeBodyServer(t, `<html><body>Just a moment... cf-chl-</body></html>`)
	store := newEngineStore(t)
	cfg := engineTestCfg(srv.URL + "/")
	cfg.Mode = ""
	cfg.UseSitemap = false
	ctx := context.Background()
	jobID, err := store.CreateJob(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	renderer := &fakeRenderer{html: `<html><body><a href="https://rendered.example/r">r</a></body></html>`}
	var mu sync.Mutex
	var links []models.OutboundLink
	eng := NewEngine(store, renderer,
		WithHTTPClient(srv.Client()),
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
	if calls := renderer.rendered(); len(calls) != 1 {
		t.Fatalf("renderer calls = %v, want exactly 1 (default mode must be HYBRID)", calls)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(links) == 0 {
		t.Fatal("no links extracted from the rendered page")
	}
	for _, l := range links {
		if l.TargetRootDomain != "rendered.example" {
			t.Fatalf("link root = %q, want rendered.example", l.TargetRootDomain)
		}
	}
}
