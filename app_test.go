package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
	"github.com/xuri/excelize/v2"

	"backlink-domain-hunter/internal/checker"
	"backlink-domain-hunter/internal/crawler"
	"backlink-domain-hunter/internal/events"
	"backlink-domain-hunter/internal/models"
	"backlink-domain-hunter/internal/storage"
)

type rpcSurface interface {
	StartScan(cfg models.ScanConfig) (int64, error)
	ResumeScan(jobID int64) error
	PauseScan(jobID int64) error
	StopScan(jobID int64) error
	GetJobs() ([]models.ScanJob, error)
	DeleteJob(jobID int64) error
	QueryLinks(filter models.LinkFilter) (models.PaginatedLinks, error)
	RecheckLinks(linkIDs []int64) error
	ExportExcel(jobID int64) (string, error)
	ExportJSON(jobID int64) (string, error)
	ExportCSV(jobID int64) (string, error)
	CheckBrowserHealth() (map[string]string, error)
	AddToWatchlist(rootDomain string) error
	RemoveFromWatchlist(rootDomain string) error
	GetWatchlist() ([]string, error)
}

var _ rpcSurface = (*App)(nil)

func TestAppRPCSurface(t *testing.T) {
	surface := reflect.TypeOf((*rpcSurface)(nil)).Elem()
	appType := reflect.TypeOf(&App{})
	want := make(map[string]reflect.Type, surface.NumMethod())
	for i := 0; i < surface.NumMethod(); i++ {
		m := surface.Method(i)
		want[m.Name] = m.Type
	}
	if len(want) != 15 {
		t.Fatalf("rpcSurface declares %d methods, want 15", len(want))
	}
	seen := make(map[string]bool)
	for i := 0; i < appType.NumMethod(); i++ {
		m := appType.Method(i)
		if m.Name == "OnStartup" || m.Name == "OnShutdown" {
			continue
		}
		seen[m.Name] = true
		w, ok := want[m.Name]
		if !ok {
			t.Errorf("unexpected exported method %s on App", m.Name)
			continue
		}
		in := make([]reflect.Type, 0, m.Type.NumIn()-1)
		for j := 1; j < m.Type.NumIn(); j++ {
			in = append(in, m.Type.In(j))
		}
		out := make([]reflect.Type, 0, m.Type.NumOut())
		for j := 0; j < m.Type.NumOut(); j++ {
			out = append(out, m.Type.Out(j))
		}
		got := reflect.FuncOf(in, out, m.Type.IsVariadic())
		if got != w {
			t.Errorf("%s signature = %v, want %v", m.Name, got, w)
		}
	}
	for name := range want {
		if !seen[name] {
			t.Errorf("App is missing RPC method %s", name)
		}
	}
}

type recordedEvent struct {
	name    string
	payload any
}

type eventRecorder struct {
	mu     sync.Mutex
	events []recordedEvent
}

func (r *eventRecorder) emit(name string, payload any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, recordedEvent{name: name, payload: payload})
}

func (r *eventRecorder) snapshot() []recordedEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]recordedEvent(nil), r.events...)
}

func (r *eventRecorder) waitFor(t *testing.T, name string, match func(any) bool) recordedEvent {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		for _, e := range r.snapshot() {
			if e.name == name && (match == nil || match(e.payload)) {
				return e
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for event %s; got %+v", name, r.snapshot())
	return recordedEvent{}
}

func finishedWithStatus(status models.JobStatus) func(any) bool {
	return func(payload any) bool {
		p, ok := payload.(models.ProgressPayload)
		return ok && p.Status == status
	}
}

type fakeRenderer struct {
	mu    sync.Mutex
	fn    func(ctx context.Context, rawURL string, cfg models.ScanConfig) (crawler.PageResult, error)
	calls []string
}

func (r *fakeRenderer) setFn(fn func(ctx context.Context, rawURL string, cfg models.ScanConfig) (crawler.PageResult, error)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fn = fn
}

func (r *fakeRenderer) Render(ctx context.Context, rawURL string, cfg models.ScanConfig) (crawler.PageResult, error) {
	r.mu.Lock()
	r.calls = append(r.calls, rawURL)
	fn := r.fn
	r.mu.Unlock()
	if fn == nil {
		return crawler.PageResult{}, fmt.Errorf("fakeRenderer: no render function set")
	}
	return fn(ctx, rawURL, cfg)
}

func (r *fakeRenderer) rendered() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.calls...)
}

