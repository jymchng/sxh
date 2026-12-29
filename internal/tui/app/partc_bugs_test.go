package app

import (
	"errors"
	"fmt"
	"github.com/sxh-io/sxh/internal/tui/composer"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// Side-by-side 2026-12-03 B2 / CMD-49: an unknown /command answers with
// Claude Code's `∷ Unknown command: /x` line, visible on the screen
// (the old footer toast was hidden by the suggestion row), leaves the
// composer empty and makes no daemon call.
func TestUnknownCommandNotice(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	before := len(f.link.Calls())
	f.typeText("/nosuchcommand")
	if !strings.Contains(f.screen(), `No commands match "/nosuchcommand"`) {
		t.Fatalf("no live hint while typing:\n%s", f.screen())
	}
	f.key("enter")
	scr := f.screen()
	if !strings.Contains(scr, "∷ Unknown command: /nosuchcommand\n") {
		t.Fatalf("no `∷ Unknown command` line:\n%s", scr)
	}
	if !f.m.comp.Empty() || strings.Contains(scr, "No commands match") {
		t.Fatalf("the composer keeps the command:\n%s", scr)
	}
	if calls := f.link.Calls()[before:]; len(calls) != 0 {
		t.Fatalf("an unknown command reached the daemon: %v", methodNames(f.link)[before:])
	}
	// A second Enter changes nothing and still shows the line.
	f.key("enter")
	if !strings.Contains(f.screen(), "∷ Unknown command: /nosuchcommand") {
		t.Fatalf("the notice went away on Enter:\n%s", f.screen())
	}
	// Up recalls the text.
	f.key("up")
	if got := f.m.comp.Value(); got != "/nosuchcommand" {
		t.Fatalf("Up recalled %q", got)
	}
}

// Claude Code's suggestion wording: `Unknown command: /x. Did you mean /y?`.
func TestUnknownCommandSuggestion(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.typeText("/hlep")
	f.m.comp.CloseMenu()
	f.key("enter")
	if !strings.Contains(f.screen(), "∷ Unknown command: /hlep. Did you mean /help?") {
		t.Fatalf("no suggestion:\n%s", f.screen())
	}
}

// Side-by-side 2026-12-03 B6 / COMP-08, COMP-33: the double-press window
// is Claude Code's 800 ms for Esc, Ctrl+C and Ctrl+D alike, the hint is
// visible for exactly that long, and other messages arriving in between
// (frames, events) do not shorten it.
func TestDoublePressWindow(t *testing.T) {
	if doublePress != 800*time.Millisecond {
		t.Fatalf("doublePress = %v, Claude Code 2.1.335 uses 800 ms", doublePress)
	}
	for _, tc := range []struct{ key, hint string }{
		{"ctrl+c", "ctrl+c again to exit"},
		{"ctrl+d", "ctrl+d again to exit"},
	} {
		// A second press after the window only re-arms.
		f := newFixture(t, daemonlink.RoleApprover)
		f.key(tc.key)
		f.advance(790 * time.Millisecond)
		if !strings.Contains(f.screen(), tc.hint) {
			t.Fatalf("%s: hint gone before 800 ms:\n%s", tc.key, f.screen())
		}
		f.advance(20 * time.Millisecond)
		if strings.Contains(f.screen(), tc.hint) {
			t.Fatalf("%s: hint still shown after 800 ms:\n%s", tc.key, f.screen())
		}
		f.key(tc.key)
		if f.m.quiting {
			t.Fatalf("%s: a press after the window exited", tc.key)
		}
		// A second press 600 ms later exits (detaches).
		f.advance(600 * time.Millisecond)
		f.key(tc.key)
		if !f.m.quiting {
			t.Fatalf("%s: a second press after 600 ms did not exit", tc.key)
		}
	}

	f := newFixture(t, daemonlink.RoleApprover)
	f.typeText("draft")
	f.key("esc")
	f.advance(600 * time.Millisecond)
	if !strings.Contains(f.screen(), "esc again to clear") {
		t.Fatalf("esc hint gone after 600 ms:\n%s", f.screen())
	}
	f.key("esc")
	if !f.m.comp.Empty() {
		t.Fatalf("Esc Esc 600 ms apart did not clear: %q", f.m.comp.Value())
	}
	f.typeText("draft")
	f.key("esc")
	f.advance(900 * time.Millisecond)
	f.key("esc")
	if f.m.comp.Value() != "draft" {
		t.Fatalf("Esc Esc 900 ms apart cleared the draft")
	}
}

// CMD-03, LAUNCH-13: /exit and /quit quit the TUI (the session is only
// detached: Run sends session.detach after the program ends).
func TestExitAndQuitCommands(t *testing.T) {
	for _, cmd := range []string{"/exit", "/quit"} {
		f := newFixture(t, daemonlink.RoleApprover)
		f.typeText(cmd)
		f.m.comp.CloseMenu()
		f.key("enter")
		if !f.m.quiting {
			t.Fatalf("%s did not quit", cmd)
		}
		if n := len(f.link.CallsTo("session.cancel")) + len(f.link.CallsTo("turn.cancel")); n != 0 {
			t.Fatalf("%s stopped work (%d calls)", cmd, n)
		}
	}
}

// COMP-33, LAUNCH-13: Ctrl+D on an empty composer arms the exit and a
// second press quits; with text it deletes the character under the
// cursor and never arms the exit.
func TestCtrlDRouting(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.typeText("abc")
	f.key("left")
	f.key("ctrl+d")
	if got := f.m.comp.Value(); got != "ab" || strings.Contains(f.screen(), "ctrl+d again to exit") {
		t.Fatalf("ctrl+d with text: draft %q\n%s", got, f.screen())
	}
	f.key("ctrl+d") // at the end of the draft: nothing to delete, no exit
	if f.m.quiting || f.m.comp.Value() != "ab" {
		t.Fatalf("ctrl+d at the end: quitting %v draft %q", f.m.quiting, f.m.comp.Value())
	}

	f = newFixture(t, daemonlink.RoleApprover)
	f.key("ctrl+d")
	if !strings.Contains(f.screen(), "ctrl+d again to exit") || f.m.quiting {
		t.Fatalf("first ctrl+d:\n%s", f.screen())
	}
	f.advance(300 * time.Millisecond)
	f.key("ctrl+d")
	if !f.m.quiting {
		t.Fatal("ctrl+d twice did not quit")
	}
}

// LAUNCH-14: the exit information counts the background work that
// keeps running in sxh-daemon.
func TestExitInfoCountsBackgroundWork(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	runningTurn(f)
	f.emit(f.ev("process.started", map[string]any{"process_id": "prc_1", "session_id": "ses-1", "command": "make slow", "call_id": "c1", "started_by": "agent", "pid": 4242}))
	f.emit(f.ev("subagent.started", map[string]any{"child_session_id": "ses-c1", "call_id": "c3", "turn_id": "turn-1", "description": "Inspect", "subagent_type": "Explore", "background": true, "depth": 1, "run": 1}))
	info := f.m.Exit()
	if info.SessionID != "ses-1" || !info.Active || info.Shells != 1 || info.Agents != 1 || info.Monitors != 0 {
		t.Fatalf("exit info %+v", info)
	}
}

// An expired toast does not keep the frame clock running (it re-armed
// a frame every 50 ms at idle: found while timing B6).
func TestExpiredToastStopsFrames(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	var next time.Duration
	sched := func(d time.Duration, _ func(time.Time) tea.Msg) tea.Cmd { next = d; return nil }
	f.typeText("draft")
	f.key("esc")
	f.m.ticker = anim.Ticker{Schedule: sched}
	if f.m.arm(); next != doublePress {
		t.Fatalf("the hint arms a frame in %v, want %v", next, doublePress)
	}
	f.advance(time.Second)
	f.m.ticker = anim.Ticker{Schedule: sched}
	if f.m.arm(); f.m.ticker.Pending() && next <= time.Second {
		t.Fatalf("a frame is armed %v ahead at idle after the hint expired", next)
	}
}

// Side-by-side 2026-12-03 B8 / REND-24: the plan call's result shows
// fixed wording, never the model-facing tool result prose.
func TestPlanResultFixedWording(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, tui3Features...)
	f.configChanged("plan")
	f.link.CallFn = func(method string, params, result any) error { return nil }
	planRequested(f, "int-1")
	f.key("1")
	content := map[string]any{"interaction_id": "int-1", "call_id": "cp", "kind": "plan", "state": "ANSWERED",
		"plan":   "# Plan: Add mod()\n\nAdd `mod(a, b)` under div().\n",
		"answer": map[string]any{"approved": true, "next_mode": "acceptEdits"}, "answered_by": f.link.ClientID()}
	upd := f.ev("message.updated", map[string]any{"item_id": "it-pi", "turn_id": "turn-1", "type": state.ItemPlan})
	upd.Item = item("it-pi", "turn-1", state.ItemPlan, 11, content)
	res := f.ev("message.created", map[string]any{"item_id": "it-pr", "turn_id": "turn-1", "type": state.ItemToolResult})
	res.Item = item("it-pr", "turn-1", state.ItemToolResult, 12, map[string]any{"call_id": "cp", "output": map[string]any{
		"output": "The user approved the plan. Plan mode is off; the permission mode is now acceptEdits. You can start implementing.", "is_error": false}})
	f.emit(upd, f.ev("interaction.answered", map[string]any{"interaction_id": "int-1", "kind": "plan", "state": "ANSWERED",
		"answer": content["answer"], "answered_by": f.link.ClientID()}), res)
	f.configChanged("acceptEdits")
	s := f.screen()
	if strings.Contains(s, "Plan mode is off") || strings.Contains(s, "You can start implementing") {
		t.Fatalf("model-facing prose shown:\n%s", s)
	}
	// Claude Code 2.1.341's rows (captures cc-2.1.341/plan-rows), "sxh"
	// for "Claude": no call row, no status row, no box.
	want := "● Approved sxh's plan\n  ⎿ \u00a0Plan saved to: ~/.local/share/sxh/plans/ses-1.md · /plan to edit\n     Plan: Add mod()\n\n     Add mod(a, b) under div()"
	if !strings.Contains(s, want) {
		t.Fatalf("no approval rows:\n%s", s)
	}
	for _, not := range []string{"User approved the plan", "Plan approved", "● Plan", "╭"} {
		if strings.Contains(s, not) {
			t.Fatalf("%q shown:\n%s", not, s)
		}
	}
}

