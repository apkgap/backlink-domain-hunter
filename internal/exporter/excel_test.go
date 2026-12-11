package exporter

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"

	"backlink-domain-hunter/internal/models"
	"backlink-domain-hunter/internal/storage"
)

// thaiAnchor is the acceptance example from docs/manual ch.5 §5.1: Thai
// anchor text must round-trip through the .xlsx unchanged.
const thaiAnchor = "อ่านรีวิวฉบับเต็ม"

// ---------------------------------------------------------------------------
// Offline fixtures: a real SQLite store in a temp dir (never the user config
// dir), seeded through the public storage surface.
// ---------------------------------------------------------------------------

func newTestStore(t *testing.T) *storage.Store {
	t.Helper()
	s, err := storage.Open(filepath.Join(t.TempDir(), "export_test.db"),
		storage.WithFlushInterval(5*time.Millisecond))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Errorf("store.Close: %v", err)
		}
	})
	return s
}

func mustCreateJob(t *testing.T, s *storage.Store, seed string) int64 {
	t.Helper()
	id, err := s.CreateJob(context.Background(), models.ScanConfig{
		SeedURLs: []string{seed},
		Mode:     models.CrawlModeFast,
	})
	if err != nil {
		t.Fatalf("CreateJob: %v", err)
	}
	return id
}

func link(scannedAt, sourceURL, targetURL, targetRoot string, placement models.LinkPlacement,
	status models.LinkStatus, avail models.DomainAvailability, httpCode int, anchor string) models.OutboundLink {
	host := strings.TrimPrefix(targetURL, "https://")
	if i := strings.Index(host, "/"); i >= 0 {
		host = host[:i]
	}
	return models.OutboundLink{
		ScannedAt:          scannedAt,
		SourceRootDomain:   "seed.example.com",
		SourceURL:          sourceURL,
		TargetHost:         host,
		TargetRootDomain:   targetRoot,
		TargetURL:          targetURL,
		AnchorText:         anchor,
		Placement:          placement,
		LinkType:           "dofollow",
		Rel:                "-",
		HttpCode:           httpCode,
		Status:             status,
		DomainAvailability: avail,
	}
}

