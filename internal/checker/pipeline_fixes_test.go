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
	"backlink-domain-hunter/internal/storage"
)

func TestRecheckRefusesCachedAvailableOnLiveRow(t *testing.T) {
	s := newTestStore(t)
	jobID := newTestJob(t, s)
	ctx := context.Background()

	if err := s.SetDomainIntelCache(ctx, storage.DomainIntel{
		RootDomain:         "example.com",
		DNSHasNS:           NSAbsent,
		DomainAvailability: models.AvailAvailable,
		WhoisSource:        WhoisSourceRDAP,
		CheckedAt:          time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	statusSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer statusSrv.Close()
	var rdapHits atomic.Int32
	rdap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rdapHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer rdap.Close()

	link := testLink(jobID, "https://seed.example.com/p1", statusSrv.URL+"/page", "127.0.0.1", "example.com")
	link.Status = models.StatusActive
	if err := s.UpsertOutboundLinks(ctx, []models.OutboundLink{link}); err != nil {
		t.Fatal(err)
	}
	rows := queryAll(t, s, jobID)

	p := NewPipeline(s, jobID,
		WithStatusChecker(NewStatusChecker(WithStatusHTTPClient(statusSrv.Client()))),
		WithWhoisChecker(NewWhoisChecker(WithRDAPEndpoint(rdap.URL), WithWhoisHTTPClient(rdap.Client()), WithWhoisLimiter(fastLimiter()))),
		WithWaybackChecks(false),
		WithPipelineSleeper(noopSleeper),
	)
	t.Cleanup(p.Close)

	payloads, err := p.RecheckLinks(ctx, []int64{rows[0].ID})
	if err != nil {
		t.Fatalf("RecheckLinks: %v", err)
	}
	if rdapHits.Load() != 1 {
		t.Fatalf("cached AVAILABLE on a live row must re-verify availability; RDAP hits = %d, want 1", rdapHits.Load())
	}
	if payloads[0].DomainAvailability == models.AvailAvailable {
		t.Fatalf("recheck stamped cached AVAILABLE onto a live row: %+v", payloads[0])
	}
	after := queryAll(t, s, jobID)
	if after[0].Status != models.StatusActive {
		t.Fatalf("live row status = %q, want ACTIVE_200", after[0].Status)
	}
	if after[0].DomainAvailability == models.AvailAvailable {
		t.Fatalf("live row persisted AVAILABLE: %q", after[0].DomainAvailability)
	}
	if after[0].DomainAvailability != models.AvailTaken {
		t.Fatalf("live row availability = %q, want TAKEN from fresh RDAP 200", after[0].DomainAvailability)
	}
}

func TestRecheckObserverStreamsPerItem(t *testing.T) {
	s := newTestStore(t)
	jobID := newTestJob(t, s)
	ctx := context.Background()
	statusSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer statusSrv.Close()

	links := []models.OutboundLink{
		testLink(jobID, "https://seed.example.com/p1", statusSrv.URL+"/a", "127.0.0.1", "example.com"),
		testLink(jobID, "https://seed.example.com/p2", statusSrv.URL+"/b", "127.0.0.1", "example.com"),
		testLink(jobID, "https://seed.example.com/p3", statusSrv.URL+"/c", "127.0.0.1", "example.com"),
	}
	if err := s.UpsertOutboundLinks(ctx, links); err != nil {
		t.Fatal(err)
	}
	rows := queryAll(t, s, jobID)
	ids := []int64{rows[0].ID, rows[1].ID, rows[2].ID}

	var mu sync.Mutex
	var observed []int64
	p := NewPipeline(s, jobID,
		WithStatusChecker(NewStatusChecker(WithStatusHTTPClient(statusSrv.Client()))),
		WithWhoisChecks(false),
		WithWaybackChecks(false),
		WithPipelineSleeper(noopSleeper),
		WithRecheckObserver(func(pl models.RecheckUpdatedPayload) {
			mu.Lock()
			observed = append(observed, pl.LinkID)
			mu.Unlock()
		}),
	)
	t.Cleanup(p.Close)

	payloads, err := p.RecheckLinks(ctx, ids)
	if err != nil {
		t.Fatalf("RecheckLinks: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(observed) != len(ids) {
		t.Fatalf("observer fired %d times, want %d (one per finished item)", len(observed), len(ids))
	}
	for i, pl := range payloads {
		if observed[i] != pl.LinkID {
			t.Fatalf("observer order[%d] = %d, want completion order %d", i, observed[i], pl.LinkID)
		}
	}
}

func TestHTTPStagePerHostGateAndJitter(t *testing.T) {
	var active, maxActive, requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := active.Add(1)
		for {
			old := maxActive.Load()
			if cur <= old || maxActive.CompareAndSwap(old, cur) {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
		active.Add(-1)
		requests.Add(1)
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
		WithCheckWorkers(10),
		WithCheckDelayRange(5, 10),
		WithPipelineSleeper(func(ctx context.Context, d time.Duration) error {
			mu.Lock()
			delays = append(delays, d)
			mu.Unlock()
			return ctx.Err()
		}),
	)
	t.Cleanup(p.Close)

	var links []models.OutboundLink
	for i := 0; i < 10; i++ {
		links = append(links, testLink(jobID, fmt.Sprintf("https://seed.example.com/p%d", i), fmt.Sprintf("%s/p%d", srv.URL, i), "127.0.0.1", "example.com"))
	}
	if err := p.ProcessLinks(context.Background(), links); err != nil {
		t.Fatalf("ProcessLinks: %v", err)
	}
	if got := maxActive.Load(); got != 1 {
		t.Fatalf("max concurrent same-host requests = %d, want 1 (per-host gate)", got)
	}
	if requests.Load() != 10 {
		t.Fatalf("requests = %d, want 10", requests.Load())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(delays) != int(requests.Load()) {
		t.Fatalf("delay count = %d, want one per request (%d)", len(delays), requests.Load())
	}
	for _, d := range delays {
		if d < 5*time.Millisecond || d > 10*time.Millisecond {
			t.Fatalf("jitter %v outside [5ms,10ms]", d)
		}
	}
}

func TestWaybackEnqueueAfterCloseNoPanic(t *testing.T) {
	w := NewWaybackChecker(WithCDXEndpoint("http://127.0.0.1:0"), WithWaybackDelay(0), WithWaybackSleeper(noopSleeper))
	for trial := 0; trial < 200; trial++ {
		q := NewWaybackQueue(w)
		var wg sync.WaitGroup
		for i := 0; i < 4; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = q.Enqueue(context.Background(), "example.com", nil)
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			q.Close()
		}()
		wg.Wait()
		if err := q.Enqueue(context.Background(), "example.com", nil); err == nil {
			t.Fatalf("trial %d: Enqueue after Close returned nil, want error", trial)
		}
	}
}

func TestHTTPDoneBounded(t *testing.T) {
	s := newTestStore(t)
	jobID := newTestJob(t, s)
	p := NewPipeline(s, jobID, WithWhoisChecks(false), WithWaybackChecks(false), WithPipelineSleeper(noopSleeper))
	t.Cleanup(p.Close)
	p.httpDoneCap = 3
	p.mu.Lock()
	for i := 0; i < 20; i++ {
		p.rememberHTTP(fmt.Sprintf("https://example.com/%d", i), StatusResult{Status: models.StatusActive})
	}
	n := len(p.httpDone)
	keys := len(p.httpDoneKeys)
	p.mu.Unlock()
	if n > 3 {
		t.Fatalf("httpDone grew to %d entries, want bounded at 3", n)
	}
	if keys > 3 {
		t.Fatalf("httpDoneKeys grew to %d, want bounded at 3", keys)
	}
}

func TestSharedWaybackQueueNotClosedByPipeline(t *testing.T) {
	s := newTestStore(t)
	jobID := newTestJob(t, s)
	shared := NewWaybackQueue(NewWaybackChecker(WithCDXEndpoint("http://127.0.0.1:0"), WithWaybackDelay(0), WithWaybackSleeper(noopSleeper)))
	defer shared.Close()
	p := NewPipeline(s, jobID, WithWaybackQueue(shared), WithWhoisChecks(false), WithHTTPChecks(false))
	p.Close()
	if err := shared.Enqueue(context.Background(), "example.com", nil); err != nil {
		t.Fatalf("pipeline.Close closed the shared WaybackQueue: %v", err)
	}
}

func TestDomainStageConcurrentRootDedup(t *testing.T) {
	s := newTestStore(t)
	jobID := newTestJob(t, s)
	ctx := context.Background()
	var rdapHits atomic.Int32
	rdap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rdapHits.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer rdap.Close()

	p := NewPipeline(s, jobID,
		WithStatusChecker(deadStatusChecker(noNS)),
		WithWhoisChecker(NewWhoisChecker(WithRDAPEndpoint(rdap.URL), WithWhoisHTTPClient(rdap.Client()), WithWhoisLimiter(fastLimiter()))),
		WithWaybackChecks(false),
		WithPipelineSleeper(noopSleeper),
	)
	t.Cleanup(p.Close)

	var wg sync.WaitGroup
	for b := 0; b < 2; b++ {
		wg.Add(1)
		go func(b int) {
			defer wg.Done()
			links := []models.OutboundLink{
				testLink(jobID, fmt.Sprintf("https://seed.example.com/b%d", b), "http://dead.example.com/x", "dead.example.com", "example.com"),
			}
			if err := p.ProcessLinks(ctx, links); err != nil {
				t.Errorf("ProcessLinks batch %d: %v", b, err)
			}
		}(b)
	}
	wg.Wait()
	if got := rdapHits.Load(); got != 1 {
		t.Fatalf("concurrent same-root availability checks fired RDAP %d times, want 1 (per-root dedup)", got)
	}
}
