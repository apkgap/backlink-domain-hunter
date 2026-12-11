package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"backlink-domain-hunter/internal/checker"
	"backlink-domain-hunter/internal/crawler"
	"backlink-domain-hunter/internal/events"
	"backlink-domain-hunter/internal/models"
)

func TestRecheckInvalidatesRunningJobHTTPDedup(t *testing.T) {
	var targetCode atomic.Int32
	targetCode.Store(http.StatusOK)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(int(targetCode.Load()))
	}))
	defer target.Close()

	pageHTML := `<html><body><a href="` + target.URL + `/out">out</a><a href="/a">a</a></body></html>`
	release := make(chan struct{})
	browser := newFakeBrowser()
	browser.renderer.setFn(func(ctx context.Context, rawURL string, cfg models.ScanConfig) (crawler.PageResult, error) {
		if strings.HasSuffix(rawURL, "/a") {
			select {
			case <-release:
			case <-ctx.Done():
				return crawler.PageResult{}, ctx.Err()
			}
		}
		return crawler.PageResult{HTML: pageHTML, FinalURL: rawURL}, nil
	})

	app, rec, store := newTestApp(t, withFakeBrowser(browser), WithPipelineOptions(
		checker.WithStatusChecker(checker.NewStatusChecker()),
		checker.WithWhoisChecks(false),
		checker.WithWaybackChecks(false),
	))
	ctx := context.Background()
	jobID, err := app.StartScan(testScanConfig("https://seed.example.com/"))
	if err != nil {
		t.Fatalf("StartScan: %v", err)
	}

	var rowID int64
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		page, qerr := store.QueryLinks(ctx, models.LinkFilter{JobID: jobID})
		if qerr == nil && len(page.Items) == 1 && page.Items[0].Status == models.StatusActive {
			rowID = page.Items[0].ID
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if rowID == 0 {
		t.Fatal("outbound row never reached ACTIVE_200 in the running job")
	}

	targetCode.Store(http.StatusNotFound)
	if err := app.RecheckLinks([]int64{rowID}); err != nil {
		t.Fatalf("RecheckLinks: %v", err)
	}
	rec.waitFor(t, events.EventRecheckUpdated, func(payload any) bool {
		p, ok := payload.(models.RecheckUpdatedPayload)
		return ok && p.LinkID == rowID && p.Status == models.StatusBrokenPage
	})

	close(release)
	waitJobStatus(t, store, jobID, models.JobCompleted)

	page, err := store.QueryLinks(ctx, models.LinkFilter{JobID: jobID, PageSize: 100})
	if err != nil {
		t.Fatalf("QueryLinks: %v", err)
	}
	if len(page.Items) != 2 {
		t.Fatalf("items = %d, want 2 (one per source page)", len(page.Items))
	}
	for _, l := range page.Items {
		if l.Status != models.StatusBrokenPage {
			t.Fatalf("row source=%s status = %q, want BROKEN_404; the running job resurrected a stale dedup result after recheck", l.SourceURL, l.Status)
		}
	}
}
