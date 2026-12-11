package checker

// wayback.go — Wayback Machine CDX enrichment (docs/04 §2.7, docs/00 B13).
//
//   - Separate queue, concurrency 1, 1500 ms delay between requests, 12 s
//     timeout per request.
//   - Only AVAILABLE / DEAD_DOMAIN items are eligible (docs/02 Stage 4).
//   - WaybackSnapshots counts distinct MONTHS with snapshots (0–100), not
//     raw snapshots: the CDX query uses collapse=timestamp:6&limit=100 and
//     the result is deduplicated by YYYYMM again defensively (B13).
//   - Graceful degradation: a failed/timed-out CDX query skips the enrichment
//     and never fails the job.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"backlink-domain-hunter/internal/models"
)

const (
	// DefaultCDXEndpoint is the Wayback CDX search API.
	DefaultCDXEndpoint = "https://web.archive.org/cdx/search/cdx"
	// WaybackDelay is the gap between consecutive CDX requests.
	WaybackDelay = 1500 * time.Millisecond
	// WaybackTimeout is the per-request timeout.
	WaybackTimeout = 12 * time.Second
	// WaybackConcurrency is fixed at 1 (docs/04 §2.7).
	WaybackConcurrency = 1
	// maxWaybackMonths caps WaybackSnapshots at 100 (B13).
	maxWaybackMonths = 100
	// cdxBodyLimit bounds the CDX response read (limit=100 rows is tiny).
	cdxBodyLimit = 1 << 20
)

// WaybackResult is the enrichment outcome for one root domain.
type WaybackResult struct {
	FirstSeen string // YYYY-MM-DD of the first snapshot, or "" when none
	Months    int    // distinct months with snapshots, 0–100 (B13)
}

// WaybackChecker queries the CDX API. Construct with NewWaybackChecker.
type WaybackChecker struct {
	endpoint string
	client   *http.Client
	delay    time.Duration
	sleep    func(ctx context.Context, d time.Duration) error
}

// WaybackOption customizes a WaybackChecker (B22: everything injectable).
type WaybackOption func(*WaybackChecker)

// WithCDXEndpoint overrides the CDX base URL.
func WithCDXEndpoint(endpoint string) WaybackOption {
	return func(w *WaybackChecker) {
		if endpoint != "" {
			w.endpoint = strings.TrimRight(endpoint, "/")
		}
	}
}

// WithWaybackHTTPClient injects the HTTP client (default timeout 12 s).
func WithWaybackHTTPClient(c *http.Client) WaybackOption {
	return func(w *WaybackChecker) {
		if c != nil {
			w.client = c
		}
	}
}

// WithWaybackTimeout overrides the 12 s per-request timeout.
func WithWaybackTimeout(d time.Duration) WaybackOption {
	return func(w *WaybackChecker) {
		if d > 0 {
			w.client.Timeout = d
		}
	}
}

// WithWaybackDelay overrides the 1500 ms inter-request delay.
func WithWaybackDelay(d time.Duration) WaybackOption {
	return func(w *WaybackChecker) {
		if d >= 0 {
			w.delay = d
		}
	}
}

// WithWaybackSleeper injects the ctx-aware sleeper used between requests.
func WithWaybackSleeper(fn func(ctx context.Context, d time.Duration) error) WaybackOption {
	return func(w *WaybackChecker) {
		if fn != nil {
			w.sleep = fn
		}
	}
}

// NewWaybackChecker builds a checker with the spec defaults.
func NewWaybackChecker(opts ...WaybackOption) *WaybackChecker {
	w := &WaybackChecker{
		endpoint: DefaultCDXEndpoint,
		client:   &http.Client{Timeout: WaybackTimeout},
		delay:    WaybackDelay,
		sleep:    ctxSleep,
	}
	for _, fn := range opts {
		fn(w)
	}
	return w
}

// WaybackEligible reports whether an item may enter the Wayback queue:
// only AVAILABLE domains or DEAD_DOMAIN links (docs/02 Stage 4).
func WaybackEligible(status models.LinkStatus, avail models.DomainAvailability) bool {
	return avail == models.AvailAvailable || status == models.StatusDeadDomain
}

