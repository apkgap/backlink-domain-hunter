package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"backlink-domain-hunter/internal/models"
)

// testClock is an injectable, advanceable clock so TTL and name-synthesis
// tests are deterministic and offline.
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func (c *testClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = t
}

// newTestStore opens a store on a fresh temp-dir database (never the real user
// config dir). The flush interval is shortened so tests run fast; individual
// tests override it when they exercise the flush triggers themselves.
func newTestStore(t *testing.T, opts ...Option) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test_data.db")
	base := []Option{WithFlushInterval(5 * time.Millisecond)}
	s, err := Open(path, append(base, opts...)...)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return s
}

func mustCreateJob(t *testing.T, s *Store, seeds ...string) int64 {
	t.Helper()
	if len(seeds) == 0 {
		seeds = []string{"https://seed.example.com/"}
	}
	id, err := s.CreateJob(context.Background(), models.ScanConfig{
		SeedURLs: seeds,
		Mode:     models.CrawlModeFast,
	})
	if err != nil {
		t.Fatalf("CreateJob: %v", err)
	}
	return id
}

func TestOpenIdempotentAndSchema(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "idempotent.db")

	s1, err := Open(path)
	if err != nil {
		t.Fatalf("first Open: %v", err)
	}

	// All four contract tables exist with the exact frozen names (B1).
	wantTables := map[string]bool{
		"scan_jobs":          false,
		"crawl_queue":        false,
		"outbound_links":     false,
		"domain_intel_cache": false,
	}
	rows, err := s1.db.QueryContext(context.Background(),
		`SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		t.Fatalf("query sqlite_master: %v", err)
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan table name: %v", err)
		}
		if _, ok := wantTables[name]; ok {
			wantTables[name] = true
		}
		// Tables the docs explicitly say must NOT exist (D1/D2).
		switch name {
		case "domain_intel", "visited_urls", "url_queue":
			t.Errorf("forbidden table %q exists", name)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate tables: %v", err)
	}
	rows.Close()
	for name, found := range wantTables {
		if !found {
			t.Errorf("contract table %q missing", name)
		}
	}

	// All contract indexes exist.
	wantIndexes := []string{
		"idx_crawl_queue_job_state",
		"idx_links_job_status",
		"idx_links_job_avail",
		"idx_links_target_dom",
	}
	for _, idx := range wantIndexes {
		var name string
		err := s1.db.QueryRowContext(context.Background(),
			`SELECT name FROM sqlite_master WHERE type = 'index' AND name = ?`, idx).Scan(&name)
		if err != nil {
			t.Errorf("index %q missing: %v", idx, err)
		}
	}

	// Pragmas required by docs/03 §3.
	var mode string
	if err := s1.db.QueryRowContext(context.Background(), "PRAGMA journal_mode").Scan(&mode); err != nil {
		t.Fatalf("journal_mode: %v", err)
	}
	if !strings.EqualFold(mode, "wal") {
		t.Errorf("journal_mode = %q, want wal", mode)
	}
	var syncLevel, fk, busy int
	if err := s1.db.QueryRowContext(context.Background(), "PRAGMA synchronous").Scan(&syncLevel); err != nil {
		t.Fatalf("synchronous: %v", err)
	}
	if syncLevel != 1 {
		t.Errorf("synchronous = %d, want 1 (NORMAL)", syncLevel)
	}
	if err := s1.db.QueryRowContext(context.Background(), "PRAGMA foreign_keys").Scan(&fk); err != nil {
		t.Fatalf("foreign_keys: %v", err)
	}
	if fk != 1 {
		t.Errorf("foreign_keys = %d, want 1 (ON)", fk)
	}
	if err := s1.db.QueryRowContext(context.Background(), "PRAGMA busy_timeout").Scan(&busy); err != nil {
		t.Fatalf("busy_timeout: %v", err)
	}
	if busy != 5000 {
		t.Errorf("busy_timeout = %d, want 5000", busy)
	}

	// Write a row so the second open has real data to migrate over.
	jobID := mustCreateJob(t, s1)
	if err := s1.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}

	// Second open over the same file must succeed (idempotent migration).
	s2, err := Open(path)
	if err != nil {
		t.Fatalf("second Open (idempotency): %v", err)
	}
	defer s2.Close()
	j, err := s2.GetJob(context.Background(), jobID)
	if err != nil {
		t.Fatalf("GetJob after reopen: %v", err)
	}
	if j.ID != jobID {
		t.Errorf("job id after reopen = %d, want %d", j.ID, jobID)
	}
	// And a third open for good measure.
	s3, err := Open(path)
	if err != nil {
		t.Fatalf("third Open: %v", err)
	}
	s3.Close()
}

func TestConcurrentWritersNoLostRows(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	jobID := mustCreateJob(t, s)

	const goroutines = 20
	const linksPerG = 50
	const urlsPerG = 10

	errCh := make(chan error, goroutines*(linksPerG+urlsPerG+1))
	var wg sync.WaitGroup
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			// Single-row writes so operations genuinely coalesce through the
			// writer channel and its 50-row / timer flush triggers.
			for i := 0; i < linksPerG; i++ {
				l := models.OutboundLink{
					JobID:            jobID,
					SourceRootDomain: "seed.example.com",
					SourceURL:        fmt.Sprintf("https://seed.example.com/p%d", i),
					TargetHost:       fmt.Sprintf("g%d.example.com", g),
					TargetRootDomain: fmt.Sprintf("g%d.example.com", g),
					TargetURL:        fmt.Sprintf("https://g%d.example.com/link%d", g, i),
					Status:           models.StatusPending,
				}
				if err := s.UpsertOutboundLinks(ctx, []models.OutboundLink{l}); err != nil {
					errCh <- fmt.Errorf("goroutine %d upsert %d: %w", g, i, err)
					return
				}
			}
			items := make([]QueueItem, urlsPerG)
			for i := range items {
				items[i] = QueueItem{URL: fmt.Sprintf("https://seed.example.com/q%d-%d", g, i), Depth: 1}
			}
			if err := s.EnqueueURLs(ctx, jobID, items); err != nil {
				errCh <- fmt.Errorf("goroutine %d enqueue: %w", g, err)
				return
			}
			if err := s.UpdateJobStats(ctx, jobID, JobStats{Status: models.JobRunning, PagesScanned: g}); err != nil {
				errCh <- fmt.Errorf("goroutine %d stats: %w", g, err)
			}
		}(g)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err == nil {
			continue
		}
		msg := err.Error()
		if strings.Contains(msg, "SQLITE_BUSY") || strings.Contains(msg, "database is locked") {
			t.Errorf("locking error under 20-goroutine load: %v", err)
		} else {
			t.Errorf("write error under 20-goroutine load: %v", err)
		}
	}

	// Zero lost rows: every one of the 1000 distinct links must be present.
	page, err := s.QueryLinks(ctx, models.LinkFilter{JobID: jobID, PageSize: 100})
	if err != nil {
		t.Fatalf("QueryLinks: %v", err)
	}
	if page.TotalCount != goroutines*linksPerG {
		t.Errorf("TotalCount = %d, want %d (lost rows!)", page.TotalCount, goroutines*linksPerG)
	}
	seen := 0
	unique := make(map[string]bool)
	for p := 1; ; p++ {
		page, err := s.QueryLinks(ctx, models.LinkFilter{JobID: jobID, Page: p, PageSize: 100})
		if err != nil {
			t.Fatalf("QueryLinks page %d: %v", p, err)
		}
		if len(page.Items) == 0 {
			break
		}
		for _, l := range page.Items {
			if unique[l.TargetURL] {
				t.Errorf("duplicate row for %s", l.TargetURL)
			}
			unique[l.TargetURL] = true
			seen++
		}
	}
	if seen != goroutines*linksPerG {
		t.Errorf("paged row count = %d, want %d", seen, goroutines*linksPerG)
	}

	remaining, err := s.QueueRemaining(ctx, jobID)
	if err != nil {
		t.Fatalf("QueueRemaining: %v", err)
	}
	if remaining != goroutines*urlsPerG {
		t.Errorf("QueueRemaining = %d, want %d", remaining, goroutines*urlsPerG)
	}
}

// seedLinks inserts a fixed, varied dataset for filter/sort/pagination tests.
func seedLinks(t *testing.T, s *Store, jobID int64) {
	t.Helper()
	base := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	links := []models.OutboundLink{
		{JobID: jobID, ScannedAt: base.Add(1 * time.Minute).Format(time.RFC3339Nano), SourceURL: "https://seed.example.com/a", TargetHost: "alpha.com", TargetRootDomain: "alpha.com", TargetURL: "https://alpha.com/1", AnchorText: "alpha anchor", Placement: models.PlacementContent, LinkType: "dofollow", Status: models.StatusActive, DomainAvailability: models.AvailTaken, HttpCode: 200},
		{JobID: jobID, ScannedAt: base.Add(2 * time.Minute).Format(time.RFC3339Nano), SourceURL: "https://seed.example.com/b", TargetHost: "beta.com", TargetRootDomain: "beta.com", TargetURL: "https://beta.com/2", AnchorText: "beta anchor", Placement: models.PlacementBoilerplate, LinkType: "nofollow", Rel: "noopener sponsored", Status: models.StatusBrokenPage, DomainAvailability: models.AvailTaken, HttpCode: 404},
		{JobID: jobID, ScannedAt: base.Add(3 * time.Minute).Format(time.RFC3339Nano), SourceURL: "https://seed.example.com/c", TargetHost: "gamma.co.th", TargetRootDomain: "gamma.co.th", TargetURL: "https://gamma.co.th/3", AnchorText: "gamma anchor", Placement: models.PlacementContent, LinkType: "dofollow", Status: models.StatusBlockedWAF, DomainAvailability: models.AvailUnchecked, HttpCode: 403},
		{JobID: jobID, ScannedAt: base.Add(4 * time.Minute).Format(time.RFC3339Nano), SourceURL: "https://seed.example.com/d", TargetHost: "delta.co.th", TargetRootDomain: "delta.co.th", TargetURL: "https://delta.co.th/4", AnchorText: "delta anchor", Placement: models.PlacementUnknown, LinkType: "dofollow", Status: models.StatusDeadDomain, DomainAvailability: models.AvailManualCheck, HttpCode: 0},
		// Both preset conditions at once: must be counted exactly once.
		{JobID: jobID, ScannedAt: base.Add(5 * time.Minute).Format(time.RFC3339Nano), SourceURL: "https://seed.example.com/e", TargetHost: "epsilon.com", TargetRootDomain: "epsilon.com", TargetURL: "https://epsilon.com/5", AnchorText: "epsilon anchor", Placement: models.PlacementContent, LinkType: "nofollow", Status: models.StatusBlockedWAF, DomainAvailability: models.AvailManualCheck, HttpCode: 429},
		{JobID: jobID, ScannedAt: base.Add(6 * time.Minute).Format(time.RFC3339Nano), SourceURL: "https://seed.example.com/f", TargetHost: "zeta.com", TargetRootDomain: "zeta.com", TargetURL: "https://zeta.com/6", AnchorText: "zeta anchor", Placement: models.PlacementBoilerplate, LinkType: "dofollow", Status: models.StatusActive, DomainAvailability: models.AvailAvailable, HttpCode: 200},
		{JobID: jobID, ScannedAt: base.Add(7 * time.Minute).Format(time.RFC3339Nano), SourceURL: "https://seed.example.com/g", TargetHost: "eta.com", TargetRootDomain: "eta.com", TargetURL: "https://eta.com/7", AnchorText: "eta anchor", Placement: models.PlacementContent, LinkType: "dofollow", Status: models.StatusTimeout, DomainAvailability: models.AvailUnchecked, HttpCode: 0},
		{JobID: jobID, ScannedAt: base.Add(8 * time.Minute).Format(time.RFC3339Nano), SourceURL: "https://seed.example.com/h", TargetHost: "theta.com", TargetRootDomain: "theta.com", TargetURL: "https://theta.com/8", AnchorText: "theta anchor", Placement: models.PlacementUnknown, LinkType: "nofollow", Status: models.StatusServerErr, DomainAvailability: models.AvailError, HttpCode: 500},
	}
	if err := s.UpsertOutboundLinks(context.Background(), links); err != nil {
		t.Fatalf("seed links: %v", err)
	}
}

func TestQueryLinksFiltersSortPagination(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	jobID := mustCreateJob(t, s)
	seedLinks(t, s, jobID)

	// A second job's rows must never leak into the first job's queries.
	otherJob := mustCreateJob(t, s, "https://other.example.org/")
	if err := s.UpsertOutboundLinks(ctx, []models.OutboundLink{{
		JobID: otherJob, SourceURL: "https://other.example.org/x", TargetHost: "alpha.com",
		TargetRootDomain: "alpha.com", TargetURL: "https://alpha.com/other", Status: models.StatusActive,
	}}); err != nil {
		t.Fatalf("seed other job: %v", err)
	}

	targets := func(pl models.PaginatedLinks) []string {
		out := make([]string, len(pl.Items))
		for i, l := range pl.Items {
			out[i] = l.TargetURL
		}
		return out
	}

	t.Run("no filter defaults", func(t *testing.T) {
		pl, err := s.QueryLinks(ctx, models.LinkFilter{JobID: jobID})
		if err != nil {
			t.Fatalf("QueryLinks: %v", err)
		}
		if pl.TotalCount != 8 {
			t.Errorf("TotalCount = %d, want 8", pl.TotalCount)
		}
		if pl.PageSize != 50 {
			t.Errorf("default PageSize = %d, want 50 (B5)", pl.PageSize)
		}
		if pl.Page != 1 {
			t.Errorf("default Page = %d, want 1", pl.Page)
		}
		if len(pl.Items) != 8 {
			t.Errorf("items = %d, want 8", len(pl.Items))
		}
	})

	t.Run("status filter", func(t *testing.T) {
		pl, err := s.QueryLinks(ctx, models.LinkFilter{JobID: jobID, Status: string(models.StatusBrokenPage)})
		if err != nil {
			t.Fatalf("QueryLinks: %v", err)
		}
		if pl.TotalCount != 1 || len(pl.Items) != 1 || pl.Items[0].TargetRootDomain != "beta.com" {
			t.Errorf("BROKEN_404 filter got %v", targets(pl))
		}
	})

	t.Run("domain availability filter", func(t *testing.T) {
		pl, err := s.QueryLinks(ctx, models.LinkFilter{JobID: jobID, DomainAvailability: string(models.AvailAvailable)})
		if err != nil {
			t.Fatalf("QueryLinks: %v", err)
		}
		if pl.TotalCount != 1 || pl.Items[0].TargetRootDomain != "zeta.com" {
			t.Errorf("AVAILABLE filter got %v", targets(pl))
		}
	})

	t.Run("placement filter", func(t *testing.T) {
		pl, err := s.QueryLinks(ctx, models.LinkFilter{JobID: jobID, Placement: string(models.PlacementContent)})
		if err != nil {
			t.Fatalf("QueryLinks: %v", err)
		}
		if pl.TotalCount != 4 {
			t.Errorf("CONTENT filter count = %d, want 4", pl.TotalCount)
		}
		for _, l := range pl.Items {
			if l.Placement != models.PlacementContent {
				t.Errorf("non-CONTENT row leaked: %s", l.Placement)
			}
		}
	})

	t.Run("link type filter", func(t *testing.T) {
		pl, err := s.QueryLinks(ctx, models.LinkFilter{JobID: jobID, LinkType: "nofollow"})
		if err != nil {
			t.Fatalf("QueryLinks: %v", err)
		}
		if pl.TotalCount != 3 {
			t.Errorf("nofollow filter count = %d, want 3", pl.TotalCount)
		}
	})

	t.Run("search", func(t *testing.T) {
		pl, err := s.QueryLinks(ctx, models.LinkFilter{JobID: jobID, Search: "gamma"})
		if err != nil {
			t.Fatalf("QueryLinks: %v", err)
		}
		if pl.TotalCount != 1 || pl.Items[0].TargetRootDomain != "gamma.co.th" {
			t.Errorf("search gamma got %v", targets(pl))
		}
		// Search must also hit anchor text and source URL.
		pl, err = s.QueryLinks(ctx, models.LinkFilter{JobID: jobID, Search: "zeta anchor"})
		if err != nil {
			t.Fatalf("QueryLinks anchor search: %v", err)
		}
		if pl.TotalCount != 1 {
			t.Errorf("anchor search count = %d, want 1", pl.TotalCount)
		}
		// LIKE wildcards in the term are escaped, not interpreted.
		pl, err = s.QueryLinks(ctx, models.LinkFilter{JobID: jobID, Search: "%"})
		if err != nil {
			t.Fatalf("QueryLinks wildcard search: %v", err)
		}
		if pl.TotalCount != 0 {
			t.Errorf("literal %% search count = %d, want 0", pl.TotalCount)
		}
	})

	t.Run("preset NEEDS_ATTENTION OR", func(t *testing.T) {
		pl, err := s.QueryLinks(ctx, models.LinkFilter{JobID: jobID, Preset: "NEEDS_ATTENTION"})
		if err != nil {
			t.Fatalf("QueryLinks preset: %v", err)
		}
		// gamma (BLOCKED_WAF), delta (MANUAL_CHECK), epsilon (both, once).
		if pl.TotalCount != 3 {
			t.Fatalf("preset TotalCount = %d, want 3 (OR across columns, no double count)", pl.TotalCount)
		}
		got := map[string]bool{}
		for _, l := range pl.Items {
			got[l.TargetRootDomain] = true
			if l.Status != models.StatusBlockedWAF && l.DomainAvailability != models.AvailManualCheck {
				t.Errorf("preset leaked unrelated row %s", l.TargetURL)
			}
		}
		for _, want := range []string{"gamma.co.th", "delta.co.th", "epsilon.com"} {
			if !got[want] {
				t.Errorf("preset missing %s", want)
			}
		}
	})

	t.Run("preset combined with AND filters", func(t *testing.T) {
		pl, err := s.QueryLinks(ctx, models.LinkFilter{JobID: jobID, Preset: "NEEDS_ATTENTION", Status: string(models.StatusBlockedWAF)})
		if err != nil {
			t.Fatalf("QueryLinks preset+status: %v", err)
		}
		if pl.TotalCount != 2 {
			t.Errorf("preset+BLOCKED_WAF count = %d, want 2 (gamma, epsilon)", pl.TotalCount)
		}
	})

	t.Run("unknown preset rejected", func(t *testing.T) {
		_, err := s.QueryLinks(ctx, models.LinkFilter{JobID: jobID, Preset: "BOGUS"})
		if err == nil {
			t.Error("unknown preset must error, got nil")
		}
	})

	t.Run("pagination", func(t *testing.T) {
		p1, err := s.QueryLinks(ctx, models.LinkFilter{JobID: jobID, Page: 1, PageSize: 3, SortBy: "scanned_at", SortDir: "asc"})
		if err != nil {
			t.Fatalf("page 1: %v", err)
		}
		p2, err := s.QueryLinks(ctx, models.LinkFilter{JobID: jobID, Page: 2, PageSize: 3, SortBy: "scanned_at", SortDir: "asc"})
		if err != nil {
			t.Fatalf("page 2: %v", err)
		}
		if p1.TotalCount != 8 || p2.TotalCount != 8 {
			t.Errorf("TotalCount must stay 8 across pages, got %d/%d", p1.TotalCount, p2.TotalCount)
		}
		if len(p1.Items) != 3 || len(p2.Items) != 3 {
			t.Fatalf("page sizes = %d/%d, want 3/3", len(p1.Items), len(p2.Items))
		}
		if p1.Items[2].TargetURL == p2.Items[0].TargetURL {
			t.Error("pages overlap")
		}
		if p2.Items[0].ScannedAt <= p1.Items[2].ScannedAt {
			t.Error("page 2 must continue after page 1 in asc order")
		}
		p3, err := s.QueryLinks(ctx, models.LinkFilter{JobID: jobID, Page: 3, PageSize: 3, SortBy: "scanned_at", SortDir: "asc"})
		if err != nil {
			t.Fatalf("page 3: %v", err)
		}
		if len(p3.Items) != 2 {
			t.Errorf("last page items = %d, want 2", len(p3.Items))
		}
		p99, err := s.QueryLinks(ctx, models.LinkFilter{JobID: jobID, Page: 99, PageSize: 3})
		if err != nil {
			t.Fatalf("page 99: %v", err)
		}
		if len(p99.Items) != 0 || p99.TotalCount != 8 {
			t.Errorf("out-of-range page: items=%d total=%d, want 0/8", len(p99.Items), p99.TotalCount)
		}
	})

	t.Run("page size clamps", func(t *testing.T) {
		cases := []struct{ in, want int }{
			{0, 50}, {-7, 50}, {1, 1}, {100, 100}, {500, 100}, {101, 100},
		}
		for _, c := range cases {
			pl, err := s.QueryLinks(ctx, models.LinkFilter{JobID: jobID, PageSize: c.in})
			if err != nil {
				t.Fatalf("PageSize %d: %v", c.in, err)
			}
			if pl.PageSize != c.want {
				t.Errorf("PageSize %d -> %d, want %d (B5)", c.in, pl.PageSize, c.want)
			}
		}
		pl, err := s.QueryLinks(ctx, models.LinkFilter{JobID: jobID, Page: -3})
		if err != nil {
			t.Fatalf("negative page: %v", err)
		}
		if pl.Page != 1 {
			t.Errorf("Page -3 -> %d, want 1", pl.Page)
		}
	})

	t.Run("sort", func(t *testing.T) {
		asc, err := s.QueryLinks(ctx, models.LinkFilter{JobID: jobID, SortBy: "target_root_domain", SortDir: "asc", PageSize: 100})
		if err != nil {
			t.Fatalf("sort asc: %v", err)
		}
		for i := 1; i < len(asc.Items); i++ {
			if asc.Items[i-1].TargetRootDomain > asc.Items[i].TargetRootDomain {
				t.Errorf("target_root_domain asc broken at %d", i)
			}
		}
		desc, err := s.QueryLinks(ctx, models.LinkFilter{JobID: jobID, SortBy: "scanned_at", SortDir: "desc", PageSize: 100})
		if err != nil {
			t.Fatalf("sort desc: %v", err)
		}
		for i := 1; i < len(desc.Items); i++ {
			if desc.Items[i-1].ScannedAt < desc.Items[i].ScannedAt {
				t.Errorf("scanned_at desc broken at %d", i)
			}
		}
		byStatus, err := s.QueryLinks(ctx, models.LinkFilter{JobID: jobID, SortBy: "status", SortDir: "asc", PageSize: 100})
		if err != nil {
			t.Fatalf("sort status: %v", err)
		}
		for i := 1; i < len(byStatus.Items); i++ {
			if byStatus.Items[i-1].Status > byStatus.Items[i].Status {
				t.Errorf("status asc broken at %d", i)
			}
		}
		if _, err := s.QueryLinks(ctx, models.LinkFilter{JobID: jobID, SortBy: "id; DROP TABLE outbound_links"}); err == nil {
			t.Error("non-whitelisted sortBy must error")
		}
		if _, err := s.QueryLinks(ctx, models.LinkFilter{JobID: jobID, SortDir: "sideways"}); err == nil {
			t.Error("invalid sortDir must error")
		}
	})

	t.Run("job isolation", func(t *testing.T) {
		pl, err := s.QueryLinks(ctx, models.LinkFilter{JobID: otherJob})
		if err != nil {
			t.Fatalf("other job query: %v", err)
		}
		if pl.TotalCount != 1 {
			t.Errorf("other job TotalCount = %d, want 1", pl.TotalCount)
		}
	})
}

func TestCrawlQueueResumeSkipsVisited(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "resume.db")
	ctx := context.Background()

	s, err := Open(path, WithFlushInterval(5*time.Millisecond))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	jobID := mustCreateJob(t, s)
	urls := []QueueItem{
		{URL: "https://seed.example.com/1", Depth: 0},
		{URL: "https://seed.example.com/2", Depth: 1},
		{URL: "https://seed.example.com/3", Depth: 1},
		{URL: "https://seed.example.com/4", Depth: 2},
		{URL: "https://seed.example.com/5", Depth: 2},
	}
	if err := s.EnqueueURLs(ctx, jobID, urls); err != nil {
		t.Fatalf("EnqueueURLs: %v", err)
	}

	// Claim two URLs (they become VISITED atomically).
	e1, ok, err := s.PopNextURL(ctx, jobID)
	if err != nil || !ok {
		t.Fatalf("pop 1: ok=%v err=%v", ok, err)
	}
	e2, ok, err := s.PopNextURL(ctx, jobID)
	if err != nil || !ok {
		t.Fatalf("pop 2: ok=%v err=%v", ok, err)
	}
	if e1.URL != urls[0].URL || e2.URL != urls[1].URL {
		t.Fatalf("pop order = %s, %s; want %s, %s", e1.URL, e2.URL, urls[0].URL, urls[1].URL)
	}
	if e1.Depth != 0 || e2.Depth != 1 {
		t.Errorf("depths not preserved: %d, %d", e1.Depth, e2.Depth)
	}
	if n, _ := s.QueueRemaining(ctx, jobID); n != 3 {
		t.Errorf("QueueRemaining after 2 pops = %d, want 3", n)
	}

	// Simulate app restart: close and reopen the same file.
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	s2, err := Open(path, WithFlushInterval(5*time.Millisecond))
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s2.Close()

	// Resume must continue at URL 3, skipping the VISITED rows (B2).
	e3, ok, err := s2.PopNextURL(ctx, jobID)
	if err != nil || !ok {
		t.Fatalf("resume pop: ok=%v err=%v", ok, err)
	}
	if e3.URL != urls[2].URL {
		t.Errorf("resume popped %s, want %s (VISITED rows must be skipped)", e3.URL, urls[2].URL)
	}

	// Mark URL 4 FAILED; re-enqueueing everything must not reset states.
	if err := s2.MarkURLState(ctx, jobID, urls[3].URL, QueueFailed); err != nil {
		t.Fatalf("MarkURLState FAILED: %v", err)
	}
	if err := s2.EnqueueURLs(ctx, jobID, urls); err != nil {
		t.Fatalf("re-enqueue: %v", err)
	}
	e5, ok, err := s2.PopNextURL(ctx, jobID)
	if err != nil || !ok {
		t.Fatalf("pop after re-enqueue: ok=%v err=%v", ok, err)
	}
	if e5.URL != urls[4].URL {
		t.Errorf("popped %s, want %s (FAILED row must not be re-queued by INSERT OR IGNORE)", e5.URL, urls[4].URL)
	}
	// Queue is now empty.
	if _, ok, err := s2.PopNextURL(ctx, jobID); err != nil || ok {
		t.Errorf("empty queue pop: ok=%v err=%v, want ok=false", ok, err)
	}
	// Re-queue the FAILED row explicitly and claim it again.
	if err := s2.MarkURLState(ctx, jobID, urls[3].URL, QueueQueued); err != nil {
		t.Fatalf("MarkURLState QUEUED: %v", err)
	}
	e4, ok, err := s2.PopNextURL(ctx, jobID)
	if err != nil || !ok || e4.URL != urls[3].URL {
		t.Errorf("re-queued pop = %+v ok=%v err=%v, want %s", e4, ok, err, urls[3].URL)
	}

	// Invalid inputs are rejected.
	if err := s2.MarkURLState(ctx, jobID, urls[0].URL, QueueState("BOGUS")); err == nil {
		t.Error("invalid state must error")
	}
	if err := s2.MarkURLState(ctx, jobID, "https://never.example.com/", QueueVisited); err == nil {
		t.Error("unknown URL must error")
	}
}

func TestDomainIntelCacheTTL(t *testing.T) {
	clock := &testClock{now: time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)}
	s := newTestStore(t, WithClock(clock.Now))
	ctx := context.Background()

	// Absent entry: not fresh, no error (caller must fire RDAP/WHOIS, B7).
	d, fresh, err := s.GetDomainIntelCache(ctx, "example.co.th")
	if err != nil {
		t.Fatalf("absent get: %v", err)
	}
	if fresh || d.RootDomain != "" {
		t.Errorf("absent entry: fresh=%v entry=%+v, want fresh=false zero entry", fresh, d)
	}

	entry := DomainIntel{
		RootDomain:         "example.co.th",
		DNSHasNS:           0,
		DomainAvailability: models.AvailAvailable,
		WhoisSource:        "WHOIS_TCP",
		WaybackFirstSeen:   "2018-04-12",
		WaybackSnapshots:   42,
	}
	if err := s.SetDomainIntelCache(ctx, entry); err != nil {
		t.Fatalf("SetDomainIntelCache: %v", err)
	}

	// Fresh immediately after write (zero CheckedAt stamped with the clock).
	d, fresh, err = s.GetDomainIntelCache(ctx, "example.co.th")
	if err != nil {
		t.Fatalf("fresh get: %v", err)
	}
	if !fresh {
		t.Error("entry just written must be fresh")
	}
	if d.RootDomain != entry.RootDomain || d.DNSHasNS != 0 ||
		d.DomainAvailability != models.AvailAvailable || d.WhoisSource != "WHOIS_TCP" ||
		d.WaybackFirstSeen != "2018-04-12" || d.WaybackSnapshots != 42 {
		t.Errorf("cache round-trip mismatch: %+v", d)
	}
	if !d.CheckedAt.Equal(clock.Now()) {
		t.Errorf("CheckedAt = %v, want clock %v", d.CheckedAt, clock.Now())
	}

	// Just under 24 h: still fresh.
	clock.Advance(24*time.Hour - time.Second)
	_, fresh, err = s.GetDomainIntelCache(ctx, "example.co.th")
	if err != nil {
		t.Fatalf("get at 24h-1s: %v", err)
	}
	if !fresh {
		t.Error("entry at 23:59:59 must still be fresh")
	}

	// Exactly 24 h: stale (B7 fires when checked_at is 24 h old or older).
	clock.Advance(time.Second)
	d, fresh, err = s.GetDomainIntelCache(ctx, "example.co.th")
	if err != nil {
		t.Fatalf("get at 24h: %v", err)
	}
	if fresh {
		t.Error("entry at exactly 24h must be stale")
	}
	if d.DomainAvailability != models.AvailAvailable {
		t.Error("stale entry data must still be returned for reuse")
	}

	// Upsert refreshes the entry (no duplicate row).
	entry.DomainAvailability = models.AvailTaken
	entry.WhoisSource = "RDAP"
	if err := s.SetDomainIntelCache(ctx, entry); err != nil {
		t.Fatalf("refresh SetDomainIntelCache: %v", err)
	}
	d, fresh, err = s.GetDomainIntelCache(ctx, "example.co.th")
	if err != nil || !fresh {
		t.Fatalf("after refresh: fresh=%v err=%v", fresh, err)
	}
	if d.DomainAvailability != models.AvailTaken || d.WhoisSource != "RDAP" {
		t.Errorf("upsert did not update fields: %+v", d)
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM domain_intel_cache WHERE root_domain = 'example.co.th'`).Scan(&n); err != nil {
		t.Fatalf("count cache rows: %v", err)
	}
	if n != 1 {
		t.Errorf("cache rows = %d, want 1 (upsert, not insert)", n)
	}

	// Explicit CheckedAt in the past is honored.
	old := DomainIntel{RootDomain: "old.example.com", CheckedAt: clock.Now().Add(-48 * time.Hour), DomainAvailability: models.AvailTaken}
	if err := s.SetDomainIntelCache(ctx, old); err != nil {
		t.Fatalf("set old entry: %v", err)
	}
	_, fresh, err = s.GetDomainIntelCache(ctx, "old.example.com")
	if err != nil {
		t.Fatalf("get old entry: %v", err)
	}
	if fresh {
		t.Error("48h-old entry must be stale")
	}
}

