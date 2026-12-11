package crawler

// Offline tests for the browser lifecycle manager (docs/00 M5 gate).
// All browser interaction goes through injected fakes — no real browser is
// launched and nothing is downloaded here. The optional real-browser smoke
// lives in renderer_test.go and skips when no Chrome/Edge is installed.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-rod/rod/lib/launcher/flags"
	"github.com/go-rod/rod/lib/proto"

	"backlink-domain-hunter/internal/models"
)

// opRecorder is a shared, mutex-guarded operation log so tests can assert
// ordering across tab and router fakes.
type opRecorder struct {
	mu  sync.Mutex
	ops []string
}

func (r *opRecorder) record(op string) {
	r.mu.Lock()
	r.ops = append(r.ops, op)
	r.mu.Unlock()
}

func (r *opRecorder) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.ops...)
}

// fakeBrowserSession is an offline stand-in for a launched browser.
type fakeBrowserSession struct {
	mu         sync.Mutex
	tabs       []*fakeBrowserTab
	closeCount int
	killCount  int
	newTabErr  error
	closeFn    func() error
	killFn     func()
	tabFactory func() *fakeBrowserTab
}

func (s *fakeBrowserSession) NewTab(ctx context.Context) (browserTab, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.newTabErr != nil {
		return nil, s.newTabErr
	}
	var tab *fakeBrowserTab
	if s.tabFactory != nil {
		tab = s.tabFactory()
	} else {
		tab = newFakeBrowserTab()
	}
	s.tabs = append(s.tabs, tab)
	return tab, nil
}

func (s *fakeBrowserSession) Close() error {
	s.mu.Lock()
	s.closeCount++
	fn := s.closeFn
	s.mu.Unlock()
	if fn != nil {
		return fn()
	}
	return nil
}

func (s *fakeBrowserSession) Kill() {
	s.mu.Lock()
	s.killCount++
	fn := s.killFn
	s.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (s *fakeBrowserSession) snapshotTabs() []*fakeBrowserTab {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*fakeBrowserTab(nil), s.tabs...)
}

func (s *fakeBrowserSession) counts() (closes, kills int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closeCount, s.killCount
}

// fakeBrowserTab is an offline stand-in for *rod.Page.
type fakeBrowserTab struct {
	mu         sync.Mutex
	ops        []string
	rec        *opRecorder
	ctx        context.Context
	router     *fakeHijackRouter
	closed     bool
	closeCount int
	done       chan struct{} // closed on first Close
	html       string
	htmlErr    error
	infoURL    string
	infoTitle  string
	infoErr    error
	navigateFn func(url string) error
	waitLoadFn func() error
	evalFn     func(js string) error
	evalIntFn  func(js string) (int, error)
	closeFn    func() error
}

func newFakeBrowserTab() *fakeBrowserTab {
	return &fakeBrowserTab{
		done:   make(chan struct{}),
		html:   "<html><body>fake hydrated</body></html>",
		router: newFakeHijackRouter(),
	}
}

func (t *fakeBrowserTab) record(op string) {
	t.mu.Lock()
	t.ops = append(t.ops, op)
	rec := t.rec
	t.mu.Unlock()
	if rec != nil {
		rec.record(op)
	}
}

func (t *fakeBrowserTab) Context(ctx context.Context) browserTab {
	t.mu.Lock()
	t.ctx = ctx
	t.mu.Unlock()
	t.record("context")
	return t
}

func (t *fakeBrowserTab) Timeout(d time.Duration) browserTab {
	t.record("timeout:" + d.String())
	return t
}

func (t *fakeBrowserTab) HijackRequests() hijackRouter {
	t.record("hijack")
	return t.router
}

func (t *fakeBrowserTab) Navigate(url string) error {
	t.record("navigate:" + url)
	if t.navigateFn != nil {
		return t.navigateFn(url)
	}
	return nil
}

func (t *fakeBrowserTab) WaitLoad() error {
	t.record("waitload")
	if t.waitLoadFn != nil {
		return t.waitLoadFn()
	}
	return nil
}

func (t *fakeBrowserTab) WaitRequestIdle(d time.Duration, includes, excludes []string) func() {
	t.record(fmt.Sprintf("idle:%s:%v:%v", d, includes, excludes))
	return func() { t.record("idle-wait") }
}

func (t *fakeBrowserTab) Eval(js string, args ...any) error {
	t.record("eval:" + js)
	if t.evalFn != nil {
		return t.evalFn(js)
	}
	return nil
}

