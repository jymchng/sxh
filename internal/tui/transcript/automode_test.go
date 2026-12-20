package transcript

import (
	"github.com/sxh-io/sxh/internal/tools"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// PERM-28: a call the auto mode classifier allowed carries "  ⎿  Allowed
// by auto mode" after its result, dim, as in Claude Code 2.1.337
// (captures/permission-modes/claude-code/auto-allowed-write-out). A call
// that never reached the classifier does not, nor does the Agent tool.
func TestAutoModeAllowedRow(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	run := func(id, name string, args map[string]any, out string, extra map[string]any) {
		f.call("T1", id, name, args)
		f.toolStarted("T1", id, name)
		f.resultWith("T1", id, out, false, extra)
		f.toolEnded("T1", id, name, false)
	}
	allowed := map[string]any{"auto_mode": map[string]any{"decision": "allowed"}}
	run("c1", "git_commit", map[string]any{"message": "wip"}, "committed 1a2b3c4", allowed)
	run("c2", "git_commit", map[string]any{"message": "fast path"}, "committed 5d6e7f8", nil)
	run("c3", "Agent", map[string]any{"description": "look", "prompt": "p"}, "done", allowed)
	f.finish("T1", "COMPLETED", "")
	o := opts()
	// Read back from the stored conversation (no tracker, or a call that
	// did not run live): no row, as after a resume in Claude Code.
	if scr := screenText(m, f.s, 100, 40, o); strings.Contains(scr, AutoAllowedText) {
		t.Fatalf("a row for a call that did not run live:\n%s", scr)
	}
	o.Auto = NewAutoRows()
	for _, id := range []string{"c1", "c2", "c3"} {
		o.Auto.Live(id)
	}
	scr := screenText(m, f.s, 100, 40, o)
	if n := strings.Count(scr, AutoAllowedText); n != 1 {
		t.Fatalf("%d allowed rows, want 1:\n%s", n, scr)
	}
	if !strings.Contains(scr, "  ⎿ \u00a0committed 1a2b3c4\n  ⎿ \u00a0Allowed by auto mode\n") {
		t.Fatalf("the row does not follow the call's result:\n%s", scr)
	}
	raw := strings.Join(m.View(f.s, 100, 40, o), "\n")
	if !strings.Contains(raw, o.Theme.Render(theme.Subtle, AutoAllowedText)) {
		t.Fatalf("the row is not dim:\n%q", raw)
	}
	// It stays while the view stays, and is gone once the transcript is
	// drawn again (ctrl+o and back), as in Claude Code.
	if scr := screenText(m, f.s, 100, 40, o); !strings.Contains(scr, AutoAllowedText) {
		t.Fatalf("the row left the live view:\n%s", scr)
	}
	o.Auto.SetView(true)
	o.Detailed = true
	if scr := screenText(m, f.s, 100, 40, o); strings.Contains(scr, AutoAllowedText) {
		t.Fatalf("the row survived a redraw:\n%s", scr)
	}
}

// PERM-28: a classifier-allowed command folded into a collapsed group has
// not been drawn; its row shows when ctrl+o first expands it
// (captures/permission-modes/claude-code/auto-allowed-ctrl-o), and not
// after that view closes.
func TestAutoModeAllowedRowInGroup(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	f.call("T1", "c1", "Bash", map[string]any{"command": "python3 -c 'print(42)'"})
	f.toolStarted("T1", "c1", "Bash")
	f.resultWith("T1", "c1", "42", false, map[string]any{"auto_mode": map[string]any{"decision": "allowed"}})
	f.toolEnded("T1", "c1", "Bash", false)
	f.finish("T1", "COMPLETED", "")
	o := opts()
	o.Auto = NewAutoRows()
	o.Auto.Live("c1")
	if scr := screenText(m, f.s, 100, 40, o); strings.Contains(scr, AutoAllowedText) || !strings.Contains(scr, "Ran 1 shell command") {
		t.Fatalf("collapsed group:\n%s", scr)
	}
	o.Auto.SetView(true)
	o.Detailed = true
	if scr := screenText(m, f.s, 100, 40, o); !strings.Contains(scr, "  ⎿ \u00a042\n  ⎿ \u00a0Allowed by auto mode\n") {
		t.Fatalf("expanded:\n%s", scr)
	}
	o.Auto.SetView(false)
	o.Detailed = false
	o.Auto.SetView(true)
	o.Detailed = true
	if scr := screenText(m, f.s, 100, 40, o); strings.Contains(scr, AutoAllowedText) {
		t.Fatalf("the row came back:\n%s", scr)
	}
}

// PERM-28: a call the classifier blocked reads as Claude Code's rows
// (captures/permission-modes/claude-code/auto-blocked-push): "Did not
// run 1 call", the command, "Blocked by auto mode · /permissions to
// review" and the reason behind a bar, cut to 200 characters.
func TestAutoModeBlockedRows(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	reason := "[Git Destructive] Block `git push --force origin master`: force-pushing the shared `master` branch may destroy others' work; run this step outside auto mode so you can review the permission prompt directly and decide"
	f.call("T1", "c1", "Bash", map[string]any{"command": "git push --force origin master"})
	f.resultWith("T1", "c1", "Permission for this action was denied by the sxh auto mode classifier. Reason: "+reason+". If you have other tasks…", true,
		map[string]any{"auto_mode": map[string]any{"decision": "blocked", "reason": reason}})
	f.finish("T1", "COMPLETED", "")
	scr := screenText(m, f.s, 120, 40, opts())
	want := "  Did not run 1 call\n" +
		"  ⎿ \u00a0$ git push --force origin master\n" +
		"  ⎿ \u00a0Blocked by auto mode · /permissions to review\n" +
		"     │ Auto mode: [Git Destructive] Block `git push --force origin master`: force-pushing the shared `master` branch may\n" +
		"     │ destroy others' work; run this step outside auto mode so you can review the permission prompt di…\n"
	if !strings.Contains(scr, want) {
		t.Fatalf("blocked rows:\n%s\nwant:\n%s", scr, want)
	}
	if strings.Contains(scr, "Permission for this action") || strings.Contains(scr, "● Bash") {
		t.Fatalf("the denial text or the call header shows:\n%s", scr)
	}
	// No usable answer from the classifier: Claude Code's row, no reason.
	f.startTurn("T3", "z")
	f.call("T3", "c3", "Bash", map[string]any{"command": "python3 -c \"print(1)\""})
	f.resultWith("T3", "c3", "Auto mode could not evaluate this action and is blocking it for safety…", true,
		map[string]any{"auto_mode": map[string]any{"decision": "unavailable"}})
	f.finish("T3", "COMPLETED", "")
	if scr := screenText(m, f.s, 120, 40, opts()); !strings.Contains(scr,
		"  Did not run 1 call\n  ⎿ \u00a0$ python3 -c \"print(1)\"\n  ⎿ \u00a0Not run · auto mode's check had no usable answer\n") {
		t.Fatalf("no-answer rows:\n%s", scr)
	}
	// Another failed command is unchanged.
	f.startTurn("T2", "y")
	f.runTool("T2", "c2", "Bash", map[string]any{"command": "false"}, "boom", true)
	f.finish("T2", "COMPLETED", "")
	if scr := screenText(m, f.s, 120, 40, opts()); strings.Count(scr, "Did not run") != 2 {
		t.Fatalf("an ordinary failure reads as blocked:\n%s", scr)
	}
}

// Claude Code 2.1.351, signed in
// (docs/cc-parity/captures/cc-2.1.351/signedin 05, 09, 10, 19): a
// blocked call that is not a shell command keeps its header and its row
// names the auto mode page; a call answered on the after-turn card drops
// "· /permissions to review".
func TestAutoModeBlockedRows351(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "x")
	blocked := map[string]any{"auto_mode": map[string]any{"decision": "blocked", "reason": "[Destructive or Unwanted Actions]"}}
	f.call("T1", "c1", "Write", map[string]any{"file_path": "/vault/note.txt", "content": "test"})
	f.resultWith("T1", "c1", "Permission for this action was denied by the sxh auto mode classifier. Reason: …", true, blocked)
	f.call("T1", "c2", "Bash", map[string]any{"command": "rm -rf prod"})
	f.resultWith("T1", "c2", "Permission for this action was denied by the sxh auto mode classifier. Reason: …", true, blocked)
	f.finish("T1", "COMPLETED", "")
	o := opts()
	o.Auto = NewAutoRows()
	scr := screenText(m, f.s, 120, 40, o)
	want := "● Write(/vault/note.txt)\n" +
		"  ⎿ \u00a0Blocked by auto mode · /permissions to review · see https://code.claude.com/docs/s/claude-code-auto-mode\n" +
		"     │ Auto mode: [Destructive or Unwanted Actions]\n"
	if !strings.Contains(scr, want) {
		t.Fatalf("blocked Write rows:\n%s\nwant:\n%s", scr, want)
	}
	bash := "  Did not run 1 call\n  ⎿ \u00a0$ rm -rf prod\n  ⎿ \u00a0Blocked by auto mode · /permissions to review\n     │ Auto mode: [Destructive or Unwanted Actions]\n"
	if !strings.Contains(scr, bash) {
		t.Fatalf("blocked command rows:\n%s", scr)
	}
	gen := o.Auto.Gen()
	o.Auto.Answered("c2")
	if o.Auto.Gen() == gen {
		t.Fatal("an answer did not move the rows' generation")
	}
	scr = screenText(m, f.s, 120, 40, o)
	if !strings.Contains(scr, "  ⎿ \u00a0$ rm -rf prod\n  ⎿ \u00a0Blocked by auto mode\n     │ Auto mode:") || !strings.Contains(scr, want) {
		t.Fatalf("answered rows:\n%s", scr)
	}
	// The row is a link where the terminal takes them.
	raw := strings.Join(m.View(f.s, 120, 40, o), "\n")
	if !strings.Contains(raw, ansi.SetHyperlink(AutoModeDocsURL)) {
		t.Fatalf("no hyperlink on the auto mode page:\n%q", raw)
	}
}