func TestCreateJobSynthesizesName(t *testing.T) {
	clock := &testClock{now: time.Date(2026, 12, 11, 14, 0, 0, 0, time.UTC)}
	s := newTestStore(t, WithClock(clock.Now))
	ctx := context.Background()

	cfg := models.ScanConfig{
		SeedURLs:        []string{"https://blog.example.co.th/post?utm_source=x", "https://shop.example.co.th/"},
		Mode:            models.CrawlModeFast,
		MaxPagesPerSite: 100,
		CrawlWorkers:    5,
		CheckWorkers:    10,
		MinDelayMs:      500,
		MaxDelayMs:      1200,
	}
	id, err := s.CreateJob(ctx, cfg)
	if err != nil {
		t.Fatalf("CreateJob: %v", err)
	}
	j, err := s.GetJob(ctx, id)
	if err != nil {
		t.Fatalf("GetJob: %v", err)
	}
	// B24: first seed's root domain (eTLD+1, .co.th aware) + start timestamp.
	if want := "example.co.th 2026-12-11 14:00"; j.Name != want {
		t.Errorf("Name = %q, want %q", j.Name, want)
	}
	if j.Status != models.JobPending {
		t.Errorf("Status = %q, want PENDING", j.Status)
	}
	if j.CreatedAt == "" || j.UpdatedAt == "" {
		t.Error("timestamps must be set")
	}
	var back models.ScanConfig
	if err := json.Unmarshal([]byte(j.ConfigJSON), &back); err != nil {
		t.Fatalf("config_json not valid JSON: %v", err)
	}
	if len(back.SeedURLs) != 2 || back.Mode != models.CrawlModeFast || back.MaxPagesPerSite != 100 {
		t.Errorf("config round-trip mismatch: %+v", back)
	}

	// Bare host seed also works.
	id2, err := s.CreateJob(ctx, models.ScanConfig{SeedURLs: []string{"other.co.th"}})
	if err != nil {
		t.Fatalf("CreateJob bare host: %v", err)
	}
	j2, err := s.GetJob(ctx, id2)
	if err != nil {
		t.Fatalf("GetJob 2: %v", err)
	}
	if want := "other.co.th 2026-12-11 14:00"; j2.Name != want {
		t.Errorf("bare-host Name = %q, want %q", j2.Name, want)
	}

	// No seeds: name cannot be synthesized, must error instead of violating NOT NULL.
	if _, err := s.CreateJob(ctx, models.ScanConfig{}); err == nil {
		t.Error("CreateJob with no seeds must error")
	}

	// UpdateJobStats updates counters and status.
	if err := s.UpdateJobStats(ctx, id, JobStats{
		Status: models.JobRunning, PagesDiscovered: 30, PagesScanned: 10,
		TotalOutbound: 120, Broken404Count: 3, DeadDomainCount: 2, AvailableCount: 1,
	}); err != nil {
		t.Fatalf("UpdateJobStats: %v", err)
	}
	j, err = s.GetJob(ctx, id)
	if err != nil {
		t.Fatalf("GetJob after stats: %v", err)
	}
	if j.Status != models.JobRunning || j.PagesDiscovered != 30 || j.PagesScanned != 10 ||
		j.TotalOutbound != 120 || j.Broken404Count != 3 || j.DeadDomainCount != 2 || j.AvailableCount != 1 {
		t.Errorf("stats not persisted: %+v", j)
	}
	if err := s.UpdateJobStats(ctx, 99999, JobStats{Status: models.JobRunning}); err == nil {
		t.Error("UpdateJobStats on missing job must error")
	}

	// GetJobs returns both jobs.
	jobs, err := s.GetJobs(ctx)
	if err != nil {
		t.Fatalf("GetJobs: %v", err)
	}
	if len(jobs) != 2 {
		t.Errorf("GetJobs len = %d, want 2", len(jobs))
	}
}