func (t *fakeBrowserTab) EvalInt(js string) (int, error) {
	t.record("evalint:" + js)
	if t.evalIntFn != nil {
		return t.evalIntFn(js)
	}
	return 1000, nil
}

func (t *fakeBrowserTab) HTML() (string, error) {
	t.record("html")
	return t.html, t.htmlErr
}

func (t *fakeBrowserTab) Info() (browserPageInfo, error) {
	t.record("info")
	return browserPageInfo{URL: t.infoURL, Title: t.infoTitle}, t.infoErr
}

func (t *fakeBrowserTab) Close() error {
	t.mu.Lock()
	t.closeCount++
	first := !t.closed
	t.closed = true
	fn := t.closeFn
	t.mu.Unlock()
	t.record("close")
	if first {
		close(t.done)
	}
	if fn != nil {
		return fn()
	}
	return nil
}

func (t *fakeBrowserTab) getContext() context.Context {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.ctx
}

func (t *fakeBrowserTab) isClosed() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.closed
}

func (t *fakeBrowserTab) closes() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.closeCount
}

type fakeHijackRouter struct {
	mu      sync.Mutex
	rec     *opRecorder
	adds    []fakeHijackAdd
	ran     bool
	stopped bool
	addErr  error

	runStarted chan struct{} // closed when the pump goroutine enters Run
	stopPump   chan struct{} // closed by Stop to unblock the pump
	pumpDone   chan struct{} // closed when the pump goroutine exits Run
}

type fakeHijackAdd struct {
	pattern      string
	resourceType proto.NetworkResourceType
	handler      func(hijackedRequest)
}

func newFakeHijackRouter() *fakeHijackRouter {
	return &fakeHijackRouter{
		runStarted: make(chan struct{}),
		stopPump:   make(chan struct{}),
		pumpDone:   make(chan struct{}),
	}
}

func (r *fakeHijackRouter) Add(pattern string, resourceType proto.NetworkResourceType, handler func(hijackedRequest)) error {
	r.mu.Lock()
	r.adds = append(r.adds, fakeHijackAdd{pattern: pattern, resourceType: resourceType, handler: handler})
	rec := r.rec
	addErr := r.addErr
	r.mu.Unlock()
	if rec != nil {
		rec.record("router-add")
	}
	return addErr
}

func (r *fakeHijackRouter) Run() {
	r.mu.Lock()
	r.ran = true
	rec := r.rec
	r.mu.Unlock()
	if rec != nil {
		rec.record("router-run")
	}
	close(r.runStarted)
	<-r.stopPump // block like rod's pump until Stop
	close(r.pumpDone)
}

func (r *fakeHijackRouter) Stop() error {
	r.mu.Lock()
	first := !r.stopped
	r.stopped = true
	rec := r.rec
	r.mu.Unlock()
	if first {
		close(r.stopPump)
	}
	if rec != nil {
		rec.record("router-stop")
	}
	return nil
}

func (r *fakeHijackRouter) state() (adds []fakeHijackAdd, ran, stopped bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]fakeHijackAdd(nil), r.adds...), r.ran, r.stopped
}

// fakeHijackedRequest is an offline stand-in for one paused request.
type fakeHijackedRequest struct {
	resourceType proto.NetworkResourceType
	url          string
	failed       bool
	failReason   proto.NetworkErrorReason
	continued    bool
}

func (h *fakeHijackedRequest) ResourceType() proto.NetworkResourceType { return h.resourceType }
func (h *fakeHijackedRequest) URL() string                             { return h.url }
func (h *fakeHijackedRequest) FailRequest(reason proto.NetworkErrorReason) {
	h.failed = true
	h.failReason = reason
}
func (h *fakeHijackedRequest) ContinueRequest() { h.continued = true }

// newFakeManager wires a manager to fakes: installed-browser lookup succeeds
// and launch returns the given session without touching a real browser.
func newFakeManager(maxTabs int, session *fakeBrowserSession) *BrowserManager {
	m := NewBrowserManager(maxTabs)
	m.lookPath = func() (string, bool) { return `C:\fake\chrome.exe`, true }
	m.launch = func(ctx context.Context, bin string) (browserSession, error) {
		return session, nil
	}
	return m
}