// seedFixture creates two jobs. Job 1 has 10 links (2 AVAILABLE, 4
// BROKEN_404 with mixed placements inserted BOILERPLATE/UNKNOWN first so the
// CONTENT-first ordering is actually exercised); job 2 has 2 links to prove
// job scoping. Returns (job1ID, job2ID).
func seedFixture(t *testing.T, s *storage.Store) (int64, int64) {
	t.Helper()
	ctx := context.Background()
	job1 := mustCreateJob(t, s, "https://seed.example.com/")
	job2 := mustCreateJob(t, s, "https://other-seed.example.com/")

	l1 := link("2026-12-11T10:01:00Z", "https://seed.example.com/a", "https://taken.com/footer-gone", "taken.com",
		models.PlacementBoilerplate, models.StatusBrokenPage, models.AvailTaken, 404, "ลิงก์ส่วนท้าย")
	l2 := link("2026-12-11T10:02:00Z", "https://seed.example.com/a", "https://taken.com/unknown-gone", "taken.com",
		models.PlacementUnknown, models.StatusBrokenPage, models.AvailTaken, 410, "ไม่ทราบตำแหน่ง")
	l3 := link("2026-12-11T10:03:00Z", "https://seed.example.com/b", "https://taken.com/gone", "taken.com",
		models.PlacementContent, models.StatusBrokenPage, models.AvailTaken, 404, "บทความแนะนำ")
	l4 := link("2026-12-11T10:04:00Z", "https://seed.example.com/b", "https://other.com/deep", "other.com",
		models.PlacementContent, models.StatusBrokenPage, models.AvailTaken, 404, "เนื้อหาลึก")
	l5 := link("2026-12-11T10:00:00Z", "https://seed.example.com/c", "https://expired-one.com/page", "expired-one.com",
		models.PlacementContent, models.StatusDeadDomain, models.AvailAvailable, 0, thaiAnchor)
	l5.WaybackFirstSeen = "2018-04-12"
	l5.WaybackSnapshots = 71
	l6 := link("2026-12-11T10:05:00Z", "https://seed.example.com/c", "https://expired-two.co.th/post", "expired-two.co.th",
		models.PlacementBoilerplate, models.StatusDeadDomain, models.AvailAvailable, 0, "ลิงก์เก่า")
	l7 := link("2026-12-11T10:06:00Z", "https://seed.example.com/d", "https://healthy.com/ok", "healthy.com",
		models.PlacementContent, models.StatusActive, models.AvailTaken, 200, "เว็บปกติ")
	l8 := link("2026-12-11T10:07:00Z", "https://seed.example.com/d", "https://shielded.com/x", "shielded.com",
		models.PlacementUnknown, models.StatusBlockedWAF, models.AvailUnchecked, 403, "โดนบล็อก")
	l9 := link("2026-12-11T10:08:00Z", "https://seed.example.com/e", "https://ambiguous.co.th/y", "ambiguous.co.th",
		models.PlacementBoilerplate, models.StatusDeadDomain, models.AvailManualCheck, 0, "คลุมเครือ")
	l10 := link("2026-12-11T10:09:00Z", "https://seed.example.com/e", "https://moved.com/z", "moved.com",
		models.PlacementUnknown, models.StatusRedirect, models.AvailTaken, 301, "ย้ายแล้ว")
	l10.FinalURL = "https://moved.com/new"

	job1Links := []models.OutboundLink{l1, l2, l3, l4, l5, l6, l7, l8, l9, l10}
	for i := range job1Links {
		job1Links[i].JobID = job1
	}
	if err := s.UpsertOutboundLinks(ctx, job1Links); err != nil {
		t.Fatalf("UpsertOutboundLinks job1: %v", err)
	}

	j2a := link("2026-12-11T11:00:00Z", "https://other-seed.example.com/x", "https://job2-available.com/a", "job2-available.com",
		models.PlacementContent, models.StatusDeadDomain, models.AvailAvailable, 0, "โดเมนว่างงานสอง")
	j2b := link("2026-12-11T11:01:00Z", "https://other-seed.example.com/x", "https://job2-broken.com/b", "job2-broken.com",
		models.PlacementContent, models.StatusBrokenPage, models.AvailTaken, 404, "ลิงก์เสียงานสอง")
	job2Links := []models.OutboundLink{j2a, j2b}
	for i := range job2Links {
		job2Links[i].JobID = job2
	}
	if err := s.UpsertOutboundLinks(ctx, job2Links); err != nil {
		t.Fatalf("UpsertOutboundLinks job2: %v", err)
	}
	return job1, job2
}

// writeAndOpenExcel exports jobID to a temp file and re-opens it with
// excelize, exactly like a user opening the file in Excel.
func writeAndOpenExcel(t *testing.T, s *storage.Store, jobID int64) (*excelize.File, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), fmt.Sprintf("job-%d.xlsx", jobID))
	if err := WriteExcel(context.Background(), s, jobID, path); err != nil {
		t.Fatalf("WriteExcel: %v", err)
	}
	f, err := excelize.OpenFile(path)
	if err != nil {
		t.Fatalf("excelize.OpenFile: %v", err)
	}
	t.Cleanup(func() {
		if err := f.Close(); err != nil {
			t.Errorf("excelize.Close: %v", err)
		}
	})
	return f, path
}

// headerIndex maps header name -> 1-based column number for a sheet.
func headerIndex(t *testing.T, f *excelize.File, sheet string) map[string]int {
	t.Helper()
	rows, err := f.GetRows(sheet)
	if err != nil {
		t.Fatalf("GetRows(%s): %v", sheet, err)
	}
	if len(rows) == 0 {
		t.Fatalf("sheet %s has no header row", sheet)
	}
	idx := make(map[string]int, len(rows[0]))
	for i, h := range rows[0] {
		idx[h] = i + 1
	}
	return idx
}

