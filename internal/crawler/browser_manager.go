package crawler

// Browser lifecycle manager for JS rendering (docs/04-backend-go-spec.md §2.3,
// docs/02 risks #4 and #5, docs/00-build-plan.md M5/B28).
//
// One BrowserManager per scan session owns at most one headless browser, found
// via launcher.LookPath among the Chrome/Edge already installed on the machine.
// Chromium is NEVER downloaded. Shutdown closes every tab, closes the browser
// and calls launcher.Kill so no chrome.exe survives on Windows.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"

	"backlink-domain-hunter/internal/models"
)

const (
	defaultMaxTabs = 2 // concurrent tabs per session (JS crawl workers default, docs/00 B16)
	maxTabsCap     = 4 // hard ceiling for concurrent tabs

	browserShutdownTimeout = 5 * time.Second // graceful-close budget before launcher.Kill
	browserTabCloseTimeout = 5 * time.Second // per-tab close budget
)

var (
	// ErrBrowserNotFound means no installed Chrome/Edge was found. The app
	// never downloads a browser; the UI should surface status "not_found".
	ErrBrowserNotFound = errors.New("crawler: no installed Chrome/Edge found; Chromium is never downloaded")

	// ErrManagerClosed means Shutdown already ran; the session is over.
	ErrManagerClosed = errors.New("crawler: browser manager already shut down")
)

// browserSession is the seam over a launched browser plus its launcher.
// Production uses go-rod (rodSession); offline tests inject fakes.
type browserSession interface {
	NewTab(ctx context.Context) (browserTab, error)
	Close() error // browser.Close()
	Kill()        // launcher.Kill() — the zombie backstop
}

type browserPageInfo struct {
	URL   string
	Title string
}

// browserTab is the seam over *rod.Page covering exactly what Render needs.
type browserTab interface {
	Context(ctx context.Context) browserTab
	Timeout(d time.Duration) browserTab
	HijackRequests() hijackRouter
	Navigate(url string) error
	WaitLoad() error
	WaitRequestIdle(d time.Duration, includes, excludes []string) func()
	Eval(js string, args ...any) error
	EvalInt(js string) (int, error)
	HTML() (string, error)
	Info() (browserPageInfo, error)
	Close() error
}

// hijackRouter is the seam over *rod.HijackRouter.
type hijackRouter interface {
	Add(pattern string, resourceType proto.NetworkResourceType, handler func(hijackedRequest)) error
	// Run pumps hijack events and BLOCKS until Stop (or ctx end), exactly
	// like rod's HijackRouter.Run; callers must launch it in a goroutine.
	Run()
	Stop() error
}

// hijackedRequest is the seam over *rod.Hijack for one paused request.
type hijackedRequest interface {
	ResourceType() proto.NetworkResourceType
	URL() string
	FailRequest(reason proto.NetworkErrorReason)
	ContinueRequest()
}

// BrowserManager is the singleton browser owner for one scan session. Create
// one per job, share it across that job's render workers, and call Shutdown
// when the job ends (or the app closes). It is safe for concurrent use.
type BrowserManager struct {
	sem  chan struct{} // tab semaphore: cap = clamped maxTabs
	done chan struct{} // closed by Shutdown; unblocks permit waiters

	ctx    context.Context // session lifetime; canceled by Shutdown
	cancel context.CancelFunc

	mu       sync.Mutex
	launchMu sync.Mutex // serializes browser launches without blocking Shutdown
	session  browserSession
	tabs     map[browserTab]struct{}
	closed   bool

	// Injectable seams (docs/00 B22): production uses go-rod, tests use fakes.
	lookPath     func() (string, bool)
	launch       func(ctx context.Context, bin string) (browserSession, error)
	closeTimeout time.Duration
}

