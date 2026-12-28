package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// Session-flow commands with Claude Code 2.1.337's outcomes (group A of
// docs/cc-parity/commands-audit.md).

func TestFocusRecordsAsClaudeCode(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(nil), recFeatures...)
	f.command("/focus")
	wantRecord(t, f, "focus", "", "Focus view enabled", "system", false)
	f.command("/focus")
	wantRecord(t, f, "focus", "", "Focus view disabled", "system", false)
}

func colorFixture(t *testing.T) *fixture {
	return newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Handle("session.update", func(p any) (any, error) {
			return map[string]any{"id": "ses-1", "metadata": p.(map[string]any)["metadata"]}, nil
		})
	}), recFeatures...)
}

func TestColorRecordsAsClaudeCode(t *testing.T) {
	f := colorFixture(t)
	f.command("/color teal")
	wantRecord(t, f, "color", "teal", `"teal" isn't an available color. Options: red, blue, green, yellow, purple, orange, pink, cyan, default`, "system", false)
	f.command("/color Pink")
	wantRecord(t, f, "color", "Pink", "Session color set to: pink", "system", false)
	for _, w := range []string{"gray", "grey", "none", "reset", "default"} {
		f.command("/color " + w)
		wantRecord(t, f, "color", w, "Session color reset to default", "system", false)
	}
	// No argument picks a random colour.
	f.command("/color")
	var p recParams
	lastParams(t, f.link, "session.record_local_command", &p)
	c, ok := strings.CutPrefix(p.out(), "Session color set to: ")
	if _, known := sessionColors[c]; !ok || !known {
		t.Fatalf("random colour record %q", p.out())
	}
}

func TestClearNamesTheNewSessionSilently(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(nil), recFeatures...)
	f.link.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-2", WorkspacePath: "/home/dev/src/calc", Status: "ACTIVE"}}
	f.command("/clear  my next task ")
	create := f.link.CallsTo("session.create")
	if len(create) != 1 || create[0].Args[0] != "my next task" {
		t.Fatalf("session.create %+v", create)
	}
	// Claude Code 2.1.341 records the /clear in the new session, with
	// no output.
	if f.toastText() != "" || recordCount(f) != 1 {
		t.Fatalf("toast %q records %d", f.toastText(), recordCount(f))
	}
	wantRecord(t, f, "clear", "my next task", "", "", false)
	// 2.1.358 draws no row for it (live, OWN-122).
	if scr := f.screen(); strings.Contains(scr, "/clear") {
		t.Fatalf("the /clear record is drawn:\n%s", scr)
	}
}

func TestClearCarriesLoopsOver(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("schedule.list", map[string]any{"schedules": []map[string]any{
			{"id": "sch_a", "session_id": "ses-1", "prompt": "check CI", "kind": "recurring", "interval_ms": 600000, "enabled": true, "run_count": 2},
			{"id": "sch_b", "session_id": "ses-1", "prompt": "nightly", "kind": "recurring", "cron": "0 3 * * *", "enabled": false, "max_runs": 5, "run_count": 1},
			{"id": "sch_c", "session_id": "ses-1", "prompt": "done", "kind": "recurring", "interval_ms": 600000, "enabled": true, "end_reason": "expired"},
		}})
		n := 0
		l.Handle("schedule.create", func(any) (any, error) {
			n++
			return map[string]any{"id": "sch_new" + string(rune('0'+n))}, nil
		})
		l.Respond("schedule.update", map[string]any{})
		l.Respond("schedule.delete", map[string]any{"deleted": true})
	}, "schedules")
	f.link.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-2", WorkspacePath: "/home/dev/src/calc", Status: "ACTIVE"}}
	f.command("/clear")
	cr := f.link.CallsTo("schedule.create")
	if len(cr) != 2 {
		t.Fatalf("schedule.create %+v", cr)
	}
	var a, b map[string]any
	_ = daemonlink.Params(cr[0], &a)
	_ = daemonlink.Params(cr[1], &b)
	if a["session_id"] != "ses-fake" || a["prompt"] != "check CI" || a["interval_ms"] != float64(600000) {
		t.Fatalf("first %v", a)
	}
	if b["cron"] != "0 3 * * *" || b["max_runs"] != float64(4) {
		t.Fatalf("second %v", b)
	}
	if u := f.link.CallsTo("schedule.update"); len(u) != 1 {
		t.Fatalf("paused loop not paused again: %+v", u)
	}
	if d := f.link.CallsTo("schedule.delete"); len(d) != 2 {
		t.Fatalf("schedule.delete %+v", d)
	}
}