func (r *fakeRenderer) waitCalls(t *testing.T, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if len(r.rendered()) >= n {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %d renders; got %v", n, r.rendered())
}

type fakeBrowser struct {
	mu        sync.Mutex
	shutdowns int
	health    map[string]string
	renderer  *fakeRenderer
}

func newFakeBrowser() *fakeBrowser {
	return &fakeBrowser{
		health:   map[string]string{"browser": "chrome", "path": "C:/fake/chrome.exe", "status": "ok"},
		renderer: &fakeRenderer{},
	}
}

func (b *fakeBrowser) CheckBrowserHealth() map[string]string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.health
}

func (b *fakeBrowser) Shutdown() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.shutdowns++
}

func (b *fakeBrowser) Renderer() pageRenderer {
	return b.renderer
}

func (b *fakeBrowser) shutdownCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.shutdowns
}

func withFakeBrowser(b *fakeBrowser) AppOption {
	return WithBrowserFactory(func(maxTabs int) browserSession { return b })
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func statusOKClient() *http.Client {
	return &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader("")),
			Header:     make(http.Header),
			Request:    req,
		}, nil
	})}
}

func offlinePipelineOpts() []checker.PipelineOption {
	return []checker.PipelineOption{
		checker.WithStatusChecker(checker.NewStatusChecker(checker.WithStatusHTTPClient(statusOKClient()))),
		checker.WithWhoisChecks(false),
		checker.WithWaybackChecks(false),
	}
}

func newTestApp(t *testing.T, opts ...AppOption) (*App, *eventRecorder, *storage.Store) {
	t.Helper()
	store, err := storage.Open(filepath.Join(t.TempDir(), "app_data.db"), storage.WithFlushInterval(20*time.Millisecond))
	if err != nil {
		t.Fatalf("open temp store: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	rec := &eventRecorder{}
	base := []AppOption{
		WithEmitFunc(rec.emit),
		WithSleeper(func(ctx context.Context, d time.Duration) error { return ctx.Err() }),
		WithLogWriter(io.Discard),
	}
	app := NewApp(store, append(base, opts...)...)
	t.Cleanup(func() { app.OnShutdown(context.Background()) })
	return app, rec, store
}

func testScanConfig(seed string) models.ScanConfig {
	return models.ScanConfig{
		SeedURLs:        []string{seed},
		Mode:            models.CrawlModeJS,
		MaxPagesPerSite: 10,
		CrawlWorkers:    1,
		CheckWorkers:    2,
		MinDelayMs:      0,
		MaxDelayMs:      0,
		JSRenderWaitMs:  0,
		AutoScroll:      false,
		UseSitemap:      false,
		CheckHTTPStatus: true,
		CheckWhois:      false,
		CheckWayback:    false,
		ExcludeSocial:   true,
	}
}

func waitJobStatus(t *testing.T, store *storage.Store, jobID int64, want models.JobStatus) models.ScanJob {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		job, err := store.GetJob(context.Background(), jobID)
		if err == nil && job.Status == want {
			return job
		}
		time.Sleep(5 * time.Millisecond)
	}
	job, _ := store.GetJob(context.Background(), jobID)
	t.Fatalf("job %d status = %q, want %q", jobID, job.Status, want)
	return models.ScanJob{}
}

func waitQueueDrained(t *testing.T, store *storage.Store, jobID int64) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		rem, err := store.QueueRemaining(context.Background(), jobID)
		if err == nil && rem == 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("queue of job %d never drained into in-flight renders", jobID)
}

func blockUntilCanceled(ctx context.Context, rawURL string, cfg models.ScanConfig) (crawler.PageResult, error) {
	<-ctx.Done()
	return crawler.PageResult{}, ctx.Err()
}

