package events

import (
	"sync"
	"testing"
	"time"

	"backlink-domain-hunter/internal/models"
)

// ---------------------------------------------------------------------------
// Offline test doubles (B22: injectable emit + ticker, no Wails runtime)
// ---------------------------------------------------------------------------

type recordedEmit struct {
	event   string
	payload any
}

// recorder is a concurrency-safe EmitFunc double.
type recorder struct {
	mu    sync.Mutex
	emits []recordedEmit
}

func (r *recorder) emit(event string, payload any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.emits = append(r.emits, recordedEmit{event: event, payload: payload})
}

func (r *recorder) snapshot() []recordedEmit {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]recordedEmit, len(r.emits))
	copy(out, r.emits)
	return out
}

func (r *recorder) count(event string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, e := range r.emits {
		if e.event == event {
			n++
		}
	}
	return n
}

// manualTicker is a deterministic Ticker: the test decides exactly when a
// tick happens. Tick blocks until the broadcaster loop receives it.
type manualTicker struct {
	ch      chan time.Time
	mu      sync.Mutex
	stopped bool
}

func newManualTicker() *manualTicker {
	return &manualTicker{ch: make(chan time.Time)}
}

func (m *manualTicker) Chan() <-chan time.Time { return m.ch }

func (m *manualTicker) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stopped = true
}

func (m *manualTicker) Tick() { m.ch <- time.Now() }

// waitForEmits polls until at least want emits were recorded. The deadline
// only guards against a broken implementation; a correct one delivers in
// microseconds, so this never flakes.
func waitForEmits(t *testing.T, r *recorder, want int) []recordedEmit {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		emits := r.snapshot()
		if len(emits) >= want {
			return emits
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %d emits, got %d", want, len(emits))
		}
		time.Sleep(200 * time.Microsecond)
	}
}

func progress(jobID int64, scanned int) models.ProgressPayload {
	return models.ProgressPayload{
		JobID:        jobID,
		Status:       models.JobRunning,
		Stage:        "CRAWLING",
		PagesScanned: scanned,
	}
}

// ---------------------------------------------------------------------------
// Contract event names
// ---------------------------------------------------------------------------

func TestEventNamesMatchContract(t *testing.T) {
	cases := map[string]string{
		EventScanProgress:   "scan:progress",
		EventScanLog:        "scan:log",
		EventScanFinished:   "scan:finished",
		EventRecheckUpdated: "recheck:updated",
	}
	for got, want := range cases {
		if got != want {
			t.Errorf("event constant = %q, want %q (docs/03 §2 frozen names)", got, want)
		}
	}
	if DefaultInterval != 250*time.Millisecond {
		t.Errorf("DefaultInterval = %v, want 250ms (docs/02 risk #9)", DefaultInterval)
	}
}

// ---------------------------------------------------------------------------
// Throttle: 1,000 updates within one simulated second -> <= 4 progress emits
// ---------------------------------------------------------------------------

