package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"backlink-domain-hunter/internal/checker"
	"backlink-domain-hunter/internal/crawler"
	"backlink-domain-hunter/internal/events"
	"backlink-domain-hunter/internal/exporter"
	"backlink-domain-hunter/internal/logger"
	"backlink-domain-hunter/internal/models"
	"backlink-domain-hunter/internal/storage"
)

type pageRenderer interface {
	Render(ctx context.Context, rawURL string, cfg models.ScanConfig) (crawler.PageResult, error)
}

type browserSession interface {
	CheckBrowserHealth() map[string]string
	Shutdown()
	Renderer() pageRenderer
}

type rodBrowserSession struct {
	manager  *crawler.BrowserManager
	renderer *crawler.RodRenderer
}

func (s *rodBrowserSession) CheckBrowserHealth() map[string]string {
	return s.manager.CheckBrowserHealth()
}

func (s *rodBrowserSession) Shutdown() {
	s.manager.Shutdown()
}

func (s *rodBrowserSession) Renderer() pageRenderer {
	return s.renderer
}

func newRodBrowserSession(maxTabs int) browserSession {
	m := crawler.NewBrowserManager(maxTabs)
	return &rodBrowserSession{manager: m, renderer: crawler.NewRodRenderer(m)}
}

type saveDialogFunc func(ctx context.Context, opts runtime.SaveDialogOptions) (string, error)

type sleeperFunc func(ctx context.Context, d time.Duration) error

type App struct {
	mu              sync.Mutex
	ctx             context.Context
	store           *storage.Store
	runs            map[int64]*scanRun
	closed          bool
	broadcaster     *events.Broadcaster
	emit            events.EmitFunc
	newBrowser      func(maxTabs int) browserSession
	saveDialog      saveDialogFunc
	now             func() time.Time
	sleeper         sleeperFunc
	pipelineOpts    []checker.PipelineOption
	health          browserSession
	recheck         *checker.Pipeline
	sharedWhois     *checker.WhoisChecker
	sharedWayback   *checker.WaybackQueue
	recheckWG       sync.WaitGroup
	prevLogger      *slog.Logger
	logWriter       io.Writer
	logFile         io.Closer
	logForwarding   atomic.Bool
	shutdownOnce    sync.Once
	shutdownTimeout time.Duration
	runWaitTimeout  time.Duration
}

type AppOption func(*App)

func WithEmitFunc(f events.EmitFunc) AppOption {
	return func(a *App) {
		if f != nil {
			a.emit = f
		}
	}
}

func WithBrowserFactory(f func(maxTabs int) browserSession) AppOption {
	return func(a *App) {
		if f != nil {
			a.newBrowser = f
		}
	}
}

func WithSaveDialog(f saveDialogFunc) AppOption {
	return func(a *App) {
		if f != nil {
			a.saveDialog = f
		}
	}
}

func WithClock(now func() time.Time) AppOption {
	return func(a *App) {
		if now != nil {
			a.now = now
		}
	}
}

func WithSleeper(f sleeperFunc) AppOption {
	return func(a *App) {
		if f != nil {
			a.sleeper = f
		}
	}
}

func WithPipelineOptions(opts ...checker.PipelineOption) AppOption {
	return func(a *App) {
		a.pipelineOpts = append(a.pipelineOpts, opts...)
	}
}

func WithLogWriter(w io.Writer) AppOption {
	return func(a *App) {
		if w != nil {
			a.logWriter = w
		}
	}
}

type scanRun struct {
	jobID    int64
	cancel   context.CancelFunc
	done     chan struct{}
	pause    atomic.Bool
	stop     atomic.Bool
	browser  browserSession
	pipeline *checker.Pipeline

	mu   sync.Mutex
	last models.ProgressPayload
}