func TestStartPauseResumeLifecycle(t *testing.T) {
	pageHTML := `<html><body><a href="http://example.com/out">out</a><a href="/a">a</a><a href="/b">b</a></body></html>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, pageHTML)
	}))
	defer srv.Close()

	browser := newFakeBrowser()
	var renderCount atomic.Int64
	browser.renderer.setFn(func(ctx context.Context, rawURL string, cfg models.ScanConfig) (crawler.PageResult, error) {
		if renderCount.Add(1) == 1 {
			return crawler.PageResult{HTML: pageHTML}, nil
		}
		return blockUntilCanceled(ctx, rawURL, cfg)
	})

	app, rec, store := newTestApp(t, withFakeBrowser(browser), WithPipelineOptions(offlinePipelineOpts()...))
	jobID, err := app.StartScan(testScanConfig(srv.URL))
	if err != nil {
		t.Fatalf("StartScan: %v", err)
	}
	if jobID <= 0 {
		t.Fatalf("StartScan returned jobID %d", jobID)
	}
	waitJobStatus(t, store, jobID, models.JobRunning)
	browser.renderer.waitCalls(t, 2)
	waitQueueDrained(t, store, jobID)

	if err := app.PauseScan(jobID); err != nil {
		t.Fatalf("PauseScan: %v", err)
	}
	waitJobStatus(t, store, jobID, models.JobPaused)
	rec.waitFor(t, events.EventScanFinished, finishedWithStatus(models.JobPaused))
	if rem, rerr := store.QueueRemaining(context.Background(), jobID); rerr != nil || rem != 2 {
		t.Errorf("queue remaining after pause = %d (err=%v), want 2 (in-flight URLs requeued)", rem, rerr)
	}
	if err := app.PauseScan(jobID); err == nil {
		t.Errorf("PauseScan on a paused job should error")
	}

	callsBeforeResume := len(browser.renderer.rendered())
	browser.renderer.setFn(func(ctx context.Context, rawURL string, cfg models.ScanConfig) (crawler.PageResult, error) {
		return crawler.PageResult{HTML: "<html><body>leaf</body></html>"}, nil
	})
	if err := app.ResumeScan(jobID); err != nil {
		t.Fatalf("ResumeScan: %v", err)
	}
	rec.waitFor(t, events.EventScanFinished, finishedWithStatus(models.JobCompleted))
	waitJobStatus(t, store, jobID, models.JobCompleted)

	after := browser.renderer.rendered()[callsBeforeResume:]
	if len(after) == 0 {
		t.Fatalf("resume rendered nothing; queue was not continued")
	}
	for _, u := range after {
		if u == srv.URL || u == srv.URL+"/" {
			t.Errorf("resume re-rendered the visited seed %q", u)
		}
	}
	foundQueued := false
	for _, u := range after {
		if strings.HasSuffix(u, "/b") {
			foundQueued = true
		}
	}
	if !foundQueued {
		t.Errorf("resume did not render the remaining queued URL /b; rendered %v", after)
	}

	page, err := app.QueryLinks(models.LinkFilter{JobID: jobID})
	if err != nil {
		t.Fatalf("QueryLinks: %v", err)
	}
	if page.TotalCount != 1 || len(page.Items) != 1 {
		t.Fatalf("QueryLinks total = %d items = %d, want 1/1", page.TotalCount, len(page.Items))
	}
	if page.Items[0].Status != models.StatusActive {
		t.Errorf("outbound link status = %q, want ACTIVE_200 (OnLinks pipeline wiring)", page.Items[0].Status)
	}
	if browser.shutdownCount() == 0 {
		t.Errorf("browser manager was never shut down after job completion")
	}
}

func TestStopScanClosesBrowser(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html><body>seed</body></html>")
	}))
	defer srv.Close()

	browser := newFakeBrowser()
	browser.renderer.setFn(blockUntilCanceled)
	app, rec, store := newTestApp(t, withFakeBrowser(browser), WithPipelineOptions(offlinePipelineOpts()...))
	jobID, err := app.StartScan(testScanConfig(srv.URL))
	if err != nil {
		t.Fatalf("StartScan: %v", err)
	}
	browser.renderer.waitCalls(t, 1)
	if err := app.StopScan(jobID); err != nil {
		t.Fatalf("StopScan: %v", err)
	}
	waitJobStatus(t, store, jobID, models.JobStopped)
	rec.waitFor(t, events.EventScanFinished, finishedWithStatus(models.JobStopped))
	if browser.shutdownCount() == 0 {
		t.Errorf("StopScan did not shut down the browser manager (rod tabs stay open)")
	}
	if err := app.StopScan(jobID); err == nil {
		t.Errorf("StopScan on a stopped job should error")
	}
}

func TestRecheckLinksEmitsPayloads(t *testing.T) {
	rdap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rdap+json")
		fmt.Fprint(w, `{"objectClassName":"domain","handle":"EXAMPLE"}`)
	}))
	defer rdap.Close()

	app, rec, store := newTestApp(t, WithPipelineOptions(
		checker.WithStatusChecker(checker.NewStatusChecker(checker.WithStatusHTTPClient(statusOKClient()))),
		checker.WithWhoisChecker(checker.NewWhoisChecker(
			checker.WithRDAPEndpoint(rdap.URL),
			checker.WithWhoisHTTPClient(rdap.Client()),
		)),
		checker.WithWaybackChecks(false),
	))
	ctx := context.Background()
	jobID, err := store.CreateJob(ctx, models.ScanConfig{SeedURLs: []string{"http://seed.example.com"}})
	if err != nil {
		t.Fatalf("CreateJob: %v", err)
	}
	links := []models.OutboundLink{
		{
			JobID: jobID, SourceURL: "http://seed.example.com/", TargetHost: "example.com",
			TargetRootDomain: "example.com", TargetURL: "http://example.com/one",
			Status: models.StatusTimeout, DomainAvailability: models.AvailUnchecked,
		},
		{
			JobID: jobID, SourceURL: "http://seed.example.com/", TargetHost: "example.com",
			TargetRootDomain: "example.com", TargetURL: "http://example.com/two",
			Status: models.StatusBlockedWAF, DomainAvailability: models.AvailUnchecked,
		},
	}
	if err := store.UpsertOutboundLinks(ctx, links); err != nil {
		t.Fatalf("UpsertOutboundLinks: %v", err)
	}
	page, err := store.QueryLinks(ctx, models.LinkFilter{JobID: jobID, SortDir: "asc"})
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("QueryLinks: %v items=%d", err, len(page.Items))
	}
	ids := []int64{page.Items[0].ID, page.Items[1].ID}
	if err := app.RecheckLinks(ids); err != nil {
		t.Fatalf("RecheckLinks: %v", err)
	}
	for _, id := range ids {
		wantID := id
		ev := rec.waitFor(t, events.EventRecheckUpdated, func(payload any) bool {
			p, ok := payload.(models.RecheckUpdatedPayload)
			return ok && p.LinkID == wantID
		})
		p := ev.payload.(models.RecheckUpdatedPayload)
		if p.Status != models.StatusActive || p.HttpCode != http.StatusOK {
			t.Errorf("recheck payload for %d = %+v, want ACTIVE_200/200", id, p)
		}
		if p.DomainAvailability != models.AvailTaken {
			t.Errorf("recheck payload for %d availability = %q, want TAKEN (B26: any row)", id, p.DomainAvailability)
		}
	}
	updated, err := store.GetLinksByIDs(ctx, ids)
	if err != nil {
		t.Fatalf("GetLinksByIDs: %v", err)
	}
	for _, l := range updated {
		if l.Status != models.StatusActive {
			t.Errorf("link %d persisted status = %q, want ACTIVE_200", l.ID, l.Status)
		}
	}
}

func TestExportExcelJSONAndCSV(t *testing.T) {
	browser := newFakeBrowser()
	dir := t.TempDir()
	xlsxPath := filepath.Join(dir, "out.xlsx")
	jsonPath := filepath.Join(dir, "out.json")
	csvPath := filepath.Join(dir, "out.csv")
	var dialogOpts []runtime.SaveDialogOptions
	var dialogMu sync.Mutex
	dialog := func(ctx context.Context, opts runtime.SaveDialogOptions) (string, error) {
		dialogMu.Lock()
		dialogOpts = append(dialogOpts, opts)
		dialogMu.Unlock()
		if strings.HasSuffix(opts.DefaultFilename, ".xlsx") {
			return xlsxPath, nil
		}
		if strings.HasSuffix(opts.DefaultFilename, ".csv") {
			return csvPath, nil
		}
		return jsonPath, nil
	}
	app, _, store := newTestApp(t, withFakeBrowser(browser), WithSaveDialog(dialog))
	ctx := context.Background()
	jobID, err := store.CreateJob(ctx, models.ScanConfig{SeedURLs: []string{"http://example.co.th"}})
	if err != nil {
		t.Fatalf("CreateJob: %v", err)
	}
	links := []models.OutboundLink{
		{
			JobID: jobID, SourceURL: "http://example.co.th/", TargetHost: "gone.example.com",
			TargetRootDomain: "example.com", TargetURL: "http://gone.example.com/page",
			Status: models.StatusBrokenPage, DomainAvailability: models.AvailAvailable,
			Placement: models.PlacementContent, AnchorText: "ลิงก์ภาษาไทย",
		},
		{
			JobID: jobID, SourceURL: "http://example.co.th/", TargetHost: "ok.example.org",
			TargetRootDomain: "example.org", TargetURL: "http://ok.example.org/page",
			Status: models.StatusActive, DomainAvailability: models.AvailTaken,
		},
	}
	if err := store.UpsertOutboundLinks(ctx, links); err != nil {
		t.Fatalf("UpsertOutboundLinks: %v", err)
	}

	gotXLSX, err := app.ExportExcel(jobID)
	if err != nil {
		t.Fatalf("ExportExcel: %v", err)
	}
	if gotXLSX != xlsxPath {
		t.Fatalf("ExportExcel path = %q, want %q", gotXLSX, xlsxPath)
	}
	f, err := excelize.OpenFile(gotXLSX)
	if err != nil {
		t.Fatalf("open exported xlsx: %v", err)
	}
	sheets := f.GetSheetList()
	for _, want := range []string{"Available_Domains", "Broken_Links_404", "All_Outbound_Links"} {
		found := false
		for _, s := range sheets {
			if s == want {
				found = true
			}
		}
		if !found {
			t.Errorf("exported xlsx missing sheet %q; has %v", want, sheets)
		}
	}
	f.Close()

	gotJSON, err := app.ExportJSON(jobID)
	if err != nil {
		t.Fatalf("ExportJSON: %v", err)
	}
	if gotJSON != jsonPath {
		t.Fatalf("ExportJSON path = %q, want %q", gotJSON, jsonPath)
	}
	raw, err := os.ReadFile(gotJSON)
	if err != nil {
		t.Fatalf("read exported json: %v", err)
	}
	var rows []models.OutboundLink
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatalf("decode exported json: %v", err)
	}
	if len(rows) != 2 {
		t.Errorf("exported json rows = %d, want 2", len(rows))
	}

	gotCSV, err := app.ExportCSV(jobID)
	if err != nil {
		t.Fatalf("ExportCSV: %v", err)
	}
	if gotCSV != csvPath {
		t.Fatalf("ExportCSV path = %q, want %q", gotCSV, csvPath)
	}
	csvRaw, err := os.ReadFile(gotCSV)
	if err != nil {
		t.Fatalf("read exported csv: %v", err)
	}
	if !bytes.HasPrefix(csvRaw, []byte{0xEF, 0xBB, 0xBF}) {
		t.Errorf("exported csv missing UTF-8 BOM")
	}
	csvRecords, err := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(csvRaw, []byte{0xEF, 0xBB, 0xBF}))).ReadAll()
	if err != nil {
		t.Fatalf("parse exported csv: %v", err)
	}
	if len(csvRecords)-1 != 2 {
		t.Errorf("exported csv data rows = %d, want 2", len(csvRecords)-1)
	}

	dialogMu.Lock()
	opts := append([]runtime.SaveDialogOptions(nil), dialogOpts...)
	dialogMu.Unlock()
	if len(opts) != 3 {
		t.Fatalf("save dialog called %d times, want 3", len(opts))
	}
	for _, o := range opts {
		if o.DefaultFilename == "" || strings.ContainsAny(o.DefaultFilename, `\/:*?"<>|`) {
			t.Errorf("invalid default filename %q", o.DefaultFilename)
		}
		if len(o.Filters) != 1 {
			t.Errorf("dialog filters = %+v, want one filter", o.Filters)
		}
	}

	app.saveDialog = func(ctx context.Context, opts runtime.SaveDialogOptions) (string, error) {
		return "", nil
	}
	p, err := app.ExportExcel(jobID)
	if err != nil || p != "" {
		t.Errorf("cancelled dialog: path=%q err=%v, want empty path and nil error", p, err)
	}
	if _, err := app.ExportExcel(999999); err == nil {
		t.Errorf("ExportExcel for unknown job should error")
	}
	p, err = app.ExportCSV(jobID)
	if err != nil || p != "" {
		t.Errorf("cancelled CSV dialog: path=%q err=%v, want empty path and nil error", p, err)
	}
	if _, err := app.ExportCSV(999999); err == nil {
		t.Errorf("ExportCSV for unknown job should error")
	}
}

