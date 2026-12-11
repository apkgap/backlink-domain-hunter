package exporter

import (
	"bytes"
	"context"
	"encoding/csv"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"backlink-domain-hunter/internal/models"
	"backlink-domain-hunter/internal/storage"
)

var csvBOM = []byte{0xEF, 0xBB, 0xBF}

var wantCSVHeader = []string{
	"ID",
	"Job ID",
	"Scanned At",
	"Source Root Domain",
	"Source URL",
	"Target Host",
	"Target Root Domain",
	"Target URL",
	"Final URL",
	"Anchor Text",
	"Placement",
	"Link Type",
	"Rel",
	"HTTP Code",
	"Status",
	"Domain Availability",
	"Wayback First Seen",
	"เดือนที่มี snapshot (สูงสุด 100)",
	"Error Message",
	"Context Text",
	"Flags",
	"Score",
	"Score Reasons",
}

func writeCSVFixture(t *testing.T, s *storage.Store, jobID int64) ([]byte, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "export.csv")
	if err := WriteCSV(context.Background(), s, jobID, path); err != nil {
		t.Fatalf("WriteCSV: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	return data, path
}

func parseCSV(t *testing.T, data []byte) [][]string {
	t.Helper()
	if !bytes.HasPrefix(data, csvBOM) {
		t.Fatal("CSV file does not start with a UTF-8 BOM")
	}
	r := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, csvBOM)))
	records, err := r.ReadAll()
	if err != nil {
		t.Fatalf("csv.ReadAll: %v", err)
	}
	if len(records) == 0 {
		t.Fatal("CSV file has no header record")
	}
	return records
}

func wantCSVRow(l models.OutboundLink) []string {
	return []string{
		strconv.FormatInt(l.ID, 10),
		strconv.FormatInt(l.JobID, 10),
		l.ScannedAt,
		l.SourceRootDomain,
		l.SourceURL,
		l.TargetHost,
		l.TargetRootDomain,
		l.TargetURL,
		l.FinalURL,
		l.AnchorText,
		string(l.Placement),
		l.LinkType,
		l.Rel,
		strconv.Itoa(l.HttpCode),
		string(l.Status),
		string(l.DomainAvailability),
		l.WaybackFirstSeen,
		strconv.Itoa(l.WaybackSnapshots),
		l.ErrorMessage,
		l.ContextText,
		l.Flags,
		strconv.Itoa(l.Score),
		l.ScoreReasons,
	}
}

func dbRows(t *testing.T, s *storage.Store, jobID int64) []models.OutboundLink {
	t.Helper()
	page, err := s.QueryLinks(context.Background(), models.LinkFilter{
		JobID: jobID, PageSize: 100, SortBy: "scanned_at", SortDir: "asc",
	})
	if err != nil {
		t.Fatalf("QueryLinks: %v", err)
	}
	if len(page.Items) != page.TotalCount {
		t.Fatalf("fixture too large for one page: %d items, %d total", len(page.Items), page.TotalCount)
	}
	return page.Items
}

func TestWriteCSVBOMPresent(t *testing.T) {
	s := newTestStore(t)
	job1, _ := seedFixture(t, s)
	data, _ := writeCSVFixture(t, s, job1)
	if !bytes.HasPrefix(data, csvBOM) {
		t.Errorf("CSV missing UTF-8 BOM prefix; first bytes = % x", data[:3])
	}
}

func TestWriteCSVCRLFLineEndings(t *testing.T) {
	s := newTestStore(t)
	job1, _ := seedFixture(t, s)
	data, _ := writeCSVFixture(t, s, job1)
	body := bytes.TrimPrefix(data, csvBOM)
	for i := 0; i < len(body); i++ {
		if body[i] == '\n' && (i == 0 || body[i-1] != '\r') {
			t.Fatalf("bare LF at byte %d; want CRLF record separators", i)
		}
		if body[i] == '\r' && (i+1 >= len(body) || body[i+1] != '\n') {
			t.Fatalf("bare CR at byte %d; want CRLF record separators", i)
		}
	}
	records := parseCSV(t, data)
	if got := bytes.Count(body, []byte("\r\n")); got != len(records) {
		t.Errorf("CRLF count = %d, want %d (header + rows)", got, len(records))
	}
}

func TestWriteCSVHeaderFrozenColumns(t *testing.T) {
	s := newTestStore(t)
	job1, _ := seedFixture(t, s)
	data, _ := writeCSVFixture(t, s, job1)
	records := parseCSV(t, data)
	if !reflect.DeepEqual(records[0], wantCSVHeader) {
		t.Errorf("header mismatch:\n got %q\nwant %q", records[0], wantCSVHeader)
	}
}

func TestWriteCSVRowCountMatchesDB(t *testing.T) {
	s := newTestStore(t)
	job1, _ := seedFixture(t, s)
	data, _ := writeCSVFixture(t, s, job1)
	records := parseCSV(t, data)
	want := dbCount(t, s, job1)
	if want != 10 {
		t.Fatalf("fixture sanity: DB count = %d, want 10", want)
	}
	if len(records)-1 != want {
		t.Errorf("CSV data rows = %d, want DB count %d", len(records)-1, want)
	}
	for _, rec := range records[1:] {
		if rec[1] != strconv.FormatInt(job1, 10) {
			t.Errorf("row with Job ID %q leaked into export of job %d", rec[1], job1)
		}
		if strings.Contains(rec[7], "job2-") {
			t.Errorf("job-2 row %q leaked into job-1 export", rec[7])
		}
	}
}