func NewApp(store *storage.Store, opts ...AppOption) *App {
	a := &App{
		store:           store,
		runs:            make(map[int64]*scanRun),
		newBrowser:      newRodBrowserSession,
		saveDialog:      runtime.SaveFileDialog,
		now:             time.Now,
		shutdownTimeout: 30 * time.Second,
		runWaitTimeout:  30 * time.Second,
	}
	for _, fn := range opts {
		fn(a)
	}
	if a.emit == nil {
		a.emit = func(event string, payload any) {
			a.mu.Lock()
			ctx := a.ctx
			a.mu.Unlock()
			if ctx != nil {
				runtime.EventsEmit(ctx, event, payload)
			}
		}
	}
	a.broadcaster = events.NewBroadcaster(a.emit)
	a.health = a.newBrowser(0)
	a.sharedWhois = checker.NewWhoisChecker()
	a.sharedWayback = checker.NewWaybackQueue(checker.NewWaybackChecker())
	recheckOpts := append(a.pipelineOptions(nil),
		checker.WithRecheckObserver(func(p models.RecheckUpdatedPayload) {
			a.broadcaster.Emit(events.EventRecheckUpdated, p)
		}))
	a.recheck = checker.NewPipeline(store, 0, recheckOpts...)
	return a
}

func (a *App) OnStartup(ctx context.Context) {
	a.mu.Lock()
	a.ctx = ctx
	a.prevLogger = slog.Default()
	a.mu.Unlock()
	var w io.Writer = os.Stderr
	if a.logWriter != nil {
		w = a.logWriter
	} else if f, err := logger.FileSink(); err == nil {
		a.logFile = f
		w = f
	} else {
		slog.Warn("app: open log file failed; falling back to stderr", "error", err)
	}
	inner := slog.NewJSONHandler(w, &slog.HandlerOptions{Level: slog.LevelInfo})
	slog.SetDefault(slog.New(&scanLogHandler{Handler: inner, app: a}))
	health := a.health.CheckBrowserHealth()
	if health["status"] == "ok" {
		a.logEvent("info", fmt.Sprintf("browser ready: %s (%s)", health["browser"], health["path"]))
	}
}

func (a *App) OnShutdown(ctx context.Context) {
	a.shutdownOnce.Do(func() {
		a.mu.Lock()
		a.closed = true
		runs := make([]*scanRun, 0, len(a.runs))
		for _, run := range a.runs {
			runs = append(runs, run)
		}
		prev := a.prevLogger
		a.mu.Unlock()

		for _, run := range runs {
			run.pause.Store(true)
			run.cancel()
		}
		deadline := time.Now().Add(a.shutdownTimeout)
		for _, run := range runs {
			select {
			case <-run.done:
			case <-time.After(time.Until(deadline)):
				slog.Warn("app: shutdown gave up waiting for job", "job", run.jobID)
			}
		}
		recheckDone := make(chan struct{})
		go func() {
			a.recheckWG.Wait()
			close(recheckDone)
		}()
		select {
		case <-recheckDone:
		case <-time.After(time.Until(deadline)):
			slog.Warn("app: shutdown gave up waiting for recheck")
		}
		a.health.Shutdown()
		a.recheck.Close()
		a.sharedWayback.Close()
		if prev != nil {
			slog.SetDefault(prev)
		}
		a.broadcaster.Close()
		if err := a.store.Close(); err != nil {
			slog.Warn("app: close store", "error", err)
		}
		if a.logFile != nil {
			_ = a.logFile.Close()
		}
	})
}

func (a *App) StartScan(cfg models.ScanConfig) (int64, error) {
	jobID, err := a.store.CreateJob(a.rpcCtx(), cfg)
	if err != nil {
		return 0, err
	}
	if err := a.launchRun(jobID, cfg); err != nil {
		return jobID, err
	}
	return jobID, nil
}

func (a *App) ResumeScan(jobID int64) error {
	a.mu.Lock()
	closed := a.closed
	_, active := a.runs[jobID]
	a.mu.Unlock()
	if closed {
		return errors.New("app: shut down")
	}
	if active {
		return fmt.Errorf("app: job %d is already running", jobID)
	}
	job, err := a.store.GetJob(a.rpcCtx(), jobID)
	if err != nil {
		return err
	}
	var cfg models.ScanConfig
	if err := json.Unmarshal([]byte(job.ConfigJSON), &cfg); err != nil {
		return fmt.Errorf("app: decode config of job %d: %w", jobID, err)
	}
	return a.launchRun(jobID, cfg)
}

