package crawler

// Offline tests for the JS renderer (docs/00 M5 gate): hijack rule table,
// hydration sequence, ctx cancellation cleanup, and the PageRenderer method
// set. The real-browser smoke at the bottom is OPTIONAL: it skips with a log
// when no installed Chrome/Edge is found and never downloads a browser.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"

	"backlink-domain-hunter/internal/models"
)

// Compile-time proof of the fixed cross-agent contract: the engine declares
// PageRenderer with exactly this method set; *RodRenderer must satisfy it
// structurally. The interface is NOT redeclared in production code.
var _ interface {
	Render(ctx context.Context, rawURL string, cfg models.ScanConfig) (PageResult, error)
} = (*RodRenderer)(nil)

func TestRendererHijackRuleTable(t *testing.T) {
	cases := []struct {
		name         string
		resourceType proto.NetworkResourceType
		url          string
		wantBlock    bool
	}{
		{"image blocked", proto.NetworkResourceTypeImage, "https://cdn.example.com/a.png", true},
		{"media blocked", proto.NetworkResourceTypeMedia, "https://example.com/v.mp4", true},
		{"font blocked", proto.NetworkResourceTypeFont, "https://fonts.example.com/f.woff2", true},
		{"stylesheet blocked", proto.NetworkResourceTypeStylesheet, "https://example.com/s.css", true},
		{"document kept", proto.NetworkResourceTypeDocument, "https://example.com/", false},
		{"script kept", proto.NetworkResourceTypeScript, "https://example.com/app.js", false},
		{"xhr kept", proto.NetworkResourceTypeXHR, "https://example.com/api", false},
		{"fetch kept", proto.NetworkResourceTypeFetch, "https://example.com/api", false},
		{"other kept", proto.NetworkResourceTypeOther, "https://example.com/x", false},
		{"google-analytics apex", proto.NetworkResourceTypeScript, "https://google-analytics.com/analytics.js", true},
		{"google-analytics www", proto.NetworkResourceTypeXHR, "https://www.google-analytics.com/j/collect", true},
		{"google-analytics subdomain", proto.NetworkResourceTypeScript, "https://ssl.google-analytics.com/ga.js", true},
		{"googletagmanager", proto.NetworkResourceTypeScript, "https://www.googletagmanager.com/gtm.js", true},
		{"facebook.net subdomain", proto.NetworkResourceTypeScript, "https://connect.facebook.net/en_US/fbevents.js", true},
		{"facebook.net apex document", proto.NetworkResourceTypeDocument, "https://facebook.net/", true},
		{"tracker uppercase host", proto.NetworkResourceTypeDocument, "https://WWW.GOOGLE-ANALYTICS.COM/", true},
		{"tracker with port", proto.NetworkResourceTypeScript, "https://www.google-analytics.com:443/ga.js", true},
		{"lookalike prefix kept", proto.NetworkResourceTypeScript, "https://notgoogle-analytics.com/a.js", false},
		{"lookalike suffix kept", proto.NetworkResourceTypeScript, "https://google-analytics.com.evil.com/a.js", false},
		{"facebook lookalike kept", proto.NetworkResourceTypeScript, "https://facebook.netlify.app/a.js", false},
		{"unparseable url kept", proto.NetworkResourceTypeDocument, "://bad", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldBlockRequest(tc.resourceType, tc.url); got != tc.wantBlock {
				t.Fatalf("shouldBlockRequest(%s, %s) = %v, want %v", tc.resourceType, tc.url, got, tc.wantBlock)
			}
		})
	}
}

