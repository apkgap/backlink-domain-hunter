package exporter

import (
	"context"
	"testing"

	"backlink-domain-hunter/internal/models"
)

func TestWriteExcelAllSheetContextTextAndFlags(t *testing.T) {
	s := newTestStore(t)
	jobID := mustCreateJob(t, s, "https://seed.example.com/")
	ctx := context.Background()
	l := link("2026-12-11T10:00:00Z", "https://seed.example.com/a", "https://parked.com/x", "parked.com",
		models.PlacementContent, models.StatusActive, models.AvailTaken, 200, "anchor")
	l.JobID = jobID
	l.ContextText = "surrounding paragraph text"
	l.Flags = "parked,soft404"
	if err := s.UpsertOutboundLinks(ctx, []models.OutboundLink{l}); err != nil {
		t.Fatalf("UpsertOutboundLinks: %v", err)
	}
	f, _ := writeAndOpenExcel(t, s, jobID)

	idx := headerIndex(t, f, SheetAll)
	ctCol, okCT := idx["Context Text"]
	flCol, okFL := idx["Flags"]
	if !okCT || !okFL {
		t.Fatalf("All sheet missing Context Text/Flags headers: %v", idx)
	}
	if got := cellAt(t, f, SheetAll, ctCol, 2); got != "surrounding paragraph text" {
		t.Fatalf("All sheet Context Text = %q, want surrounding paragraph text", got)
	}
	if got := cellAt(t, f, SheetAll, flCol, 2); got != "parked,soft404" {
		t.Fatalf("All sheet Flags = %q, want parked,soft404", got)
	}
}