func TestOnShutdownFlushesAndIsIdempotent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html><body>seed</body></html>")
	}))
	defer srv.Close()

	browser := newFakeBrowser()
	browser.renderer.setFn(blockUntilCanceled)
	dbPath := filepath.Join(t.TempDir(), "app_data.db")
	store, err := storage.Open(dbPath, storage.WithFlushInterval(20*time.Millisecond))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	rec := &eventRecorder{}
	app := NewApp(store,
		WithEmitFunc(rec.emit),
		WithSleeper(func(ctx context.Context, d time.Duration) error { return ctx.Err() }),
		withFakeBrowser(browser),
		WithPipelineOptions(offlinePipelineOpts()...),
	)
	jobID, err := app.StartScan(testScanConfig(srv.URL))
	if err != nil {
		t.Fatalf("StartScan: %v", err)
	}
	browser.renderer.waitCalls(t, 1)
	app.broadcaster.Emit(events.EventScanProgress, models.ProgressPayload{
		JobID: jobID, Status: models.JobRunning, Stage: "CRAWLING", PagesScanned: 1,
	})

	app.OnShutdown(context.Background())

	rec.waitFor(t, events.EventScanProgress, func(payload any) bool {
		p, ok := payload.(models.ProgressPayload)
		return ok && p.JobID == jobID && p.PagesScanned == 1
	})
	rec.waitFor(t, events.EventScanFinished, finishedWithStatus(models.JobPaused))
	if browser.shutdownCount() == 0 {
		t.Errorf("OnShutdown did not close the browser manager")
	}

	reopened, err := storage.Open(dbPath)
	if err != nil {
		t.Fatalf("reopen store after shutdown: %v", err)
	}
	defer reopened.Close()
	job, err := reopened.GetJob(context.Background(), jobID)
	if err != nil {
		t.Fatalf("GetJob after shutdown: %v", err)
	}
	if job.Status != models.JobPaused {
		t.Errorf("job status after shutdown = %q, want PAUSED (resumable)", job.Status)
	}

	if _, err := app.GetJobs(); err == nil {
		t.Errorf("GetJobs after shutdown should fail on the closed store")
	}
	before := len(rec.snapshot())
	app.broadcaster.Emit(events.EventScanLog, models.LogPayload{Level: "info", Message: "after close"})
	if got := len(rec.snapshot()); got != before {
		t.Errorf("broadcaster emitted after Close: %d -> %d events", before, got)
	}

	done := make(chan struct{})
	go func() {
		app.OnShutdown(context.Background())
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("second OnShutdown did not return promptly (not idempotent)")
	}
}

