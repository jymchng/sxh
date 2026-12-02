// Package observability provides structured logging setup and a small,
// dependency-free metrics registry used across the daemon.
package observability

import (
	"fmt"
	"log/slog"
	"os"
	"strings"
)

// ParseLevel converts a level name into a slog.Level. Unknown values
// default to info with an error, so callers can log the misconfiguration.
func ParseLevel(name string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "debug":
		return slog.LevelDebug, nil
	case "info", "":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return slog.LevelInfo, fmt.Errorf("observability: unknown log level %q", name)
	}
}

// NewLogger builds the process-wide logger according to configuration.
// format is "json" or "text". Secrets must never be passed to this logger
// by callers; the daemon redacts sensitive fields before logging.
func NewLogger(level, format string) (*slog.Logger, error) {
	lv, err := ParseLevel(level)
	if err != nil {
		return nil, err
	}
	opts := &slog.HandlerOptions{Level: lv}
	var h slog.Handler
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "json":
		h = slog.NewJSONHandler(os.Stderr, opts)
	case "text":
		h = slog.NewTextHandler(os.Stderr, opts)
	default:
		return nil, fmt.Errorf("observability: unknown log format %q", format)
	}
	return slog.New(h), nil
}

// NewNopLogger returns a logger that discards everything; useful in tests
// and for optional instrumentation paths.
func NewNopLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(nopWriter{}, &slog.HandlerOptions{Level: slog.LevelError + 10}))
}

type nopWriter struct{}

func (nopWriter) Write(p []byte) (int, error) { return len(p), nil }