// NewBrowserManager creates a session manager. maxTabs is clamped to [1,4];
// values <= 0 select the default of 2 concurrent tabs.
func NewBrowserManager(maxTabs int) *BrowserManager {
	switch {
	case maxTabs <= 0:
		maxTabs = defaultMaxTabs
	case maxTabs > maxTabsCap:
		maxTabs = maxTabsCap
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &BrowserManager{
		sem:          make(chan struct{}, maxTabs),
		done:         make(chan struct{}),
		ctx:          ctx,
		cancel:       cancel,
		tabs:         make(map[browserTab]struct{}),
		lookPath:     launcher.LookPath,
		launch:       launchRodSession,
		closeTimeout: browserShutdownTimeout,
	}
}

// CheckBrowserHealth reports whether an installed Chrome/Edge was found.
// It returns exactly the keys "browser", "path", "status" where status is
// "ok" or "not_found" (docs/00 B28). It never launches or downloads anything.
func (m *BrowserManager) CheckBrowserHealth() map[string]string {
	path, ok := m.lookPath()
	if !ok || path == "" {
		return map[string]string{"browser": "", "path": "", "status": "not_found"}
	}
	return map[string]string{
		"browser": browserNameFromPath(path),
		"path":    path,
		"status":  "ok",
	}
}

func browserNameFromPath(path string) string {
	lower := strings.ToLower(path)
	base := strings.TrimSuffix(filepath.Base(lower), ".exe")
	switch {
	case strings.Contains(base, "edge"):
		return "edge"
	case strings.Contains(base, "chromium"),
		strings.Contains(lower, "chromium"+string(filepath.Separator)):
		// Chromium installs ship a chrome.exe binary under a Chromium dir;
		// report what LookPath actually found, not just the binary name.
		return "chromium"
	case strings.Contains(base, "chrome"):
		return "chrome"
	default:
		return base
	}
}

// acquireTab takes a semaphore permit (honoring ctx and Shutdown), lazily
// launches the session browser once, and opens a tracked tab.
func (m *BrowserManager) acquireTab(ctx context.Context) (browserTab, error) {
	select {
	case m.sem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-m.done:
		return nil, ErrManagerClosed
	}

	type sessionResult struct {
		session browserSession
		err     error
	}
	ch := make(chan sessionResult, 1)
	go func() {
		s, err := m.ensureSession()
		ch <- sessionResult{session: s, err: err}
	}()
	var session browserSession
	select {
	case r := <-ch:
		if r.err != nil {
			<-m.sem
			return nil, r.err
		}
		session = r.session
	case <-ctx.Done():
		select {
		case <-m.done:
			<-ch
			<-m.sem
			return nil, ErrManagerClosed
		default:
		}
		<-m.sem
		return nil, ctx.Err()
	case <-m.done:
		<-ch
		<-m.sem
		return nil, ErrManagerClosed
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		<-m.sem
		return nil, ErrManagerClosed
	}
	m.mu.Unlock()

	tab, err := session.NewTab(ctx)
	if err != nil {
		<-m.sem
		return nil, fmt.Errorf("crawler: open tab: %w", err)
	}

	m.mu.Lock()
	if m.closed {
		// Shutdown raced the tab creation: reap it and give the permit back.
		m.mu.Unlock()
		closeBrowserResource(tab.Close)
		<-m.sem
		return nil, ErrManagerClosed
	}
	m.tabs[tab] = struct{}{}
	m.mu.Unlock()
	return tab, nil
}

// releaseTab closes a tracked tab and returns its semaphore permit. Tabs that
// Shutdown already reaped are skipped, so every tab is closed exactly once.
func (m *BrowserManager) releaseTab(tab browserTab) {
	m.mu.Lock()
	_, tracked := m.tabs[tab]
	if tracked {
		delete(m.tabs, tab)
	}
	m.mu.Unlock()
	if !tracked {
		return
	}
	closeBrowserResource(tab.Close)
	<-m.sem
}

// ensureSession returns the session's single browser, launching it on first
// use. The launch itself runs without holding m.mu so Shutdown can always
// cancel it via the session context.
func (m *BrowserManager) ensureSession() (browserSession, error) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, ErrManagerClosed
	}
	if m.session != nil {
		session := m.session
		m.mu.Unlock()
		return session, nil
	}
	m.mu.Unlock()

	m.launchMu.Lock()
	defer m.launchMu.Unlock()

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, ErrManagerClosed
	}
	if m.session != nil {
		session := m.session
		m.mu.Unlock()
		return session, nil
	}
	m.mu.Unlock()

	// LookPath FIRST: only an installed Chrome/Edge is ever launched.
	bin, ok := m.lookPath()
	if !ok || bin == "" {
		return nil, ErrBrowserNotFound
	}
	session, err := m.launch(m.ctx, bin)
	if err != nil {
		return nil, fmt.Errorf("crawler: %w", err)
	}

	m.mu.Lock()
	if m.closed {
		// Shutdown raced the launch: reap the fresh browser, keep nothing.
		m.mu.Unlock()
		m.reapSession(session)
		return nil, ErrManagerClosed
	}
	m.session = session
	m.mu.Unlock()
	return session, nil
}

