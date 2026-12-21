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

// TERM-11, Claude Code 2.1.353 (live, captures cc-2.1.353/trust/short-*;
// h is the screen's height, the caller adds the empty first row): the
// trust dialog is whole when two rows more than it needs are there;
// below that its empty rows go; the options shrink to the rows past
// eight; when three rows are not left free a bold "Trusting: <path>"
// row follows the key row and the dialog shows its end with an empty
// row under it. Path rows too wide are cut in the middle.
func TestTrustDialogShortScreen(t *testing.T) {
	e := env(nil)
	view := func(info TrustInfo, w, h int) string {
		t.Helper()
		rows := NewTrust(info, "/home/dev").View(e, w, h)
		if len(rows) > h {
			t.Fatalf("%dx%d: %d rows", w, h, len(rows))
		}
		checkWidth(t, rows, w)
		return strings.Join(strings.Split(plain(rows), "\n"), "|")
	}
	rule := strings.Repeat("─", 60)
	folder := TrustInfo{Path: "/var/tmp/cc353/d1/p/plainproj", Required: true}
	const full = "| Trust this folder?|| /var/tmp/cc353/d1/p/plainproj|| Files here can run code without asking. Learn more|| ❯ No, exit|   Yes, I trust this folder|| enter to confirm · esc to cancel"
	const packed = "| Trust this folder?| /var/tmp/cc353/d1/p/plainproj| Files here can run code without asking. Learn more| ❯ No, exit|   Yes, I trust this folder| enter to confirm · esc to cancel"
	const one = "| Trust this folder?| /var/tmp/cc353/d1/p/plainproj| Files here can run code without asking. Learn more| ❯ No, exit| enter to confirm · esc to cancel"
	for _, c := range []struct {
		h    int
		want string
	}{
		{13, rule + full}, {12, rule + packed}, {10, rule + packed}, {9, rule + one},
		{8, rule + one + "| Trusting: /var/tmp/cc353/d1/p/plainproj|"},
		{7, strings.TrimPrefix(one, "|") + "| Trusting: /var/tmp/cc353/d1/p/plainproj|"},
		{5, " Files here can run code without asking. Learn more| ❯ No, exit| enter to confirm · esc to cancel| Trusting: /var/tmp/cc353/d1/p/plainproj|"},
	} {
		if got := view(folder, 60, c.h); got != c.want {
			t.Errorf("60x%d:\n%s\nwant\n%s", c.h, got, c.want)
		}
	}
	wt := TrustInfo{Path: "/var/tmp/cc353/d1/p/w2-with-a-long-name", RepoRoot: "/var/tmp/cc353/d1/p/r", Required: true}
	const wtHead = "| Trust this repository?| /var/tmp/cc353/d1/p/r| Opened from /var/tmp/cc353/d1/p/w2-with-a-long-name| Files here can run code without asking. Learn more| ❯ No, exit"
	for _, c := range []struct {
		w, h int
		want string
	}{
		{60, 12, rule + wtHead + "|   Yes, I trust this repository| enter to confirm · esc to cancel"},
		{60, 11, rule + wtHead + "|   Yes, I trust this repository| enter to confirm · esc to cancel"},
		{60, 10, rule + wtHead + "|   Yes, I trust this repository| enter to confirm · esc to cancel| Trusting: /var/tmp/cc353/d1/p/r|"},
		{60, 9, rule + wtHead + "| enter to confirm · esc to cancel| Trusting: /var/tmp/cc353/d1/p/r|"},
		{52, 8, " Trust this repository?| /var/tmp/cc353/d1/p/r| Opened from /var/tmp/… [+21 chars] …long-name| Files here can run code without asking. Learn more| ❯ No, exit| enter to confirm · esc to cancel| Trusting: /var/tmp/cc353/d1/p/r|"},
		{48, 8, " /var/tmp/cc353/d1/p/r| Opened from /var/tm… [+25 chars] …ng-name| Files here can run code without asking.| Learn more| ❯ No, exit| enter to confirm · esc to cancel| Trusting: /var/tmp/cc353/d1/p/r|"},
		{40, 14, strings.Repeat("─", 40) + "| Trust this repository?| /var/tmp/cc353/d1/p/r| Opened from /var… [+31 chars] …name| Files here can run code without| asking.| Learn more| ❯ No, exit|   Yes, I trust this repository| enter to confirm · esc to cancel"},
		{40, 11, " Trust this repository?| /var/tmp/cc353/d1/p/r| Opened from /var… [+31 chars] …name| Files here can run code without| asking.| Learn more| ❯ No, exit|   Yes, I trust this repository| enter to confirm · esc to cancel| Trusting: /var/tmp/cc353/d1/p/r|"},
		{36, 8, " Opened from /var……+31 chars] …name| Files here can run code without| asking.| Learn more| ❯ No, exit| enter to confirm · esc to cancel| Trusting: /var/tmp/cc353/d1/p/r|"},
		{34, 8, " Opened from /var…31 chars] …name| Files here can run code without| asking.| Learn more| ❯ No, exit| enter to confirm · esc to cancel| Trusting: /var… …13 chars] …/p/r|"},
		{30, 8, " Files here can run code| without asking.| Learn more| ❯ No, exit| enter to confirm · esc to| cancel| Trusting: /var… chars] …/p/r|"},
		{24, 9, " Opened from…ars] …name| Files here can run| code without asking.| Learn more| ❯ No, exit| enter to confirm · esc| to cancel| Trusting: /…ars] …/p/r|"},
		{20, 9, " Files here can run| code without| asking.| Learn more| ❯ No, exit| enter to confirm ·| esc to cancel| Trusting:…s] …/p/r|"},
	} {
		if got := view(wt, c.w, c.h); got != c.want {
			t.Errorf("%dx%d:\n%s\nwant\n%s", c.w, c.h, got, c.want)
		}
	}
	// The last row is bold.
	if raw := strings.Join(NewTrust(wt, "/home/dev").View(e, 60, 9), "\n"); !strings.Contains(raw, TitleSpec.Render("Trusting: /var/tmp/cc353/d1/p/r")) {
		t.Fatalf("Trusting row:\n%q", raw)
	}
}
