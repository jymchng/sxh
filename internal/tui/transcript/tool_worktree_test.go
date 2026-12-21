package transcript

import (
	"strings"
	"testing"
	"time"
)

// TOOL-54: EnterWorktree and ExitWorktree have their own rows, titled
// with Claude Code's tool names, and show the tool's result text as it
// is: c1, c2 have the curly-quoted paths of Claude Code 2.1.351 and later
// (and sxh now), c3, c4 the unquoted ones of older sxh sessions.
func TestWorktreeToolLines(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	run := func(id, name string, args map[string]any, out string) {
		f.call("T1", id, name, args)
		f.toolStarted("T1", id, name)
		f.resultWith("T1", id, out, false, nil)
		f.toolEnded("T1", id, name, false)
	}
	run("c1", "EnterWorktree", map[string]any{"name": "feature-x"},
		"Created worktree at \u201c/r/.sxh-worktrees/feature-x\u201d on branch \u201cworktree-feature-x\u201d. The session is now working in the worktree. Use ExitWorktree to leave mid-session.")
	run("c2", "ExitWorktree", map[string]any{"action": "remove", "discard_changes": true},
		"Exited and removed worktree at \u201c/r/.sxh-worktrees/feature-x\u201d. Session is now back in \u201c/r\u201d.")
	run("c3", "EnterWorktree", map[string]any{"path": "/r/.sxh-worktrees/other"},
		"Entered worktree at /r/.sxh-worktrees/other on branch b. The session is now working in the worktree. Use ExitWorktree to leave mid-session.")
	run("c4", "ExitWorktree", map[string]any{"action": "keep"},
		"Exited worktree. Your work is preserved at /r/.sxh-worktrees/other on branch b. Session is now back in /r.")
	o := opts()
	o.Detailed = true
	scr := screenText(m, f.s, 200, 60, o)
	for _, want := range []string{
		"● EnterWorktree(feature-x)\n  ⎿ \u00a0Created worktree at \u201c/r/.sxh-worktrees/feature-x\u201d",
		"● ExitWorktree(remove, discard changes)\n  ⎿ \u00a0Exited and removed worktree",
		"● EnterWorktree(/r/.sxh-worktrees/other)\n  ⎿ \u00a0Entered worktree at",
		"● ExitWorktree(keep)\n  ⎿ \u00a0Exited worktree. Your work is preserved",
	} {
		if !strings.Contains(scr, want) {
			t.Fatalf("missing %q:\n%s", want, scr)
		}
	}
}