func TestRendererHijackHandlerFailsBlockedByClient(t *testing.T) {
	cases := []struct {
		name         string
		resourceType proto.NetworkResourceType
		url          string
		wantFail     bool
	}{
		{"image failed", proto.NetworkResourceTypeImage, "https://example.com/a.png", true},
		{"tracker failed", proto.NetworkResourceTypeScript, "https://www.googletagmanager.com/gtm.js", true},
		{"document continued", proto.NetworkResourceTypeDocument, "https://example.com/", false},
		{"script continued", proto.NetworkResourceTypeScript, "https://example.com/app.js", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := &fakeHijackedRequest{resourceType: tc.resourceType, url: tc.url}
			hijackHandler(h)
			if tc.wantFail {
				if !h.failed || h.failReason != proto.NetworkErrorReasonBlockedByClient {
					t.Fatalf("failed=%v reason=%q, want FailRequest(BlockedByClient)", h.failed, h.failReason)
				}
				if h.continued {
					t.Fatal("blocked request was also continued")
				}
			} else {
				if h.failed {
					t.Fatalf("allowed request was failed with %q", h.failReason)
				}
				if !h.continued {
					t.Fatal("allowed request not continued; rod would fulfill it with an empty 200")
				}
			}
		})
	}
}

func TestRendererHijackRegistrationCatchAll(t *testing.T) {
	router := newFakeHijackRouter()
	if err := installHijackRules(router); err != nil {
		t.Fatalf("installHijackRules: %v", err)
	}
	adds, _, _ := router.state()
	if len(adds) != 1 {
		t.Fatalf("registered %d handlers, want 1 catch-all", len(adds))
	}
	if adds[0].pattern != "" || adds[0].resourceType != "" {
		t.Fatalf("handler pattern=%q resourceType=%q, want empty/empty catch-all", adds[0].pattern, adds[0].resourceType)
	}
	if adds[0].handler == nil {
		t.Fatal("registered handler is nil")
	}
	// The registered handler must apply the rule table.
	h := &fakeHijackedRequest{resourceType: proto.NetworkResourceTypeImage, url: "https://example.com/a.png"}
	adds[0].handler(h)
	if !h.failed || h.failReason != proto.NetworkErrorReasonBlockedByClient {
		t.Fatalf("registered handler did not fail an image with BlockedByClient: %+v", h)
	}

	sentinel := errors.New("enable failed")
	broken := newFakeHijackRouter()
	broken.addErr = sentinel
	if err := installHijackRules(broken); !errors.Is(err, sentinel) {
		t.Fatalf("installHijackRules error = %v, want propagated %v", err, sentinel)
	}
}

func TestRendererRunPumpIsAsync(t *testing.T) {
	session := &fakeBrowserSession{}
	m := newFakeManager(2, session)
	r := NewRodRenderer(m)
	r.sleep = func(ctx context.Context, d time.Duration) error { return ctx.Err() }

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := r.Render(ctx, "https://example.com/", models.ScanConfig{})
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Render: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Render blocked on the hijack pump; Run must be launched with `go router.Run()`")
	}

	tabs := session.snapshotTabs()
	if len(tabs) != 1 {
		t.Fatalf("expected 1 tab, got %d", len(tabs))
	}
	router := tabs[0].router
	select {
	case <-router.runStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("pump never started")
	}
	select {
	case <-router.pumpDone:
	case <-time.After(3 * time.Second):
		t.Fatal("pump leaked: deferred Stop did not terminate it")
	}
}