// Shutdown closes every open tab, closes the browser, and calls
// launcher.Kill. It is idempotent, safe to call concurrently, and survives
// panics or hung Close calls: graceful closes run under a time budget and
// launcher.Kill is the unconditional backstop that reaps the process.
func (m *BrowserManager) Shutdown() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	close(m.done)
	m.cancel() // abort any in-flight launch
	tabs := make([]browserTab, 0, len(m.tabs))
	for tab := range m.tabs {
		tabs = append(tabs, tab)
	}
	m.tabs = make(map[browserTab]struct{})
	session := m.session
	m.session = nil
	m.mu.Unlock()

	finished := make(chan struct{})
	go func() {
		defer close(finished)
		for _, tab := range tabs {
			closeBrowserResource(tab.Close)
		}
		if session != nil {
			closeBrowserResource(session.Close)
		}
	}()
	select {
	case <-finished:
	case <-time.After(m.closeTimeout):
		slog.Warn("crawler: browser shutdown timed out; killing browser process")
	}

	if session != nil {
		func() {
			defer func() {
				if r := recover(); r != nil {
					slog.Warn("crawler: panic killing browser process", "panic", r)
				}
			}()
			session.Kill() // launcher.Kill()
		}()
	}
}

// closeBrowserResource runs a close func, logging errors and recovering
// panics so one bad resource can never abort the rest of the cleanup.
func closeBrowserResource(close func() error) {
	defer func() {
		if r := recover(); r != nil {
			slog.Warn("crawler: panic closing browser resource", "panic", r)
		}
	}()
	if err := close(); err != nil {
		slog.Debug("crawler: closing browser resource", "error", err)
	}
}

func (m *BrowserManager) reapSession(session browserSession) {
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		closeBrowserResource(session.Close)
	}()
	select {
	case <-finished:
	case <-time.After(m.closeTimeout):
		slog.Warn("crawler: browser close timed out reaping a racing launch; killing browser process")
	}
	func() {
		defer func() {
			if r := recover(); r != nil {
				slog.Warn("crawler: panic killing browser process", "panic", r)
			}
		}()
		session.Kill()
	}()
}

// newRodLauncher builds the launcher for an ALREADY INSTALLED binary.
// Setting Bin disables go-rod's auto-download; the flags match docs/04 §2.3.
func newRodLauncher(bin string) *launcher.Launcher {
	return launcher.New().
		Bin(bin).          // installed Chrome/Edge only — never download Chromium
		HeadlessNew(true). // --headless=new
		Set("disable-gpu").
		NoSandbox(true). // --no-sandbox
		Set("disable-dev-shm-usage").
		Set("user-agent", models.UserAgent).
		Delete("enable-automation").
		Leakless(true) // guardian kills the browser if the app process dies
}

// launchRodSession is the production launch seam: LookPath result in,
// connected rod browser out. The launcher is bound to the session context so
// Shutdown can abort a launch that is still waiting for the devtools URL.
func launchRodSession(ctx context.Context, bin string) (browserSession, error) {
	l := newRodLauncher(bin).Context(ctx)
	u, err := l.Launch()
	if err != nil {
		l.Kill()
		return nil, fmt.Errorf("launch browser: %w", err)
	}
	b, err := connectRod(ctx, u, l.Kill)
	if err != nil {
		return nil, fmt.Errorf("connect to browser: %w", err)
	}
	return &rodSession{browser: b, launcher: l}, nil
}

func connectRod(ctx context.Context, controlURL string, kill func()) (*rod.Browser, error) {
	b := rod.New().Context(ctx).ControlURL(controlURL)
	done := make(chan error, 1)
	go func() { done <- b.Connect() }()
	select {
	case err := <-done:
		if err != nil {
			kill()
			return nil, err
		}
		return b, nil
	case <-ctx.Done():
		kill()
		return nil, ctx.Err()
	}
}

// rodSession adapts *rod.Browser + *launcher.Launcher to browserSession.
type rodSession struct {
	browser  *rod.Browser
	launcher *launcher.Launcher
}

