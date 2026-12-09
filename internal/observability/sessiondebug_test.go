package observability

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSessionDebug: once a session's debug log is on, the records that
// name the session (any level, even below the daemon's level) go to its
// file too; the file is created by the first record; other sessions'
// records do not.
func TestSessionDebug(t *testing.T) {
	var base bytes.Buffer
	l := WithSessionDebug(slog.New(slog.NewTextHandler(&base, &slog.HandlerOptions{Level: slog.LevelWarn})))
	path := filepath.Join(t.TempDir(), "debug", "ses_1.txt")
	t.Cleanup(func() { DisableSessionDebug("ses_1") })
	if on, _ := EnableSessionDebug("ses_1", path); on {
		t.Fatal("already on")
	}
	if on, _ := EnableSessionDebug("ses_1", path); !on {
		t.Fatal("not on the second time")
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("the file exists before any record")
	}
	l.Debug("turn started", "session", "ses_1", "turn", "t1")
	l.With("session_id", "ses_1").Warn("tool failed", "err", "boom")
	l.Info("other", "session", "ses_2")
	l.Info("no session")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	if !strings.Contains(got, "[DEBUG] turn started session=ses_1 turn=t1\n") || !strings.Contains(got, "[WARN] tool failed session_id=ses_1 err=boom\n") ||
		strings.Contains(got, "other") || strings.Contains(got, "no session") {
		t.Fatalf("debug log:\n%s", got)
	}
	if strings.Contains(base.String(), "turn started") || !strings.Contains(base.String(), "tool failed") {
		t.Fatalf("daemon log:\n%s", base.String())
	}
	DisableSessionDebug("ses_1")
	if SessionDebugOn("ses_1") {
		t.Fatal("still on")
	}
}
