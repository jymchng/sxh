package hub

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// timedTurn applies a turn with its own start and (when completed) end.
func (f *fx) timedTurn(id, trigger, status string, start, end time.Time) {
	tr := &state.Turn{ID: id, SessionID: "S1", Status: status, StartedAt: &start, CreatedAt: start,
		Metadata: map[string]string{"source": "system", "trigger": trigger}}
	typ := "turn.started"
	if status == state.TurnCompleted {
		tr.CompletedAt = &end
		typ = "turn.completed"
	}
	f.ev(typ, map[string]any{"turn_id": id}, nil, tr)
}

// goalRun is a goal that takes two turns: not met after the first,
// achieved after the second (65 s after the first one started).
func goalRun(f *fx) {
	usage := map[string]any{"input_tokens": 900, "output_tokens": 53}
	f.ev("goal.set", map[string]any{"condition": "tests pass"}, nil, nil)
	f.timedTurn("t1", "goal_start", state.TurnRunning, t0.Add(-65*time.Second), time.Time{})
	// The first prompt as the daemon sends it now (Claude Code 2.1.351);
	// TestGoalStatusRowsWithoutMarks keeps the older text.
	f.item("u1", "t1", state.ItemUser, map[string]any{"text": "<command-name>/goal</command-name>\n            <command-message>goal</command-message>\n            <command-args>tests pass</command-args>\n\n\n<local-command-stdout>Goal set: tests pass</local-command-stdout>\n\n\nA session-scoped Stop hook is now active with condition: \"tests pass\". Briefly acknowledge the goal, then immediately start (or continue) working toward it."})
	f.item("a1", "t1", state.ItemAssistant, map[string]any{"text": "Fixed one test."})
	f.timedTurn("t1", "goal_start", state.TurnCompleted, t0.Add(-65*time.Second), t0.Add(-40*time.Second))
	f.ev("goal.evaluated", map[string]any{"turn_id": "t1", "condition": "tests pass", "met": false, "reason": "2 tests fail", "iteration": 1}, nil, nil)
	f.timedTurn("t2", "goal_continue", state.TurnRunning, t0.Add(-30*time.Second), time.Time{})
	f.item("u2", "t2", state.ItemUser, map[string]any{"text": "Continue toward the goal: tests pass. Evaluator: 2 tests fail"})
	f.item("a2", "t2", state.ItemAssistant, map[string]any{"text": "Fixed the other two."})
	f.timedTurn("t2", "goal_continue", state.TurnCompleted, t0.Add(-30*time.Second), t0)
	f.ev("goal.evaluated", map[string]any{"turn_id": "t2", "condition": "tests pass", "met": true, "reason": "all tests pass", "iteration": 1, "usage": usage}, nil, nil)
	f.ev("goal.achieved", map[string]any{"turn_id": "t2", "condition": "tests pass", "reason": "all tests pass", "turns": 2, "duration_ms": 65000}, nil, nil)
}

func screenLines(out string) []string {
	ls := strings.Split(out, "\n")
	for i, l := range ls {
		ls[i] = strings.TrimRight(l, " ")
	}
	return ls
}

func lineIndex(ls []string, want string) int {
	for i, l := range ls {
		if l == want {
			return i
		}
	}
	return -1
}