func cellAt(t *testing.T, f *excelize.File, sheet string, col, row int) string {
	t.Helper()
	name, err := excelize.ColumnNumberToName(col)
	if err != nil {
		t.Fatalf("ColumnNumberToName(%d): %v", col, err)
	}
	v, err := f.GetCellValue(sheet, fmt.Sprintf("%s%d", name, row))
	if err != nil {
		t.Fatalf("GetCellValue(%s!%s%d): %v", sheet, name, row, err)
	}
	return v
}

func rowCount(t *testing.T, f *excelize.File, sheet string) int {
	t.Helper()
	rows, err := f.GetRows(sheet)
	if err != nil {
		t.Fatalf("GetRows(%s): %v", sheet, err)
	}
	return len(rows)
}

// colorEqual accepts the exact RGB or the alpha-prefixed form.
func colorEqual(got, want string) bool {
	return strings.EqualFold(got, want) || strings.EqualFold(got, "FF"+want)
}

// ---------------------------------------------------------------------------
// Sheet names, filters and row counts
// ---------------------------------------------------------------------------

func TestWriteExcelSheetNamesAndRowCounts(t *testing.T) {
	s := newTestStore(t)
	job1, _ := seedFixture(t, s)
	f, _ := writeAndOpenExcel(t, s, job1)

	got := f.GetSheetList()
	want := []string{SheetAvailable, SheetBroken404, SheetAll}
	if len(got) != len(want) {
		t.Fatalf("sheets = %v, want exactly %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("sheet %d = %q, want %q", i, got[i], want[i])
		}
	}

	// Header + data rows: 2 AVAILABLE, 4 BROKEN_404, 10 total.
	if n := rowCount(t, f, SheetAvailable); n != 3 {
		t.Errorf("Available_Domains rows = %d, want 3 (header + 2)", n)
	}
	if n := rowCount(t, f, SheetBroken404); n != 5 {
		t.Errorf("Broken_Links_404 rows = %d, want 5 (header + 4)", n)
	}
	if n := rowCount(t, f, SheetAll); n != 11 {
		t.Errorf("All_Outbound_Links rows = %d, want 11 (header + 10)", n)
	}

	// Available sheet contains only AVAILABLE rows.
	availIdx := headerIndex(t, f, SheetAvailable)
	for r := 2; r <= 3; r++ {
		if v := cellAt(t, f, SheetAvailable, availIdx["Domain Availability"], r); v != string(models.AvailAvailable) {
			t.Errorf("Available row %d availability = %q, want AVAILABLE", r, v)
		}
	}
	// 404 sheet contains only BROKEN_404 rows.
	brokenIdx := headerIndex(t, f, SheetBroken404)
	for r := 2; r <= 5; r++ {
		if v := cellAt(t, f, SheetBroken404, brokenIdx["Status"], r); v != string(models.StatusBrokenPage) {
			t.Errorf("404 row %d status = %q, want BROKEN_404", r, v)
		}
	}
	// All sheet carries every job-1 target URL and nothing from job 2.
	allIdx := headerIndex(t, f, SheetAll)
	seen := make(map[string]bool)
	for r := 2; r <= 11; r++ {
		seen[cellAt(t, f, SheetAll, allIdx["Target URL"], r)] = true
	}
	for _, u := range []string{
		"https://taken.com/footer-gone", "https://taken.com/unknown-gone",
		"https://taken.com/gone", "https://other.com/deep",
		"https://expired-one.com/page", "https://expired-two.co.th/post",
		"https://healthy.com/ok", "https://shielded.com/x",
		"https://ambiguous.co.th/y", "https://moved.com/z",
	} {
		if !seen[u] {
			t.Errorf("All sheet missing %q", u)
		}
	}
	for u := range seen {
		if strings.Contains(u, "job2-") {
			t.Errorf("All sheet leaked job-2 row %q", u)
		}
	}
}