// Check queries the CDX API for rootDomain. An error means "skip enrichment"
// (graceful degradation); a domain with no archives returns a zero result
// and nil error.
func (w *WaybackChecker) Check(ctx context.Context, rootDomain string) (WaybackResult, error) {
	u := fmt.Sprintf("%s?url=%s&matchType=domain&output=json&fl=timestamp&collapse=timestamp:6&limit=100",
		w.endpoint, url.QueryEscape(rootDomain))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return WaybackResult{}, fmt.Errorf("wayback: build request: %w", err)
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := w.client.Do(req)
	if err != nil {
		return WaybackResult{}, fmt.Errorf("wayback: query: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return WaybackResult{}, fmt.Errorf("wayback: CDX status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, cdxBodyLimit))
	if err != nil {
		return WaybackResult{}, fmt.Errorf("wayback: read body: %w", err)
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return WaybackResult{}, nil // never archived
	}
	var rows [][]string
	if err := json.Unmarshal(body, &rows); err != nil {
		return WaybackResult{}, fmt.Errorf("wayback: decode CDX json: %w", err)
	}

	months := make(map[string]struct{})
	firstSeen := ""
	for i, row := range rows {
		if len(row) == 0 {
			continue
		}
		ts := strings.TrimSpace(row[0])
		if i == 0 && ts == "timestamp" {
			continue // header row
		}
		if len(ts) < 8 {
			continue
		}
		if firstSeen == "" {
			if t, perr := time.Parse("20060102", ts[:8]); perr == nil {
				firstSeen = t.Format("2006-01-02")
			}
		}
		months[ts[:6]] = struct{}{} // YYYYMM; collapse already dedups, belt & braces
	}
	n := len(months)
	if n > maxWaybackMonths {
		n = maxWaybackMonths
	}
	return WaybackResult{FirstSeen: firstSeen, Months: n}, nil
}

// waybackJob is one queued enrichment. apply runs on the single worker
// goroutine after a successful CDX query; done closes when the job finishes.
type waybackJob struct {
	ctx   context.Context
	root  string
	apply func(context.Context, WaybackResult)
	done  chan struct{}
}

// WaybackQueue is the separate single-concurrency enrichment queue. Enqueue
// blocks until the job has been processed (or ctx is canceled), so callers
// can rely on results being persisted before they proceed. A failed query
// skips apply and returns nil: enrichment never fails the job.
type WaybackQueue struct {
	checker   *WaybackChecker
	jobs      chan *waybackJob
	done      chan struct{}
	quit      chan struct{}
	closeOnce sync.Once
	ctx       context.Context
	cancel    context.CancelFunc

	mu     sync.Mutex
	closed bool
}

// NewWaybackQueue starts the single worker goroutine. Call Close when done.
func NewWaybackQueue(c *WaybackChecker) *WaybackQueue {
	ctx, cancel := context.WithCancel(context.Background())
	q := &WaybackQueue{
		checker: c,
		jobs:    make(chan *waybackJob, 256),
		done:    make(chan struct{}),
		quit:    make(chan struct{}),
		ctx:     ctx,
		cancel:  cancel,
	}
	go q.run()
	return q
}

func (q *WaybackQueue) run() {
	defer close(q.done)
	first := true
	for {
		select {
		case <-q.quit:
			return
		case j := <-q.jobs:
			q.process(j, &first)
		}
	}
}

func (q *WaybackQueue) process(j *waybackJob, first *bool) {
	defer close(j.done)
	ctx, cancel := context.WithCancel(j.ctx)
	defer cancel()
	stop := context.AfterFunc(q.ctx, cancel)
	defer stop()
	if ctx.Err() != nil {
		return
	}
	if !*first {
		if err := q.checker.sleep(ctx, q.checker.delay); err != nil {
			return
		}
	}
	*first = false
	res, err := q.checker.Check(ctx, j.root)
	if err != nil {
		slog.WarnContext(ctx, "checker: wayback CDX query skipped", "root", j.root, "error", err)
		return
	}
	if j.apply != nil {
		j.apply(ctx, res)
	}
}

// Enqueue submits rootDomain for enrichment and waits for it to complete.
// apply (optional) receives the result on the worker goroutine. Returns
// ctx.Err() on cancellation; a failed CDX query is not an error.
func (q *WaybackQueue) Enqueue(ctx context.Context, rootDomain string, apply func(context.Context, WaybackResult)) error {
	q.mu.Lock()
	closed := q.closed
	q.mu.Unlock()
	if closed {
		return errors.New("checker: wayback queue is closed")
	}
	j := &waybackJob{ctx: ctx, root: rootDomain, apply: apply, done: make(chan struct{})}
	select {
	case q.jobs <- j:
	case <-ctx.Done():
		return ctx.Err()
	case <-q.quit:
		return errors.New("checker: wayback queue is closed")
	}
	select {
	case <-j.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-q.quit:
		return errors.New("checker: wayback queue is closed")
	}
}

// Close stops the worker after draining queued jobs. Safe to call once;
// subsequent Enqueue calls return an error.
func (q *WaybackQueue) Close() {
	q.closeOnce.Do(func() {
		q.mu.Lock()
		q.closed = true
		q.mu.Unlock()
		q.cancel()
		close(q.quit)
	})
	<-q.done
}
