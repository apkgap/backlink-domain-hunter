package crawler

import (
	"context"
	"strings"
	"testing"
	"time"

	"backlink-domain-hunter/internal/models"
)

func TestRendererWAFChallengeFails(t *testing.T) {
	cases := []struct {
		name  string
		title string
		html  string
	}{
		{"challenge title", "Just a moment...", "<html><body>please wait</body></html>"},
		{"attention required", "Attention Required! | Cloudflare", "<html><body>blocked</body></html>"},
		{"cf-mitigated marker", "", "<html><head><script>cf-chl-bypass</script></head><body>x</body></html>"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			title, html := tc.title, tc.html
			session := &fakeBrowserSession{tabFactory: func() *fakeBrowserTab {
				tab := newFakeBrowserTab()
				tab.infoTitle = title
				tab.html = html
				return tab
			}}
			m := newFakeManager(2, session)
			r := NewRodRenderer(m)
			r.sleep = func(ctx context.Context, d time.Duration) error { return ctx.Err() }
			_, err := r.Render(context.Background(), "https://example.com/", models.ScanConfig{})
			if err == nil {
				t.Fatal("WAF challenge page rendered as scanned; want failure")
			}
			if !strings.Contains(err.Error(), "WAF challenge") {
				t.Fatalf("error = %v, want WAF challenge detection", err)
			}
			if got := len(m.sem); got != 0 {
				t.Fatalf("semaphore leaked on challenge: %d held", got)
			}
		})
	}
}

func TestRendererNormalPageSucceeds(t *testing.T) {
	session := &fakeBrowserSession{tabFactory: func() *fakeBrowserTab {
		tab := newFakeBrowserTab()
		tab.infoTitle = "Normal Page"
		tab.infoURL = "https://example.com/final"
		tab.html = "<html><body>ok</body></html>"
		return tab
	}}
	m := newFakeManager(2, session)
	r := NewRodRenderer(m)
	r.sleep = func(ctx context.Context, d time.Duration) error { return ctx.Err() }
	res, err := r.Render(context.Background(), "https://example.com/start", models.ScanConfig{})
	if err != nil {
		t.Fatalf("normal page failed: %v", err)
	}
	if res.FinalURL != "https://example.com/final" {
		t.Fatalf("FinalURL = %q, want the post-redirect URL", res.FinalURL)
	}
}

func TestRendererWholeRenderDeadline(t *testing.T) {
	session := &fakeBrowserSession{tabFactory: func() *fakeBrowserTab {
		tab := newFakeBrowserTab()
		tab.waitLoadFn = func() error {
			ctx := tab.getContext()
			<-ctx.Done()
			return ctx.Err()
		}
		return tab
	}}
	m := newFakeManager(2, session)
	r := NewRodRenderer(m)
	r.totalTimeout = 100 * time.Millisecond
	r.sleep = func(ctx context.Context, d time.Duration) error { return ctx.Err() }

	start := time.Now()
	_, err := r.Render(context.Background(), "https://example.com/", models.ScanConfig{})
	if err == nil {
		t.Fatal("blackholed WaitLoad rendered successfully; want deadline error")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("Render took %v; whole-render deadline did not bound it", elapsed)
	}
	if got := len(m.sem); got != 0 {
		t.Fatalf("semaphore permit held after deadline: %d", got)
	}
	m.mu.Lock()
	tracked := len(m.tabs)
	m.mu.Unlock()
	if tracked != 0 {
		t.Fatalf("tab map leaked after deadline: %d tracked", tracked)
	}
}

func TestRendererWaitLoadAndHTMLCapped(t *testing.T) {
	rec := &opRecorder{}
	session := &fakeBrowserSession{tabFactory: func() *fakeBrowserTab {
		tab := newFakeBrowserTab()
		tab.rec = rec
		tab.router.rec = rec
		return tab
	}}
	m := newFakeManager(2, session)
	r := NewRodRenderer(m)
	r.sleep = func(ctx context.Context, d time.Duration) error { return ctx.Err() }
	if _, err := r.Render(context.Background(), "https://example.com/", models.ScanConfig{}); err != nil {
		t.Fatalf("Render: %v", err)
	}
	ops := rec.snapshot()
	var waitLoadTimeout, htmlTimeout bool
	for i, op := range ops {
		if op == "waitload" && i > 0 && strings.HasPrefix(ops[i-1], "timeout:") {
			waitLoadTimeout = true
		}
		if op == "html" && i > 0 && strings.HasPrefix(ops[i-1], "timeout:") {
			htmlTimeout = true
		}
	}
	if !waitLoadTimeout {
		t.Fatalf("WaitLoad not wrapped in page.Timeout; ops = %v", ops)
	}
	if !htmlTimeout {
		t.Fatalf("HTML not wrapped in page.Timeout; ops = %v", ops)
	}
}