func (a *App) PauseScan(jobID int64) error {
	run, err := a.activeRun(jobID)
	if err != nil {
		return err
	}
	run.pause.Store(true)
	run.cancel()
	err = waitRun(run, a.runWaitTimeout)
	a.broadcaster.Flush()
	return err
}

func (a *App) StopScan(jobID int64) error {
	run, err := a.activeRun(jobID)
	if err != nil {
		return err
	}
	run.stop.Store(true)
	run.cancel()
	err = waitRun(run, a.runWaitTimeout)
	a.broadcaster.Flush()
	return err
}

func (a *App) GetJobs() ([]models.ScanJob, error) {
	return a.store.GetJobs(a.rpcCtx())
}

func (a *App) DeleteJob(jobID int64) error {
	a.mu.Lock()
	run := a.runs[jobID]
	a.mu.Unlock()
	if run != nil {
		run.stop.Store(true)
		run.cancel()
		if err := waitRun(run, a.runWaitTimeout); err != nil {
			return fmt.Errorf("app: job %d still running; refusing delete: %w", jobID, err)
		}
	}
	return a.store.DeleteJob(a.rpcCtx(), jobID)
}

func (a *App) QueryLinks(filter models.LinkFilter) (models.PaginatedLinks, error) {
	return a.store.QueryLinks(a.rpcCtx(), filter)
}

func (a *App) RecheckLinks(linkIDs []int64) error {
	a.mu.Lock()
	closed := a.closed
	a.mu.Unlock()
	if closed {
		return errors.New("app: shut down")
	}
	ctx := a.rpcCtx()
	a.recheckWG.Add(1)
	go func() {
		defer a.recheckWG.Done()
		urls := a.recheckTargetURLs(ctx, linkIDs)
		a.invalidateRunningHTTPDone(urls)
		if _, err := a.recheck.RecheckLinks(ctx, linkIDs); err != nil {
			if ctx.Err() == nil {
				a.logEvent("error", fmt.Sprintf("recheck failed: %v", err))
			}
		}
		a.invalidateRunningHTTPDone(urls)
	}()
	return nil
}

func (a *App) recheckTargetURLs(ctx context.Context, linkIDs []int64) []string {
	links, err := a.store.GetLinksByIDs(ctx, linkIDs)
	if err != nil {
		return nil
	}
	urls := make([]string, 0, len(links))
	for _, l := range links {
		if l.TargetURL != "" {
			urls = append(urls, l.TargetURL)
		}
	}
	return urls
}

func (a *App) invalidateRunningHTTPDone(urls []string) {
	if len(urls) == 0 {
		return
	}
	a.mu.Lock()
	pipelines := make([]*checker.Pipeline, 0, len(a.runs))
	for _, run := range a.runs {
		if run.pipeline != nil {
			pipelines = append(pipelines, run.pipeline)
		}
	}
	a.mu.Unlock()
	for _, p := range pipelines {
		p.InvalidateHTTPDone(urls)
	}
}

func (a *App) ExportExcel(jobID int64) (string, error) {
	return a.exportJob(jobID, ".xlsx", "Excel Workbook", "*.xlsx", exporter.WriteExcel)
}

func (a *App) ExportJSON(jobID int64) (string, error) {
	return a.exportJob(jobID, ".json", "JSON File", "*.json", exporter.WriteJSON)
}

func (a *App) ExportCSV(jobID int64) (string, error) {
	return a.exportJob(jobID, ".csv", "CSV File", "*.csv", exporter.WriteCSV)
}

func (a *App) CheckBrowserHealth() (map[string]string, error) {
	return a.health.CheckBrowserHealth(), nil
}

func (a *App) AddToWatchlist(rootDomain string) error {
	return a.store.AddToWatchlist(a.rpcCtx(), rootDomain)
}

func (a *App) RemoveFromWatchlist(rootDomain string) error {
	return a.store.RemoveFromWatchlist(a.rpcCtx(), rootDomain)
}

func (a *App) GetWatchlist() ([]string, error) {
	return a.store.GetWatchlist(a.rpcCtx())
}

func (a *App) focusMainWindow() {
	a.mu.Lock()
	ctx := a.ctx
	a.mu.Unlock()
	if ctx == nil {
		return
	}
	runtime.WindowUnminimise(ctx)
	runtime.WindowShow(ctx)
}