// BG-31: the rows read as Claude Code 2.1.337's, stand above the run's
// one summary row, and the continuation prompt is hidden.
func TestGoalStatusRows(t *testing.T) {
	f := newFx(t)
	goalRun(f)
	out := f.render(100, false)
	ls := screenLines(out)
	if set := lineIndex(ls, "❯ /goal tests pass"); set < 0 || ls[set+1] != "  ⎿ \u00a0Goal set: tests pass" || strings.Contains(out, "Stop hook") {
		t.Fatalf("the goal's first prompt is not `❯ /goal tests pass` and `⎿  Goal set: tests pass`:\n%s", out)
	}
	notMet := lineIndex(ls, "◯ Goal not yet met… continuing")
	met := lineIndex(ls, "✔ Goal achieved (1m · 2 turns)")
	if notMet < 0 || met < 0 {
		t.Fatalf("goal rows missing:\n%s", out)
	}
	if ls[notMet-1] != "" || ls[notMet+1] != "" || ls[met-1] != "" || ls[met+1] != "" {
		t.Errorf("goal rows are not set apart by blank rows:\n%s", out)
	}
	// One summary row for the run, after the achieved row, timed from
	// the run's first turn (65 s), not the last turn (30 s).
	if n := strings.Count(out, "✻"); n != 1 {
		t.Errorf("%d summary rows, want 1:\n%s", n, out)
	}
	if !strings.HasPrefix(ls[met+2], "✻ ") || !strings.Contains(ls[met+2], " for 1m 5s") {
		t.Errorf("row after the achieved row = %q", ls[met+2])
	}
	for _, not := range []string{"Continuing toward the goal", "Evaluator:", "2 tests fail", "all tests pass", "Goal: ", "Reason: ", "not met yet"} {
		if strings.Contains(out, not) {
			t.Errorf("unexpected %q:\n%s", not, out)
		}
	}
}

// BG-31: the detailed transcript (Ctrl+O) drops the hint and adds the
// condition and the evaluator's reason.
func TestGoalStatusRowsDetailed(t *testing.T) {
	f := newFx(t)
	goalRun(f)
	out := f.render(100, true)
	ls := screenLines(out)
	notMet := lineIndex(ls, "◯ Goal not yet met… continuing")
	met := lineIndex(ls, "✔ Goal achieved (1m · 2 turns)")
	if notMet < 0 || met < 0 {
		t.Fatalf("goal rows missing:\n%s", out)
	}
	if ls[notMet+1] != "  Goal: tests pass" || ls[notMet+2] != "  Reason: 2 tests fail" || ls[notMet+3] != "" {
		t.Errorf("not-met detail = %q", ls[notMet+1:notMet+4])
	}
	if ls[met+1] != "  Goal: tests pass" || ls[met+2] != "  Reason: all tests pass" || ls[met+3] != "" {
		t.Errorf("achieved detail = %q", ls[met+1:met+4])
	}
	if strings.Contains(out, "ctrl+o to expand)") && strings.Contains(ls[notMet], "ctrl+o") {
		t.Errorf("hint in the detailed transcript:\n%s", out)
	}
}