func TestJobsQueryDeleteRPCs(t *testing.T) {
	app, _, store := newTestApp(t, withFakeBrowser(newFakeBrowser()))
	ctx := context.Background()
	job1, err := store.CreateJob(ctx, models.ScanConfig{SeedURLs: []string{"http://one.example.com"}})
	if err != nil {
		t.Fatalf("CreateJob: %v", err)
	}
	job2, err := store.CreateJob(ctx, models.ScanConfig{SeedURLs: []string{"http://two.example.com"}})
	if err != nil {
		t.Fatalf("CreateJob: %v", err)
	}
	links := []models.OutboundLink{
		{JobID: job1, SourceURL: "http://one.example.com/", TargetHost: "a.example.org", TargetRootDomain: "example.org", TargetURL: "http://a.example.org/1", Status: models.StatusActive},
		{JobID: job1, SourceURL: "http://one.example.com/", TargetHost: "b.example.org", TargetRootDomain: "example.org", TargetURL: "http://b.example.org/2", Status: models.StatusBrokenPage},
	}
	if err := store.UpsertOutboundLinks(ctx, links); err != nil {
		t.Fatalf("UpsertOutboundLinks: %v", err)
	}

	jobs, err := app.GetJobs()
	if err != nil {
		t.Fatalf("GetJobs: %v", err)
	}
	if len(jobs) != 2 || jobs[0].ID != job2 {
		t.Fatalf("GetJobs = %+v, want 2 jobs newest first", jobs)
	}
	if !strings.HasPrefix(jobs[0].Name, "example.com ") {
		t.Errorf("job name %q not synthesized per B24", jobs[0].Name)
	}

	page, err := app.QueryLinks(models.LinkFilter{JobID: job1, Page: 1, PageSize: 1})
	if err != nil {
		t.Fatalf("QueryLinks: %v", err)
	}
	if page.TotalCount != 2 || len(page.Items) != 1 || page.PageSize != 1 {
		t.Fatalf("QueryLinks page = %+v, want total 2 with 1 item", page)
	}

	if err := app.DeleteJob(job1); err != nil {
		t.Fatalf("DeleteJob: %v", err)
	}
	page, err = app.QueryLinks(models.LinkFilter{JobID: job1})
	if err != nil {
		t.Fatalf("QueryLinks after delete: %v", err)
	}
	if page.TotalCount != 0 {
		t.Errorf("links of deleted job remain: %d", page.TotalCount)
	}
	jobs, err = app.GetJobs()
	if err != nil || len(jobs) != 1 {
		t.Fatalf("GetJobs after delete = %+v err=%v, want 1 job", jobs, err)
	}
	if err := app.DeleteJob(999999); err == nil {
		t.Errorf("DeleteJob for unknown job should error")
	}
}

