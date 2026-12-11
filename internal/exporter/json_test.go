package exporter

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"backlink-domain-hunter/internal/models"
	"backlink-domain-hunter/internal/storage"
)

// contractJSONKeys are all 23 frozen OutboundLink JSON fields (docs/03 §1,
// including amendment H contextText, amendment I flags and amendment J
// score/scoreReasons).
var contractJSONKeys = []string{
	"id", "jobId", "scannedAt", "sourceRootDomain", "sourceUrl",
	"targetHost", "targetRootDomain", "targetUrl", "finalUrl", "anchorText",
	"placement", "linkType", "rel", "httpCode", "status",
	"domainAvailability", "waybackFirstSeen", "waybackSnapshots", "errorMessage",
	"contextText", "flags", "score", "scoreReasons",
}

func writeJSONFixture(t *testing.T, s *storage.Store, jobID int64) ([]byte, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "export.json")
	if err := WriteJSON(context.Background(), s, jobID, path); err != nil {
		t.Fatalf("WriteJSON: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	return data, path
}

// dbCount reads the authoritative row count for the job straight from the
// store (SELECT COUNT(*) behind QueryLinks.TotalCount).
func dbCount(t *testing.T, s *storage.Store, jobID int64) int {
	t.Helper()
	page, err := s.QueryLinks(context.Background(), models.LinkFilter{JobID: jobID, PageSize: 1})
	if err != nil {
		t.Fatalf("QueryLinks: %v", err)
	}
	return page.TotalCount
}

func TestWriteJSONRowCountMatchesDB(t *testing.T) {
	s := newTestStore(t)
	job1, _ := seedFixture(t, s)
	data, _ := writeJSONFixture(t, s, job1)

	var links []models.OutboundLink
	if err := json.Unmarshal(data, &links); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	want := dbCount(t, s, job1)
	if want != 10 {
		t.Fatalf("fixture sanity: DB count = %d, want 10", want)
	}
	if len(links) != want {
		t.Errorf("JSON records = %d, want DB count %d", len(links), want)
	}
	// Job scoping: nothing from job 2 may leak in.
	for _, l := range links {
		if l.JobID != job1 {
			t.Errorf("record %d belongs to job %d, want %d", l.ID, l.JobID, job1)
		}
		if strings.Contains(l.TargetURL, "job2-") {
			t.Errorf("job-2 row %q leaked into job-1 export", l.TargetURL)
		}
	}
}

func TestWriteJSONAllContractFieldsPresent(t *testing.T) {
	s := newTestStore(t)
	job1, _ := seedFixture(t, s)
	data, _ := writeJSONFixture(t, s, job1)

	var records []map[string]any
	if err := json.Unmarshal(data, &records); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if len(records) == 0 {
		t.Fatal("no records exported")
	}
	for i, rec := range records {
		if len(rec) != len(contractJSONKeys) {
			t.Errorf("record %d has %d fields, want exactly %d", i, len(rec), len(contractJSONKeys))
		}
		for _, key := range contractJSONKeys {
			if _, ok := rec[key]; !ok {
				t.Errorf("record %d missing contract field %q", i, key)
			}
		}
	}
}

func TestWriteJSONValuesRoundTrip(t *testing.T) {
	s := newTestStore(t)
	job1, _ := seedFixture(t, s)
	data, _ := writeJSONFixture(t, s, job1)

	var links []models.OutboundLink
	if err := json.Unmarshal(data, &links); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	var got *models.OutboundLink
	for i := range links {
		if links[i].TargetURL == "https://expired-one.com/page" {
			got = &links[i]
			break
		}
	}
	if got == nil {
		t.Fatal("expired-one.com row missing from JSON export")
	}
	// Rebuild the exact fixture row; only ID/JobID are DB-assigned.
	want := link("2026-12-11T10:00:00Z", "https://seed.example.com/c", "https://expired-one.com/page", "expired-one.com",
		models.PlacementContent, models.StatusDeadDomain, models.AvailAvailable, 0, thaiAnchor)
	want.WaybackFirstSeen = "2018-04-12"
	want.WaybackSnapshots = 71
	want.ID = got.ID
	want.JobID = job1
	if !reflect.DeepEqual(*got, want) {
		t.Errorf("round-trip mismatch:\n got %+v\nwant %+v", *got, want)
	}
	if got.ID <= 0 {
		t.Errorf("ID = %d, want DB-assigned positive ID", got.ID)
	}
	// Thai text is stored as raw UTF-8, not escaped or mangled.
	if !bytes.Contains(data, []byte(thaiAnchor)) {
		t.Error("JSON file does not contain the raw UTF-8 Thai anchor text")
	}
}

func TestWriteJSONRedirectFinalURL(t *testing.T) {
	s := newTestStore(t)
	job1, _ := seedFixture(t, s)
	data, _ := writeJSONFixture(t, s, job1)

	var links []models.OutboundLink
	if err := json.Unmarshal(data, &links); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	for _, l := range links {
		if l.TargetURL == "https://moved.com/z" {
			if l.FinalURL != "https://moved.com/new" || l.Status != models.StatusRedirect || l.HttpCode != 301 {
				t.Errorf("redirect row = %+v, want FinalURL/status/httpCode preserved", l)
			}
			return
		}
	}
	t.Error("redirect row missing from JSON export")
}

func TestWriteJSONEmptyJob(t *testing.T) {
	s := newTestStore(t)
	jobID := mustCreateJob(t, s, "https://empty.example.com/")
	data, _ := writeJSONFixture(t, s, jobID)

	if strings.TrimSpace(string(data)) != "[]" {
		t.Errorf("empty job JSON = %q, want []", string(data))
	}
	var links []models.OutboundLink
	if err := json.Unmarshal(data, &links); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if len(links) != dbCount(t, s, jobID) || len(links) != 0 {
		t.Errorf("empty job records = %d, want 0 (= DB count)", len(links))
	}
}

func TestWriteJSONUnknownJob(t *testing.T) {
	s := newTestStore(t)
	path := filepath.Join(t.TempDir(), "nope.json")
	if err := WriteJSON(context.Background(), s, 9999, path); err == nil {
		t.Fatal("WriteJSON with unknown job: want error, got nil")
	}
}

func TestWriteJSONEmptyPath(t *testing.T) {
	s := newTestStore(t)
	jobID := mustCreateJob(t, s, "https://seed.example.com/")
	if err := WriteJSON(context.Background(), s, jobID, ""); err == nil {
		t.Fatal("WriteJSON with empty path: want error, got nil")
	}
}
