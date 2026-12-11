package checker

// wayback_test.go — offline proofs for CDX enrichment (docs/04 §2.7, B13):
// query shape, month counting, graceful degradation, single-concurrency queue
// with the 1500 ms inter-request delay.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"backlink-domain-hunter/internal/models"
)

func cdxServer(t *testing.T, rows [][]string, checkQuery func(q map[string][]string)) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if checkQuery != nil {
			checkQuery(r.URL.Query())
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(rows)
	}))
}

func TestCDXQueryShapeAndParsing(t *testing.T) {
	rows := [][]string{
		{"timestamp"},
		{"20180412120000"},
		{"20180501000000"},
		{"20190101000000"},
	}
	var gotQuery map[string][]string
	srv := cdxServer(t, rows, func(q map[string][]string) { gotQuery = q })
	defer srv.Close()

	w := NewWaybackChecker(WithCDXEndpoint(srv.URL))
	res, err := w.Check(context.Background(), "example.com")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	// Query must match docs/04 §2.7 exactly.
	want := map[string]string{
		"url":       "example.com",
		"matchType": "domain",
		"output":    "json",
		"fl":        "timestamp",
		"collapse":  "timestamp:6",
		"limit":     "100",
	}
	for k, v := range want {
		if got := gotQuery[k]; len(got) != 1 || got[0] != v {
			t.Errorf("CDX query %s = %v, want [%s]", k, got, v)
		}
	}
	if res.FirstSeen != "2018-04-12" {
		t.Fatalf("FirstSeen = %q, want 2018-04-12", res.FirstSeen)
	}
	if res.Months != 3 {
		t.Fatalf("Months = %d, want 3", res.Months)
	}
}

func TestWaybackSnapshotsCountDistinctMonths(t *testing.T) {
	// B13: months, not snapshots. Two April rows must collapse to one month
	// even if the server ignored collapse=timestamp:6.
	rows := [][]string{
		{"timestamp"},
		{"20180401000000"},
		{"20180415000000"},
		{"20180501000000"},
	}
	srv := cdxServer(t, rows, nil)
	defer srv.Close()
	w := NewWaybackChecker(WithCDXEndpoint(srv.URL))
	res, err := w.Check(context.Background(), "example.com")
	if err != nil {
		t.Fatal(err)
	}
	if res.Months != 2 {
		t.Fatalf("Months = %d, want 2 distinct months (not 3 snapshots)", res.Months)
	}
	if res.FirstSeen != "2018-04-01" {
		t.Fatalf("FirstSeen = %q, want 2018-04-01", res.FirstSeen)
	}
}

func TestWaybackMonthsCappedAt100(t *testing.T) {
	rows := [][]string{{"timestamp"}}
	for i := 0; i < 150; i++ {
		year := 2000 + i/12
		month := 1 + i%12
		rows = append(rows, []string{fmt.Sprintf("%04d%02d01000000", year, month)})
	}
	srv := cdxServer(t, rows, nil)
	defer srv.Close()
	w := NewWaybackChecker(WithCDXEndpoint(srv.URL))
	res, err := w.Check(context.Background(), "example.com")
	if err != nil {
		t.Fatal(err)
	}
	if res.Months != 100 {
		t.Fatalf("Months = %d, want cap 100 (B13)", res.Months)
	}
}

func TestWaybackEmptyResponses(t *testing.T) {
	for _, body := range []string{"", "  ", `[["timestamp"]]`, `[]`} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(body))
		}))
		w := NewWaybackChecker(WithCDXEndpoint(srv.URL))
		res, err := w.Check(context.Background(), "never-archived.com")
		srv.Close()
		if err != nil {
			t.Fatalf("body %q: unexpected error %v", body, err)
		}
		if res.FirstSeen != "" || res.Months != 0 {
			t.Fatalf("body %q: res = %+v, want zero result", body, res)
		}
	}
}

func TestWaybackNon200IsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	w := NewWaybackChecker(WithCDXEndpoint(srv.URL))
	if _, err := w.Check(context.Background(), "example.com"); err == nil {
		t.Fatal("CDX 503 must return an error (skipped by the queue)")
	}
}

