package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/diffview"
)

const calcDiff = `diff --git a/calc.go b/calc.go
index 1111111..2222222 100644
--- a/calc.go
+++ b/calc.go
@@ -1,4 +1,5 @@
 package calc

-func Add(a, b int) int { return a - b }
+// Add returns a+b.
+func Add(a, b int) int { return a + b }
`

func scriptDiff(l *daemonlink.FakeLink) {
	l.Handle("workspace.git_diff", func(p any) (any, error) {
		var q struct {
			Path     string `json:"path"`
			StatOnly bool   `json:"stat_only"`
		}
		_ = daemonlink.Params(daemonlink.FakeCall{Args: []any{p}}, &q)
		if q.Path == "calc.go" {
			return map[string]any{"is_repo": true, "base": "HEAD", "diff": calcDiff,
				"files": []map[string]any{{"path": "calc.go", "added": 2, "removed": 1}}}, nil
		}
		return map[string]any{"is_repo": true, "base": "HEAD", "files": []map[string]any{
			{"path": "calc.go", "added": 2, "removed": 1},
			{"path": "notes/todo.md", "added": 3, "removed": 0, "untracked": true},
			{"path": "logo.png", "binary": true},
		}}, nil
	})
	l.Handle("session.changes", func(p any) (any, error) {
		return map[string]any{"turns": []map[string]any{
			{"turn_id": "t1", "files": []map[string]any{{"path": "calc.go", "status": "modified", "restorable": true, "diff": calcDiff}}},
		}}, nil
	})
}

func diffFixture(t *testing.T) *fixture {
	f := newTUI4Fixture(t, withRecords(scriptDiff), append([]string{"workspace_git", "session_changes"}, recFeatures...)...)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	return f
}

func TestGoldenDiffList(t *testing.T) {
	// The panel itself at every size (an open panel stays when the
	// terminal narrows; /diff refuses to open it under 110 columns).
	goldens(t, "diff-list", diffFixture, func(f *fixture) { f.send(later(func(m *Model) tea.Cmd { return m.openDiff() })) })
}

func TestGoldenDiffDetail(t *testing.T) {
	goldens(t, "diff-detail", diffFixture, func(f *fixture) {
		f.send(later(func(m *Model) tea.Cmd { return m.openDiff() }))
		f.key("enter")
	})
}

func TestDiffListDetailAndBack(t *testing.T) {
	f := diffFixture(t)
	f.command("/diff")
	if f.topID() != diffview.ID {
		t.Fatalf("top %q", f.topID())
	}
	f.mustContain("Uncommitted changes (git diff HEAD)", "3 files changed +5 -1", "source: Current ▾",
		"calc.go", "notes/todo.md untracked", "logo.png Binary file", "↑/↓ to select · Enter to view · Esc to close")
	wantRecord(t, f, "diff", "", "Diff panel shown", "system", false)
	var p struct {
		StatOnly bool `json:"stat_only"`
	}
	lastParams(t, f.link, "workspace.git_diff", &p)
	if !p.StatOnly {
		t.Fatal("the list must use stat_only")
	}
	f.key("enter")
	f.mustContain("calc.go", "3 - func Add(a, b int) int { return a - b }", "3 + // Add returns a+b.", "4 + func Add(a, b int) int { return a + b }",
		"↑/↓ to scroll · Esc to back")
	f.key("left")
	f.mustContain("3 files changed")
	f.key("down")
	f.key("enter") // the untracked file
	f.link.Handle("workspace.git_diff", func(any) (any, error) {
		return map[string]any{"is_repo": true, "files": []map[string]any{{"path": "notes/todo.md", "untracked": true}}}, nil
	})
	f.key("esc")
	f.key("esc")
	if f.topID() != "" {
		t.Fatalf("Esc did not close: %q", f.topID())
	}
	// /diff again shows it; /diff with the panel open hides it.
	f.command("/diff")
	f.send(later(func(m *Model) tea.Cmd { return m.toggleDiff() }))
	wantRecord(t, f, "diff", "", "Diff panel hidden", "system", false)
	if f.topID() != "" {
		t.Fatalf("not hidden: %q", f.topID())
	}
	// Under 110 columns the panel is refused.
	f.send(tea.WindowSizeMsg{Width: 100, Height: 40})
	f.command("/diff")
	wantRecord(t, f, "diff", "", "Resize your terminal to at least 110 columns to show the diff panel", "system", false)
}

