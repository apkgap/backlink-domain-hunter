package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"backlink-domain-hunter/internal/checker"
	"backlink-domain-hunter/internal/events"
	"backlink-domain-hunter/internal/models"
)

func TestOnShutdownTwoStuckRunsReturnByDeadline(t *testing.T) {
	browser := newFakeBrowser()
	app, _, store := newTestApp(t, withFakeBrowser(browser))
	app.shutdownTimeout = 200 * time.Millisecond

	app.mu.Lock()
	app.runs[101] = &scanRun{jobID: 101, cancel: func() {}, done: make(chan struct{})}
	app.runs[102] = &scanRun{jobID: 102, cancel: func() {}, done: make(chan struct{})}
	app.mu.Unlock()

	start := time.Now()
	app.OnShutdown(context.Background())
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("OnShutdown took %v with two stuck runs; one absolute deadline must bound the whole wait", elapsed)
	}
	if browser.shutdownCount() == 0 {
		t.Error("OnShutdown did not close the browser despite stuck runs")
	}
	if _, err := store.GetJob(context.Background(), 1); err == nil {
		t.Error("OnShutdown did not close the store despite stuck runs")
	}
}

func TestRecheckLinksReturnsBeforeCompletion(t *testing.T) {
	release := make(chan struct{})
	statusSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
		w.WriteHeader(http.StatusOK)
	}))
	defer statusSrv.Close()

	app, rec, store := newTestApp(t, WithPipelineOptions(
		checker.WithStatusChecker(checker.NewStatusChecker(checker.WithStatusHTTPClient(statusSrv.Client()))),
		checker.WithWhoisChecks(false),
		checker.WithWaybackChecks(false),
	))
	ctx := context.Background()
	jobID, err := store.CreateJob(ctx, models.ScanConfig{SeedURLs: []string{"http://seed.example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	link := models.OutboundLink{
		JobID: jobID, SourceURL: "http://seed.example.com/", TargetHost: "example.com",
		TargetRootDomain: "example.com", TargetURL: statusSrv.URL + "/page",
		Status: models.StatusTimeout, DomainAvailability: models.AvailUnchecked,
	}
	if err := store.UpsertOutboundLinks(ctx, []models.OutboundLink{link}); err != nil {
		t.Fatal(err)
	}
	page, err := store.QueryLinks(ctx, models.LinkFilter{JobID: jobID})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("QueryLinks: %v items=%d", err, len(page.Items))
	}
	ids := []int64{page.Items[0].ID}

	start := time.Now()
	if err := app.RecheckLinks(ids); err != nil {
		t.Fatalf("RecheckLinks: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("RecheckLinks RPC blocked for %v; it must return promptly and stream via events", elapsed)
	}
	for _, e := range rec.snapshot() {
		if e.name == events.EventRecheckUpdated {
			t.Fatal("recheck:updated emitted before the blocked check finished")
		}
	}

	close(release)
	ev := rec.waitFor(t, events.EventRecheckUpdated, func(payload any) bool {
		p, ok := payload.(models.RecheckUpdatedPayload)
		return ok && p.LinkID == ids[0]
	})
	p := ev.payload.(models.RecheckUpdatedPayload)
	if p.Status != models.StatusActive {
		t.Fatalf("streamed payload status = %q, want ACTIVE_200", p.Status)
	}
}

func TestDeleteJobRefusesWhileRunAlive(t *testing.T) {
	app, _, store := newTestApp(t, withFakeBrowser(newFakeBrowser()))
	app.runWaitTimeout = 100 * time.Millisecond
	app.shutdownTimeout = 100 * time.Millisecond
	ctx := context.Background()
	jobID, err := store.CreateJob(ctx, models.ScanConfig{SeedURLs: []string{"http://one.example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	app.mu.Lock()
	app.runs[jobID] = &scanRun{jobID: jobID, cancel: func() {}, done: make(chan struct{})}
	app.mu.Unlock()

	if err := app.DeleteJob(jobID); err == nil {
		t.Fatal("DeleteJob succeeded while a run was still alive after the wait timeout")
	}
	if _, err := store.GetJob(ctx, jobID); err != nil {
		t.Fatalf("job was deleted despite a live run: %v", err)
	}
}

func TestSharedCheckersWiredIntoPipelineOptions(t *testing.T) {
	app, _, _ := newTestApp(t, withFakeBrowser(newFakeBrowser()))
	if app.sharedWhois == nil || app.sharedWayback == nil {
		t.Fatal("app must own one shared WhoisChecker and one shared WaybackQueue")
	}
	opts := app.pipelineOptions(&models.ScanConfig{CheckWorkers: 2})
	p := checker.NewPipeline(app.store, 1, opts...)
	defer p.Close()
	if err := p.ProcessLinks(context.Background(), nil); err != nil {
		t.Fatalf("empty batch with shared checkers: %v", err)
	}
	app.sharedWayback.Close()
}