// TestWriteExcelBrokenContentFirst proves the 404 sheet sorts CONTENT rows
// before BOILERPLATE/UNKNOWN even though the DB order starts with
// BOILERPLATE (insertion order in the fixture).
func TestWriteExcelBrokenContentFirst(t *testing.T) {
	s := newTestStore(t)
	job1, _ := seedFixture(t, s)
	f, _ := writeAndOpenExcel(t, s, job1)

	idx := headerIndex(t, f, SheetBroken404)
	wantPlacement := []string{"CONTENT", "CONTENT", "BOILERPLATE", "UNKNOWN"}
	wantURL := []string{
		"https://taken.com/gone", "https://other.com/deep",
		"https://taken.com/footer-gone", "https://taken.com/unknown-gone",
	}
	for i, want := range wantPlacement {
		r := i + 2
		if got := cellAt(t, f, SheetBroken404, idx["Placement"], r); got != want {
			t.Errorf("404 row %d placement = %q, want %q (CONTENT first)", r, got, want)
		}
		if got := cellAt(t, f, SheetBroken404, idx["Target URL"], r); got != wantURL[i] {
			t.Errorf("404 row %d url = %q, want %q", r, got, wantURL[i])
		}
	}
}

// ---------------------------------------------------------------------------
// Styling: freeze pane, auto-filter, dark header, widths, tab colors
// ---------------------------------------------------------------------------

func TestWriteExcelFreezePaneAndAutoFilter(t *testing.T) {
	s := newTestStore(t)
	job1, _ := seedFixture(t, s)
	f, path := writeAndOpenExcel(t, s, job1)

	for _, sheet := range []string{SheetAvailable, SheetBroken404, SheetAll} {
		panes, err := f.GetPanes(sheet)
		if err != nil {
			t.Fatalf("GetPanes(%s): %v", sheet, err)
		}
		if !panes.Freeze || panes.YSplit != 1 || panes.TopLeftCell != "A2" {
			t.Errorf("%s panes = %+v, want frozen top row (Freeze, YSplit=1, A2)", sheet, panes)
		}
	}

	// excelize v2.11 has no GetAutoFilter reader; verify the saved XML
	// directly: every worksheet must carry an <autoFilter ref="A1:...">.
	zr, err := zip.OpenReader(path)
	if err != nil {
		t.Fatalf("zip.OpenReader: %v", err)
	}
	defer zr.Close()
	found := 0
	for _, zf := range zr.File {
		if !strings.HasPrefix(zf.Name, "xl/worksheets/") || !strings.HasSuffix(zf.Name, ".xml") {
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			t.Fatalf("open %s: %v", zf.Name, err)
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatalf("read %s: %v", zf.Name, err)
		}
		if bytes.Contains(data, []byte("<autoFilter ")) {
			found++
			// excelize serializes the range with absolute coordinates
			// ($A$1:$U$3); accept either form, but it must start at A1.
			if !bytes.Contains(data, []byte(`ref="$A$1:`)) && !bytes.Contains(data, []byte(`ref="A1:`)) {
				t.Errorf("%s autoFilter does not start at header row A1", zf.Name)
			}
		}
	}
	if found != 3 {
		t.Errorf("worksheets with autoFilter = %d, want 3", found)
	}
}