func TestBrowserManagerTabLimitClamp(t *testing.T) {
	cases := []struct{ in, want int }{
		{0, 2}, {-3, 2}, {1, 1}, {2, 2}, {3, 3}, {4, 4}, {99, 4},
	}
	for _, tc := range cases {
		m := NewBrowserManager(tc.in)
		if got := cap(m.sem); got != tc.want {
			t.Errorf("NewBrowserManager(%d): semaphore cap = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestBrowserManagerSemaphoreNeverExceedsLimit(t *testing.T) {
	for _, limit := range []int{2, 4} {
		t.Run(fmt.Sprintf("limit=%d", limit), func(t *testing.T) {
			session := &fakeBrowserSession{}
			m := newFakeManager(limit, session)

			var current, peak atomic.Int32
			var wg sync.WaitGroup
			const workers = 12
			for i := 0; i < workers; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					tab, err := m.acquireTab(context.Background())
					if err != nil {
						t.Errorf("acquireTab: %v", err)
						return
					}
					n := current.Add(1)
					for {
						p := peak.Load()
						if n <= p || peak.CompareAndSwap(p, n) {
							break
						}
					}
					time.Sleep(5 * time.Millisecond) // hold the tab so permits contend
					current.Add(-1)
					m.releaseTab(tab)
				}()
			}
			wg.Wait()

			if got := peak.Load(); got > int32(limit) {
				t.Fatalf("peak concurrent tabs = %d, exceeds limit %d", got, limit)
			}
			if got := peak.Load(); got < 2 {
				t.Fatalf("expected real concurrency, peak = %d", got)
			}
			if got := len(m.sem); got != 0 {
				t.Fatalf("semaphore leaked: %d permits still held", got)
			}
			m.mu.Lock()
			tracked := len(m.tabs)
			m.mu.Unlock()
			if tracked != 0 {
				t.Fatalf("tab map leaked: %d tabs still tracked", tracked)
			}
			tabs := session.snapshotTabs()
			if len(tabs) != workers {
				t.Fatalf("created %d tabs, want %d", len(tabs), workers)
			}
			for i, tab := range tabs {
				if tab.closes() != 1 {
					t.Fatalf("tab %d closed %d times, want exactly 1", i, tab.closes())
				}
			}
		})
	}
}

func TestBrowserManagerSingletonBrowserPerSession(t *testing.T) {
	session := &fakeBrowserSession{}
	var launches atomic.Int32
	m := NewBrowserManager(4)
	m.lookPath = func() (string, bool) { return `C:\fake\chrome.exe`, true }
	m.launch = func(ctx context.Context, bin string) (browserSession, error) {
		launches.Add(1)
		return session, nil
	}

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tab, err := m.acquireTab(context.Background())
			if err != nil {
				t.Errorf("acquireTab: %v", err)
				return
			}
			time.Sleep(2 * time.Millisecond)
			m.releaseTab(tab)
		}()
	}
	wg.Wait()

	if got := launches.Load(); got != 1 {
		t.Fatalf("browser launched %d times, want exactly 1 per session", got)
	}
	if got := len(session.snapshotTabs()); got != 4 {
		t.Fatalf("created %d tabs, want 4", got)
	}
}

func TestBrowserManagerShutdownClosesEverythingAndIsIdempotent(t *testing.T) {
	session := &fakeBrowserSession{}
	m := newFakeManager(4, session)

	tabs := make([]browserTab, 0, 3)
	for i := 0; i < 3; i++ {
		tab, err := m.acquireTab(context.Background())
		if err != nil {
			t.Fatalf("acquireTab: %v", err)
		}
		tabs = append(tabs, tab)
	}

	// Sequential AND concurrent Shutdown calls must all be safe no-ops after
	// the first one.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m.Shutdown()
		}()
	}
	wg.Wait()
	m.Shutdown()
	m.Shutdown()

	for i, tab := range session.snapshotTabs() {
		if tab.closes() != 1 {
			t.Errorf("tab %d closed %d times, want exactly 1", i, tab.closes())
		}
	}
	closes, kills := session.counts()
	if closes != 1 || kills != 1 {
		t.Fatalf("browser Close called %d times, Kill %d times; want 1 and 1", closes, kills)
	}
	m.mu.Lock()
	tracked := len(m.tabs)
	m.mu.Unlock()
	if tracked != 0 {
		t.Fatalf("tab map not emptied: %d tabs", tracked)
	}
	if _, err := m.acquireTab(context.Background()); !errors.Is(err, ErrManagerClosed) {
		t.Fatalf("acquireTab after Shutdown = %v, want ErrManagerClosed", err)
	}
}