// With schedule.move each loop moves with its id, so a job of the cron
// tools (/loop) keeps its jitter, as Claude Code's loops survive /clear
// unchanged. A loop the daemon refuses to move is recreated.
func TestClearMovesLoopsWithTheirIDs(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("schedule.list", map[string]any{"schedules": []map[string]any{
			{"id": "0a1b2c3d", "session_id": "ses-1", "prompt": "check CI", "kind": "recurring", "cron": "*/10 * * * *", "enabled": true, "run_count": 2},
			{"id": "sch_b", "session_id": "ses-1", "prompt": "nightly", "kind": "recurring", "cron": "0 3 * * *", "enabled": true},
		}})
		l.Handle("schedule.move", func(p any) (any, error) {
			if m, _ := p.(map[string]any); m["schedule_id"] == "sch_b" {
				return nil, errors.New("limit")
			}
			return map[string]any{"id": "0a1b2c3d"}, nil
		})
		l.Respond("schedule.create", map[string]any{"id": "sch_new"})
		l.Respond("schedule.delete", map[string]any{"deleted": true})
	}, "schedules", "schedule_move")
	f.link.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-2", WorkspacePath: "/home/dev/src/calc", Status: "ACTIVE"}}
	f.command("/clear")
	mv := f.link.CallsTo("schedule.move")
	if len(mv) != 2 {
		t.Fatalf("schedule.move %+v", mv)
	}
	var a map[string]any
	_ = daemonlink.Params(mv[0], &a)
	if a["schedule_id"] != "0a1b2c3d" || a["session_id"] != "ses-fake" {
		t.Fatalf("move %v", a)
	}
	if cr := f.link.CallsTo("schedule.create"); len(cr) != 1 {
		t.Fatalf("schedule.create %+v", cr)
	}
	if d := f.link.CallsTo("schedule.delete"); len(d) != 1 {
		t.Fatalf("schedule.delete %+v", d)
	}
}

func TestCompactFailureAndDimSuccess(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Respond("session.compact", map[string]any{"id": "turn-c1", "session_id": "ses-1", "status": "RUNNING"})
	}), append([]string{"compaction"}, recFeatures...)...)
	f.command("/compact")
	f.emit(f.ev("turn.failed", map[string]any{"turn_id": "turn-c1", "error": "model overloaded"}))
	wantRecord(t, f, "compact", "", "Error during compaction: model overloaded", "", true)
	// S346-12: no summary text from the model.
	f.command("/compact")
	f.emit(f.ev("turn.failed", map[string]any{"turn_id": "turn-c1", "error": "history: the model returned an empty summary"}))
	wantRecord(t, f, "compact", "", CompactNoSummaryText, "", true)
	f.command("/compact")
	// A /compact stopped with Esc keeps no record (Claude Code 2.1.346).
	n := recordCount(f)
	f.emit(f.ev("turn.cancelled", map[string]any{"turn_id": "turn-c1"}))
	if recordCount(f) != n {
		t.Fatalf("a stopped /compact was recorded: %d records, want %d", recordCount(f), n)
	}

	// The success output is drawn dim.
	out := compactedText
	lc := localCommand{Command: "compact", Stdout: &out}
	rows := localCommandBlock(lc, transcript.RenderCtx{S: f.m.s, W: 80, O: f.m.trOptions()})
	dim := f.m.th.Render(theme.Subtle, compactedText)
	if !strings.Contains(strings.Join(rows, "\n"), dim) {
		t.Fatalf("not dim: %q", rows)
	}
}

func TestGoalRecordsAsClaudeCode(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Respond("session.goal.clear", map[string]any{"cleared": false})
		l.Handle("session.goal.set", func(any) (any, error) {
			return nil, &daemonlink.RPCError{Code: -32002, Message: "Goals are turned off in this workspace"}
		})
	}), append([]string{"goals"}, recFeatures...)...)
	for _, w := range []string{"clear", "STOP", "off", "reset", "none", "cancel"} {
		f.command("/goal " + w)
		wantRecord(t, f, "goal", w, "No goal set", "system", false)
	}
	long := strings.Repeat("x", 8001)
	f.command("/goal " + long)
	wantRecord(t, f, "goal", long, "Goal condition is limited to 8000 characters (got 8001)", "system", false)
	f.command("/goal tests pass")
	wantRecord(t, f, "goal", "tests pass", "Goals are turned off in this workspace", "system", false)
}

