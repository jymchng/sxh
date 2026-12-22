package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	sbdlg "github.com/sxh-io/sxh/internal/tui/dialogs/sandbox"
)

// Sandbox violations: nothing shows on the screen (Claude Code 2.1.354
// dropped the line above the input), and transcript mode lists them
// where the sandbox is not Linux's.
func TestSandboxViolationRows(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	at := time.Date(2026, 12, 9, 13, 2, 3, 0, time.Local)
	for i, v := range [][2]string{
		{"deny network-outbound example.com:443 (user denied)", "curl https://example.com"},
		{"deny openat /etc/hosts", "touch /etc/hosts"}, {"deny mkdirat /etc/x", "mkdir /etc/x"},
	} {
		f.emit(f.ev("sandbox.violation", map[string]any{"line": v[0], "command": v[1], "at": at, "total": i + 1}))
		if s := f.screen(); strings.Contains(s, "Sandbox blocked") || strings.Contains(s, "/sandbox to disable") {
			t.Fatalf("a line about the violation shows:\n%s", s)
		}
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
