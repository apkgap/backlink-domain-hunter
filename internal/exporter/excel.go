// Package exporter writes scan results straight from SQLite to .xlsx/.json
// files (docs/04 §2.8, docs/00 §3 M6, docs/02 §2 stage 5).
//
// The core functions take an explicit destination path and a read-only
// store, so they are fully testable offline without the Wails save dialog;
// app.go later wraps them with the dialog (ExportExcel/ExportJSON RPCs).
// Exporters never read caller-held slices: every row comes from
// storage.QueryLinks, paginated through the server-side pagination surface.
package exporter

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"

	"backlink-domain-hunter/internal/models"
)

// LinkStore is the read-only storage surface the exporters need.
// *storage.Store implements it.
type LinkStore interface {
	GetJob(ctx context.Context, jobID int64) (models.ScanJob, error)
	QueryLinks(ctx context.Context, f models.LinkFilter) (models.PaginatedLinks, error)
}

// Frozen sheet names (docs/04 §2.8, docs/00 M6). Exactly these three sheets
// are produced, in this order.
const (
	SheetAvailable = "Available_Domains"
	SheetBroken404 = "Broken_Links_404"
	SheetAll       = "All_Outbound_Links"
)

// Tab colors per docs/04 §2.8: green / orange / blue.
const (
	tabColorAvailable = "22C55E"
	tabColorBroken    = "F97316"
	tabColorAll       = "3B82F6"
)

// headerFillColor is the dark header row fill; header text is white bold.
const headerFillColor = "1F2937"

// ahrefsCheckerURL is the Ahrefs Free Backlink Checker (docs/05 §2, manual
// ch.5). The domain is not embedded in the URL; the Target Root Domain
// column next to it is what the user pastes into the checker.
const ahrefsCheckerURL = "https://ahrefs.com/backlink-checker"

// waybackURL builds the clickable Wayback Machine history link for a root
// domain: https://web.archive.org/web/*/{domain} (docs/04 §2.8).
func waybackURL(rootDomain string) string {
	return "https://web.archive.org/web/*/" + rootDomain
}

// baseHeaders covers every OutboundLink field in contract order. The
// WaybackSnapshots column carries the mandatory B13 label: the value counts
// months with snapshots (max 100), not individual snapshots.
var baseHeaders = []string{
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
}

// availableHeaders adds the two helper link columns to the base set.
var availableHeaders = append(append([]string{}, baseHeaders...),
	"Wayback Machine", "Ahrefs Free Checker")

var allHeaders = append(append([]string{}, baseHeaders...),
	"Context Text", "Flags", "Score", "Score Reasons")

// linkRow renders one link in baseHeaders order.
func linkRow(l models.OutboundLink) []any {
	return []any{
		l.ID, l.JobID, l.ScannedAt, l.SourceRootDomain, l.SourceURL,
		l.TargetHost, l.TargetRootDomain, l.TargetURL, l.FinalURL, l.AnchorText,
		string(l.Placement), l.LinkType, l.Rel, l.HttpCode, string(l.Status),
		string(l.DomainAvailability), l.WaybackFirstSeen, l.WaybackSnapshots, l.ErrorMessage,
	}
}

// availableRow adds the clickable Wayback + Ahrefs helper columns.
func availableRow(l models.OutboundLink) []any {
	return append(linkRow(l), waybackURL(l.TargetRootDomain), ahrefsCheckerURL)
}

func allRow(l models.OutboundLink) []any {
	return append(linkRow(l), l.ContextText, l.Flags, l.Score, l.ScoreReasons)
}