func (s *rodSession) NewTab(ctx context.Context) (browserTab, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p, err := s.browser.Page(proto.TargetCreateTarget{})
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		closeCtx, cancel := context.WithTimeout(context.Background(), browserTabCloseTimeout)
		defer cancel()
		if closeErr := p.Context(closeCtx).Close(); closeErr != nil {
			slog.Debug("crawler: close tab after context cancel", "error", closeErr)
		}
		return nil, err
	}
	return &rodTab{page: p, base: p}, nil
}

func (s *rodSession) Close() error { return s.browser.Close() }
func (s *rodSession) Kill()        { s.launcher.Kill() }

// rodTab adapts *rod.Page to browserTab. page is the context-bound view used
// for rendering; base keeps the original background context so cleanup still
// reaches the browser after the render context was canceled.
type rodTab struct {
	page *rod.Page
	base *rod.Page
}

func (t *rodTab) Context(ctx context.Context) browserTab {
	return &rodTab{page: t.page.Context(ctx), base: t.base}
}

func (t *rodTab) Timeout(d time.Duration) browserTab {
	return &rodTab{page: t.page.Timeout(d), base: t.base}
}

func (t *rodTab) HijackRequests() hijackRouter {
	return &rodHijackRouter{router: t.page.HijackRequests()}
}

func (t *rodTab) Navigate(url string) error { return t.page.Navigate(url) }
func (t *rodTab) WaitLoad() error           { return t.page.WaitLoad() }

func (t *rodTab) WaitRequestIdle(d time.Duration, includes, excludes []string) func() {
	// rod v0.116 takes a fourth excludeTypes arg; nil keeps rod's defaults
	// (WebSocket/EventSource/Media/Image/Font), which we block anyway.
	return t.page.WaitRequestIdle(d, includes, excludes, nil)
}

func (t *rodTab) Eval(js string, args ...any) error {
	_, err := t.page.Eval(js, args...)
	return err
}

func (t *rodTab) EvalInt(js string) (int, error) {
	res, err := t.page.Eval(js)
	if err != nil {
		return 0, err
	}
	return res.Value.Int(), nil
}

func (t *rodTab) HTML() (string, error) { return t.page.HTML() }

func (t *rodTab) Info() (browserPageInfo, error) {
	info, err := t.page.Info()
	if err != nil {
		return browserPageInfo{}, err
	}
	return browserPageInfo{URL: info.URL, Title: info.Title}, nil
}

func (t *rodTab) Close() error {
	// Fresh context: the render ctx may already be canceled, and cleanup
	// must still reach the browser. Bounded so a hung tab cannot block us.
	ctx, cancel := context.WithTimeout(context.Background(), browserTabCloseTimeout)
	defer cancel()
	return t.base.Context(ctx).Close()
}

// rodHijackRouter adapts *rod.HijackRouter to hijackRouter.
type rodHijackRouter struct {
	router *rod.HijackRouter
}

func (r *rodHijackRouter) Add(pattern string, resourceType proto.NetworkResourceType, handler func(hijackedRequest)) error {
	return r.router.Add(pattern, resourceType, func(h *rod.Hijack) {
		handler(&rodHijackedRequest{hijack: h})
	})
}

func (r *rodHijackRouter) Run()        { r.router.Run() }
func (r *rodHijackRouter) Stop() error { return r.router.Stop() }

// rodHijackedRequest adapts *rod.Hijack to hijackedRequest.
type rodHijackedRequest struct {
	hijack *rod.Hijack
}

func (h *rodHijackedRequest) ResourceType() proto.NetworkResourceType {
	return h.hijack.Request.Type()
}

func (h *rodHijackedRequest) URL() string {
	if u := h.hijack.Request.URL(); u != nil {
		return u.String()
	}
	return ""
}

// FailRequest issues CDP Fetch.failRequest with the given error reason.
func (h *rodHijackedRequest) FailRequest(reason proto.NetworkErrorReason) {
	h.hijack.Response.Fail(reason)
}

// ContinueRequest lets an allowed request proceed untouched. Without it the
// rod router would fulfill the request with an empty 200 response.
func (h *rodHijackedRequest) ContinueRequest() {
	h.hijack.ContinueRequest(&proto.FetchContinueRequest{})
}