func TestWriterFlushTriggers(t *testing.T) {
	// Contract constants pinned (docs/00 §3 M1).
	if DefaultBatchSize != 50 {
		t.Errorf("DefaultBatchSize = %d, want 50", DefaultBatchSize)
	}
	if DefaultFlushInterval != 500*time.Millisecond {
		t.Errorf("DefaultFlushInterval = %v, want 500ms", DefaultFlushInterval)
	}
	if CacheTTL != 24*time.Hour {
		t.Errorf("CacheTTL = %v, want 24h", CacheTTL)
	}

	t.Run("row count trigger", func(t *testing.T) {
		// Create the job under fast-flush settings first: a 1-row CreateJob
		// would otherwise block forever waiting for the count trigger.
		path := filepath.Join(t.TempDir(), "batch_trigger.db")
		s0, err := Open(path, WithFlushInterval(5*time.Millisecond))
		if err != nil {
			t.Fatalf("seed Open: %v", err)
		}
		jobID := mustCreateJob(t, s0)
		if err := s0.Close(); err != nil {
			t.Fatalf("seed Close: %v", err)
		}

		// Timer effectively disabled: only the 50-row trigger can commit.
		s, err := Open(path, WithFlushInterval(time.Hour), WithBatchSize(50))
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		t.Cleanup(func() {
			if err := s.Close(); err != nil {
				t.Errorf("Close: %v", err)
			}
		})
		ctx := context.Background()

		var wg sync.WaitGroup
		errCh := make(chan error, 50)
		for i := 0; i < 50; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				errCh <- s.EnqueueURLs(ctx, jobID, []QueueItem{{URL: fmt.Sprintf("https://seed.example.com/t%d", i)}})
			}(i)
		}
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			t.Fatal("50-row batch did not flush without the timer (50 single-row enqueues)")
		}
		close(errCh)
		for err := range errCh {
			if err != nil {
				t.Fatalf("enqueue: %v", err)
			}
		}
		if n, err := s.QueueRemaining(ctx, jobID); err != nil || n != 50 {
			t.Errorf("QueueRemaining = %d err=%v, want 50", n, err)
		}
	})

	t.Run("timer trigger", func(t *testing.T) {
		// Batch size unreachable for a single row: only the timer can commit.
		s := newTestStore(t, WithFlushInterval(20*time.Millisecond), WithBatchSize(1000))
		ctx := context.Background()
		jobID := mustCreateJob(t, s)
		start := time.Now()
		if err := s.EnqueueURLs(ctx, jobID, []QueueItem{{URL: "https://seed.example.com/timer"}}); err != nil {
			t.Fatalf("enqueue: %v", err)
		}
		if elapsed := time.Since(start); elapsed > 5*time.Second {
			t.Errorf("timer flush took %v, want well under 5s", elapsed)
		}
		if n, err := s.QueueRemaining(ctx, jobID); err != nil || n != 1 {
			t.Errorf("QueueRemaining = %d err=%v, want 1", n, err)
		}
	})
}