// WriteExcel exports job jobID to a styled .xlsx at path with exactly three
// sheets (docs/04 §2.8):
//
//  1. Available_Domains — domain_availability='AVAILABLE', plus clickable
//     Wayback Machine and Ahrefs Free Checker helper columns (green tab).
//  2. Broken_Links_404 — status='BROKEN_404', CONTENT placement first
//     (orange tab).
//  3. All_Outbound_Links — every outbound link of the job (blue tab).
//
// Every sheet gets a dark header row, frozen top row, auto-filter and
// auto-sized columns. All data is read from SQLite via store.QueryLinks;
// strings (including Thai anchor text) are written as UTF-8 and round-trip
// through Excel.
func WriteExcel(ctx context.Context, store LinkStore, jobID int64, path string) (err error) {
	if path == "" {
		return errors.New("exporter: empty excel export path")
	}
	if _, err := store.GetJob(ctx, jobID); err != nil {
		return fmt.Errorf("exporter: excel: %w", err)
	}

	baseFilter := models.LinkFilter{JobID: jobID, SortBy: "scanned_at", SortDir: "asc"}
	all, err := fetchAllLinks(ctx, store, baseFilter)
	if err != nil {
		return fmt.Errorf("exporter: excel: read all links: %w", err)
	}
	availFilter := baseFilter
	availFilter.DomainAvailability = string(models.AvailAvailable)
	available, err := fetchAllLinks(ctx, store, availFilter)
	if err != nil {
		return fmt.Errorf("exporter: excel: read available domains: %w", err)
	}
	brokenFilter := baseFilter
	brokenFilter.Status = string(models.StatusBrokenPage)
	broken, err := fetchAllLinks(ctx, store, brokenFilter)
	if err != nil {
		return fmt.Errorf("exporter: excel: read broken links: %w", err)
	}
	// CONTENT first (broken-link building value), stable so the DB order
	// survives within each placement group.
	sort.SliceStable(broken, func(i, j int) bool {
		return placementRank(broken[i].Placement) < placementRank(broken[j].Placement)
	})

	f := excelize.NewFile()
	defer func() {
		if cerr := f.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("exporter: close xlsx writer: %w", cerr)
		}
	}()

	availRows := make([][]any, 0, len(available))
	for _, l := range available {
		availRows = append(availRows, availableRow(l))
	}
	brokenRows := make([][]any, 0, len(broken))
	for _, l := range broken {
		brokenRows = append(brokenRows, linkRow(l))
	}
	allRows := make([][]any, 0, len(all))
	for _, l := range all {
		allRows = append(allRows, allRow(l))
	}

	// Helper columns 20 (Wayback) and 21 (Ahrefs) are clickable hyperlinks.
	if err := writeSheet(f, SheetAvailable, availableHeaders, availRows, tabColorAvailable, []int{20, 21}); err != nil {
		return fmt.Errorf("exporter: excel: %w", err)
	}
	if err := writeSheet(f, SheetBroken404, baseHeaders, brokenRows, tabColorBroken, nil); err != nil {
		return fmt.Errorf("exporter: excel: %w", err)
	}
	if err := writeSheet(f, SheetAll, allHeaders, allRows, tabColorAll, nil); err != nil {
		return fmt.Errorf("exporter: excel: %w", err)
	}
	// Remove the default sheet so the file has exactly the 3 contract sheets.
	if err := f.DeleteSheet("Sheet1"); err != nil {
		return fmt.Errorf("exporter: excel: remove default sheet: %w", err)
	}

	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("exporter: excel: create destination dir: %w", err)
		}
	}
	if err := f.SaveAs(path); err != nil {
		return fmt.Errorf("exporter: excel: save %q: %w", path, err)
	}
	return nil
}

// placementRank sorts CONTENT before everything else.
func placementRank(p models.LinkPlacement) int {
	if p == models.PlacementContent {
		return 0
	}
	return 1
}

