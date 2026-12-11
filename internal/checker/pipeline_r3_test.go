package checker

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"backlink-domain-hunter/internal/models"
)

func TestPipelineDefaultJitterBoundsAndHostGate(t *testing.T) {
	var active, maxActive atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := active.Add(1)
		for {
			old := maxActive.Load()
			if cur <= old || maxActive.CompareAndSwap(old, cur) {
				break
			}
		}
		time.Sleep(2 * time.Millisecond)
		active.Add(-1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	s := newTestStore(t)
	jobID := newTestJob(t, s)
	var mu sync.Mutex
	var delays []time.Duration
	p := NewPipeline(s, jobID,
		WithStatusChecker(NewStatusChecker(WithStatusHTTPClient(srv.Client()))),
		WithWhoisChecks(false),
		WithWaybackChecks(false),
		WithFlagChecks(false),
		WithCheckWorkers(4),
		WithPipelineSleeper(func(ctx context.Context, d time.Duration) error {
			mu.Lock()
			delays = append(delays, d)
			mu.Unlock()
			return ctx.Err()
		}),
	)
	t.Cleanup(p.Close)

	var links []models.OutboundLink
	for i := 0; i < 4; i++ {
		links = append(links, testLink(jobID, fmt.Sprintf("https://seed.example.com/p%d", i), fmt.Sprintf("%s/p%d", srv.URL, i), "127.0.0.1", "example.com"))
	}
	if err := p.ProcessLinks(context.Background(), links); err != nil {
		t.Fatalf("ProcessLinks: %v", err)
	}
	if got := maxActive.Load(); got != 1 {
		t.Fatalf("max concurrent same-host requests = %d, want 1 (per-host gate)", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(delays) != 4 {
		t.Fatalf("delay count = %d, want one per request (4)", len(delays))
	}
	for _, d := range delays {
		if d < 800*time.Millisecond || d > 2500*time.Millisecond {
			t.Fatalf("jitter %v outside default bounds [800ms,2500ms]", d)
		}
	}
}