func TestWriteExcelHeaderStyleWidthsAndTabColors(t *testing.T) {
	s := newTestStore(t)
	job1, _ := seedFixture(t, s)
	f, _ := writeAndOpenExcel(t, s, job1)

	wantTab := map[string]string{
		SheetAvailable: tabColorAvailable,
		SheetBroken404: tabColorBroken,
		SheetAll:       tabColorAll,
	}
	for sheet, wantColor := range wantTab {
		// Dark header row with white bold font.
		styleID, err := f.GetCellStyle(sheet, "A1")
		if err != nil {
			t.Fatalf("GetCellStyle(%s): %v", sheet, err)
		}
		style, err := f.GetStyle(styleID)
		if err != nil {
			t.Fatalf("GetStyle(%s): %v", sheet, err)
		}
		if len(style.Fill.Color) == 0 || !colorEqual(style.Fill.Color[0], headerFillColor) {
			t.Errorf("%s header fill = %v, want dark %s", sheet, style.Fill.Color, headerFillColor)
		}
		if style.Font == nil || !style.Font.Bold || !colorEqual(style.Font.Color, "FFFFFF") {
			t.Errorf("%s header font = %+v, want white bold", sheet, style.Font)
		}

		// Tab color.
		props, err := f.GetSheetProps(sheet)
		if err != nil {
			t.Fatalf("GetSheetProps(%s): %v", sheet, err)
		}
		if props.TabColorRGB == nil || !colorEqual(*props.TabColorRGB, wantColor) {
			t.Errorf("%s tab color = %v, want %s", sheet, props.TabColorRGB, wantColor)
		}

		// Auto column widths: every column sized, long URL columns wider
		// than the narrow ID column.
		idx := headerIndex(t, f, sheet)
		idWidth, err := f.GetColWidth(sheet, "A")
		if err != nil {
			t.Fatalf("GetColWidth(%s, A): %v", sheet, err)
		}
		urlCol, err := excelize.ColumnNumberToName(idx["Target URL"])
		if err != nil {
			t.Fatalf("ColumnNumberToName: %v", err)
		}
		urlWidth, err := f.GetColWidth(sheet, urlCol)
		if err != nil {
			t.Fatalf("GetColWidth(%s, %s): %v", sheet, urlCol, err)
		}
		if idWidth <= 0 || urlWidth <= 0 {
			t.Errorf("%s widths not set: id=%v url=%v", sheet, idWidth, urlWidth)
		}
		if urlWidth <= idWidth {
			t.Errorf("%s auto width: URL column (%v) should be wider than ID column (%v)", sheet, urlWidth, idWidth)
		}
	}
}

// ---------------------------------------------------------------------------
// Thai round-trip and helper link columns
// ---------------------------------------------------------------------------

func TestWriteExcelThaiAnchorRoundTrip(t *testing.T) {
	s := newTestStore(t)
	job1, _ := seedFixture(t, s)
	f, _ := writeAndOpenExcel(t, s, job1)

	for _, sheet := range []string{SheetAll, SheetAvailable} {
		idx := headerIndex(t, f, sheet)
		found := false
		for r := 2; r <= rowCount(t, f, sheet); r++ {
			if cellAt(t, f, sheet, idx["Target URL"], r) == "https://expired-one.com/page" {
				got := cellAt(t, f, sheet, idx["Anchor Text"], r)
				if got != thaiAnchor {
					t.Errorf("%s Thai anchor = %q, want %q (UTF-8 round-trip)", sheet, got, thaiAnchor)
				}
				found = true
			}
		}
		if !found {
			t.Errorf("%s: row with Thai anchor not found", sheet)
		}
	}
}

