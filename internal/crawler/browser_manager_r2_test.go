package crawler

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func hangingControlURL(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	var mu sync.Mutex
	var conns []net.Conn
	t.Cleanup(func() {
		ln.Close()
		mu.Lock()
		for _, c := range conns {
			c.Close()
		}
		mu.Unlock()
	})
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
			go func(c net.Conn) { _, _ = io.Copy(io.Discard, c) }(c)
		}
	}()
	return "ws://" + ln.Addr().String() + "/devtools/browser/hang"
}

func TestConnectRodCappedByContextAndKillsLauncher(t *testing.T) {
	controlURL := hangingControlURL(t)
	var killed atomic.Int32
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	b, err := connectRod(ctx, controlURL, func() { killed.Add(1) })
	if err == nil {
		t.Fatal("expected Connect to fail on a hanging devtools endpoint")
	}
	if b != nil {
		t.Fatal("expected a nil browser on failure")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("Connect ignored the ctx deadline and hung %v", elapsed)
	}
	if killed.Load() == 0 {
		t.Fatal("the launcher tracked before Connect was not killed when Connect hung past the deadline")
	}
}

func TestConnectRodCancelledContextKills(t *testing.T) {
	controlURL := hangingControlURL(t)
	var killed atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	b, err := connectRod(ctx, controlURL, func() { killed.Add(1) })
	if err == nil {
		t.Fatal("expected an error on a pre-cancelled ctx")
	}
	if b != nil {
		t.Fatal("expected a nil browser on a pre-cancelled ctx")
	}
	if killed.Load() == 0 {
		t.Fatal("the launcher was not killed on a cancelled ctx (Shutdown path)")
	}
}

func TestAcquireTabHonorsCallerDeadlineDuringHungLaunch(t *testing.T) {
	m := NewBrowserManager(2)
	m.lookPath = func() (string, bool) { return `C:\fake\chrome.exe`, true }
	release := make(chan struct{})
	m.launch = func(ctx context.Context, bin string) (browserSession, error) {
		select {
		case <-release:
			return &fakeBrowserSession{}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := m.acquireTab(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("acquireTab = %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("a hung launch defeated the render deadline: acquireTab took %v", elapsed)
	}
	if got := len(m.sem); got != 0 {
		t.Fatalf("semaphore leaked after the deadline: %d held", got)
	}
	close(release)
	m.Shutdown()
}