func TestWriteCSVRoundTripAgainstDB(t *testing.T) {
	s := newTestStore(t)
	job1, _ := seedFixture(t, s)
	data, _ := writeCSVFixture(t, s, job1)
	records := parseCSV(t, data)
	rows := dbRows(t, s, job1)
	if len(records)-1 != len(rows) {
		t.Fatalf("CSV rows = %d, DB rows = %d", len(records)-1, len(rows))
	}
	for i, l := range rows {
		if !reflect.DeepEqual(records[i+1], wantCSVRow(l)) {
			t.Errorf("row %d mismatch:\n got %q\nwant %q", i, records[i+1], wantCSVRow(l))
		}
	}
	if !bytes.Contains(data, []byte(thaiAnchor)) {
		t.Error("CSV file does not contain the raw UTF-8 Thai anchor text")
	}
}

func TestWriteCSVQuotesCommasQuotesNewlines(t *testing.T) {
	s := newTestStore(t)
	jobID := mustCreateJob(t, s, "https://quote.example.com/")
	l := link("2026-12-11T12:00:00Z", "https://quote.example.com/a", "https://tricky.com/page", "tricky.com",
		models.PlacementContent, models.StatusActive, models.AvailTaken, 200,
		"รีวิว \"ดีที่สุด\", อันดับ 1\nบรรทัดสอง")
	l.JobID = jobID
	l.ContextText = "he said \"go\", then left\nnext line"
	l.Flags = "parked,soft404"
	l.Score = 87
	l.ScoreReasons = "wayback:เก่า, ต่อเนื่อง \"มาก\"\nanchor สะอาด"
	l.ErrorMessage = "err, with \"quotes\""
	if err := s.UpsertOutboundLinks(context.Background(), []models.OutboundLink{l}); err != nil {
		t.Fatalf("UpsertOutboundLinks: %v", err)
	}
	data, _ := writeCSVFixture(t, s, jobID)
	records := parseCSV(t, data)
	if len(records) != 2 {
		t.Fatalf("records = %d, want header + 1 row", len(records))
	}
	rows := dbRows(t, s, jobID)
	if !reflect.DeepEqual(records[1], wantCSVRow(rows[0])) {
		t.Errorf("quoted row mismatch:\n got %q\nwant %q", records[1], wantCSVRow(rows[0]))
	}
	if !bytes.Contains(data, []byte("\"\"")) {
		t.Error("CSV does not escape embedded quotes by doubling (RFC4180)")
	}
	if !bytes.Contains(data, []byte("\n")) {
		t.Error("embedded newline missing from quoted field")
	}
}

func TestWriteCSVNormalizesCRLFInsideFields(t *testing.T) {
	s := newTestStore(t)
	jobID := mustCreateJob(t, s, "https://crlf.example.com/")
	l := link("2026-12-11T12:00:00Z", "https://crlf.example.com/a", "https://crlf.com/page", "crlf.com",
		models.PlacementContent, models.StatusActive, models.AvailTaken, 200, "anchor")
	l.JobID = jobID
	l.ContextText = "line1\r\nline2"
	if err := s.UpsertOutboundLinks(context.Background(), []models.OutboundLink{l}); err != nil {
		t.Fatalf("UpsertOutboundLinks: %v", err)
	}
	data, _ := writeCSVFixture(t, s, jobID)
	records := parseCSV(t, data)
	if len(records) != 2 {
		t.Fatalf("records = %d, want header + 1 row", len(records))
	}
	if records[1][19] != "line1\nline2" {
		t.Errorf("ContextText = %q, want %q (csv writer normalizes embedded CRLF to LF)", records[1][19], "line1\nline2")
	}
}

func TestWriteCSVEmptyJob(t *testing.T) {
	s := newTestStore(t)
	jobID := mustCreateJob(t, s, "https://empty.example.com/")
	data, _ := writeCSVFixture(t, s, jobID)
	records := parseCSV(t, data)
	if len(records) != 1 {
		t.Errorf("empty job records = %d, want header only", len(records))
	}
	if len(records)-1 != dbCount(t, s, jobID) {
		t.Errorf("empty job data rows = %d, want 0 (= DB count)", len(records)-1)
	}
}

func TestWriteCSVUnknownJob(t *testing.T) {
	s := newTestStore(t)
	path := filepath.Join(t.TempDir(), "nope.csv")
	if err := WriteCSV(context.Background(), s, 9999, path); err == nil {
		t.Fatal("WriteCSV with unknown job: want error, got nil")
	}
}

func TestWriteCSVEmptyPath(t *testing.T) {
	s := newTestStore(t)
	jobID := mustCreateJob(t, s, "https://seed.example.com/")
	if err := WriteCSV(context.Background(), s, jobID, ""); err == nil {
		t.Fatal("WriteCSV with empty path: want error, got nil")
	}
}
