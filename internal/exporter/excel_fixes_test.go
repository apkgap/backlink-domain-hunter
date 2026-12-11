package exporter

import (
	"context"
	"testing"

	"backlink-domain-hunter/internal/models"
)

func TestAvailableSheetExcludesLiveRecheckedRow(t *testing.T) {
	s := newTestStore(t)
	jobID := mustCreateJob(t, s, "https://seed.example.com/")
	ctx := context.Background()
	links := []models.OutboundLink{
		link("2026-12-11T10:00:00Z", "https://seed.example.com/p1", "https://live.example.com/page", "live.example.com", models.PlacementContent, models.StatusActive, models.AvailTaken, 200, "live"),
		link("2026-12-11T10:00:00Z", "https://seed.example.com/p2", "https://expired.example.com/page", "expired.example.com", models.PlacementContent, models.StatusDeadDomain, models.AvailAvailable, 0, "expired"),
	}
	for i := range links {
		links[i].JobID = jobID
	}
	if err := s.UpsertOutboundLinks(ctx, links); err != nil {
		t.Fatal(err)
	}
	f, _ := writeAndOpenExcel(t, s, jobID)
	if n := rowCount(t, f, SheetAvailable); n != 2 {
		t.Fatalf("Available_Domains rows = %d, want 2 (header + only the genuinely AVAILABLE row)", n)
	}
	idx := headerIndex(t, f, SheetAvailable)
	domCol := idx["Target Root Domain"]
	availCol := idx["Domain Availability"]
	if got := cellAt(t, f, SheetAvailable, domCol, 2); got != "expired.example.com" {
		t.Fatalf("Available sheet row domain = %q, want expired.example.com", got)
	}
	if got := cellAt(t, f, SheetAvailable, availCol, 2); got != string(models.AvailAvailable) {
		t.Fatalf("Available sheet row availability = %q, want AVAILABLE", got)
	}
	rows, err := f.GetRows(SheetAvailable)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		for _, cell := range row {
			if cell == "live.example.com" {
				t.Fatal("live rechecked row (TAKEN) leaked into Available_Domains")
			}
		}
	}
}