// TestThrottle1000UpdatesPerSecond drives an injected manual ticker through
// exactly four ticks (one simulated second at the contract 250 ms interval)
// while 1,000 progress updates are fired. It proves:
//   - at most 4 progress emits per second (here: exactly 4, one per tick),
//   - coalescing with latest-wins (each flush carries the newest payload),
//   - the final update + scan:finished survive Close (final flush).
func TestThrottle1000UpdatesPerSecond(t *testing.T) {
	rec := &recorder{}
	tick := newManualTicker()
	b := NewBroadcaster(rec.emit, WithTickerFactory(func(time.Duration) Ticker { return tick }))
	defer b.Close()

	const jobID int64 = 7
	sent := 0
	for round := 0; round < 4; round++ { // 4 ticks = 1 second at 250 ms
		for i := 0; i < 250; i++ {
			sent++
			b.Emit(EventScanProgress, progress(jobID, sent))
		}
		tick.Tick()
		emits := waitForEmits(t, rec, round+1)
		if len(emits) != round+1 {
			t.Fatalf("after tick %d: got %d emits, want exactly %d (throttle violated)", round+1, len(emits), round+1)
		}
		p, ok := emits[round].payload.(models.ProgressPayload)
		if !ok {
			t.Fatalf("emit %d payload type %T, want models.ProgressPayload", round, emits[round].payload)
		}
		if emits[round].event != EventScanProgress {
			t.Fatalf("emit %d event = %q, want %q", round, emits[round].event, EventScanProgress)
		}
		if p.PagesScanned != sent {
			t.Errorf("flush %d carried PagesScanned=%d, want latest %d (latest-wins coalescing)", round, p.PagesScanned, sent)
		}
	}
	if sent != 1000 {
		t.Fatalf("test setup: sent %d updates, want 1000", sent)
	}
	if got := rec.count(EventScanProgress); got > 4 {
		t.Errorf("1000 updates in one simulated second produced %d progress emits, want <= 4", got)
	}

	// A tick with no pending updates must not emit anything.
	tick.Tick()
	time.Sleep(5 * time.Millisecond)
	if got := len(rec.snapshot()); got != 4 {
		t.Errorf("empty tick emitted events: got %d total, want 4", got)
	}

	// Final update + terminal event + Close: nothing may be lost.
	b.Emit(EventScanProgress, models.ProgressPayload{JobID: jobID, Status: models.JobCompleted, Stage: "DONE", PagesScanned: 1001})
	b.Emit(EventScanFinished, models.ProgressPayload{JobID: jobID, Status: models.JobCompleted, Stage: "DONE", PagesScanned: 1001})
	b.Close()

	emits := rec.snapshot()
	if len(emits) != 6 {
		t.Fatalf("total emits = %d, want 6 (4 throttled + final progress + finished)", len(emits))
	}
	finalProgress, ok := emits[4].payload.(models.ProgressPayload)
	if !ok || emits[4].event != EventScanProgress || finalProgress.PagesScanned != 1001 {
		t.Errorf("emit 4 = %+v, want final progress flush with PagesScanned=1001", emits[4])
	}
	finished, ok := emits[5].payload.(models.ProgressPayload)
	if !ok || emits[5].event != EventScanFinished || finished.Status != models.JobCompleted {
		t.Errorf("emit 5 = %+v, want scan:finished with COMPLETED", emits[5])
	}

	// After Close nothing is emitted anymore.
	b.Emit(EventScanProgress, progress(jobID, 9999))
	if got := len(rec.snapshot()); got != 6 {
		t.Errorf("Emit after Close delivered events: got %d total, want 6", got)
	}
}

// TestCoalesce1000UpdatesNoTick fires 1,000 updates with no tick at all:
// nothing may be emitted until the final flush on Close, which must carry
// the very last payload (latest wins).
func TestCoalesce1000UpdatesNoTick(t *testing.T) {
	rec := &recorder{}
	tick := newManualTicker()
	b := NewBroadcaster(rec.emit, WithTickerFactory(func(time.Duration) Ticker { return tick }))

	for i := 1; i <= 1000; i++ {
		b.Emit(EventScanProgress, progress(1, i))
	}
	if got := len(rec.snapshot()); got != 0 {
		t.Fatalf("emits before any tick/flush = %d, want 0 (updates must be coalesced)", got)
	}
	b.Close()
	emits := rec.snapshot()
	if len(emits) != 1 {
		t.Fatalf("emits after Close = %d, want exactly 1 final flush", len(emits))
	}
	p := emits[0].payload.(models.ProgressPayload)
	if emits[0].event != EventScanProgress || p.PagesScanned != 1000 {
		t.Errorf("final flush = %+v, want latest payload PagesScanned=1000", emits[0])
	}
}

// TestFinishedNeverLostOnClose verifies the terminal event is delivered even
// when Close follows immediately, and that coalesced progress is flushed
// before it.
func TestFinishedNeverLostOnClose(t *testing.T) {
	rec := &recorder{}
	tick := newManualTicker()
	b := NewBroadcaster(rec.emit, WithTickerFactory(func(time.Duration) Ticker { return tick }))

	for i := 1; i <= 500; i++ {
		b.Emit(EventScanProgress, progress(3, i))
	}
	finishedPayload := models.ProgressPayload{JobID: 3, Status: models.JobStopped, Stage: "DONE", PagesScanned: 500}
	b.Emit(EventScanFinished, finishedPayload)
	b.Close()

	emits := rec.snapshot()
	if len(emits) != 2 {
		t.Fatalf("emits = %d, want 2 (final progress flush + finished)", len(emits))
	}
	if emits[0].event != EventScanProgress || emits[0].payload.(models.ProgressPayload).PagesScanned != 500 {
		t.Errorf("emit 0 = %+v, want final progress (500) before finished", emits[0])
	}
	if emits[1].event != EventScanFinished || emits[1].payload.(models.ProgressPayload).Status != models.JobStopped {
		t.Errorf("emit 1 = %+v, want scan:finished STOPPED", emits[1])
	}
	if got := rec.count(EventScanFinished); got != 1 {
		t.Errorf("scan:finished emitted %d times, want exactly 1", got)
	}
}