func TestCloseFlushesPendingWrites(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "flush_on_close.db")
	ctx := context.Background()
	// Create the job under fast-flush settings (a 1-row write would otherwise
	// wait an hour for the timer), then reopen with both triggers disabled so
	// only Close's final flush can commit the pending batch.
	s0, err := Open(path, WithFlushInterval(5*time.Millisecond))
	if err != nil {
		t.Fatalf("seed Open: %v", err)
	}
	jobID := mustCreateJob(t, s0)
	if err := s0.Close(); err != nil {
		t.Fatalf("seed Close: %v", err)
	}
	s, err := Open(path, WithFlushInterval(time.Hour), WithBatchSize(1000))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- s.EnqueueURLs(ctx, jobID, []QueueItem{
			{URL: "https://seed.example.com/a"},
			{URL: "https://seed.example.com/b"},
			{URL: "https://seed.example.com/c"},
		})
	}()
	// Give the goroutine time to submit through the channel before closing.
	time.Sleep(100 * time.Millisecond)
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("in-flight write lost on Close: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("in-flight write never completed after Close")
	}

	// Writes after Close are rejected; double Close is a no-op.
	if err := s.EnqueueURLs(ctx, jobID, []QueueItem{{URL: "https://late.example.com/"}}); !errors.Is(err, ErrClosed) {
		t.Errorf("post-Close write err = %v, want ErrClosed", err)
	}
	if err := s.Close(); err != nil {
		t.Errorf("second Close = %v, want nil", err)
	}

	// Reopen: the flushed rows must be durable.
	s2, err := Open(path, WithFlushInterval(5*time.Millisecond))
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s2.Close()
	if n, err := s2.QueueRemaining(ctx, jobID); err != nil || n != 3 {
		t.Errorf("QueueRemaining after reopen = %d err=%v, want 3 (Close must flush)", n, err)
	}
}