func TestWaybackTimeoutDegradesGracefully(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	w := NewWaybackChecker(WithCDXEndpoint(srv.URL), WithWaybackTimeout(30*time.Millisecond))
	if _, err := w.Check(context.Background(), "example.com"); err == nil {
		t.Fatal("expected timeout error")
	}

	// Through the queue: the failure must skip enrichment, not fail the job.
	q := NewWaybackQueue(w)
	defer q.Close()
	var applied atomic.Bool
	err := q.Enqueue(context.Background(), "example.com", func(ctx context.Context, res WaybackResult) {
		applied.Store(true)
	})
	if err != nil {
		t.Fatalf("wayback timeout failed the job: %v", err)
	}
	if applied.Load() {
		t.Fatal("apply ran despite a failed CDX query")
	}
}

func TestWaybackQueueConcurrencyOneAndDelay(t *testing.T) {
	var active, maxActive, requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := active.Add(1)
		for {
			old := maxActive.Load()
			if cur <= old || maxActive.CompareAndSwap(old, cur) {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
		active.Add(-1)
		requests.Add(1)
		_ = json.NewEncoder(w).Encode([][]string{{"timestamp"}, {"20200101000000"}})
	}))
	defer srv.Close()

	var mu sync.Mutex
	var delays []time.Duration
	w := NewWaybackChecker(
		WithCDXEndpoint(srv.URL),
		WithWaybackSleeper(func(ctx context.Context, d time.Duration) error {
			mu.Lock()
			delays = append(delays, d)
			mu.Unlock()
			return ctx.Err()
		}),
	)
	q := NewWaybackQueue(w)
	defer q.Close()

	// Three concurrent producers; the single worker must serialize them.
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			root := fmt.Sprintf("site%d.com", i)
			if err := q.Enqueue(context.Background(), root, func(ctx context.Context, res WaybackResult) {}); err != nil {
				t.Errorf("Enqueue(%s): %v", root, err)
			}
		}(i)
	}
	wg.Wait()

	if maxActive.Load() != 1 {
		t.Fatalf("max concurrent CDX requests = %d, want 1", maxActive.Load())
	}
	if requests.Load() != 3 {
		t.Fatalf("requests = %d, want 3", requests.Load())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(delays) != 2 {
		t.Fatalf("inter-request sleeps = %d, want 2 (between 3 requests)", len(delays))
	}
	for _, d := range delays {
		if d != WaybackDelay {
			t.Fatalf("delay = %v, want %v", d, WaybackDelay)
		}
	}
}

func TestWaybackQueueCancellation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	w := NewWaybackChecker(WithCDXEndpoint(srv.URL))
	q := NewWaybackQueue(w)
	defer q.Close()

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	err := q.Enqueue(ctx, "example.com", nil)
	if err == nil {
		t.Fatal("canceled enqueue must return ctx error")
	}
	if time.Since(start) > 150*time.Millisecond {
		t.Fatal("canceled enqueue did not abort promptly")
	}
}

func TestWaybackEligible(t *testing.T) {
	cases := []struct {
		status models.LinkStatus
		avail  models.DomainAvailability
		want   bool
	}{
		{models.StatusDeadDomain, models.AvailAvailable, true},
		{models.StatusDeadDomain, models.AvailManualCheck, true},
		{models.StatusDeadDomain, models.AvailUnchecked, true},
		{models.StatusActive, models.AvailAvailable, true},
		{models.StatusActive, models.AvailUnchecked, false},
		{models.StatusActive, models.AvailTaken, false},
		{models.StatusBrokenPage, models.AvailUnchecked, false},
		{models.StatusBlockedWAF, models.AvailManualCheck, false},
		{models.StatusTimeout, models.AvailUnchecked, false},
	}
	for _, tc := range cases {
		if got := WaybackEligible(tc.status, tc.avail); got != tc.want {
			t.Errorf("WaybackEligible(%s, %s) = %v, want %v", tc.status, tc.avail, got, tc.want)
		}
	}
}