// BG-31: statistics, styles and wrapping of one row.
func TestGoalStatusRowStyles(t *testing.T) {
	th := theme.Default()
	c := transcript.RenderCtx{W: 80, O: transcript.Options{Theme: th, Glyphs: term.Unicode}}
	sub := func(s string) string { return th.Render(theme.Subtle, s) }

	got := goalStatusRow(c, state.Mark{Kind: state.MarkGoalNotMet, Condition: "tests pass", Reason: "2 fail"}, false)
	if want := sub("◯ Goal not yet met… continuing"); len(got) != 1 || got[0] != want {
		t.Errorf("not met = %q, want %q", got, want)
	}
	ev := state.Mark{Kind: state.MarkGoalAchieved, Condition: "tests pass", Reason: "all pass", DurationMs: 65_000, Turns: 3, Tokens: 953, TokensKnown: true}
	got = goalStatusRow(c, ev, true)
	want := th.Render(theme.Success, "✔ ") + "Goal achieved" + sub(" (1m · 3 turns · 953 tokens)")
	if len(got) != 1 || got[0] != want {
		t.Errorf("achieved = %q, want %q", got, want)
	}
	for _, tc := range []struct {
		ev   state.Mark
		want string
	}{
		{state.Mark{DurationMs: 19_000, Turns: 1, Tokens: 174, TokensKnown: true}, "19s · 1 turn · 174 tokens"},
		{state.Mark{DurationMs: 3_600_000, Turns: 12, Tokens: 12_345, TokensKnown: true}, "1h · 12 turns · 12.3k tokens"},
		{state.Mark{DurationMs: 61_000, Turns: 1}, "1m · 1 turn"}, // tokens unknown
		{state.Mark{}, ""},
	} {
		if got := goalStats(tc.ev); got != tc.want {
			t.Errorf("goalStats(%+v) = %q, want %q", tc.ev, got, tc.want)
		}
	}
	// No statistics: no empty parentheses.
	if got := plain(goalStatusRow(c, state.Mark{Kind: state.MarkGoalAchieved}, true)); got != "✔ Goal achieved" {
		t.Errorf("achieved without statistics = %q", got)
	}

	// Narrow: the row wraps by words, every piece in its own style.
	c.W = 30
	rows := goalStatusRow(c, ev, true)
	var plainRows []string
	for _, r := range rows {
		if w := term.Width(r); w > c.W {
			t.Errorf("row %q is %d cells wide", r, w)
		}
		plainRows = append(plainRows, plain([]string{r}))
	}
	if got := strings.Join(plainRows, " "); got != "✔ Goal achieved (1m · 3 turns · 953 tokens)" || len(rows) < 2 {
		t.Errorf("wrapped rows = %q", plainRows)
	}
	if rows[0] != th.Render(theme.Success, "✔ ")+"Goal achieved"+sub(" (1m · 3 turns") {
		t.Errorf("first wrapped row = %q", rows[0])
	}

	// Detailed: long conditions wrap to the width less the indent.
	c.W, c.O.Detailed = 24, true
	rows = goalStatusRow(c, state.Mark{Kind: state.MarkGoalNotMet, Condition: "the file counter.txt contains 3", Reason: "it contains 2"}, false)
	var got2 []string
	for _, r := range rows {
		got2 = append(got2, plain([]string{r}))
	}
	if want := "◯ Goal not yet met…\ncontinuing\n  Goal: the file\n  counter.txt contains 3\n  Reason: it contains 2"; strings.Join(got2, "\n") != want {
		t.Errorf("detailed narrow =\n%s\nwant\n%s", strings.Join(got2, "\n"), want)
	}
}

// BG-31: a verdict that pauses the goal, or one the iteration limit
// follows, draws no "continuing" row; the turn keeps its summary row.
func TestGoalStatusRowsWhenNothingContinues(t *testing.T) {
	f := newFx(t)
	f.ev("goal.set", map[string]any{"condition": "tests pass"}, nil, nil)
	f.timedTurn("t1", "goal_start", state.TurnRunning, t0.Add(-20*time.Second), time.Time{})
	f.item("a1", "t1", state.ItemAssistant, map[string]any{"text": "Which database?"})
	f.timedTurn("t1", "goal_start", state.TurnCompleted, t0.Add(-20*time.Second), t0)
	f.ev("goal.evaluated", map[string]any{"turn_id": "t1", "condition": "tests pass", "met": false, "blocked": true, "reason": "waiting for the user"}, nil, nil)
	f.ev("goal.paused", map[string]any{"turn_id": "t1", "condition": "tests pass", "cause": "blocked", "reason": "waiting for the user"}, nil, nil)
	out := f.render(100, false)
	if strings.Contains(out, "Goal not yet met") || !strings.Contains(out, "Goal paused") || !strings.Contains(out, "✻") {
		t.Errorf("paused goal:\n%s", out)
	}

	f = newFx(t)
	f.ev("goal.set", map[string]any{"condition": "tests pass", "max_iterations": 1}, nil, nil)
	f.timedTurn("t1", "goal_continue", state.TurnRunning, t0.Add(-20*time.Second), time.Time{})
	f.item("a1", "t1", state.ItemAssistant, map[string]any{"text": "Still failing."})
	f.timedTurn("t1", "goal_continue", state.TurnCompleted, t0.Add(-20*time.Second), t0)
	f.ev("goal.evaluated", map[string]any{"turn_id": "t1", "condition": "tests pass", "met": false, "reason": "2 tests fail", "iteration": 1}, nil, nil)
	// While the continuation is about to start the row shows and the
	// summary row is held back.
	out = f.render(100, false)
	if !strings.Contains(out, "◯ Goal not yet met… continuing") || strings.Contains(out, "✻") {
		t.Errorf("goal going on:\n%s", out)
	}
	f.ev("goal.cleared", map[string]any{"condition": "tests pass", "reason": "max_iterations"}, nil, nil)
	out = f.render(100, false)
	if strings.Contains(out, "Goal not yet met") || !strings.Contains(out, "Goal cleared (max iterations): tests pass") || !strings.Contains(out, "✻") {
		t.Errorf("goal ended by the iteration limit:\n%s", out)
	}
}