// writeSheet creates one styled sheet: dark header row, frozen top row,
// auto-filter over header+data, auto-sized columns and a tab color.
// hyperlinkCols lists 1-based column numbers whose string cells become
// clickable external hyperlinks.
func writeSheet(f *excelize.File, sheet string, headers []string, rows [][]any, tabColor string, hyperlinkCols []int) error {
	if _, err := f.NewSheet(sheet); err != nil {
		return fmt.Errorf("create sheet %s: %w", sheet, err)
	}
	headerStyle, err := f.NewStyle(&excelize.Style{
		Fill:      excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{headerFillColor}},
		Font:      &excelize.Font{Bold: true, Color: "FFFFFF"},
		Alignment: &excelize.Alignment{Vertical: "center"},
	})
	if err != nil {
		return fmt.Errorf("sheet %s: header style: %w", sheet, err)
	}
	headerVals := make([]any, len(headers))
	for i, h := range headers {
		headerVals[i] = h
	}
	if err := f.SetSheetRow(sheet, "A1", &headerVals); err != nil {
		return fmt.Errorf("sheet %s: write header: %w", sheet, err)
	}
	lastCol, err := excelize.ColumnNumberToName(len(headers))
	if err != nil {
		return fmt.Errorf("sheet %s: column name: %w", sheet, err)
	}
	if err := f.SetCellStyle(sheet, "A1", lastCol+"1", headerStyle); err != nil {
		return fmt.Errorf("sheet %s: style header: %w", sheet, err)
	}

	// Auto width: widest cell per column (rune count, so Thai text is sized
	// correctly), padded and clamped to a readable range.
	widths := make([]int, len(headers))
	for i, h := range headers {
		widths[i] = utf8.RuneCountInString(h)
	}
	hyperNames := make([]string, len(hyperlinkCols))
	for i, c := range hyperlinkCols {
		name, err := excelize.ColumnNumberToName(c)
		if err != nil {
			return fmt.Errorf("sheet %s: hyperlink column name: %w", sheet, err)
		}
		hyperNames[i] = name
	}
	for r, row := range rows {
		axis := fmt.Sprintf("A%d", r+2)
		if err := f.SetSheetRow(sheet, axis, &row); err != nil {
			return fmt.Errorf("sheet %s: write row %d: %w", sheet, r+2, err)
		}
		for c, v := range row {
			if s, ok := v.(string); ok {
				if n := utf8.RuneCountInString(s); n > widths[c] {
					widths[c] = n
				}
			}
		}
		for i, col := range hyperlinkCols {
			url, _ := row[col-1].(string)
			if url == "" {
				continue
			}
			cell := fmt.Sprintf("%s%d", hyperNames[i], r+2)
			if err := f.SetCellHyperLink(sheet, cell, url, "External"); err != nil {
				return fmt.Errorf("sheet %s: hyperlink %s: %w", sheet, cell, err)
			}
		}
	}

	// Freeze the top row so headers stay visible while scrolling.
	if err := f.SetPanes(sheet, &excelize.Panes{
		Freeze:      true,
		YSplit:      1,
		TopLeftCell: "A2",
		ActivePane:  "bottomLeft",
		Selection:   []excelize.Selection{{SQRef: "A2", ActiveCell: "A2", Pane: "bottomLeft"}},
	}); err != nil {
		return fmt.Errorf("sheet %s: freeze panes: %w", sheet, err)
	}
	// Auto-filter across header + data (header-only when the sheet is empty).
	lastRow := len(rows) + 1
	if err := f.AutoFilter(sheet, fmt.Sprintf("A1:%s%d", lastCol, lastRow), nil); err != nil {
		return fmt.Errorf("sheet %s: auto filter: %w", sheet, err)
	}
	for i, w := range widths {
		width := float64(w) + 2
		if width < 10 {
			width = 10
		}
		if width > 60 {
			width = 60
		}
		name, err := excelize.ColumnNumberToName(i + 1)
		if err != nil {
			return fmt.Errorf("sheet %s: column name: %w", sheet, err)
		}
		if err := f.SetColWidth(sheet, name, name, width); err != nil {
			return fmt.Errorf("sheet %s: column width %s: %w", sheet, name, err)
		}
	}
	if err := f.SetSheetProps(sheet, &excelize.SheetPropsOptions{TabColorRGB: &tabColor}); err != nil {
		return fmt.Errorf("sheet %s: tab color: %w", sheet, err)
	}
	return nil
}

// fetchAllLinks drains every page of a QueryLinks filter (PageSize is
// clamped to 100 by the store) so the export contains exactly the rows the
// database holds for the filter. It aborts on context cancellation.
func fetchAllLinks(ctx context.Context, store LinkStore, f models.LinkFilter) ([]models.OutboundLink, error) {
	f.PageSize = 100
	f.Page = 1
	links := make([]models.OutboundLink, 0)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		page, err := store.QueryLinks(ctx, f)
		if err != nil {
			return nil, fmt.Errorf("query links page %d: %w", f.Page, err)
		}
		links = append(links, page.Items...)
		if len(page.Items) == 0 || len(links) >= page.TotalCount {
			return links, nil
		}
		f.Page++
	}
}