func TestDeleteJobCascades(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	jobID := mustCreateJob(t, s)
	if err := s.EnqueueURLs(ctx, jobID, []QueueItem{{URL: "https://seed.example.com/x"}}); err != nil {
		t.Fatalf("EnqueueURLs: %v", err)
	}
	if err := s.UpsertOutboundLinks(ctx, []models.OutboundLink{{
		JobID: jobID, SourceURL: "https://seed.example.com/x", TargetHost: "t.com",
		TargetRootDomain: "t.com", TargetURL: "https://t.com/1",
	}}); err != nil {
		t.Fatalf("UpsertOutboundLinks: %v", err)
	}
	if err := s.DeleteJob(ctx, jobID); err != nil {
		t.Fatalf("DeleteJob: %v", err)
	}
	if n, err := s.QueueRemaining(ctx, jobID); err != nil || n != 0 {
		t.Errorf("queue rows after delete = %d err=%v, want 0 (cascade)", n, err)
	}
	pl, err := s.QueryLinks(ctx, models.LinkFilter{JobID: jobID})
	if err != nil {
		t.Fatalf("QueryLinks after delete: %v", err)
	}
	if pl.TotalCount != 0 {
		t.Errorf("links after delete = %d, want 0 (cascade)", pl.TotalCount)
	}
	if err := s.DeleteJob(ctx, jobID); err == nil {
		t.Error("deleting a missing job must error")
	}
}

