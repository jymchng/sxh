package dialogs

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// TERM-11, Claude Code 2.1.341 (live, captures cc-2.1.341/small
// cc-perm.txt): a permission prompt on a short screen shows its end. The
// options shrink to the rows past eight (one at least), with "↓" on the
// last one shown when more follow; " ↑ N more lines" counts what the top
// edge hides, above the key row; at 2 rows the key row comes first.
func TestPermissionShortScreen(t *testing.T) {
	args := map[string]any{"description": "Create a file", "command": "touch made-by-test.txt"}
	s := richSession(t, "Bash", args, state.Approval{
		Operation: "execute", Resource: "touch made-by-test.txt",
		ApprovalPrompt: state.ApprovalPrompt{Title: "Bash command",
			GrantOptions: []state.GrantOption{{Scope: "once", Label: "Yes"}, {Scope: "session", Label: "Yes, for this session"}}},
	})
	e := env(s, GateGrantScopes)
	p := NewPermission(e, s.PendingApprovals()[0], PermissionOptions{CanApprove: true})
	full := strings.Split(plain(p.View(e, 100, 1<<20)), "\n")
	n := len(full)
	opts := 0
	for _, l := range full {
		if strings.Contains(l, ". ") && (strings.HasPrefix(l, " ❯ ") || strings.HasPrefix(l, "   ")) {
			opts++
		}
	}
	if opts < 3 {
		t.Fatalf("want three options or more:\n%s", strings.Join(full, "\n"))
	}
	// Fits: as is.
	if got := p.View(e, 100, n); len(got) != n {
		t.Fatalf("fits: %d rows, want %d", len(got), n)
	}
	// 10 rows: two options, the second marked ↓; the count; the key row.
	got := strings.Split(plain(p.View(e, 100, 10)), "\n")
	if len(got) != 10 || !strings.HasPrefix(got[9], " tab to amend") || !strings.Contains(got[8], "↑") || !strings.Contains(got[8], "more lines") ||
		!strings.HasPrefix(got[6], " ❯ 1. Yes") || !strings.HasPrefix(got[7], " ↓ 2. ") || !strings.Contains(got[5], "Do you want to proceed?") {
		t.Fatalf("10 rows:\n%s", strings.Join(got, "\n"))
	}
	// 2 rows: the key row, then the count.
	got = strings.Split(plain(p.View(e, 100, 2)), "\n")
	if len(got) != 2 || !strings.HasPrefix(got[0], " tab to amend") || !strings.Contains(got[1], "more lines") {
		t.Fatalf("2 rows:\n%s", strings.Join(got, "\n"))
	}
}

// TERM-11, Claude Code 2.1.341 (live, cc-2.1.341/small): the trust
// dialog on a short screen shows its end, the empty rows between its
// blocks gone, the options shrunk to the rows past eight, an empty row
// under the key row. 2.1.351 adds "Files here can run code…" before the
// guide (live at 60 columns: the guide alone, no address).
func TestTrustDialogShortScreen(t *testing.T) {
	e := env(nil)
	d := NewTrust(TrustInfo{Path: "/w/p", Required: true, Disclosures: &TrustDisclosures{SettingsFiles: []string{".sxh/settings.json"}}}, "/home/dev")
	got := strings.Split(plain(d.View(e, 60, 8)), "\n")
	want := []string{" asking.", " Security guide", "", " ❯ No, exit", "", " enter to confirm · esc to cancel", ""}
	if len(got) != 8 || strings.Join(got[1:], "|") != strings.Join(want, "|") {
		t.Fatalf("60x8:\n%s", strings.Join(got, "\n"))
	}
}
