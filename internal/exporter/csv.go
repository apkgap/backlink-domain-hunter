package exporter

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"backlink-domain-hunter/internal/models"
)

func WriteCSV(ctx context.Context, store LinkStore, jobID int64, path string) error {
	if path == "" {
		return errors.New("exporter: empty csv export path")
	}
	if _, err := store.GetJob(ctx, jobID); err != nil {
		return fmt.Errorf("exporter: csv: %w", err)
	}
	links, err := fetchAllLinks(ctx, store, models.LinkFilter{
		JobID:   jobID,
		SortBy:  "scanned_at",
		SortDir: "asc",
	})
	if err != nil {
		return fmt.Errorf("exporter: csv: read links: %w", err)
	}

	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	w := csv.NewWriter(&buf)
	w.UseCRLF = true
	if err := w.Write(allHeaders); err != nil {
		return fmt.Errorf("exporter: csv: write header: %w", err)
	}
	record := make([]string, len(allHeaders))
	for _, l := range links {
		row := allRow(l)
		for i, v := range row {
			record[i] = fmt.Sprint(v)
		}
		if err := w.Write(record); err != nil {
			return fmt.Errorf("exporter: csv: write row %d: %w", l.ID, err)
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return fmt.Errorf("exporter: csv: flush: %w", err)
	}
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("exporter: csv: create destination dir: %w", err)
		}
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		return fmt.Errorf("exporter: csv: write %q: %w", path, err)
	}
	return nil
}