func (a *App) rpcCtx() context.Context {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ctx != nil {
		return a.ctx
	}
	return context.Background()
}

func (a *App) pipelineOptions(cfg *models.ScanConfig) []checker.PipelineOption {
	opts := []checker.PipelineOption{
		checker.WithPipelineClock(a.now),
		checker.WithWhoisChecker(a.sharedWhois),
		checker.WithWaybackQueue(a.sharedWayback),
	}
	if a.sleeper != nil {
		opts = append(opts, checker.WithPipelineSleeper(a.sleeper))
	}
	if cfg != nil {
		minDelay, maxDelay := cfg.MinDelayMs, cfg.MaxDelayMs
		if minDelay <= 0 {
			minDelay = models.DefaultMinDelayMs
		}
		if maxDelay <= 0 {
			maxDelay = models.DefaultMaxDelayMs
		}
		if maxDelay < minDelay {
			maxDelay = minDelay
		}
		opts = append(opts,
			checker.WithCheckWorkers(cfg.CheckWorkers),
			checker.WithHTTPChecks(cfg.CheckHTTPStatus),
			checker.WithWhoisChecks(cfg.CheckWhois),
			checker.WithWaybackChecks(cfg.CheckWayback),
			checker.WithCheckDelayRange(minDelay, maxDelay),
		)
	}
	return append(opts, a.pipelineOpts...)
}

func (a *App) engineOptions(run *scanRun) []crawler.EngineOption {
	opts := []crawler.EngineOption{
		crawler.WithOnLinks(run.pipeline.ProcessLinks),
		crawler.WithOnProgress(func(p models.ProgressPayload) {
			run.mu.Lock()
			run.last = p
			run.mu.Unlock()
			a.broadcaster.Emit(events.EventScanProgress, p)
		}),
		crawler.WithClock(a.now),
	}
	if a.sleeper != nil {
		opts = append(opts, crawler.WithSleeper(a.sleeper))
	}
	return opts
}

func (a *App) launchRun(jobID int64, cfg models.ScanConfig) error {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return errors.New("app: shut down")
	}
	if _, exists := a.runs[jobID]; exists {
		a.mu.Unlock()
		return fmt.Errorf("app: job %d is already running", jobID)
	}
	a.mu.Unlock()

	runCtx, cancel := context.WithCancel(a.rpcCtx())
	run := &scanRun{jobID: jobID, cancel: cancel, done: make(chan struct{})}
	run.browser = a.newBrowser(cfg.CrawlWorkers)
	run.pipeline = checker.NewPipeline(a.store, jobID, a.pipelineOptions(&cfg)...)
	engine := crawler.NewEngine(a.store, run.browser.Renderer(), a.engineOptions(run)...)

	cleanup := func() {
		cancel()
		run.pipeline.Close()
		run.browser.Shutdown()
	}
	if err := a.setJobStatus(a.rpcCtx(), jobID, models.JobRunning); err != nil {
		cleanup()
		return err
	}

	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		cleanup()
		return errors.New("app: shut down")
	}
	if _, exists := a.runs[jobID]; exists {
		a.mu.Unlock()
		cleanup()
		return fmt.Errorf("app: job %d is already running", jobID)
	}
	a.runs[jobID] = run
	a.mu.Unlock()

	go a.runJob(run, runCtx, engine, cfg)
	return nil
}