func TestRendererHydrationSequence(t *testing.T) {
	rec := &opRecorder{}
	session := &fakeBrowserSession{
		tabFactory: func() *fakeBrowserTab {
			tab := newFakeBrowserTab()
			tab.rec = rec
			tab.router.rec = rec
			tab.html = "<html><body>hydrated links</body></html>"
			return tab
		},
	}
	m := newFakeManager(2, session)
	r := NewRodRenderer(m)
	var sleeps []time.Duration
	r.sleep = func(ctx context.Context, d time.Duration) error {
		sleeps = append(sleeps, d)
		return ctx.Err()
	}

	const rawURL = "https://example.com/page"
	// Render through the engine's exact PageRenderer method set.
	var renderer interface {
		Render(ctx context.Context, rawURL string, cfg models.ScanConfig) (PageResult, error)
	} = r
	res, err := renderer.Render(context.Background(), rawURL, models.ScanConfig{JSRenderWaitMs: 1500, AutoScroll: true})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if res.HTML != "<html><body>hydrated links</body></html>" {
		t.Fatalf("html = %q, want the tab's hydrated HTML", res.HTML)
	}

	// "router-run" is recorded by the pump goroutine, so its exact position
	// in the log is scheduling-dependent; assert it ran/stopped separately.
	want := []string{
		"context",
		"hijack",
		"router-add",
		"timeout:20s",
		"navigate:" + rawURL,
		"timeout:10s",
		"waitload",
		"timeout:5s",
		"idle:500ms:[]:[]",
		"idle-wait",
		"eval:() => window.scrollTo(0, document.body.scrollHeight)",
		"evalint:() => document.body.scrollHeight",
		"eval:() => window.scrollTo(0, document.body.scrollHeight)",
		"evalint:() => document.body.scrollHeight",
		"timeout:10s",
		"html",
		"info",
		"router-stop",
		"close",
	}
	got := rec.snapshot()
	filtered := make([]string, 0, len(got))
	for _, op := range got {
		if op != "router-run" {
			filtered = append(filtered, op)
		}
	}
	if len(filtered) != len(want) {
		t.Fatalf("operation sequence = %v, want %v", filtered, want)
	}
	for i := range want {
		if filtered[i] != want[i] {
			t.Fatalf("operation %d = %q, want %q (full sequence %v)", i, filtered[i], want[i], filtered)
		}
	}

	wantSleeps := []time.Duration{1500 * time.Millisecond, 600 * time.Millisecond, 600 * time.Millisecond}
	if len(sleeps) != len(wantSleeps) {
		t.Fatalf("sleeps = %v, want %v (JSRenderWaitMs then two 600ms scroll settles)", sleeps, wantSleeps)
	}
	for i := range wantSleeps {
		if sleeps[i] != wantSleeps[i] {
			t.Fatalf("sleeps = %v, want %v (JSRenderWaitMs then two 600ms scroll settles)", sleeps, wantSleeps)
		}
	}

	tabs := session.snapshotTabs()
	if len(tabs) != 1 || tabs[0].closes() != 1 {
		t.Fatalf("expected exactly 1 tab closed exactly once, got %d tabs", len(tabs))
	}
	router := tabs[0].router
	select {
	case <-router.runStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("hijack pump never started")
	}
	select {
	case <-router.pumpDone:
	case <-time.After(3 * time.Second):
		t.Fatal("hijack pump not terminated by the deferred Stop")
	}
	adds, ran, stopped := router.state()
	if !ran || !stopped || len(adds) != 1 {
		t.Fatalf("router ran=%v stopped=%v adds=%d, want run+stop and 1 rule", ran, stopped, len(adds))
	}
	if got := len(m.sem); got != 0 {
		t.Fatalf("semaphore leaked: %d permits held", got)
	}
	m.mu.Lock()
	tracked := len(m.tabs)
	m.mu.Unlock()
	if tracked != 0 {
		t.Fatalf("tab map leaked: %d tabs tracked", tracked)
	}
}

func TestRendererAutoScrollDisabled(t *testing.T) {
	rec := &opRecorder{}
	session := &fakeBrowserSession{
		tabFactory: func() *fakeBrowserTab {
			tab := newFakeBrowserTab()
			tab.rec = rec
			tab.router.rec = rec
			return tab
		},
	}
	m := newFakeManager(2, session)
	r := NewRodRenderer(m)
	var sleeps []time.Duration
	r.sleep = func(ctx context.Context, d time.Duration) error {
		sleeps = append(sleeps, d)
		return ctx.Err()
	}

	if _, err := r.Render(context.Background(), "https://example.com/", models.ScanConfig{JSRenderWaitMs: 0, AutoScroll: false}); err != nil {
		t.Fatalf("Render: %v", err)
	}
	for _, op := range rec.snapshot() {
		if strings.HasPrefix(op, "eval:") {
			t.Fatalf("AutoScroll=false but scroll was evaluated: %v", rec.snapshot())
		}
	}
	if len(sleeps) != 1 || sleeps[0] != 0 {
		t.Fatalf("sleeps = %v, want a single 0s hydration wait (no scroll settle)", sleeps)
	}
}