// TestFinishedDeliveredWithoutClose proves scan:finished is synchronous: it
// reaches the frontend even if the broadcaster is never ticked or closed.
func TestFinishedDeliveredWithoutClose(t *testing.T) {
	rec := &recorder{}
	tick := newManualTicker()
	b := NewBroadcaster(rec.emit, WithTickerFactory(func(time.Duration) Ticker { return tick }))
	defer b.Close()

	b.Emit(EventScanFinished, models.ProgressPayload{JobID: 9, Status: models.JobCompleted, Stage: "DONE"})
	emits := waitForEmits(t, rec, 1)
	if emits[0].event != EventScanFinished {
		t.Fatalf("event = %q, want scan:finished without any tick", emits[0].event)
	}
	b.Close()
	if got := rec.count(EventScanFinished); got != 1 {
		t.Errorf("scan:finished emitted %d times after Close, want 1 (no duplicate)", got)
	}
}

// TestLogAndRecheckImmediate verifies the low-frequency contract events are
// delivered synchronously with their exact payload types/fields.
func TestLogAndRecheckImmediate(t *testing.T) {
	rec := &recorder{}
	tick := newManualTicker()
	b := NewBroadcaster(rec.emit, WithTickerFactory(func(time.Duration) Ticker { return tick }))
	defer b.Close()

	log := models.LogPayload{Level: "error", Time: "2026-12-11T10:00:00Z", Message: "sitemap not found"}
	recheck := models.RecheckUpdatedPayload{
		LinkID:             42, // contract field is linkId, not id (B29)
		Status:             models.StatusActive,
		DomainAvailability: models.AvailTaken,
		HttpCode:           200,
		WaybackFirstSeen:   "2018-04-12",
	}
	b.Emit(EventScanLog, log)
	b.Emit(EventRecheckUpdated, recheck)

	emits := waitForEmits(t, rec, 2)
	if emits[0].event != EventScanLog || emits[0].payload.(models.LogPayload) != log {
		t.Errorf("emit 0 = %+v, want scan:log with exact payload", emits[0])
	}
	if emits[1].event != EventRecheckUpdated || emits[1].payload.(models.RecheckUpdatedPayload) != recheck {
		t.Errorf("emit 1 = %+v, want recheck:updated with exact payload", emits[1])
	}
}

// TestPerJobCoalescing verifies latest-wins is per job: concurrent jobs never
// overwrite each other's progress.
func TestPerJobCoalescing(t *testing.T) {
	rec := &recorder{}
	tick := newManualTicker()
	b := NewBroadcaster(rec.emit, WithTickerFactory(func(time.Duration) Ticker { return tick }))
	defer b.Close()

	b.Emit(EventScanProgress, progress(2, 10))
	b.Emit(EventScanProgress, progress(1, 20))
	b.Emit(EventScanProgress, progress(2, 11))
	b.Emit(EventScanProgress, progress(1, 21))
	tick.Tick()

	emits := waitForEmits(t, rec, 2)
	if len(emits) != 2 {
		t.Fatalf("emits = %d, want 2 (one per job)", len(emits))
	}
	// Deterministic ascending JobID order.
	p0 := emits[0].payload.(models.ProgressPayload)
	p1 := emits[1].payload.(models.ProgressPayload)
	if p0.JobID != 1 || p0.PagesScanned != 21 {
		t.Errorf("emit 0 = %+v, want job 1 latest (21)", p0)
	}
	if p1.JobID != 2 || p1.PagesScanned != 11 {
		t.Errorf("emit 1 = %+v, want job 2 latest (11)", p1)
	}
}

