package checker

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"backlink-domain-hunter/internal/models"
)

func TestInvalidateHTTPDoneRemovesKeysAndEntries(t *testing.T) {
	s := newTestStore(t)
	jobID := newTestJob(t, s)
	p := NewPipeline(s, jobID, WithWhoisChecks(false), WithWaybackChecks(false))
	t.Cleanup(p.Close)

	p.mu.Lock()
	p.rememberHTTP("a", StatusResult{Status: models.StatusActive})
	p.rememberHTTP("b", StatusResult{Status: models.StatusActive})
	p.rememberHTTP("c", StatusResult{Status: models.StatusActive})
	p.mu.Unlock()

	p.InvalidateHTTPDone([]string{"b"})

	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.httpDone["b"]; ok {
		t.Fatal("httpDone entry b survived invalidation")
	}
	if len(p.httpDone) != 2 {
		t.Fatalf("httpDone size = %d, want 2", len(p.httpDone))
	}
	if len(p.httpDoneKeys) != 2 {
		t.Fatalf("httpDoneKeys size = %d, want 2", len(p.httpDoneKeys))
	}
	for _, k := range p.httpDoneKeys {
		if k == "b" {
			t.Fatal("key b survived invalidation")
		}
	}
}

func TestInvalidateHTTPDoneForcesRecheck(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	s := newTestStore(t)
	jobID := newTestJob(t, s)
	p := NewPipeline(s, jobID,
		WithStatusChecker(NewStatusChecker(WithStatusHTTPClient(srv.Client()))),
		WithWhoisChecks(false),
		WithWaybackChecks(false),
		WithFlagChecks(false),
		WithPipelineSleeper(noopSleeper),
	)
	t.Cleanup(p.Close)
	ctx := context.Background()
	link := testLink(jobID, "https://seed.example.com/p1", srv.URL+"/x", "127.0.0.1", "example.com")

	if err := p.ProcessLinks(ctx, []models.OutboundLink{link}); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Fatalf("first check hits = %d, want 1", hits.Load())
	}
	if err := p.ProcessLinks(ctx, []models.OutboundLink{link}); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Fatalf("dedup failed: hits = %d, want 1", hits.Load())
	}

	p.InvalidateHTTPDone([]string{srv.URL + "/x"})

	if err := p.ProcessLinks(ctx, []models.OutboundLink{link}); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 2 {
		t.Fatalf("invalidated URL not re-checked: hits = %d, want 2", hits.Load())
	}
}