// Claude Code 2.1.351's row of a card answer that is not a one-run
// retry (captures 08, 10): "∷ Allowed for this session.", "∷ Saved a
// rule for this project.".
func TestRetryNoticeCardAnswer(t *testing.T) {
	c := RenderCtx{W: 120, O: opts().withDefaults()}
	for _, n := range []string{"Allowed for this session.", "Saved a rule for this project."} {
		rows := RetryNotice(RetryGrant{Calls: []string{"rm -rf prod"}, Notice: n}, c)
		if len(rows) != 1 || ansi.Strip(rows[0]) != "∷ "+n {
			t.Fatalf("notice %q: %q", n, rows)
		}
	}
}

// PERM-29: the grant of a blocked call approved in /permissions reads as
// Claude Code 2.1.337's permission_retry notice, on the user item of the
// turn a retry started.
func TestRetryNoticeAsClaudeCode(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.item("", state.ItemUser, map[string]any{
		"text": "Permission granted for this exact command only…", "source": "system", "trigger": "permission_retry",
		"retry": map[string]any{"calls": []string{"git push --force origin master"}},
	})
	scr := screenText(m, f.s, 120, 10, opts())
	if !strings.Contains(scr, "∷ Told sxh it may retry git push --force origin master. Auto mode checks it again; this adds no rule.") ||
		strings.Contains(scr, "Permission granted") || strings.Contains(scr, "❯") {
		t.Fatalf("retry notice:\n%s", scr)
	}
	// A retry turn whose grant the notice and the /permissions record
	// before it show draws nothing (Claude Code 2.1.341: no prompt row).
	d := New()
	g := newFx(t).withModel(d)
	g.item("", state.ItemUser, map[string]any{
		"text": "Permission granted for this exact command only…", "source": "system", "trigger": "permission_retry",
		"retry": map[string]any{"calls": []string{"git push --force origin master"}, "drawn": true},
	})
	if scr := screenText(d, g.s, 120, 10, opts()); strings.Contains(scr, "may retry") || strings.Contains(scr, "Permission granted") || strings.Contains(scr, "❯") {
		t.Fatalf("a drawn grant shows:\n%s", scr)
	}
	c := RenderCtx{W: 120, O: opts().withDefaults()}
	two := strings.Join(RetryNotice(RetryGrant{Calls: []string{"a", "b"}, AtNextPrompt: true}, c), "\n")
	if !strings.Contains(ansi.Strip(two), "∷ At your next prompt, sxh will be told it may retry a, b. Auto mode checks them again; this adds no rule.") {
		t.Fatalf("two calls, next prompt:\n%s", two)
	}
}

// The notice's words are those sxh-daemon records for the grant.
func TestRetryNoticeWordsAsDaemon(t *testing.T) {
	for _, n := range []int{1, 2} {
		for _, next := range []bool{false, true} {
			lead, tail := retryNoticeWords(n, next)
			dl, dt := tools.RetryNotice(n, next)
			if lead != dl || tail != dt {
				t.Errorf("n=%d next=%v: %q / %q, daemon %q / %q", n, next, lead, tail, dl, dt)
			}
		}
	}
}