// TestPointerProgressPayload verifies *models.ProgressPayload is coalesced
// exactly like the value form.
func TestPointerProgressPayload(t *testing.T) {
	rec := &recorder{}
	tick := newManualTicker()
	b := NewBroadcaster(rec.emit, WithTickerFactory(func(time.Duration) Ticker { return tick }))

	p := progress(5, 77)
	b.Emit(EventScanProgress, &p)
	b.Close()
	emits := rec.snapshot()
	if len(emits) != 1 {
		t.Fatalf("emits = %d, want 1", len(emits))
	}
	got, ok := emits[0].payload.(models.ProgressPayload)
	if !ok || got.PagesScanned != 77 {
		t.Errorf("payload = %+v, want dereferenced ProgressPayload(77)", emits[0].payload)
	}
}

// TestCloseIdempotentAndLoopExits verifies repeated Close is safe and the
// flush goroutine terminates (no goroutine leak).
func TestCloseIdempotentAndLoopExits(t *testing.T) {
	rec := &recorder{}
	tick := newManualTicker()
	b := NewBroadcaster(rec.emit, WithTickerFactory(func(time.Duration) Ticker { return tick }))

	b.Close()
	b.Close()
	b.Close()
	select {
	case <-b.done:
	default:
		t.Fatal("flush loop goroutine did not exit after Close")
	}
	tick.mu.Lock()
	stopped := tick.stopped
	tick.mu.Unlock()
	if !stopped {
		t.Error("ticker.Stop was not called by Close")
	}
}

// TestRealTickerBurstFinalFlush uses the real default 250 ms ticker: a burst
// of 1,000 updates (far shorter than one interval) must produce at most 4
// progress emits, and Close's final flush must carry the last payload.
func TestRealTickerBurstFinalFlush(t *testing.T) {
	rec := &recorder{}
	b := NewBroadcaster(rec.emit) // real time.Ticker at DefaultInterval
	for i := 1; i <= 1000; i++ {
		b.Emit(EventScanProgress, progress(1, i))
	}
	b.Close()

	emits := rec.snapshot()
	if len(emits) == 0 || len(emits) > 4 {
		t.Fatalf("1000-update burst produced %d emits, want 1..4 (250 ms throttle)", len(emits))
	}
	last := emits[len(emits)-1].payload.(models.ProgressPayload)
	if last.PagesScanned != 1000 {
		t.Errorf("final flush PagesScanned = %d, want 1000 (latest wins)", last.PagesScanned)
	}
	for _, e := range emits {
		if e.event != EventScanProgress {
			t.Errorf("unexpected event %q during progress burst", e.event)
		}
	}
}

// TestWithIntervalFastTicker proves the interval option drives the real
// ticker: with a fast injected interval, coalesced updates are flushed
// without Close, and the newest payload eventually arrives.
func TestWithIntervalFastTicker(t *testing.T) {
	rec := &recorder{}
	b := NewBroadcaster(rec.emit, WithInterval(2*time.Millisecond))
	defer b.Close()

	for i := 1; i <= 100; i++ {
		b.Emit(EventScanProgress, progress(1, i))
	}
	// Wait until a ticker-driven flush delivered the latest payload.
	deadline := time.Now().Add(2 * time.Second)
	for {
		emits := rec.snapshot()
		if len(emits) > 0 {
			last := emits[len(emits)-1].payload.(models.ProgressPayload)
			if last.PagesScanned == 100 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("fast ticker never flushed latest payload; emits=%d", len(rec.snapshot()))
		}
		time.Sleep(time.Millisecond)
	}
	if got := rec.count(EventScanProgress); got > 100 {
		t.Errorf("emits = %d for 100 updates, coalescing broken", got)
	}
}

// TestFlushManual verifies the exported Flush delivers coalesced progress
// synchronously (used by app.go on pause/stop paths).
func TestFlushManual(t *testing.T) {
	rec := &recorder{}
	tick := newManualTicker()
	b := NewBroadcaster(rec.emit, WithTickerFactory(func(time.Duration) Ticker { return tick }))
	defer b.Close()

	b.Emit(EventScanProgress, progress(1, 5))
	b.Flush()
	emits := rec.snapshot()
	if len(emits) != 1 || emits[0].payload.(models.ProgressPayload).PagesScanned != 5 {
		t.Fatalf("Flush emitted %+v, want one progress(5)", emits)
	}
	b.Flush() // empty buffer: no duplicate emit
	if got := len(rec.snapshot()); got != 1 {
		t.Errorf("second Flush emitted again: total %d, want 1", got)
	}
}
