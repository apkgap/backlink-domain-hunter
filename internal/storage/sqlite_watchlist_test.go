package storage

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func hasTable(t *testing.T, s *Store, table string) bool {
	t.Helper()
	var name string
	err := s.db.QueryRowContext(context.Background(),
		`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&name)
	return err == nil && name == table
}

func TestWatchlistRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "watchlist.db")
	ctx := context.Background()
	s, err := Open(path, WithFlushInterval(5*time.Millisecond))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { s.Close() })

	list, err := s.GetWatchlist(ctx)
	if err != nil {
		t.Fatalf("get empty: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("empty watchlist = %v, want none", list)
	}

	if err := s.AddToWatchlist(ctx, "example.com"); err != nil {
		t.Fatalf("add: %v", err)
	}
	if err := s.AddToWatchlist(ctx, "example.co.th"); err != nil {
		t.Fatalf("add: %v", err)
	}
	if err := s.AddToWatchlist(ctx, "example.com"); err != nil {
		t.Fatalf("re-add should be idempotent: %v", err)
	}

	list, err = s.GetWatchlist(ctx)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("watchlist = %v, want 2 unique domains", list)
	}

	if err := s.RemoveFromWatchlist(ctx, "example.com"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if err := s.RemoveFromWatchlist(ctx, "absent.com"); err != nil {
		t.Fatalf("remove absent should be a no-op: %v", err)
	}
	list, err = s.GetWatchlist(ctx)
	if err != nil {
		t.Fatalf("get after remove: %v", err)
	}
	if len(list) != 1 || list[0] != "example.co.th" {
		t.Fatalf("watchlist = %v, want [example.co.th]", list)
	}

	if err := s.AddToWatchlist(ctx, "   "); err == nil {
		t.Fatal("blank root domain was accepted")
	}
}

func TestWatchlistPersistsAcrossReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "watchlist.db")
	ctx := context.Background()
	s, err := Open(path, WithFlushInterval(5*time.Millisecond))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := s.AddToWatchlist(ctx, "persist.com"); err != nil {
		t.Fatalf("add: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := s.AddToWatchlist(ctx, "after-close.com"); !errors.Is(err, ErrClosed) {
		t.Fatalf("add after close = %v, want ErrClosed", err)
	}

	s2, err := Open(path, WithFlushInterval(5*time.Millisecond))
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	t.Cleanup(func() { s2.Close() })
	list, err := s2.GetWatchlist(ctx)
	if err != nil {
		t.Fatalf("get after reopen: %v", err)
	}
	if len(list) != 1 || list[0] != "persist.com" {
		t.Fatalf("persisted watchlist = %v, want [persist.com]", list)
	}
}

func TestOpenMigratesOldSchemaAddsWatchlist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	seedOldSchemaDB(t, path)
	ctx := context.Background()

	s, err := Open(path, WithFlushInterval(5*time.Millisecond))
	if err != nil {
		t.Fatalf("reopen old-schema db: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	if !hasTable(t, s, "watchlist") {
		t.Fatal("guarded migration did not create watchlist on an old-schema db")
	}
	if err := s.AddToWatchlist(ctx, "migrated.com"); err != nil {
		t.Fatalf("add after migration: %v", err)
	}
	list, err := s.GetWatchlist(ctx)
	if err != nil {
		t.Fatalf("get after migration: %v", err)
	}
	if len(list) != 1 || list[0] != "migrated.com" {
		t.Fatalf("migrated watchlist = %v, want [migrated.com]", list)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	s2, err := Open(path, WithFlushInterval(5*time.Millisecond))
	if err != nil {
		t.Fatalf("reopen migrated db (idempotent): %v", err)
	}
	t.Cleanup(func() { s2.Close() })
	list2, err := s2.GetWatchlist(ctx)
	if err != nil {
		t.Fatalf("get after second reopen: %v", err)
	}
	if len(list2) != 1 || list2[0] != "migrated.com" {
		t.Fatalf("watchlist after idempotent reopen = %v, want [migrated.com]", list2)
	}
}