func TestDiffDetailTexts(t *testing.T) {
	f := diffFixture(t)
	f.link.Handle("workspace.git_diff", func(p any) (any, error) {
		return map[string]any{"is_repo": true, "files": []map[string]any{
			{"path": "notes/todo.md", "untracked": true}, {"path": "logo.png", "binary": true}}}, nil
	})
	f.command("/diff")
	f.key("enter")
	f.mustContain("New file not yet staged.", "Run `git add :/notes/todo.md` to see line counts.")
	f.key("esc")
	f.key("down")
	f.key("enter")
	f.mustContain("Binary file - cannot display diff")
	g := diffFixture(t)
	g.link.Handle("workspace.git_diff", func(any) (any, error) { return map[string]any{"is_repo": true}, nil })
	g.command("/diff")
	g.mustContain("No uncommitted changes")
}

func TestDiffTurnSourceAndAsk(t *testing.T) {
	f := diffFixture(t)
	f.command("/diff")
	f.key("tab")
	f.mustContain("Turn 1", "source: T1 ▾", "1 file changed +2 -1")
	f.key("enter")
	f.mustContain("+ // Add returns a+b.")
	f.key("a")
	if f.topID() != "" || !strings.Contains(f.m.comp.Expanded(), "About this change to calc.go:\n```diff") {
		t.Fatalf("ask: top %q composer %q", f.topID(), f.m.comp.Expanded())
	}
}

func TestDiffNotARepoAndGates(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Respond("workspace.git_diff", map[string]any{"is_repo": false, "reason": "no .git directory"})
	}), append([]string{"workspace_git"}, recFeatures...)...)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/diff")
	wantRecord(t, f, "diff", "", "The diff panel shows git changes — the current directory isn't in a git repository", "system", false)
	if f.topID() != "" || len(f.link.CallsTo("session.changes")) != 0 {
		t.Fatal("opened outside git")
	}
	g := newTUI4Fixture(t, nil)
	g.command("/diff")
	if !strings.Contains(g.toastText(), "workspace_git") {
		t.Fatalf("closed gate toast %q", g.toastText())
	}
}

// /diff placement, as Claude Code: the panel sits above the composer and
// leaves it usable. It holds the keys while it has the focus; typed text
// goes to the composer, Esc there returns to the panel, Esc in the panel
// closes it.
func TestDiffPanelLeavesTheComposerUsable(t *testing.T) {
	f := diffFixture(t)
	f.command("/diff")
	d, _ := f.m.dlg.Get(diffview.ID).(*diffview.Dialog)
	if d == nil || d.Placement() != dialogs.Panel || !d.Focused() {
		t.Fatalf("panel: %+v", d)
	}
	// The composer is drawn under the panel.
	s := f.screen()
	if strings.Index(s, "↑/↓ to select · Enter to view · Esc to close") > strings.LastIndex(s, "❯") || !strings.Contains(s, "❯") {
		t.Fatalf("the composer is not under the panel:\n%s", s)
	}
	// The panel's keys still act: j moves, and nothing is typed.
	f.key("j")
	if f.m.comp.Value() != "" {
		t.Fatalf("a panel key reached the composer: %q", f.m.comp.Value())
	}
	// Text goes to the composer; the panel stays.
	f.typeText("fix it")
	if f.m.comp.Value() != "fix it" || d.Focused() || f.topID() != diffview.ID {
		t.Fatalf("typed: %q focused %v top %q", f.m.comp.Value(), d.Focused(), f.topID())
	}
	f.mustContain("3 files changed", "Esc to return to the diff · /diff to close", "fix it")
	// Esc returns to the panel and keeps the text; Esc again closes.
	f.key("esc")
	if !d.Focused() || f.m.comp.Value() != "fix it" {
		t.Fatalf("after Esc: focused %v, composer %q", d.Focused(), f.m.comp.Value())
	}
	f.mustContain("↑/↓ to select · Enter to view · Esc to close")
	f.key("esc")
	if f.topID() != "" || f.m.comp.Value() != "fix it" {
		t.Fatalf("after the second Esc: top %q, composer %q", f.topID(), f.m.comp.Value())
	}
}
