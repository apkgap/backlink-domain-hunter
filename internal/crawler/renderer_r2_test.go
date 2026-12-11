package crawler

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"backlink-domain-hunter/internal/models"
)

const scrollToOp = "eval:() => window.scrollTo(0, document.body.scrollHeight)"

func countScrollPasses(rec *opRecorder) int {
	n := 0
	for _, op := range rec.snapshot() {
		if op == scrollToOp {
			n++
		}
	}
	return n
}

func TestRendererAutoScrollStopsWhenStable(t *testing.T) {
	rec := &opRecorder{}
	session := &fakeBrowserSession{tabFactory: func() *fakeBrowserTab {
		tab := newFakeBrowserTab()
		tab.rec = rec
		tab.router.rec = rec
		tab.evalIntFn = func(js string) (int, error) { return 1000, nil }
		return tab
	}}
	m := newFakeManager(2, session)
	r := NewRodRenderer(m)
	r.sleep = func(ctx context.Context, d time.Duration) error { return ctx.Err() }
	if _, err := r.Render(context.Background(), "https://example.com/", models.ScanConfig{AutoScroll: true}); err != nil {
		t.Fatalf("Render: %v", err)
	}
	if got := countScrollPasses(rec); got != 2 {
		t.Fatalf("scroll passes = %d, want 2 (stop once scrollHeight is stable)", got)
	}
}

func TestRendererAutoScrollCapsAtFive(t *testing.T) {
	rec := &opRecorder{}
	var height atomic.Int32
	height.Store(1000)
	session := &fakeBrowserSession{tabFactory: func() *fakeBrowserTab {
		tab := newFakeBrowserTab()
		tab.rec = rec
		tab.router.rec = rec
		tab.evalIntFn = func(js string) (int, error) { return int(height.Add(1000)), nil }
		return tab
	}}
	m := newFakeManager(2, session)
	r := NewRodRenderer(m)
	r.sleep = func(ctx context.Context, d time.Duration) error { return ctx.Err() }
	if _, err := r.Render(context.Background(), "https://example.com/", models.ScanConfig{AutoScroll: true}); err != nil {
		t.Fatalf("Render: %v", err)
	}
	if got := countScrollPasses(rec); got != 5 {
		t.Fatalf("scroll passes = %d, want the cap of 5 for a never-stable page", got)
	}
}

func TestRendererAutoScrollWithinRenderDeadline(t *testing.T) {
	session := &fakeBrowserSession{tabFactory: func() *fakeBrowserTab {
		tab := newFakeBrowserTab()
		var h int
		tab.evalIntFn = func(js string) (int, error) { h += 1000; return h, nil }
		return tab
	}}
	m := newFakeManager(2, session)
	r := NewRodRenderer(m)
	r.totalTimeout = 100 * time.Millisecond
	start := time.Now()
	_, err := r.Render(context.Background(), "https://example.com/", models.ScanConfig{AutoScroll: true})
	if err == nil {
		t.Fatal("expected the render deadline to abort the scroll loop")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("scroll loop ran %v; the render deadline did not bound it", elapsed)
	}
	if got := len(m.sem); got != 0 {
		t.Fatalf("semaphore leaked after scroll deadline: %d held", got)
	}
}