func TestBrowserManagerShutdownWithoutSession(t *testing.T) {
	m := NewBrowserManager(2)
	m.Shutdown()
	m.Shutdown() // must not panic even though nothing was ever launched
}

func TestBrowserManagerShutdownUnblocksTabWaiters(t *testing.T) {
	session := &fakeBrowserSession{}
	m := newFakeManager(1, session)
	if _, err := m.acquireTab(context.Background()); err != nil {
		t.Fatalf("acquireTab: %v", err)
	}

	errCh := make(chan error, 1)
	go func() {
		_, err := m.acquireTab(context.Background())
		errCh <- err
	}()
	time.Sleep(30 * time.Millisecond) // let the waiter block on the semaphore
	m.Shutdown()

	select {
	case err := <-errCh:
		if !errors.Is(err, ErrManagerClosed) {
			t.Fatalf("blocked acquireTab after Shutdown = %v, want ErrManagerClosed", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Shutdown did not unblock the semaphore waiter")
	}
}

func TestBrowserManagerShutdownTimeoutStillKills(t *testing.T) {
	release := make(chan struct{})
	session := &fakeBrowserSession{
		closeFn: func() error { <-release; return nil },
		tabFactory: func() *fakeBrowserTab {
			tab := newFakeBrowserTab()
			tab.closeFn = func() error { <-release; return nil } // hung close
			return tab
		},
	}
	m := newFakeManager(2, session)
	m.closeTimeout = 50 * time.Millisecond
	if _, err := m.acquireTab(context.Background()); err != nil {
		t.Fatalf("acquireTab: %v", err)
	}

	start := time.Now()
	m.Shutdown()
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("Shutdown blocked %s on a hung Close; timeout guard failed", elapsed)
	}
	if _, kills := session.counts(); kills != 1 {
		t.Fatalf("Kill called %d times after timeout, want 1 (backstop)", kills)
	}

	close(release) // let the guarded cleanup goroutine finish
	deadline := time.Now().Add(3 * time.Second)
	for {
		if closes, _ := session.counts(); closes == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("cleanup goroutine never finished after release")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestBrowserManagerShutdownSurvivesPanic(t *testing.T) {
	session := &fakeBrowserSession{
		closeFn: func() error { panic("browser close boom") },
		killFn:  func() { panic("kill boom") },
		tabFactory: func() *fakeBrowserTab {
			tab := newFakeBrowserTab()
			tab.closeFn = func() error { panic("tab close boom") }
			return tab
		},
	}
	m := newFakeManager(2, session)
	if _, err := m.acquireTab(context.Background()); err != nil {
		t.Fatalf("acquireTab: %v", err)
	}

	m.Shutdown() // must recover every panic and still reach Kill
	m.Shutdown()
	if _, kills := session.counts(); kills != 1 {
		t.Fatalf("Kill called %d times, want 1 despite panics", kills)
	}
}

func TestBrowserManagerShutdownDuringLaunch(t *testing.T) {
	started := make(chan struct{})
	m := NewBrowserManager(2)
	m.lookPath = func() (string, bool) { return `C:\fake\chrome.exe`, true }
	m.launch = func(ctx context.Context, bin string) (browserSession, error) {
		close(started)
		<-ctx.Done() // the real launcher aborts when the session ctx cancels
		return nil, ctx.Err()
	}

	errCh := make(chan error, 1)
	go func() {
		_, err := m.acquireTab(context.Background())
		errCh <- err
	}()
	<-started

	done := make(chan struct{})
	go func() {
		m.Shutdown() // must not block behind the in-flight launch
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Shutdown blocked behind an in-flight launch")
	}

	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("acquireTab succeeded after Shutdown during launch")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("acquireTab never returned after Shutdown canceled the launch")
	}
	m.mu.Lock()
	sessionInstalled := m.session != nil
	m.mu.Unlock()
	if sessionInstalled {
		t.Fatal("a session was installed after Shutdown")
	}
}

func TestBrowserManagerShutdownRacesLaunchAndReapsBrowser(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	session := &fakeBrowserSession{}
	m := NewBrowserManager(2)
	m.lookPath = func() (string, bool) { return `C:\fake\chrome.exe`, true }
	m.launch = func(ctx context.Context, bin string) (browserSession, error) {
		close(started)
		<-release // launch finishes only AFTER Shutdown ran
		return session, nil
	}

	errCh := make(chan error, 1)
	go func() {
		_, err := m.acquireTab(context.Background())
		errCh <- err
	}()
	<-started
	m.Shutdown()
	close(release)

	select {
	case err := <-errCh:
		if !errors.Is(err, ErrManagerClosed) {
			t.Fatalf("acquireTab = %v, want ErrManagerClosed", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("acquireTab never returned")
	}
	closes, kills := session.counts()
	if closes != 1 || kills != 1 {
		t.Fatalf("racing browser reaped with Close=%d Kill=%d, want 1 and 1 (no zombie)", closes, kills)
	}
}

func TestBrowserManagerLookPathNotFoundNeverLaunches(t *testing.T) {
	m := NewBrowserManager(2)
	m.lookPath = func() (string, bool) { return "", false }
	m.launch = func(ctx context.Context, bin string) (browserSession, error) {
		t.Error("launch called although no installed browser was found (would risk a download)")
		return nil, errors.New("unreachable")
	}

	if _, err := m.acquireTab(context.Background()); !errors.Is(err, ErrBrowserNotFound) {
		t.Fatalf("acquireTab = %v, want ErrBrowserNotFound", err)
	}
	if got := len(m.sem); got != 0 {
		t.Fatalf("semaphore leaked after failed acquire: %d permits held", got)
	}
	health := m.CheckBrowserHealth()
	if health["status"] != "not_found" || health["browser"] != "" || health["path"] != "" {
		t.Fatalf("health = %v, want browser/path empty and status not_found", health)
	}
}

func TestBrowserManagerCheckBrowserHealth(t *testing.T) {
	cases := []struct {
		name        string
		path        string
		found       bool
		wantStatus  string
		wantBrowser string
	}{
		{"chrome", `C:\Program Files\Google\Chrome\Application\chrome.exe`, true, "ok", "chrome"},
		{"edge", `C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`, true, "ok", "edge"},
		{"chromium", `C:\Program Files\Chromium\Application\chrome.exe`, true, "ok", "chromium"},
		{"missing", "", false, "not_found", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := NewBrowserManager(2)
			m.lookPath = func() (string, bool) { return tc.path, tc.found }
			health := m.CheckBrowserHealth()
			if len(health) != 3 {
				t.Fatalf("health has %d keys, want exactly browser/path/status: %v", len(health), health)
			}
			if health["status"] != tc.wantStatus {
				t.Errorf("status = %q, want %q", health["status"], tc.wantStatus)
			}
			if health["browser"] != tc.wantBrowser {
				t.Errorf("browser = %q, want %q", health["browser"], tc.wantBrowser)
			}
			if health["path"] != tc.path {
				t.Errorf("path = %q, want %q", health["path"], tc.path)
			}
		})
	}
}

func TestBrowserManagerLauncherUsesInstalledBinaryAndFlags(t *testing.T) {
	bin := `C:\Program Files\Google\Chrome\Application\chrome.exe`
	l := newRodLauncher(bin)

	if got := l.Get(flags.Bin); got != bin {
		t.Fatalf("launcher bin = %q, want the installed binary %q (auto-download must stay disabled)", got, bin)
	}
	if !l.Has(flags.Leakless) {
		t.Fatal("leakless guardian disabled; a crashed app could leave chrome.exe behind")
	}
	args := l.FormatArgs()
	for _, want := range []string{"--headless=new", "--disable-gpu", "--no-sandbox", "--disable-dev-shm-usage"} {
		found := false
		for _, arg := range args {
			if arg == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("launcher args missing %q; got %v", want, args)
		}
	}
	if got := l.Get("user-agent"); got != models.UserAgent {
		t.Errorf("launcher user-agent = %q, want the shared realistic UA %q", got, models.UserAgent)
	}
	for _, arg := range args {
		if strings.HasPrefix(arg, "--enable-automation") {
			t.Errorf("launcher args contain %q; enable-automation must be removed (headless fingerprinting)", arg)
		}
	}
}

func TestBrowserManagerTabErrorReleasesPermit(t *testing.T) {
	session := &fakeBrowserSession{newTabErr: errors.New("tab boom")}
	m := newFakeManager(1, session)

	if _, err := m.acquireTab(context.Background()); err == nil {
		t.Fatal("acquireTab succeeded despite NewTab error")
	}
	if got := len(m.sem); got != 0 {
		t.Fatalf("permit leaked after NewTab error: %d held", got)
	}

	session.mu.Lock()
	session.newTabErr = nil
	session.mu.Unlock()
	tab, err := m.acquireTab(context.Background())
	if err != nil {
		t.Fatalf("acquireTab after recovery: %v", err)
	}
	m.releaseTab(tab)
}
