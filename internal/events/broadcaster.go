// Package events implements the throttled Go -> frontend event broadcaster
// (docs/02 §3 risk #9, docs/03 §2, docs/00 §3 M6, binding decision B22).
//
// The Wails runtime floods the Next.js UI if every crawler/checker update is
// emitted as its own event. Broadcaster coalesces scan:progress updates
// (latest wins, per job) and flushes them on a 250 ms ticker, i.e. at most
// 4 progress emits per second. The other contract events are low-frequency
// or terminal and are delivered synchronously:
//
//   - scan:log        important events only (error, sitemap found, browser ready)
//   - recheck:updated immediate, per finished recheck item
//   - scan:finished   terminal; flushes any coalesced progress first, then
//     emits synchronously so it can never be lost, even if Close follows
//     immediately (or is never called at all).
//
// Close performs a final synchronous flush of everything still coalesced, so
// no progress update is dropped on shutdown. The package is GUI-free: the
// emit function is injected (app.go later wraps runtime.EventsEmit) and the
// ticker is injectable so tests run offline and deterministically (B22).
package events

import (
	"sort"
	"sync"
	"time"

	"backlink-domain-hunter/internal/models"
)

// Contract event names (docs/03 §2). These strings are frozen; do not rename.
const (
	EventScanProgress   = "scan:progress"
	EventScanLog        = "scan:log"
	EventScanFinished   = "scan:finished"
	EventRecheckUpdated = "recheck:updated"
)

// DefaultInterval is the contract throttle: one flush every 250 ms, i.e. at
// most 4 progress emits per second (docs/02 risk #9).
const DefaultInterval = 250 * time.Millisecond

// EmitFunc delivers one event to the frontend. app.go supplies a wrapper
// around runtime.EventsEmit; tests supply a recorder. The function must not
// call back into the Broadcaster (Emit/Flush/Close) — it is invoked while the
// broadcaster lock is held during flushes.
type EmitFunc func(event string, payload any)

// Ticker is the time source driving throttled flushes. The default
// implementation wraps *time.Ticker; tests inject a manually driven ticker
// for determinism (B22).
type Ticker interface {
	// Chan returns the channel that receives one value per interval.
	Chan() <-chan time.Time
	// Stop releases the ticker. It must be safe to call more than once.
	Stop()
}

// TickerFactory creates the ticker for a Broadcaster. The interval argument
// is the configured flush interval (DefaultInterval unless overridden).
type TickerFactory func(interval time.Duration) Ticker

// Option customizes a Broadcaster at construction time.
type Option func(*options)

type options struct {
	interval      time.Duration
	tickerFactory TickerFactory
}

// WithInterval overrides the flush interval (default 250 ms). Values <= 0
// are ignored. Intended for tests that want a fast real ticker.
func WithInterval(d time.Duration) Option {
	return func(o *options) {
		if d > 0 {
			o.interval = d
		}
	}
}

// WithTickerFactory injects the ticker used by the flush loop, so tests can
// drive ticks manually instead of waiting on wall-clock time. A nil factory
// is ignored.
func WithTickerFactory(f TickerFactory) Option {
	return func(o *options) {
		if f != nil {
			o.tickerFactory = f
		}
	}
}

// realTicker adapts *time.Ticker to the Ticker interface.
type realTicker struct{ t *time.Ticker }

func (r *realTicker) Chan() <-chan time.Time { return r.t.C }
func (r *realTicker) Stop()                  { r.t.Stop() }

func defaultTickerFactory(interval time.Duration) Ticker {
	return &realTicker{t: time.NewTicker(interval)}
}

// Broadcaster aggregates scan:progress updates and emits them at most once
// per interval (4/second by default). It is safe for concurrent use by many
// crawler/checker goroutines. Create it with NewBroadcaster and stop it with
// Close; a Broadcaster must not be copied after creation.
type Broadcaster struct {
	emit   EmitFunc
	ticker Ticker

	mu       sync.Mutex
	progress map[int64]models.ProgressPayload // latest payload per job (coalesced)
	closed   bool

	quit chan struct{}
	done chan struct{}
}