func TestRendererCtxCancelMidRenderClosesAllTabs(t *testing.T) {
	session := &fakeBrowserSession{
		tabFactory: func() *fakeBrowserTab {
			tab := newFakeBrowserTab()
			tab.waitLoadFn = func() error {
				ctx := tab.getContext()
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-tab.done:
					return errors.New("tab closed")
				}
			}
			return tab
		},
	}
	m := newFakeManager(2, session)
	r := NewRodRenderer(m)

	ctx, cancel := context.WithCancel(context.Background())
	const renders = 4 // 2 hold tabs, 2 wait on the semaphore
	errCh := make(chan error, renders)
	for i := 0; i < renders; i++ {
		go func() {
			_, err := r.Render(ctx, "https://example.com/", models.ScanConfig{})
			errCh <- err
		}()
	}

	deadline := time.Now().Add(5 * time.Second)
	for len(session.snapshotTabs()) < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := len(session.snapshotTabs()); got != 2 {
		t.Fatalf("only %d tabs opened before cancel, want 2 (semaphore limit)", got)
	}
	cancel()

	for i := 0; i < renders; i++ {
		select {
		case err := <-errCh:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("render %d error = %v, want context.Canceled", i, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("render %d never returned after ctx cancel", i)
		}
	}
	for i, tab := range session.snapshotTabs() {
		if !tab.isClosed() || tab.closes() != 1 {
			t.Fatalf("tab %d not closed exactly once after cancel (closed=%v count=%d)", i, tab.isClosed(), tab.closes())
		}
	}
	if got := len(m.sem); got != 0 {
		t.Fatalf("semaphore leaked after cancel: %d permits held", got)
	}
	m.mu.Lock()
	tracked := len(m.tabs)
	m.mu.Unlock()
	if tracked != 0 {
		t.Fatalf("tab map leaked after cancel: %d tabs tracked", tracked)
	}
}

func TestRendererShutdownDuringRender(t *testing.T) {
	session := &fakeBrowserSession{
		tabFactory: func() *fakeBrowserTab {
			tab := newFakeBrowserTab()
			tab.waitLoadFn = func() error {
				<-tab.done // unblocks only when Shutdown closes the tab
				return errors.New("tab closed by shutdown")
			}
			return tab
		},
	}
	m := newFakeManager(2, session)
	r := NewRodRenderer(m)

	errCh := make(chan error, 1)
	go func() {
		// Background ctx: only Shutdown can end this render.
		_, err := r.Render(context.Background(), "https://example.com/", models.ScanConfig{})
		errCh <- err
	}()

	deadline := time.Now().Add(5 * time.Second)
	for len(session.snapshotTabs()) < 1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	m.Shutdown()

	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("Render succeeded although Shutdown closed its tab")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Render hung after Shutdown")
	}
	tabs := session.snapshotTabs()
	if len(tabs) != 1 || tabs[0].closes() != 1 {
		t.Fatalf("tab closed %d times, want exactly 1 across Shutdown+render cleanup", tabs[0].closes())
	}
	if _, kills := session.counts(); kills != 1 {
		t.Fatalf("Kill called %d times, want 1", kills)
	}
}