func (a *App) runJob(run *scanRun, runCtx context.Context, engine *crawler.Engine, cfg models.ScanConfig) {
	defer close(run.done)
	defer run.cancel()
	defer func() {
		a.mu.Lock()
		delete(a.runs, run.jobID)
		a.mu.Unlock()
	}()
	defer run.browser.Shutdown()
	defer run.pipeline.Close()

	err := engine.Run(runCtx, run.jobID, cfg)
	status := models.JobCompleted
	switch {
	case run.stop.Load():
		status = models.JobStopped
	case run.pause.Load():
		status = models.JobPaused
	case err != nil:
		status = models.JobFailed
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if serr := a.setJobStatus(ctx, run.jobID, status); serr != nil {
		slog.Warn("app: persist terminal job status", "job", run.jobID, "status", string(status), "error", serr)
	}

	run.mu.Lock()
	payload := run.last
	run.mu.Unlock()
	payload.JobID = run.jobID
	payload.Status = status
	payload.Stage = "DONE"
	if job, jerr := a.store.GetJob(ctx, run.jobID); jerr == nil {
		payload.PagesDiscovered = job.PagesDiscovered
		payload.PagesScanned = job.PagesScanned
		payload.TotalOutbound = job.TotalOutbound
		payload.Broken404Count = job.Broken404Count
		payload.DeadDomainCount = job.DeadDomainCount
		payload.AvailableCount = job.AvailableCount
	}
	a.broadcaster.Emit(events.EventScanFinished, payload)

	if err != nil && status == models.JobFailed {
		a.logEvent("error", fmt.Sprintf("scan job %d failed: %v", run.jobID, err))
	}
}

func (a *App) setJobStatus(ctx context.Context, jobID int64, status models.JobStatus) error {
	return a.store.UpdateJobStatus(ctx, jobID, status)
}

func (a *App) activeRun(jobID int64) (*scanRun, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	run, ok := a.runs[jobID]
	if !ok {
		return nil, fmt.Errorf("app: job %d is not running", jobID)
	}
	return run, nil
}

func waitRun(run *scanRun, timeout time.Duration) error {
	select {
	case <-run.done:
		return nil
	case <-time.After(timeout):
		return fmt.Errorf("app: job %d did not stop within %s", run.jobID, timeout)
	}
}

func (a *App) exportJob(jobID int64, ext, filterName, pattern string, write func(context.Context, exporter.LinkStore, int64, string) error) (string, error) {
	ctx := a.rpcCtx()
	job, err := a.store.GetJob(ctx, jobID)
	if err != nil {
		return "", err
	}
	path, err := a.saveDialog(ctx, runtime.SaveDialogOptions{
		DefaultFilename: sanitizeFileName(job.Name) + ext,
		Title:           "Export scan results",
		Filters:         []runtime.FileFilter{{DisplayName: filterName, Pattern: pattern}},
	})
	if err != nil {
		return "", err
	}
	if path == "" {
		return "", nil
	}
	if err := write(ctx, a.store, jobID, path); err != nil {
		a.logEvent("error", fmt.Sprintf("export job %d failed: %v", jobID, err))
		return "", err
	}
	return path, nil
}

func sanitizeFileName(name string) string {
	replaced := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`\/:*?"<>|`, r) {
			return '_'
		}
		return r
	}, name)
	replaced = strings.TrimSpace(replaced)
	if replaced == "" {
		return "scan"
	}
	return replaced
}

func (a *App) logEvent(level, message string) {
	a.broadcaster.Emit(events.EventScanLog, models.LogPayload{
		Level:   level,
		Time:    a.now().UTC().Format(time.RFC3339),
		Message: message,
	})
}

type scanLogHandler struct {
	slog.Handler
	app *App
}

func (h *scanLogHandler) Handle(ctx context.Context, r slog.Record) error {
	if h.shouldForward(r) {
		if h.app.logForwarding.CompareAndSwap(false, true) {
			h.app.logEvent(strings.ToLower(r.Level.String()), renderLogMessage(r))
			h.app.logForwarding.Store(false)
		}
	}
	return h.Handler.Handle(ctx, r)
}

func (h *scanLogHandler) shouldForward(r slog.Record) bool {
	if r.Level >= slog.LevelError {
		return true
	}
	msg := strings.ToLower(r.Message)
	return strings.Contains(msg, "sitemap found") || strings.Contains(msg, "browser ready")
}

func renderLogMessage(r slog.Record) string {
	var b strings.Builder
	b.WriteString(r.Message)
	r.Attrs(func(a slog.Attr) bool {
		b.WriteString(" ")
		b.WriteString(a.Key)
		b.WriteString("=")
		b.WriteString(a.Value.String())
		return true
	})
	return b.String()
}

func (h *scanLogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &scanLogHandler{Handler: h.Handler.WithAttrs(attrs), app: h.app}
}

func (h *scanLogHandler) WithGroup(name string) slog.Handler {
	return &scanLogHandler{Handler: h.Handler.WithGroup(name), app: h.app}
}
