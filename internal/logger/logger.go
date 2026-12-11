// Package logger provides the application's structured logging setup built on
// log/slog (docs/04 §1). All backend modules log through a *slog.Logger created
// here so output is machine-parseable JSON with a consistent shape.
package logger

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
)

func FileSink() (io.WriteCloser, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	logDir := filepath.Join(dir, "backlink-domain-hunter", "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return nil, err
	}
	return os.OpenFile(filepath.Join(logDir, "app.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
}

// New returns a structured JSON *slog.Logger writing to w at the given level.
// A nil writer defaults to os.Stderr. The handler emits RFC3339 timestamps and
// includes the source file/line of each call site so log lines can be traced
// back to the module that produced them.
func New(w io.Writer, level slog.Level) *slog.Logger {
	if w == nil {
		w = os.Stderr
	}
	h := slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level:     level,
		AddSource: true,
	})
	return slog.New(h)
}

// NewDefault returns the production logger: JSON to stderr at LevelInfo.
func NewDefault() *slog.Logger {
	return New(os.Stderr, slog.LevelInfo)
}

// Discard returns a logger that drops everything. Useful in tests and offline
// benchmarks where log output would be noise.
func Discard() *slog.Logger {
	return New(io.Discard, slog.LevelError+1)
}