// BG-31: a session opened after the evaluations has no marks of them;
// the continuation prompt then stands for the not-met row, and the turn
// before it still has no summary row.
func TestGoalStatusRowsWithoutMarks(t *testing.T) {
	f := newFx(t)
	f.timedTurn("t1", "goal_start", state.TurnRunning, t0.Add(-65*time.Second), time.Time{})
	f.item("u1", "t1", state.ItemUser, map[string]any{"text": "Work toward this goal and stop when it is met: tests pass"})
	f.item("a1", "t1", state.ItemAssistant, map[string]any{"text": "Fixed one test."})
	f.timedTurn("t1", "goal_start", state.TurnCompleted, t0.Add(-65*time.Second), t0.Add(-40*time.Second))
	f.timedTurn("t2", "goal_continue", state.TurnRunning, t0.Add(-30*time.Second), time.Time{})
	f.item("u2", "t2", state.ItemUser, map[string]any{"text": "Continue toward the goal: tests pass. Evaluator: 2 tests fail. See b_test.go\n(Automatic continuation 1 of at most 20, sent because the goal set with /goal is not met yet. It is not a message from the user.)"})
	f.item("a2", "t2", state.ItemAssistant, map[string]any{"text": "Fixed the other two."})
	f.timedTurn("t2", "goal_continue", state.TurnCompleted, t0.Add(-30*time.Second), t0)
	out := f.render(100, false)
	ls := screenLines(out)
	row := lineIndex(ls, "◯ Goal not yet met… continuing")
	if row < 0 || ls[row-1] != "" || ls[row-2] != "● Fixed one test." || ls[row+1] != "" || ls[row+2] != "● Fixed the other two." {
		t.Fatalf("row from the continuation prompt:\n%s", out)
	}
	if n := strings.Count(out, "✻"); n != 1 || !strings.Contains(out, " for 1m 5s") {
		t.Errorf("%d summary rows, want one for the run (1m 5s):\n%s", n, out)
	}
	if strings.Contains(out, "Continue toward") || strings.Contains(out, "Automatic continuation") {
		t.Errorf("raw continuation prompt shown:\n%s", out)
	}
	ls = screenLines(f.render(100, true))
	row = lineIndex(ls, "◯ Goal not yet met… continuing")
	if row < 0 || ls[row+1] != "  Goal: tests pass" || ls[row+2] != "  Reason: 2 tests fail. See b_test.go" {
		t.Errorf("detailed row from the continuation prompt: %q", ls)
	}

	if cond, reason := goalContinuation("Continue toward the goal: tests pass"); cond != "tests pass" || reason != "" {
		t.Errorf("prompt without a reason = %q, %q", cond, reason)
	}
}