func TestRendererPreCancelledContext(t *testing.T) {
	session := &fakeBrowserSession{}
	m := newFakeManager(2, session)
	r := NewRodRenderer(m)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := r.Render(ctx, "https://example.com/", models.ScanConfig{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Render with pre-cancelled ctx = %v, want context.Canceled", err)
	}
	if got := len(session.snapshotTabs()); got != 0 {
		t.Fatalf("%d tabs opened for a pre-cancelled render", got)
	}
	if got := len(m.sem); got != 0 {
		t.Fatalf("semaphore leaked: %d permits held", got)
	}
}

func TestRendererBrowserNotFound(t *testing.T) {
	m := NewBrowserManager(2)
	m.lookPath = func() (string, bool) { return "", false }
	m.launch = func(ctx context.Context, bin string) (browserSession, error) {
		t.Error("launch called without an installed browser")
		return nil, errors.New("unreachable")
	}
	r := NewRodRenderer(m)
	if _, err := r.Render(context.Background(), "https://example.com/", models.ScanConfig{}); !errors.Is(err, ErrBrowserNotFound) {
		t.Fatalf("Render without browser = %v, want ErrBrowserNotFound", err)
	}
}

func TestRendererSleepHonorsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if err := rendererSleep(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatalf("rendererSleep with cancelled ctx = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("rendererSleep ignored cancellation for %s", elapsed)
	}
	if err := rendererSleep(context.Background(), 5*time.Millisecond); err != nil {
		t.Fatalf("rendererSleep(5ms) = %v, want nil", err)
	}
	if err := rendererSleep(context.Background(), 0); err != nil {
		t.Fatalf("rendererSleep(0) = %v, want nil", err)
	}
}

// TestRendererRealBrowserSmoke is the OPTIONAL real-browser check (docs/00 M5,
// docs/06 §2.2). It is gated behind BLH_REAL_BROWSER=1 (and skipped under
// -short) so the default `go test` stays hermetic. It uses only an installed
// Chrome/Edge found by launcher.LookPath and a local httptest page; it skips
// with a log when no browser is installed and NEVER downloads Chromium.
func TestRendererRealBrowserSmoke(t *testing.T) {
	if testing.Short() {
		t.Skip("real-browser smoke skipped in -short mode (hermetic default)")
	}
	if os.Getenv("BLH_REAL_BROWSER") != "1" {
		t.Skip("real-browser smoke skipped by default; set BLH_REAL_BROWSER=1 to run it (hermetic default)")
	}
	t.Logf("real-browser smoke enabled via BLH_REAL_BROWSER=1")
	bin, ok := launcher.LookPath()
	if !ok || bin == "" {
		t.Skipf("no installed Chrome/Edge found via launcher.LookPath; skipping real-browser smoke (Chromium is never downloaded)")
	}
	t.Logf("real-browser smoke: using installed browser %s", bin)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><head><title>smoke</title></head><body>
<div id="root"></div>
<script>
setTimeout(function () {
  var a = document.createElement('a');
  a.href = 'https://example.com/outbound';
  a.textContent = 'js-injected-link';
  document.getElementById('root').appendChild(a);
}, 150);
</script>
</body></html>`)
	}))
	defer srv.Close()

	m := NewBrowserManager(2)
	defer m.Shutdown()
	r := NewRodRenderer(m)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	res, err := r.Render(ctx, srv.URL, models.ScanConfig{JSRenderWaitMs: 500, AutoScroll: true})
	if err != nil {
		t.Fatalf("real render: %v", err)
	}
	if !strings.Contains(res.HTML, "js-injected-link") {
		t.Fatalf("JS hydration did not run; html = %s", res.HTML)
	}
	t.Log("JS-rendered HTML contains the post-load injected link")

	var pid int
	m.mu.Lock()
	if s, ok := m.session.(*rodSession); ok {
		pid = s.launcher.PID()
	}
	m.mu.Unlock()

	m.Shutdown()
	m.Shutdown() // idempotent on the real path too

	if pid > 0 {
		if err := waitBrowserProcessGone(t, pid, 10*time.Second); err != nil {
			t.Fatalf("browser process survived Shutdown (zombie chrome.exe): %v", err)
		}
		t.Logf("browser pid %d reaped after Shutdown; no zombie process", pid)
	}
}

// waitBrowserProcessGone polls Windows tasklist until pid disappears.
func waitBrowserProcessGone(t *testing.T, pid int, timeout time.Duration) error {
	t.Helper()
	if runtime.GOOS != "windows" {
		t.Logf("process-reap check skipped on %s (tasklist is Windows-only)", runtime.GOOS)
		return nil
	}
	pidStr := strconv.Itoa(pid)
	deadline := time.Now().Add(timeout)
	for {
		out, err := exec.Command("tasklist", "/FI", "PID eq "+pidStr, "/NH").Output()
		if err != nil {
			t.Logf("tasklist unavailable (%v); cannot verify process reap", err)
			return nil
		}
		alive := false
		for _, line := range strings.Split(string(out), "\n") {
			fields := strings.Fields(line)
			if len(fields) >= 2 && fields[1] == pidStr {
				alive = true
				break
			}
		}
		if !alive {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("pid %d still listed after %s", pid, timeout)
		}
		time.Sleep(200 * time.Millisecond)
	}
}