func TestUpsertOutboundLinksUpdatesExisting(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	jobID := mustCreateJob(t, s)
	l := models.OutboundLink{
		JobID: jobID, SourceURL: "https://seed.example.com/p", TargetHost: "t.com",
		TargetRootDomain: "t.com", TargetURL: "https://t.com/1",
		AnchorText: "anchor", Placement: models.PlacementContent, LinkType: "dofollow",
	}
	if err := s.UpsertOutboundLinks(ctx, []models.OutboundLink{l}); err != nil {
		t.Fatalf("insert: %v", err)
	}
	// Checker-style update of the same (job, source, target) key.
	l.Status = models.StatusBrokenPage
	l.HttpCode = 404
	l.DomainAvailability = models.AvailTaken
	l.ErrorMessage = "not found"
	if err := s.UpsertOutboundLinks(ctx, []models.OutboundLink{l}); err != nil {
		t.Fatalf("update: %v", err)
	}
	pl, err := s.QueryLinks(ctx, models.LinkFilter{JobID: jobID})
	if err != nil {
		t.Fatalf("QueryLinks: %v", err)
	}
	if pl.TotalCount != 1 {
		t.Fatalf("TotalCount = %d, want 1 (upsert must not duplicate)", pl.TotalCount)
	}
	got := pl.Items[0]
	if got.Status != models.StatusBrokenPage || got.HttpCode != 404 ||
		got.DomainAvailability != models.AvailTaken || got.ErrorMessage != "not found" {
		t.Errorf("upsert did not update checker fields: %+v", got)
	}
	if got.Placement != models.PlacementContent || got.AnchorText != "anchor" {
		t.Errorf("upsert lost crawler fields: %+v", got)
	}

	// Empty enums normalize to schema defaults.
	if err := s.UpsertOutboundLinks(ctx, []models.OutboundLink{{
		JobID: jobID, SourceURL: "https://seed.example.com/q", TargetHost: "u.com",
		TargetRootDomain: "u.com", TargetURL: "https://u.com/2",
	}}); err != nil {
		t.Fatalf("insert defaults: %v", err)
	}
	links, err := s.GetLinksByIDs(ctx, []int64{got.ID})
	if err != nil || len(links) != 1 {
		t.Fatalf("GetLinksByIDs: %v len=%d", err, len(links))
	}
	pl, err = s.QueryLinks(ctx, models.LinkFilter{JobID: jobID, Search: "u.com"})
	if err != nil || pl.TotalCount != 1 {
		t.Fatalf("query defaults: %v total=%d", err, pl.TotalCount)
	}
	d := pl.Items[0]
	if d.Status != models.StatusPending || d.DomainAvailability != models.AvailUnchecked ||
		d.Placement != models.PlacementUnknown || d.LinkType != "dofollow" || d.ScannedAt == "" {
		t.Errorf("defaults not applied: %+v", d)
	}
}