func TestCheckBrowserHealthKeys(t *testing.T) {
	browser := newFakeBrowser()
	app, _, _ := newTestApp(t, withFakeBrowser(browser))
	health, err := app.CheckBrowserHealth()
	if err != nil {
		t.Fatalf("CheckBrowserHealth: %v", err)
	}
	for _, key := range []string{"browser", "path", "status"} {
		if _, ok := health[key]; !ok {
			t.Errorf("health map missing key %q (B28): %+v", key, health)
		}
	}
	if health["status"] != "ok" && health["status"] != "not_found" {
		t.Errorf("health status = %q, want ok or not_found", health["status"])
	}
}

func TestScanLogHookAndRestore(t *testing.T) {
	browser := newFakeBrowser()
	app, rec, _ := newTestApp(t, withFakeBrowser(browser))
	before := slog.Default()
	app.OnStartup(context.Background())

	ready := rec.waitFor(t, events.EventScanLog, func(payload any) bool {
		p, ok := payload.(models.LogPayload)
		return ok && strings.Contains(p.Message, "browser ready")
	})
	if ready.payload.(models.LogPayload).Level != "info" {
		t.Errorf("browser ready log level = %q, want info", ready.payload.(models.LogPayload).Level)
	}

	slog.Error("engine exploded")
	rec.waitFor(t, events.EventScanLog, func(payload any) bool {
		p, ok := payload.(models.LogPayload)
		return ok && p.Level == "error" && strings.Contains(p.Message, "engine exploded")
	})
	slog.Info("sitemap found: http://example.com/sitemap.xml")
	rec.waitFor(t, events.EventScanLog, func(payload any) bool {
		p, ok := payload.(models.LogPayload)
		return ok && strings.Contains(p.Message, "sitemap found")
	})

	slog.Warn("crawler: fetch failed", "url", "http://example.com/x")
	time.Sleep(100 * time.Millisecond)
	for _, e := range rec.snapshot() {
		if e.name != events.EventScanLog {
			continue
		}
		if p, ok := e.payload.(models.LogPayload); ok && strings.Contains(p.Message, "crawler: fetch failed") {
			t.Errorf("routine WARN forwarded to scan:log; allowlist must restrict to milestones: %+v", p)
		}
	}

	slog.Error("boom", "job", 7, "code", 500)
	rec.waitFor(t, events.EventScanLog, func(payload any) bool {
		p, ok := payload.(models.LogPayload)
		return ok && strings.Contains(p.Message, "boom") && strings.Contains(p.Message, "job=7") && strings.Contains(p.Message, "code=500")
	})

	app.OnShutdown(context.Background())
	if slog.Default() != before {
		t.Errorf("OnShutdown did not restore the previous slog default")
	}
}
