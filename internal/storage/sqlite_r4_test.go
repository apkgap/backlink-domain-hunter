package storage

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"backlink-domain-hunter/internal/models"
)

const oldOutboundLinksDDL = `CREATE TABLE outbound_links (
	id                  INTEGER PRIMARY KEY AUTOINCREMENT,
	job_id              INTEGER NOT NULL,
	scanned_at          TEXT NOT NULL,
	source_root_domain  TEXT NOT NULL,
	source_url          TEXT NOT NULL,
	target_host         TEXT NOT NULL,
	target_root_domain  TEXT NOT NULL,
	target_url          TEXT NOT NULL,
	final_url           TEXT NOT NULL DEFAULT '',
	anchor_text         TEXT NOT NULL DEFAULT '',
	placement           TEXT NOT NULL DEFAULT 'UNKNOWN',
	link_type           TEXT NOT NULL DEFAULT 'dofollow',
	rel                 TEXT NOT NULL DEFAULT '-',
	http_code           INTEGER NOT NULL DEFAULT 0,
	status              TEXT NOT NULL DEFAULT 'PENDING',
	domain_availability TEXT NOT NULL DEFAULT 'UNCHECKED',
	wayback_first_seen  TEXT NOT NULL DEFAULT '',
	wayback_snapshots   INTEGER NOT NULL DEFAULT 0,
	error_message       TEXT NOT NULL DEFAULT '',
	UNIQUE(job_id, source_url, target_url)
)`

const oldScanJobsDDL = `CREATE TABLE scan_jobs (
	id                INTEGER PRIMARY KEY AUTOINCREMENT,
	name              TEXT NOT NULL,
	status            TEXT NOT NULL DEFAULT 'PENDING',
	config_json       TEXT NOT NULL,
	pages_discovered  INTEGER NOT NULL DEFAULT 0,
	pages_scanned     INTEGER NOT NULL DEFAULT 0,
	total_outbound    INTEGER NOT NULL DEFAULT 0,
	broken_404_count  INTEGER NOT NULL DEFAULT 0,
	dead_domain_count INTEGER NOT NULL DEFAULT 0,
	available_count   INTEGER NOT NULL DEFAULT 0,
	created_at        TEXT NOT NULL,
	updated_at        TEXT NOT NULL
)`

func seedOldSchemaDB(t *testing.T, path string) {
	t.Helper()
	dsn := filepath.ToSlash(path) + "?_pragma=journal_mode(WAL)"
	db, err := sql.Open(driverName, dsn)
	if err != nil {
		t.Fatalf("open raw old db: %v", err)
	}
	defer db.Close()
	ctx := context.Background()
	for _, ddl := range []string{oldScanJobsDDL, oldOutboundLinksDDL} {
		if _, err := db.ExecContext(ctx, ddl); err != nil {
			t.Fatalf("create old schema: %v", err)
		}
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO scan_jobs (name, config_json, created_at, updated_at) VALUES ('old', '{}', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatalf("seed old job: %v", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO outbound_links (job_id, scanned_at, source_root_domain, source_url, target_host, target_root_domain, target_url, anchor_text, status, http_code) VALUES (1, '2026-01-01T00:00:00Z', 'seed.example.com', 'https://seed.example.com/p', 'old.example.com', 'example.com', 'https://old.example.com/x', 'old anchor', 'ACTIVE_200', 200)`); err != nil {
		t.Fatalf("seed old link: %v", err)
	}
}

func hasColumn(t *testing.T, s *Store, col string) bool {
	t.Helper()
	var name string
	err := s.db.QueryRowContext(context.Background(), `SELECT name FROM pragma_table_info('outbound_links') WHERE name = ?`, col).Scan(&name)
	return err == nil && name == col
}

func TestOpenMigratesOldSchemaAddsContextTextAndFlags(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	seedOldSchemaDB(t, path)
	ctx := context.Background()

	s, err := Open(path, WithFlushInterval(5*time.Millisecond))
	if err != nil {
		t.Fatalf("reopen old-schema db: %v", err)
	}
	if !hasColumn(t, s, "context_text") || !hasColumn(t, s, "flags") {
		t.Fatal("guarded migration did not add context_text/flags to an old-schema db")
	}

	page, err := s.QueryLinks(ctx, models.LinkFilter{JobID: 1, PageSize: 100})
	if err != nil {
		t.Fatalf("query old row after migration: %v", err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("old row lost: items = %d, want 1", len(page.Items))
	}
	old := page.Items[0]
	if old.AnchorText != "old anchor" || old.ContextText != "" || old.Flags != "" {
		t.Fatalf("old row = %+v, want preserved anchor and empty context_text/flags defaults", old)
	}

	if err := s.UpsertOutboundLinks(ctx, []models.OutboundLink{{
		JobID:            1,
		SourceRootDomain: "seed.example.com",
		SourceURL:        "https://seed.example.com/p",
		TargetHost:       "new.example.com",
		TargetRootDomain: "example.com",
		TargetURL:        "https://new.example.com/y",
		AnchorText:       "new anchor",
		Status:           models.StatusActive,
		HttpCode:         200,
		ContextText:      "surrounding paragraph text",
		Flags:            "parked,soft404",
	}}); err != nil {
		t.Fatalf("upsert with new columns: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	s2, err := Open(path, WithFlushInterval(5*time.Millisecond))
	if err != nil {
		t.Fatalf("second reopen (idempotent migration): %v", err)
	}
	t.Cleanup(func() { s2.Close() })
	if !hasColumn(t, s2, "context_text") || !hasColumn(t, s2, "flags") {
		t.Fatal("columns missing after idempotent reopen")
	}
	page2, err := s2.QueryLinks(ctx, models.LinkFilter{JobID: 1, PageSize: 100, SortBy: "scanned_at", SortDir: "asc"})
	if err != nil {
		t.Fatalf("query after reopen: %v", err)
	}
	var found bool
	for _, l := range page2.Items {
		if l.TargetURL == "https://new.example.com/y" {
			found = true
			if l.ContextText != "surrounding paragraph text" || l.Flags != "parked,soft404" {
				t.Fatalf("new columns did not round-trip: %+v", l)
			}
		}
	}
	if !found {
		t.Fatal("upserted row missing after reopen")
	}
}