func TestWriteExcelWaybackAhrefsHelperColumns(t *testing.T) {
	s := newTestStore(t)
	job1, _ := seedFixture(t, s)
	f, _ := writeAndOpenExcel(t, s, job1)

	idx := headerIndex(t, f, SheetAvailable)
	waybackCol, okW := idx["Wayback Machine"]
	ahrefsCol, okA := idx["Ahrefs Free Checker"]
	if !okW || !okA {
		t.Fatalf("Available sheet missing helper columns, headers=%v", idx)
	}
	// Row 2 is expired-one.com (scanned_at asc).
	if got := cellAt(t, f, SheetAvailable, waybackCol, 2); got != "https://web.archive.org/web/*/expired-one.com" {
		t.Errorf("Wayback cell = %q, want https://web.archive.org/web/*/expired-one.com", got)
	}
	if got := cellAt(t, f, SheetAvailable, ahrefsCol, 2); got != ahrefsCheckerURL {
		t.Errorf("Ahrefs cell = %q, want %q", got, ahrefsCheckerURL)
	}
	// Both helper cells are clickable external hyperlinks.
	for _, col := range []int{waybackCol, ahrefsCol} {
		name, err := excelize.ColumnNumberToName(col)
		if err != nil {
			t.Fatalf("ColumnNumberToName: %v", err)
		}
		cell := fmt.Sprintf("%s2", name)
		isLink, target, err := f.GetCellHyperLink(SheetAvailable, cell)
		if err != nil {
			t.Fatalf("GetCellHyperLink(%s): %v", cell, err)
		}
		if !isLink || target != cellAt(t, f, SheetAvailable, col, 2) {
			t.Errorf("cell %s hyperlink = (%v, %q), want clickable link to the cell URL", cell, isLink, target)
		}
	}
	// The B13 label must be present on the snapshots column.
	if _, ok := idx["เดือนที่มี snapshot (สูงสุด 100)"]; !ok {
		t.Errorf("Available sheet missing B13 snapshots label; headers=%v", idx)
	}
	if got := cellAt(t, f, SheetAvailable, idx["เดือนที่มี snapshot (สูงสุด 100)"], 2); got != "71" {
		t.Errorf("snapshots cell = %q, want 71", got)
	}
}

// ---------------------------------------------------------------------------
// Scoping, empty job, error paths
// ---------------------------------------------------------------------------

func TestWriteExcelJobScoping(t *testing.T) {
	s := newTestStore(t)
	_, job2 := seedFixture(t, s)
	f, _ := writeAndOpenExcel(t, s, job2)

	if n := rowCount(t, f, SheetAll); n != 3 {
		t.Errorf("job2 All rows = %d, want 3 (header + 2)", n)
	}
	if n := rowCount(t, f, SheetAvailable); n != 2 {
		t.Errorf("job2 Available rows = %d, want 2 (header + 1)", n)
	}
	if n := rowCount(t, f, SheetBroken404); n != 2 {
		t.Errorf("job2 404 rows = %d, want 2 (header + 1)", n)
	}
	idx := headerIndex(t, f, SheetAll)
	for r := 2; r <= 3; r++ {
		u := cellAt(t, f, SheetAll, idx["Target URL"], r)
		if !strings.Contains(u, "job2-") {
			t.Errorf("job2 export leaked foreign row %q", u)
		}
	}
}

func TestWriteExcelEmptyJob(t *testing.T) {
	s := newTestStore(t)
	jobID := mustCreateJob(t, s, "https://empty.example.com/")
	f, _ := writeAndOpenExcel(t, s, jobID)

	for _, sheet := range []string{SheetAvailable, SheetBroken404, SheetAll} {
		if n := rowCount(t, f, sheet); n != 1 {
			t.Errorf("empty job %s rows = %d, want 1 (header only)", sheet, n)
		}
		panes, err := f.GetPanes(sheet)
		if err != nil || !panes.Freeze {
			t.Errorf("empty job %s: freeze pane missing (panes=%+v err=%v)", sheet, panes, err)
		}
	}
}

func TestWriteExcelUnknownJob(t *testing.T) {
	s := newTestStore(t)
	path := filepath.Join(t.TempDir(), "nope.xlsx")
	if err := WriteExcel(context.Background(), s, 9999, path); err == nil {
		t.Fatal("WriteExcel with unknown job: want error, got nil")
	}
}

func TestWriteExcelEmptyPath(t *testing.T) {
	s := newTestStore(t)
	jobID := mustCreateJob(t, s, "https://seed.example.com/")
	if err := WriteExcel(context.Background(), s, jobID, ""); err == nil {
		t.Fatal("WriteExcel with empty path: want error, got nil")
	}
}
