package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	sbdlg "github.com/sxh-io/sxh/internal/tui/dialogs/sandbox"
)

// Sandbox violations: Claude Code 2.1.337's notice for five seconds,
// counting the operations refused since the last one, and its list in
// transcript mode where the sandbox is not Linux's.
func TestSandboxViolationNotice(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	at := time.Date(2026, 12, 9, 13, 2, 3, 0, time.Local)
	f.emit(f.ev("sandbox.violation", map[string]any{"line": "deny network-outbound example.com:443 (user denied)",
		"command": "curl https://example.com", "at": at, "total": 1}))
	if s := f.screen(); !strings.Contains(s, "⧈ Sandbox blocked 1 operation · ctrl+o for details · /sandbox to disable") {
		t.Fatalf("notice:\n%s", s)
	}
	f.advance(6 * time.Second)
	if s := f.screen(); strings.Contains(s, "Sandbox blocked") {
		t.Fatalf("the notice stayed after five seconds:\n%s", s)
	}
	f.emit(f.ev("sandbox.violation", map[string]any{"line": "deny openat /etc/hosts", "command": "touch /etc/hosts", "at": at, "total": 2}))
	f.emit(f.ev("sandbox.violation", map[string]any{"line": "deny mkdirat /etc/x", "command": "mkdir /etc/x", "at": at, "total": 3}))
	if s := f.screen(); !strings.Contains(s, "⧈ Sandbox blocked 1 operation ·") {
		// Each notice counts what came since the last.
		t.Fatalf("second notice:\n%s", s)
	}

	// Transcript mode: nothing on Linux, the list elsewhere.
	*sandboxCache(f.m) = sandboxState{known: true, st: sbdlg.Status{Platform: "linux", Enabled: true}}
	if rows := sandboxViolationRows(f.m, 100); rows != nil {
		t.Fatalf("rows on Linux: %q", rows)
	}
	*sandboxCache(f.m) = sandboxState{known: true, st: sbdlg.Status{Platform: "darwin", Enabled: true}}
	rows := strings.Join(sandboxViolationRows(f.m, 100), "\n")
	for _, want := range []string{"⧈ Sandbox blocked 3 total operations", "1:02:03pm curl https://example.com: deny network-outbound example.com:443 (user denied)",
		"1:02:03pm touch /etc/hosts: deny openat /etc/hosts", "… showing last 3 of 3"} {
		if !strings.Contains(rows, want) {
			t.Fatalf("missing %q in:\n%s", want, rows)
		}
	}
}