// Claude Code's rows for a goal whose turn ended early (the retry and
// pause notices the daemon words), one an error cleared, and one the
// evaluator found impossible: "✘ Goal couldn't be achieved".
func TestGoalInterruptionAndImpossibleRows(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	f := newFx(t)
	f.ev("goal.set", map[string]any{"condition": "tests pass"}, nil, nil)
	f.timedTurn("t1", "goal_start", state.TurnRunning, t0.Add(-20*time.Second), time.Time{})
	f.item("a1", "t1", state.ItemAssistant, map[string]any{"text": "Working."})
	f.timedTurn("t1", "goal_start", state.TurnFailed, t0.Add(-20*time.Second), t0)
	retry := "Goal still active · the server was overloaded · retrying in 1 min (1/3) · send a message to retry now"
	f.ev("goal.retry", map[string]any{"turn_id": "t1", "condition": "tests pass", "cause": "overloaded", "notice": retry}, nil, nil)
	if out := f.render(120, false); !strings.Contains(out, "∷ "+retry) || strings.Contains(out, "Goal paused") {
		t.Errorf("retry notice:\n%s", out)
	}
	paused := "Goal paused · retries exhausted · send a message to continue"
	f.ev("goal.paused", map[string]any{"turn_id": "t1", "condition": "tests pass", "cause": "retries_exhausted", "notice": paused}, nil, nil)
	if out := f.render(120, false); !strings.Contains(out, paused) {
		t.Errorf("pause notice:\n%s", out)
	}

	f = newFx(t)
	f.ev("goal.set", map[string]any{"condition": "tests pass"}, nil, nil)
	f.timedTurn("t1", "goal_start", state.TurnRunning, t0.Add(-20*time.Second), time.Time{})
	f.item("a1", "t1", state.ItemAssistant, map[string]any{"text": "It cannot be done."})
	f.timedTurn("t1", "goal_start", state.TurnCompleted, t0.Add(-20*time.Second), t0)
	f.ev("goal.evaluated", map[string]any{"turn_id": "t1", "condition": "tests pass", "met": false, "impossible": true, "reason": "the test suite needs a database that is not installed"}, nil, nil)
	f.ev("goal.cleared", map[string]any{"turn_id": "t1", "condition": "tests pass", "reason": "impossible",
		"detail": "the test suite needs a database that is not installed", "turns": 3, "duration_ms": 61000}, nil, nil)
	out := f.render(120, false)
	if !strings.Contains(out, "✘ Goal couldn't be achieved (1m · 3 turns") || !strings.Contains(out, "the test suite needs a database that is not installed") ||
		strings.Contains(out, "Goal not yet met") || strings.Contains(out, "Goal cleared") {
		t.Errorf("impossible goal:\n%s", out)
	}
	if out := f.render(120, true); !strings.Contains(out, "Goal: tests pass") {
		t.Errorf("impossible goal, detailed:\n%s", out)
	}

	f = newFx(t)
	f.ev("goal.set", map[string]any{"condition": "tests pass"}, nil, nil)
	f.timedTurn("t1", "goal_start", state.TurnRunning, t0.Add(-20*time.Second), time.Time{})
	f.item("a1", "t1", state.ItemAssistant, map[string]any{"text": "Working."})
	f.timedTurn("t1", "goal_start", state.TurnFailed, t0.Add(-20*time.Second), t0)
	f.ev("goal.cleared", map[string]any{"turn_id": "t1", "condition": "tests pass", "reason": "error", "notice": "Goal cleared after an authentication error: tests pass"}, nil, nil)
	if out := f.render(120, false); !strings.Contains(out, "Goal cleared after an authentication error: tests pass") {
		t.Errorf("error clear:\n%s", out)
	}
}

// The retry notice after a turn that completed but whose check could
// not finish: `∷ Goal still active …` above the summary row, a blank row
// apart (Claude Code 2.1.351, captures cc-2.1.351/r3-tui 20).
func TestGoalRetryRowAboveTheSummary(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	f := newFx(t)
	f.ev("goal.set", map[string]any{"condition": "tests pass"}, nil, nil)
	f.timedTurn("t1", "goal_start", state.TurnRunning, t0.Add(-20*time.Second), time.Time{})
	f.item("a1", "t1", state.ItemAssistant, map[string]any{"text": "Working."})
	f.timedTurn("t1", "goal_start", state.TurnCompleted, t0.Add(-20*time.Second), t0)
	retry := "Goal still active · the goal check could not complete · retrying in 1 min (1/3) · send a message to retry now"
	f.ev("goal.retry", map[string]any{"turn_id": "t1", "condition": "tests pass", "cause": "eval_failed", "notice": retry}, nil, nil)
	out := f.render(140, false)
	ls := screenLines(out)
	row := lineIndex(ls, "∷ "+retry)
	if row < 0 || ls[row+1] != "" || !strings.HasPrefix(ls[row+2], "✻ ") {
		t.Fatalf("the retry row is not above the summary row:\n%s", out)
	}
}

