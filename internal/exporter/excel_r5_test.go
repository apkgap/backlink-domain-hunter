package exporter

import (
	"context"
	"testing"

	"backlink-domain-hunter/internal/models"
)

func TestWriteExcelAllSheetScoreAndReasons(t *testing.T) {
	s := newTestStore(t)
	jobID := mustCreateJob(t, s, "https://seed.example.com/")
	ctx := context.Background()
	l := link("2026-12-11T10:00:00Z", "https://seed.example.com/a", "https://old.com/x", "old.com",
		models.PlacementContent, models.StatusDeadDomain, models.AvailAvailable, 0, "anchor")
	l.JobID = jobID
	l.Score = 87
	l.ScoreReasons = "age=12y;months=41;injob=7;anchor=clean;flags=none;avail=AVAILABLE"
	if err := s.UpsertOutboundLinks(ctx, []models.OutboundLink{l}); err != nil {
		t.Fatalf("UpsertOutboundLinks: %v", err)
	}
	f, _ := writeAndOpenExcel(t, s, jobID)

	idx := headerIndex(t, f, SheetAll)
	scoreCol, okScore := idx["Score"]
	reasonsCol, okReasons := idx["Score Reasons"]
	if !okScore || !okReasons {
		t.Fatalf("All sheet missing Score/Score Reasons headers: %v", idx)
	}
	if got := cellAt(t, f, SheetAll, scoreCol, 2); got != "87" {
		t.Fatalf("All sheet Score = %q, want 87", got)
	}
	if got := cellAt(t, f, SheetAll, reasonsCol, 2); got != l.ScoreReasons {
		t.Fatalf("All sheet Score Reasons = %q, want %q", got, l.ScoreReasons)
	}
}
