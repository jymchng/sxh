package app

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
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
	return newFixtureWith(t, scriptDiff, "workspace_git", "session_changes")
}

func TestGoldenDiffList(t *testing.T) {
	goldens(t, "diff-list", diffFixture, func(f *fixture) { f.command("/diff") })
}

func TestGoldenDiffDetail(t *testing.T) {
	goldens(t, "diff-detail", diffFixture, func(f *fixture) {
		f.command("/diff")
		f.key("enter")
	})
}

func TestDiffListDetailAndBack(t *testing.T) {
	f := diffFixture(t)
	f.command("/diff")
	if f.topID() != diffview.ID {
		t.Fatalf("top %q", f.topID())
	}
	f.mustContain("Uncommitted changes (git diff HEAD)", "3 files changed", "+5 -1", "source: Current ▾",
		"calc.go", "notes/todo.md untracked", "logo.png binary")
	var p struct {
		StatOnly bool `json:"stat_only"`
	}
	lastParams(t, f.link, "workspace.git_diff", &p)
	if !p.StatOnly {
		t.Fatal("the list must use stat_only")
	}
	f.key("enter")
	f.mustContain("calc.go", "3 - func Add(a, b int) int { return a - b }", "3 + // Add returns a+b.", "4 + func Add(a, b int) int { return a + b }")
	f.key("left")
	f.mustContain("3 files changed")
	f.key("esc")
	if f.topID() != "" {
		t.Fatalf("Esc did not close: %q", f.topID())
	}
}

func TestDiffTurnSourceAndAsk(t *testing.T) {
	f := diffFixture(t)
	f.command("/diff")
	f.key("tab")
	f.mustContain("Changes made in turn T1", "source: T1 ▾", "1 file changed", "+2 -1")
	f.key("enter")
	f.mustContain("+ // Add returns a+b.")
	f.key("a")
	if f.topID() != "" || !strings.Contains(f.m.comp.Expanded(), "About this change to calc.go:\n```diff") {
		t.Fatalf("ask: top %q composer %q", f.topID(), f.m.comp.Expanded())
	}
}

func TestDiffNotARepoAndGates(t *testing.T) {
	f := newFixtureWith(t, func(l *daemonlink.FakeLink) {
		l.Respond("workspace.git_diff", map[string]any{"is_repo": false, "reason": "no .git directory"})
	}, "workspace_git")
	f.command("/diff")
	f.mustContain("Not a git repository: no .git directory")
	if strings.Contains(f.screen(), "▾") || len(f.link.CallsTo("session.changes")) != 0 {
		t.Fatal("turn sources without the session_changes gate")
	}
	g := newFixtureWith(t, nil)
	g.command("/diff")
	if !strings.Contains(g.toastText(), "workspace_git") {
		t.Fatalf("closed gate toast %q", g.toastText())
	}
}