// CMD-01: F1 opens /help; the Custom commands tab lists the daemon's
// custom commands, skills and MCP prompts (not ones a built-in
// shadows); every tab ends with the docs link.
// CMD-47: an MCP prompt is listed with its description alone (Claude
// Code 2.1.337 adds no source label to MCP prompts) and runs through
// commands.render.
func TestHelpTabsAndMCPPromptCommand(t *testing.T) {
	link := newScriptLink("commands")
	link.on("commands.list", func(map[string]any) (any, error) {
		return map[string]any{"commands": []map[string]any{
			{"name": "deploy", "description": "Deploy the app", "argument_hint": "<env>", "source": "project", "scope": "project", "kind": "command"},
			{"name": "mcp__docs__summarize", "description": "Summarize a page", "kind": "mcp_prompt"},
			{"name": "help", "description": "shadowed by the built-in", "kind": "command"},
		}}, nil
	})
	var rendered map[string]any
	link.on("commands.render", func(p map[string]any) (any, error) {
		rendered = p
		return map[string]any{"prompt": "Summarize https://example.test now."}, nil
	})
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.send(tea.WindowSizeMsg{Width: 100, Height: 40})
	f.key("f1")
	s := f.screen()
	if !strings.Contains(s, "General   Commands   Custom commands") && !strings.Contains(s, "Custom commands") {
		t.Fatalf("F1 did not open help with three tabs:\n%s", s)
	}
	if !strings.Contains(s, "For more help: https://github.com/jymchng/sxh/tree/main/docs") {
		t.Fatalf("no docs link:\n%s", s)
	}
	f.key("right")
	f.key("right")
	s = f.screen()
	for _, want := range []string{"/deploy", "Deploy the app (project)", "/mcp__docs__summarize", "Summarize a page"} {
		if !strings.Contains(s, want) {
			t.Fatalf("custom tab misses %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "shadowed by the built-in") {
		t.Fatalf("a shadowed custom command is listed:\n%s", s)
	}
	f.key("esc")

	f.typeText("/mcp__docs__sum")
	if s := f.screen(); !strings.Contains(s, "Summarize a page") || strings.Contains(s, "(MCP)") {
		t.Fatalf("menu row of the MCP prompt:\n%s", s)
	}
	f.m.comp.CloseMenu()
	f.m.comp.SetValue("/mcp__docs__summarize https://example.test")
	f.key("enter")
	if rendered["name"] != "mcp__docs__summarize" || rendered["arguments"] != "https://example.test" {
		t.Fatalf("commands.render params %v", rendered)
	}
	if calls := f.link.CallsTo("turn.submit"); len(calls) != 1 || calls[0].Args[1] != "Summarize https://example.test now." {
		t.Fatalf("turn.submit = %+v", calls)
	}
}

// COMP-32: Esc on a turn that has produced nothing puts its prompt back
// into the composer when the daemon confirms the cancel; a turn that
// already produced output leaves the composer alone.
func TestInterruptBeforeOutputRestoresPrompt(t *testing.T) {
	start := func(f *fixture) {
		now := f.clock.Now()
		st := f.ev("turn.started", map[string]any{"turn_id": "turn-1"})
		st.Turn = &state.Turn{ID: "turn-1", SessionID: "ses-1", Input: "explain calc.py", Status: state.TurnRunning, StartedAt: &now, CreatedAt: now}
		user := f.ev("message.created", map[string]any{"item_id": "it-1", "turn_id": "turn-1", "type": state.ItemUser})
		user.Item = item("it-1", "turn-1", state.ItemUser, 1, map[string]any{"text": "explain calc.py"})
		f.emit(st, user)
	}
	f := newFixture(t, daemonlink.RoleApprover)
	start(f)
	f.key("esc")
	// The cancel says that the prompt comes back (restore_prompt): the
	// daemon takes the turn out of the conversation.
	if c := f.link.CallsTo("turn.cancel"); len(c) != 1 || len(c[0].Args) != 3 || c[0].Args[2] != "restore_prompt" {
		t.Fatalf("Esc's turn.cancel = %+v", c)
	}
	f.emit(f.ev("turn.cancelled", map[string]any{"turn_id": "turn-1"}))
	if got := f.m.comp.Value(); got != "explain calc.py" {
		t.Fatalf("draft after the cancel = %q", got)
	}
	// session.rewound drops the prompt from the transcript.
	f.emit(f.ev("session.rewound", map[string]any{"to_turn_id": "turn-1", "mode": "conversation", "boundary_seq": 0, "reason": "cancelled_before_output"}))
	for _, it := range f.m.s.Items() {
		if it.TurnID == "turn-1" {
			t.Fatalf("the rewound prompt is still in the transcript: %+v", it)
		}
	}

	// With prompts queued the interrupted prompt stays where it is and
	// the queue runs after it (Claude Code 2.1.358, live): the cancel
	// does not ask for the prompt and the composer stays empty.
	f = newFixture(t, daemonlink.RoleApprover)
	start(f)
	f.turnQueued("q1", "queued one")
	f.key("esc")
	if c := f.link.CallsTo("turn.cancel"); len(c) != 1 || len(c[0].Args) != 2 {
		t.Fatalf("Esc's turn.cancel with a queued prompt = %+v", c)
	}
	f.emit(f.ev("turn.cancelled", map[string]any{"turn_id": "turn-1"}))
	if !f.m.comp.Empty() {
		t.Fatalf("the interrupted prompt came back with a prompt queued: %q", f.m.comp.Value())
	}

	// The prompt that came back is no longer in this run's history: it
	// is the draft (Claude Code 2.1.358, live: Ctrl+R does not list it).
	f = newFixture(t, daemonlink.RoleApprover)
	f.typeText("explain calc.py")
	f.key("enter")
	inHistory := func() bool {
		es, _ := f.m.comp.PromptHistory(composer.ScopeAll)
		for _, e := range es {
			if e.Text == "explain calc.py" {
				return true
			}
		}
		return false
	}
	if !inHistory() {
		t.Fatal("the submitted prompt is not in the history")
	}
	start(f)
	f.key("esc")
	f.emit(f.ev("turn.cancelled", map[string]any{"turn_id": "turn-1"}))
	f.emit(f.ev("session.rewound", map[string]any{"to_turn_id": "turn-1", "mode": "conversation", "boundary_seq": 0, "reason": "cancelled_before_output"}))
	if got := f.m.comp.Value(); got != "explain calc.py" || inHistory() {
		t.Fatalf("after the cancel: draft %q, in the history %v", got, inHistory())
	}

	// A turn that started from two queued prompts gives both back, one
	// per line (Claude Code 2.1.358, live).
	f = newFixture(t, daemonlink.RoleApprover)
	start(f)
	second := f.ev("message.created", map[string]any{"item_id": "it-1b", "turn_id": "turn-1", "type": state.ItemUser})
	second.Item = item("it-1b", "turn-1", state.ItemUser, 2, map[string]any{"text": "and test it"})
	f.emit(second)
	f.key("esc")
	f.emit(f.ev("turn.cancelled", map[string]any{"turn_id": "turn-1"}))
	if got := f.m.comp.Value(); got != "explain calc.py\nand test it" {
		t.Fatalf("draft after the cancel of a turn with two prompts = %q", got)
	}

	// The daemon decides: when it took the turn out although an item
	// arrived after Esc, session.rewound brings the prompt into the
	// composer.
	f = newFixture(t, daemonlink.RoleApprover)
	start(f)
	f.key("esc")
	late := f.ev("message.created", map[string]any{"item_id": "it-2", "turn_id": "turn-1", "type": state.ItemToolCall})
	late.Item = item("it-2", "turn-1", state.ItemToolCall, 2, map[string]any{"call_id": "c1", "name": "Read"})
	f.emit(late, f.ev("turn.cancelled", map[string]any{"turn_id": "turn-1"}))
	if !f.m.comp.Empty() {
		t.Fatalf("a turn with a tool call restored its prompt: %q", f.m.comp.Value())
	}
	f.emit(f.ev("session.rewound", map[string]any{"to_turn_id": "turn-1", "mode": "conversation", "boundary_seq": 0, "reason": "cancelled_before_output"}))
	if got := f.m.comp.Value(); got != "explain calc.py" {
		t.Fatalf("draft after session.rewound = %q", got)
	}

	// With text in the composer the prompt does not come back, and the
	// cancel does not ask the daemon to drop it.
	f = newFixture(t, daemonlink.RoleApprover)
	start(f)
	f.m.comp.SetValue("draft")
	f.run(f.m.interrupt(), 0)
	if c := f.link.CallsTo("turn.cancel"); len(c) != 1 || len(c[0].Args) != 2 {
		t.Fatalf("turn.cancel with a draft = %+v", c)
	}

	f = newFixture(t, daemonlink.RoleApprover)
	runningTurn(f) // has a tool call and a result
	f.key("esc")
	if c := f.link.CallsTo("turn.cancel"); len(c) != 1 || len(c[0].Args) != 2 {
		t.Fatalf("turn.cancel of a turn with output = %+v", c)
	}
	f.emit(f.ev("turn.cancelled", map[string]any{"turn_id": "turn-1"}))
	if !f.m.comp.Empty() {
		t.Fatalf("a turn with output restored its prompt: %q", f.m.comp.Value())
	}
}

// CMD-41: /cd moves the session's working directory through
// session.cwd.set; errors are shown; no argument shows the usage.
func TestCdCommand(t *testing.T) {
	f := rootsFixture(t)
	f.link.Handle("session.cwd.set", func(p any) (any, error) {
		path := p.(map[string]any)["path"].(string)
		if path == "/etc" {
			return nil, errors.New("path is outside the session's roots")
		}
		return obj{"session_id": "ses-1", "cwd": "/home/dev/src/calc/" + path, "primary": "/home/dev/src/calc", "changed": true}, nil
	})
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/cd sub")
	var p struct {
		SessionID string `json:"session_id"`
		Path      string `json:"path"`
	}
	lastParams(t, f.link, "session.cwd.set", &p)
	if p.SessionID != "ses-1" || p.Path != "sub" {
		t.Fatalf("session.cwd.set %+v", p)
	}
	f.mustContain("Moved to ~/src/calc/sub")
	f.command("/cd ~/src/calc")
	lastParams(t, f.link, "session.cwd.set", &p)
	if p.Path != "/home/dev/src/calc" {
		t.Fatalf("~ not expanded: %+v", p)
	}
	f.command("/cd /etc")
	if !strings.Contains(f.toastText(), "/cd failed: path is outside the session's roots") {
		t.Fatalf("error toast %q", f.toastText())
	}
	f.command("/cd")
	if !strings.Contains(f.toastText(), "Usage: /cd <path>") {
		t.Fatalf("usage toast %q", f.toastText())
	}
}

// COMP-04: a long draft grows the composer to max(3, rows/3) rows and
// then scrolls inside it: both rules and the caret row stay on screen,
// and the draft survives dialogs and transcript mode.
func TestComposerCapAndDraftKept(t *testing.T) {
	for _, size := range [][2]int{{100, 30}, {80, 24}, {60, 12}} {
		f := newFixture(t, daemonlink.RoleApprover)
		f.send(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		var b strings.Builder
		for i := 1; i <= 45; i++ {
			fmt.Fprintf(&b, "draft line %02d\n", i)
		}
		b.WriteString("caret line")
		f.m.comp.SetValue(b.String())
		f.send(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		f.checkFrame()
		rows := strings.Split(f.screen(), "\n")
		top, bottom := -1, -1
		for i, r := range rows {
			if strings.HasPrefix(r, "────") || strings.HasPrefix(r, "──") && strings.HasSuffix(r, "─") {
				if top >= 0 && bottom < 0 && i > top+1 {
					bottom = i
				} else if top < 0 || bottom < 0 {
					top = i
				}
			}
		}
		if top < 0 || bottom < 0 {
			t.Fatalf("%v: composer rules not found:\n%s", size, f.screen())
		}
		capRows := max(3, size[1]/3)
		if h := bottom - top - 1; h != capRows {
			t.Fatalf("%v: composer is %d rows, want the cap %d:\n%s", size, h, capRows, f.screen())
		}
		if !strings.Contains(strings.Join(rows[top:bottom], "\n"), "caret line") {
			t.Fatalf("%v: the caret row scrolled away:\n%s", size, f.screen())
		}
	}

	f := newFixture(t, daemonlink.RoleApprover)
	f.typeText("keep this draft")
	f.key("f1")
	if !strings.Contains(f.screen(), "General") {
		t.Fatalf("help did not open:\n%s", f.screen())
	}
	f.key("esc")
	f.key("ctrl+o")
	f.key("ctrl+o")
	if got := f.m.comp.Value(); got != "keep this draft" || !strings.Contains(f.screen(), "❯\u00a0keep this draft") {
		t.Fatalf("draft after a dialog and transcript mode: %q\n%s", got, f.screen())
	}
}

// Owner decision 2026-12-10: /buddy is left out (differences-from-cc.md),
// and sxh answers as Claude Code 2.1.341 does with its gate off (live
// capture, docs/cc-parity/captures/cc-2.1.341/buddy): `∷ Unknown command:
// /buddy` with no suggestion, and for `/buddy play` a second row
// `∷ Args from unknown skill: play`. Nothing reaches the daemon.
func TestBuddyIsUnknown(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	before := len(f.link.Calls())
	f.typeText("/buddy")
	if !strings.Contains(f.screen(), `No commands match "/buddy"`) {
		t.Fatalf("/buddy is offered:\n%s", f.screen())
	}
	f.key("enter")
	if scr := f.screen(); !strings.Contains(scr, "∷ Unknown command: /buddy\n") || strings.Contains(scr, "Args from unknown skill") {
		t.Fatalf("/buddy:\n%s", scr)
	}
	f.typeText("/buddy play")
	f.m.comp.CloseMenu()
	f.key("enter")
	scr := f.screen()
	if strings.Count(scr, "∷ Unknown command: /buddy\n") != 2 || !strings.Contains(scr, "∷ Args from unknown skill: play\n") {
		t.Fatalf("/buddy play:\n%s", scr)
	}
	if calls := f.link.Calls()[before:]; len(calls) != 0 {
		t.Fatalf("/buddy reached the daemon: %v", methodNames(f.link)[before:])
	}
}
