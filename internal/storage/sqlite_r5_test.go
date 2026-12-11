package storage

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"backlink-domain-hunter/internal/models"
)

func TestScoreAndReasonsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "score.db")
	ctx := context.Background()
	s, err := Open(path, WithFlushInterval(5*time.Millisecond))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	jobID, err := s.CreateJob(ctx, models.ScanConfig{SeedURLs: []string{"https://seed.example.com/"}})
	if err != nil {
		t.Fatalf("create job: %v", err)
	}
	reasons := "age=12y;months=41;injob=7;anchor=clean;flags=none;avail=AVAILABLE"
	l := models.OutboundLink{
		JobID:            jobID,
		SourceRootDomain: "seed.example.com",
		SourceURL:        "https://seed.example.com/a",
		TargetHost:       "old.example.com",
		TargetRootDomain: "example.com",
		TargetURL:        "https://old.example.com/x",
		Status:           models.StatusDeadDomain,
		Score:            87,
		ScoreReasons:     reasons,
	}
	if err := s.UpsertOutboundLinks(ctx, []models.OutboundLink{l}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	page, err := s.QueryLinks(ctx, models.LinkFilter{JobID: jobID})
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if len(page.Items) != 1 || page.Items[0].Score != 87 || page.Items[0].ScoreReasons != reasons {
		t.Fatalf("round-trip = %+v, want score 87 and reasons %q", page.Items, reasons)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	s2, err := Open(path, WithFlushInterval(5*time.Millisecond))
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	t.Cleanup(func() { s2.Close() })
	page2, err := s2.QueryLinks(ctx, models.LinkFilter{JobID: jobID})
	if err != nil {
		t.Fatalf("query after reopen: %v", err)
	}
	if len(page2.Items) != 1 || page2.Items[0].Score != 87 || page2.Items[0].ScoreReasons != reasons {
		t.Fatalf("persisted round-trip = %+v, want score 87 and reasons %q", page2.Items, reasons)
	}
}

func TestOpenMigratesOldSchemaAddsScoreColumns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	seedOldSchemaDB(t, path)
	ctx := context.Background()

	s, err := Open(path, WithFlushInterval(5*time.Millisecond))
	if err != nil {
		t.Fatalf("reopen old-schema db: %v", err)
	}
	if !hasColumn(t, s, "score") || !hasColumn(t, s, "score_reasons") {
		t.Fatal("guarded migration did not add score/score_reasons to an old-schema db")
	}
	page, err := s.QueryLinks(ctx, models.LinkFilter{JobID: 1, PageSize: 100})
	if err != nil {
		t.Fatalf("query old row after migration: %v", err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("old row lost: items = %d, want 1", len(page.Items))
	}
	old := page.Items[0]
	if old.Score != 0 || old.ScoreReasons != "" {
		t.Fatalf("old row = %+v, want zero score and empty reasons defaults", old)
	}

	if err := s.UpsertOutboundLinks(ctx, []models.OutboundLink{{
		JobID:            1,
		SourceRootDomain: "seed.example.com",
		SourceURL:        "https://seed.example.com/p",
		TargetHost:       "new.example.com",
		TargetRootDomain: "example.com",
		TargetURL:        "https://new.example.com/y",
		Status:           models.StatusActive,
		HttpCode:         200,
		Score:            65,
		ScoreReasons:     "age=none;months=0;injob=2;anchor=clean;flags=none;avail=TAKEN",
	}}); err != nil {
		t.Fatalf("upsert with score columns: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	s2, err := Open(path, WithFlushInterval(5*time.Millisecond))
	if err != nil {
		t.Fatalf("second reopen (idempotent migration): %v", err)
	}
	t.Cleanup(func() { s2.Close() })
	if !hasColumn(t, s2, "score") || !hasColumn(t, s2, "score_reasons") {
		t.Fatal("score columns missing after idempotent reopen")
	}
	page2, err := s2.QueryLinks(ctx, models.LinkFilter{JobID: 1, PageSize: 100})
	if err != nil {
		t.Fatalf("query after reopen: %v", err)
	}
	var found bool
	for _, l := range page2.Items {
		if l.TargetURL == "https://new.example.com/y" {
			found = true
			if l.Score != 65 || l.ScoreReasons != "age=none;months=0;injob=2;anchor=clean;flags=none;avail=TAKEN" {
				t.Fatalf("score columns did not round-trip: %+v", l)
			}
		}
	}
	if !found {
		t.Fatal("upserted row missing after reopen")
	}
}

func TestQueryLinksSortByScore(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "sort.db"), WithFlushInterval(5*time.Millisecond))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	ctx := context.Background()
	jobID, err := s.CreateJob(ctx, models.ScanConfig{SeedURLs: []string{"https://seed.example.com/"}})
	if err != nil {
		t.Fatalf("create job: %v", err)
	}
	scores := []int{10, 90, 50, 90}
	var links []models.OutboundLink
	for i, score := range scores {
		links = append(links, models.OutboundLink{
			JobID:            jobID,
			SourceRootDomain: "seed.example.com",
			SourceURL:        "https://seed.example.com/p",
			TargetHost:       "t.example.com",
			TargetRootDomain: "example.com",
			TargetURL:        "https://t.example.com/" + string(rune('a'+i)),
			ScannedAt:        "2026-12-1" + string(rune('0'+i)) + "T00:00:00Z",
			Score:            score,
		})
	}
	if err := s.UpsertOutboundLinks(ctx, links); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	desc, err := s.QueryLinks(ctx, models.LinkFilter{JobID: jobID, SortBy: "score", SortDir: "desc"})
	if err != nil {
		t.Fatalf("query desc: %v", err)
	}
	wantDesc := []int{90, 90, 50, 10}
	for i, l := range desc.Items {
		if l.Score != wantDesc[i] {
			t.Fatalf("desc order = %v, want %v", scoresOf(desc.Items), wantDesc)
		}
	}
	if desc.Items[0].ID >= desc.Items[1].ID {
		t.Fatalf("score tie not broken by id ASC: ids %d, %d", desc.Items[0].ID, desc.Items[1].ID)
	}
	asc, err := s.QueryLinks(ctx, models.LinkFilter{JobID: jobID, SortBy: "score", SortDir: "asc"})
	if err != nil {
		t.Fatalf("query asc: %v", err)
	}
	wantAsc := []int{10, 50, 90, 90}
	for i, l := range asc.Items {
		if l.Score != wantAsc[i] {
			t.Fatalf("asc order = %v, want %v", scoresOf(asc.Items), wantAsc)
		}
	}
	if _, err := s.QueryLinks(ctx, models.LinkFilter{JobID: jobID, SortBy: "bogus"}); err == nil {
		t.Fatal("unknown sortBy accepted, want whitelist error")
	}
}

func scoresOf(links []models.OutboundLink) []int {
	out := make([]int, len(links))
	for i, l := range links {
		out[i] = l.Score
	}
	return out
}

func TestCountInboundByRootIsJobScoped(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "counts.db"), WithFlushInterval(5*time.Millisecond))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	ctx := context.Background()
	job1, err := s.CreateJob(ctx, models.ScanConfig{SeedURLs: []string{"https://seed.example.com/"}})
	if err != nil {
		t.Fatalf("create job1: %v", err)
	}
	job2, err := s.CreateJob(ctx, models.ScanConfig{SeedURLs: []string{"https://other.example.com/"}})
	if err != nil {
		t.Fatalf("create job2: %v", err)
	}
	var links []models.OutboundLink
	for i := range 3 {
		links = append(links, models.OutboundLink{
			JobID: job1, SourceURL: "https://seed.example.com/p",
			TargetRootDomain: "a.com", TargetURL: "https://a.com/" + string(rune('a'+i)),
		})
	}
	for i := range 2 {
		links = append(links, models.OutboundLink{
			JobID: job1, SourceURL: "https://seed.example.com/p",
			TargetRootDomain: "b.com", TargetURL: "https://b.com/" + string(rune('a'+i)),
		})
	}
	links = append(links, models.OutboundLink{
		JobID: job2, SourceURL: "https://other.example.com/p",
		TargetRootDomain: "a.com", TargetURL: "https://a.com/job2",
	})
	if err := s.UpsertOutboundLinks(ctx, links); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	counts1, err := s.CountInboundByRoot(ctx, job1)
	if err != nil {
		t.Fatalf("count job1: %v", err)
	}
	if counts1["a.com"] != 3 || counts1["b.com"] != 2 || len(counts1) != 2 {
		t.Fatalf("job1 counts = %v, want a.com=3 b.com=2", counts1)
	}
	counts2, err := s.CountInboundByRoot(ctx, job2)
	if err != nil {
		t.Fatalf("count job2: %v", err)
	}
	if counts2["a.com"] != 1 || len(counts2) != 1 {
		t.Fatalf("job2 counts = %v, want a.com=1 only", counts2)
	}
}