func TestListAgentsIsARecord(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Respond("session.peers", map[string]any{
			"self":  map[string]any{"session_id": "ses-1", "name": "calc", "handle": "calc"},
			"peers": []any{map[string]any{"session_id": "ses-9", "name": "docs", "handle": "docs", "relation": "other", "status": "idle", "workspace": "/src/docs"}},
		})
	}), append([]string{"peers"}, recFeatures...)...)
	f.command("/list-agents")
	wantRecord(t, f, "list-agents", "", "This session: calc (the name other sessions use to message it)\n\nOther sxh sessions (1):\n  [idle]  ·  docs  ·  /src/docs", "", false)
}

// Claude Code's /fork tells the model how to reach the copy when
// sessions can message each other.
func TestForkTellsTheModelHowToReachTheCopy(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Respond("session.fork", map[string]any{"id": "ses_f2", "name": "calc-mod"})
	}), append([]string{"session_fork", "messaging", "local_command_meta"}, recFeatures...)...)
	conversation(f, 1)
	f.command("/fork")
	// Outside a git repository there is no checkout to share: no chip
	// (Claude Code 2.1.341 shows "edits this checkout" only for a fork
	// working in the source's checkout).
	wantRecord(t, f, "fork", "", "session waiting for a prompt · calc-mod · f2", "system", false)
	var p map[string]any
	lastParams(t, f.link, "session.record_local_command", &p)
	meta, _ := p["meta"].([]any)
	if len(meta) != 1 || !strings.Contains(meta[0].(string), "it appears in the ListAgents listing as 'calc-mod' (it may be renamed later) and SendMessage can message it there") {
		t.Fatalf("meta %v", p["meta"])
	}
}

// Claude Code 2.1.351 (docs/cc-parity/captures/cc-2.1.351/
// hooks-session-start, D347-29): SessionStart hooks run when the
// session opens and at once on /clear, and their rows are above the
// "/clear" row: the TUI asks sxh-daemon to run them at its start and,
// after /clear, for the new session before it records the command.
func TestSessionStartHooksAtStartAndClear(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
		l.Caps.Methods["hooks.session_start"] = true
		l.Respond("hooks.session_start", map[string]any{"ran": 1})
	}), recFeatures...)
	sessionOf := func(c daemonlink.FakeCall) any {
		p, _ := c.Args[0].(map[string]any)
		return p["session_id"]
	}
	if c := f.link.CallsTo("hooks.session_start"); len(c) != 1 || sessionOf(c[0]) != "ses-1" {
		t.Fatalf("at start: %+v", c)
	}
	f.link.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-2", WorkspacePath: "/home/dev/src/calc", Status: "ACTIVE"}}
	f.command("/clear")
	if c := f.link.CallsTo("hooks.session_start"); len(c) != 2 || sessionOf(c[1]) != "ses-2" {
		t.Fatalf("after /clear: %+v", c)
	}
	started, recorded := -1, -1
	for i, c := range f.link.Calls() {
		switch c.Method {
		case "hooks.session_start":
			started = i
		case "session.record_local_command":
			recorded = i
		}
	}
	if recorded < 0 || started > recorded {
		t.Fatalf("hooks.session_start (call %d) must come before the /clear record (call %d)", started, recorded)
	}
}

// OWN-122: Claude Code 2.1.358 draws no row for the /clear that opened
// the conversation (live, captures cc-2.1.358/clear: the screen after
// /clear is the header and the prompt; 2.1.341 drew `❯ /clear`, and so
// did sxh). A /clear that failed keeps its row and its reason.
func TestClearRecordHasNoRow(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(nil), recFeatures...)
	ctx := transcript.RenderCtx{S: f.m.s, W: 80, O: f.m.trOptions()}
	empty := ""
	for _, lc := range []localCommand{{Command: "clear"}, {Command: "clear", Stdout: &empty}, {Command: "clear", Args: "next task", Stdout: &empty}} {
		if rows := localCommandBlock(lc, ctx); len(rows) != 0 {
			t.Fatalf("/clear %q drew rows: %q", lc.Args, rows)
		}
	}
	bad := "Not cleared · the daemon is gone"
	if rows := term.StripANSI(strings.Join(localCommandBlock(localCommand{Command: "clear", Stderr: &bad}, ctx), "\n")); !strings.Contains(rows, "/clear") || !strings.Contains(rows, bad) {
		t.Fatalf("a failed /clear: %q", rows)
	}
	// Other commands without output keep their row.
	if rows := localCommandBlock(localCommand{Command: "color", Stdout: &empty}, ctx); len(rows) == 0 {
		t.Fatal("a command without output lost its row")
	}
}