// NewBroadcaster starts a broadcaster that delivers events through emit.
// A nil emit is replaced by a no-op so a misconfigured broadcaster can never
// panic the pipeline. The flush loop runs until Close.
func NewBroadcaster(emit EmitFunc, opts ...Option) *Broadcaster {
	o := options{
		interval:      DefaultInterval,
		tickerFactory: defaultTickerFactory,
	}
	for _, fn := range opts {
		fn(&o)
	}
	if emit == nil {
		emit = func(string, any) {}
	}
	b := &Broadcaster{
		emit:     emit,
		ticker:   o.tickerFactory(o.interval),
		progress: make(map[int64]models.ProgressPayload),
		quit:     make(chan struct{}),
		done:     make(chan struct{}),
	}
	go b.loop()
	return b
}

// Emit routes one event per the contract (docs/03 §2):
//
//   - scan:progress with a models.ProgressPayload (value or pointer) is
//     coalesced: only the latest payload per JobID survives until the next
//     tick or flush. A payload of any other type is emitted immediately.
//   - scan:finished first flushes coalesced progress (so final stats arrive
//     before the finished signal), then emits synchronously — it is never
//     buffered and therefore never lost.
//   - scan:log, recheck:updated and any other event name are emitted
//     synchronously; the contract marks them low-frequency/immediate.
//
// After Close, Emit is a no-op: call Emit(finished) before Close.
func (b *Broadcaster) Emit(event string, payload any) {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	switch event {
	case EventScanProgress:
		switch p := payload.(type) {
		case models.ProgressPayload:
			b.progress[p.JobID] = p
			b.mu.Unlock()
			return
		case *models.ProgressPayload:
			if p != nil {
				b.progress[p.JobID] = *p
			}
			b.mu.Unlock()
			return
		default:
			// Non-contract payload: nothing to coalesce by job; deliver as-is.
			b.mu.Unlock()
			b.emit(event, payload)
			return
		}
	case EventScanFinished:
		b.flushLocked()
		b.mu.Unlock()
		b.emit(event, payload)
		return
	default:
		b.mu.Unlock()
		b.emit(event, payload)
		return
	}
}

// Flush synchronously emits every coalesced progress update (latest per
// job). The ticker calls it every interval; Close calls it one final time.
// It is also safe for app.go to call on pause/stop paths.
func (b *Broadcaster) Flush() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.flushLocked()
}

// flushLocked emits the coalesced progress payloads in ascending JobID
// order (deterministic for tests) and clears the buffer. b.mu must be held.
func (b *Broadcaster) flushLocked() {
	if len(b.progress) == 0 {
		return
	}
	ids := make([]int64, 0, len(b.progress))
	for id := range b.progress {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		b.emit(EventScanProgress, b.progress[id])
	}
	clear(b.progress)
}

// Close stops the flush loop and performs a final synchronous flush so no
// coalesced progress update is lost. It is safe to call more than once and
// blocks until the loop goroutine has exited. Events emitted after Close
// are dropped; emit scan:finished before closing.
func (b *Broadcaster) Close() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		<-b.done
		return
	}
	b.closed = true
	close(b.quit)
	b.flushLocked() // final flush: nothing coalesced is lost on shutdown
	b.mu.Unlock()
	b.ticker.Stop()
	<-b.done
}

// loop flushes on every tick until quit is closed. Close guarantees the
// final flush under the same lock, so a tick racing with Close can never
// double-emit: whichever flush runs second finds an empty buffer.
func (b *Broadcaster) loop() {
	defer close(b.done)
	for {
		select {
		case <-b.quit:
			return
		case <-b.ticker.Chan():
			b.Flush()
		}
	}
}