// D354-113: a goal only its own limit ended, and one whose checks were
// capped (Claude Code 2.1.354, captures/cc-2.1.354/goal).
func TestGoalUnfinishedAndCappedRows(t *testing.T) {
	th := theme.Default()
	c := transcript.RenderCtx{W: 100, O: transcript.Options{Theme: th, Glyphs: term.Unicode}}
	sub := func(s string) string { return th.Render(theme.Subtle, s) }
	f := newFx(t)
	goal := func() {
		f.ev("goal.set", map[string]any{"condition": "say hi, or stop after 2 turns"}, nil, nil)
		f.timedTurn("t1", "goal_start", state.TurnRunning, t0.Add(-2*time.Second), time.Time{})
		f.item("a1", "t1", state.ItemAssistant, map[string]any{"text": "Hi."})
		f.timedTurn("t1", "goal_start", state.TurnCompleted, t0.Add(-2*time.Second), t0)
	}
	goal()
	f.ev("goal.evaluated", map[string]any{"turn_id": "t1", "met": true, "unfinished": true, "reason": "The limit ended it.", "usage": map[string]any{"output_tokens": 40}}, nil, nil)
	f.ev("goal.achieved", map[string]any{"turn_id": "t1", "condition": "say hi, or stop after 2 turns", "reason": "The limit ended it.", "turns": 2, "duration_ms": 1902, "unfinished": true}, nil, nil)
	if out := f.render(100, false); !strings.Contains(out, "⚠ Goal ended by its own stop rule (1s · 2 turns · 40 tokens)\n  The limit ended it.") || strings.Contains(out, "Goal achieved") {
		t.Errorf("unfinished goal:\n%s", out)
	}
	if out := f.render(100, true); !strings.Contains(out, "\n  The limit ended it.\n  Goal: say hi, or stop after 2 turns") {
		t.Errorf("unfinished goal, detailed:\n%s", out)
	}
	marks := f.s.Background().MarksFor("t1")
	if got := goalEndedRow(c, marks[len(marks)-1], "⚠", "Goal ended by its own stop rule", theme.Warning, false); got[0] != th.Render(theme.Warning, "⚠ ")+"Goal ended by its own stop rule"+sub(" (1s · 2 turns · 40 tokens)") {
		t.Errorf("styles: %q", got[0])
	}

	f = newFx(t)
	goal()
	f.ev("goal.evaluated", map[string]any{"turn_id": "t1", "met": false, "reason": "no"}, nil, nil)
	f.ev("hook.stop_overridden", map[string]any{"turn_id": "t1", "blocks": 9, "message": "A hook blocked the turn from ending 9 consecutive times"}, nil, nil)
	f.ev("goal.paused", map[string]any{"turn_id": "t1", "cause": "goal_check_capped", "reason": "no", "notice": "Goal paused · goal checks kept finding it unmet this turn · send a message to continue"}, nil, nil)
	ls := screenLines(f.render(100, false))
	var got []string
	for _, l := range ls {
		if strings.HasPrefix(l, "◯") || strings.HasPrefix(l, "∷") || strings.HasPrefix(l, "✻") {
			got = append(got, strings.Fields(l)[0]+" "+strings.Fields(l)[1])
		}
	}
	if len(got) != 4 || got[0] != "◯ Goal" || got[1] != "∷ A" || got[2] != "∷ Goal" || !strings.HasPrefix(got[3], "✻") {
		t.Errorf("rows of the capped goal: %q", got)
	}
}

// A continuation carries its condition and reason in its metadata; its
// text is the model's reminder and never shown.
func TestGoalContinuationFromMetadata(t *testing.T) {
	tr := &state.Turn{ID: "t2", Metadata: map[string]string{"trigger": "goal_continue", "goal_condition": "tests pass", "goal_reason": "2 fail"}}
	c := transcript.RenderCtx{W: 80, O: transcript.Options{Theme: theme.Default(), Glyphs: term.Unicode, Detailed: true}}
	if got := plain(goalContinueRows(tr, "<system-reminder>\nx\n</system-reminder>", c)); got != "◯ Goal not yet met… continuing\n  Goal: tests pass\n  Reason: 2 fail" {
		t.Errorf("%q", got)
	}
}
