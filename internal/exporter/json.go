package exporter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"backlink-domain-hunter/internal/models"
)

// WriteJSON exports every outbound link of job jobID to a UTF-8 .json file
// at path. The file is a JSON array of objects carrying all OutboundLink
// fields with the frozen camelCase JSON tags (docs/03 §1), and the record
// count equals the database row count for the job: rows are drained from
// SQLite through store.QueryLinks pagination, never from caller-held slices
// (docs/00 §3 M6, manual ch.5 §5.2).
//
// The core function takes an explicit path so it is testable without the
// Wails save dialog; app.go wraps it for the ExportJSON RPC.
func WriteJSON(ctx context.Context, store LinkStore, jobID int64, path string) error {
	if path == "" {
		return errors.New("exporter: empty json export path")
	}
	if _, err := store.GetJob(ctx, jobID); err != nil {
		return fmt.Errorf("exporter: json: %w", err)
	}
	links, err := fetchAllLinks(ctx, store, models.LinkFilter{
		JobID:   jobID,
		SortBy:  "scanned_at",
		SortDir: "asc",
	})
	if err != nil {
		return fmt.Errorf("exporter: json: read links: %w", err)
	}

	// Encode with the contract JSON tags; keep Thai text as raw UTF-8
	// (no HTML escaping) and indent for human readability.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(links); err != nil {
		return fmt.Errorf("exporter: json: encode links: %w", err)
	}
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("exporter: json: create destination dir: %w", err)
		}
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		return fmt.Errorf("exporter: json: write %q: %w", path, err)
	}
	return nil
}
