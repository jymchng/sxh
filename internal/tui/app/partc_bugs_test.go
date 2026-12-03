package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/hub"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// Side-by-side 2026-12-03 B2 / CMD-49: an unknown /command answers with
// Claude Code's `● Unknown command: /x` line, visible on the screen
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
	if !strings.Contains(scr, "● Unknown command: /nosuchcommand\n") {
		t.Fatalf("no `● Unknown command` line:\n%s", scr)
	}
	if !f.m.comp.Empty() || strings.Contains(scr, "No commands match") {
		t.Fatalf("the composer keeps the command:\n%s", scr)
	}
	if calls := f.link.Calls()[before:]; len(calls) != 0 {
		t.Fatalf("an unknown command reached the daemon: %v", methodNames(f.link)[before:])
	}
	// A second Enter changes nothing and still shows the line.
	f.key("enter")
	if !strings.Contains(f.screen(), "● Unknown command: /nosuchcommand") {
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
	if !strings.Contains(f.screen(), "● Unknown command: /hlep. Did you mean /help?") {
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
		{"ctrl+c", "Press Ctrl-C again to exit"},
		{"ctrl+d", "Press Ctrl-D again to exit"},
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
	if got := f.m.comp.Value(); got != "ab" || strings.Contains(f.screen(), "Press Ctrl-D again to exit") {
		t.Fatalf("ctrl+d with text: draft %q\n%s", got, f.screen())
	}
	f.key("ctrl+d") // at the end of the draft: nothing to delete, no exit
	if f.m.quiting || f.m.comp.Value() != "ab" {
		t.Fatalf("ctrl+d at the end: quitting %v draft %q", f.m.quiting, f.m.comp.Value())
	}

	f = newFixture(t, daemonlink.RoleApprover)
	f.key("ctrl+d")
	if !strings.Contains(f.screen(), "Press Ctrl-D again to exit") || f.m.quiting {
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
	if !strings.Contains(s, "⎿  Approved the plan") || !strings.Contains(s, "Plan approved · accept edits on") {
		t.Fatalf("no fixed approval row:\n%s", s)
	}
}

// CMD-01: F1 opens /help; the Custom commands tab lists the daemon's
// custom commands, skills and MCP prompts (not ones a built-in
// shadows); every tab ends with the docs link.
// CMD-47: an MCP prompt is listed as `(MCP)` and runs through
// commands.render.
func TestHelpTabsAndMCPPromptCommand(t *testing.T) {
	link := newScriptLink("commands")
	link.on("commands.list", func(map[string]any) (any, error) {
		return map[string]any{"commands": []map[string]any{
			{"name": "deploy", "description": "Deploy the app", "argument_hint": "<env>", "source": "project", "kind": "command"},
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
	for _, want := range []string{"/deploy <env>", "Deploy the app (project)", "/mcp__docs__summarize", "Summarize a page (MCP)"} {
		if !strings.Contains(s, want) {
			t.Fatalf("custom tab misses %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "shadowed by the built-in") {
		t.Fatalf("a shadowed custom command is listed:\n%s", s)
	}
	f.key("esc")

	f.typeText("/mcp__docs__sum")
	if s := f.screen(); !strings.Contains(s, "(MCP)") {
		t.Fatalf("menu has no (MCP) label:\n%s", s)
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
	if len(f.link.CallsTo("turn.cancel")) != 1 {
		t.Fatal("Esc did not cancel the turn")
	}
	f.emit(f.ev("turn.cancelled", map[string]any{"turn_id": "turn-1"}))
	if got := f.m.comp.Value(); got != "explain calc.py" {
		t.Fatalf("draft after the cancel = %q", got)
	}
	// The daemon drops the prompt (session.rewound, reason
	// cancelled_before_output): it leaves the transcript, as in CC.
	if !strings.Contains(f.screen(), "explain calc.py\n") && !strings.Contains(f.screen(), "❯ explain calc.py") {
		t.Fatalf("prompt not shown before the drop:\n%s", f.screen())
	}
	f.emit(f.ev("session.rewound", map[string]any{"rewind_id": "rwd-1", "to_turn_id": "turn-1", "position": "before",
		"mode": "conversation", "boundary_seq": 0, "items_hidden": 1, "by": "sxh-daemon", "reason": "cancelled_before_output"}))
	if f.m.s.Item("it-1") != nil || len(f.m.s.Items()) != 0 {
		t.Fatalf("the dropped prompt is still in the mirror: %d items", len(f.m.s.Items()))
	}
	if n := strings.Count(f.screen(), "explain calc.py"); n != 1 { // the composer only
		t.Fatalf("prompt shown %d times after the drop:\n%s", n, f.screen())
	}

	f = newFixture(t, daemonlink.RoleApprover)
	runningTurn(f) // has a tool call and a result
	f.key("esc")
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
	f.mustContain("Working directory: ~/src/calc/sub")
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
	if got := f.m.comp.Value(); got != "keep this draft" || !strings.Contains(f.screen(), "❯ keep this draft") {
		t.Fatalf("draft after a dialog and transcript mode: %q\n%s", got, f.screen())
	}
}

// Owner decision 2026-12-03: Claude Code's plan-result wording with
// "the plan" for "Claude's plan".
func TestPlanCallTextWording(t *testing.T) {
	ans := func(st string, answer string) *state.Interaction {
		return &state.Interaction{State: st, Answer: json.RawMessage(answer)}
	}
	for _, c := range []struct {
		in   *state.Interaction
		want string
	}{
		{nil, "Exited plan mode"},
		{ans(state.InteractionAnswered, `{"approved":true}`), "Approved the plan"},
		{ans(state.InteractionAnswered, `{"approved":false}`), "Rejected the plan:"},
		{ans(state.InteractionCancelled, ``), "Interrupted · no decision saved on the plan:"},
		{ans(state.InteractionExpired, ``), "Interrupted · no decision saved on the plan:"},
	} {
		if got, _ := planCallText(c.in); got != c.want {
			t.Errorf("%+v: %q, want %q", c.in, got, c.want)
		}
	}
}

// LAUNCH-17: the header names the model with its effort, follows an
// effort change, and leaves the effort out for a model without one.
func TestHeaderShowsEffort(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		scriptModels(l)
		l.Snap.Session.Config = nil
	}, "model_switch")
	f.mustContain("gpt-6-luna with high effort · gateway")
	f.emit(f.ev("session.config_changed", map[string]any{"changed": map[string]any{"effort": "xhigh"}, "by": "cli"}))
	if f.m.o.Header.Model != "gpt-6-luna with xhigh effort" {
		t.Fatalf("after /effort xhigh: %q", f.m.o.Header.Model)
	}
	f.emit(f.ev("session.config_changed", map[string]any{"changed": map[string]any{"provider": "fake", "model": "fake"}, "by": "cli"}))
	if f.m.o.Header.Model != "fake" {
		t.Fatalf("a model without effort: %q", f.m.o.Header.Model)
	}
}

// KEY-09: Claude Code's context names resolve to sxh contexts once every
// dialog package registered its own (Settings is the /config dialog,
// Footer the footer focus); the chord timeout is CC's 3 s.
func TestKeybindingContextNamesAndChordTimeout(t *testing.T) {
	k := keymap.Default()
	for _, name := range []string{"Settings", "Footer", "ModelPicker", "EffortSlider", "ThemePicker", "Help", "MessageSelector", "Chat", "Confirmation"} {
		if diags := k.ApplyJSON([]byte(`{"bindings": [{"context": "` + name + `", "bindings": {"alt+j": "select:next"}}]}`)); len(diags) != 0 {
			t.Errorf("%s: %v", name, diags)
		}
	}
	if keymap.ChordTimeout != 3*time.Second {
		t.Errorf("chord timeout %v, want CC's 3s", keymap.ChordTimeout)
	}
}

// KEY-13 at app level: Tab and Shift+Tab switch tabs (help); PgUp under
// a short permission prompt still scrolls the transcript.
func TestDialogTabKeysAndPagingFallback(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	f.key("f1")
	if !strings.Contains(f.screen(), "General") {
		t.Fatalf("help not open:\n%s", f.screen())
	}
	helpBefore := f.screen()
	f.key("tab")
	after := f.screen()
	if helpBefore == after {
		t.Fatalf("Tab did not switch the help tab:\n%s", after)
	}
	f.key("shift+tab")
	if f.screen() != helpBefore {
		t.Fatalf("Shift+Tab did not go back:\n%s", f.screen())
	}

	// A permission prompt's four options fit in a page: PgUp scrolls the
	// transcript behind it instead of doing nothing.
	g := newFixture(t, daemonlink.RoleApprover)
	g.send(tea.WindowSizeMsg{Width: 80, Height: 40})
	runningTurn(g)
	for i := 0; i < 40; i++ {
		a := g.ev("message.created", map[string]any{"item_id": fmt.Sprint("a", i), "turn_id": "turn-1", "type": state.ItemAssistant})
		a.Item = item(fmt.Sprint("a", i), "turn-1", state.ItemAssistant, int64(10+i), map[string]any{"text": fmt.Sprint("reply line ", i)})
		g.emit(a)
	}
	raisePrompt(g)
	before := g.screen()
	g.key("pgup")
	if g.screen() == before {
		t.Fatalf("PgUp under the permission prompt did not scroll:\n%s", before)
	}
	if !strings.Contains(g.screen(), "Do you want to proceed?") {
		t.Fatalf("the prompt closed:\n%s", g.screen())
	}
}

// KEY-08: Ctrl+N on the last row reaches the footer like Down; `f` on a
// running background agent row opens it and calls agent.foreground, the
// focus staying in the panel; `f` on a foreground child only opens it.
func TestFooterCtrlNAndForegroundKey(t *testing.T) {
	f := tui5Fixture(t, append(append([]string(nil), tui5Features...), "agent_foreground")...)
	r := agentsRouter()
	r["agent.foreground"] = okv(map[string]any{"session_id": "ses-c1", "moved": true, "background": false, "status": "running"})
	f.route(r)
	f.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	subagents(f)
	f.link.AttachFn = func(id string, role daemonlink.Role) (state.Snapshot, error) {
		if id == "ses-1" {
			return f.link.Snap, nil
		}
		return childSnapshot(id), nil
	}
	f.typeText("draft")
	f.key("ctrl+n")
	if fc := f.m.focus(); fc == nil || fc.Pill != hub.PillAgents || fc.Row != 1 {
		t.Fatalf("ctrl+n focus = %+v", fc)
	}
	f.key("f")
	if p := f.lastCall("agent.foreground"); p["session_id"] != "ses-c1" {
		t.Fatalf("agent.foreground %+v", p)
	}
	if f.m.viewing() != "ses-c1" || f.m.focus() == nil {
		t.Fatalf("viewing %q focus %+v", f.m.viewing(), f.m.focus())
	}
	n := len(f.link.CallsTo("agent.foreground"))
	f.key("down")
	f.key("f") // ses-c2 runs in the foreground: opened, no call
	if got := len(f.link.CallsTo("agent.foreground")); got != n {
		t.Fatalf("foreground child called agent.foreground (%d calls)", got)
	}
	if f.m.viewing() != "ses-c2" {
		t.Fatalf("viewing %q", f.m.viewing())
	}
}

// CMD-40: /sandbox shows sandbox.status in CC's tabs, read-only in CC's
// managed form; the slash menu describes the live state; a sandbox that
// cannot start shows the Dependencies tab alone.
func TestSandboxCommand(t *testing.T) {
	status := map[string]any{
		"platform": "linux", "backend": "bwrap", "available": true, "tested": true,
		"dependencies": []map[string]any{
			{"name": "bwrap", "found": true, "required": true, "version": "0.9.0"},
			{"name": "socat", "found": false, "required": false, "install": "apt install socat"},
		},
		"errors": []string{}, "warnings": []string{"no seccomp filter on this architecture"},
		"enabled": true, "active": true, "auto_allow": true, "allow_unsandboxed_commands": true,
		"excluded_commands": []string{"docker *"},
		"network":           map[string]any{"mode": "proxy", "allowed_domains": []string{"github.com", "*.npmjs.org"}, "denied_domains": []string{}, "blocked": []map[string]any{{"host": "evil.example", "port": 443, "count": 2}}},
		"filesystem":        map[string]any{"allow_write": []string{"/tmp/cache"}, "protected": []string{".git/hooks"}, "hidden": []string{"/home/u/.local/share/sxh"}},
		"session_id":        "ses-1", "writable_dirs": []string{"/home/u/src/calc"},
	}
	link := newScriptLink("sandbox")
	link.on("sandbox.status", func(map[string]any) (any, error) { return status, nil })
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.send(tea.WindowSizeMsg{Width: 100, Height: 40})
	f.typeText("/sandb")
	f.mustContain("/sandbox", "✔ sandbox enabled (auto-allow), fallback allowed (⏎ to configure)")
	f.m.comp.SetValue("")
	f.command("/sandbox")
	f.mustContain("Mode", "Dependencies", "Overrides", "Config", "Current setting:", "Sandbox commands, with auto-allow", "sandbox.enabled, sandbox.auto_allow")
	f.key("tab")
	f.mustContain("bwrap", "✔ installed", "socat (optional)", "✘ not installed · apt install socat", "⚠ no seccomp filter")
	f.key("tab")
	f.mustContain("Allow unsandboxed fallback", "Strict sandbox mode:")
	f.key("tab")
	f.mustContain("Excluded commands:", "docker *", "Writes allowed:", "/home/u/src/calc, /tmp/cache", "Writes denied:", ".git/hooks",
		"Reads denied:", "Hosts allowed:", "github.com, *.npmjs.org", "Recently blocked:", "evil.example")
	f.key("esc")

	// Disabled, then unavailable: ◯ / ⚠ and the Dependencies tab alone.
	status["enabled"], status["active"] = false, false
	f.command("/sandbox")
	f.mustContain("No sandbox")
	f.key("left")
	f.mustContain("Sandbox is not enabled")
	f.key("esc")
	f.typeText("/sandb")
	f.mustContain("◯ sandbox disabled (⏎ to configure)")
	f.m.comp.SetValue("")
	status["available"], status["errors"] = false, []string{"bwrap is not installed"}
	f.command("/sandbox")
	f.mustContain("Dependencies", "✘ bwrap is not installed")
	if strings.Contains(f.screen(), "Overrides") {
		t.Fatalf("an unavailable sandbox shows more than Dependencies:\n%s", f.screen())
	}
}

// CMD-51: while a turn runs, immediate commands (/status, /tasks, /usage,
// /model, /effort, /context …) open at once; any other command waits,
// shown under the prompt, and runs when the turn ends.
func TestCommandsWaitForTurnEnd(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	f.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	runningTurn(f)
	for _, name := range []string{"status", "tasks", "usage", "model", "effort", "context", "interrupt", "steer"} {
		c, ok := commands.Lookup(name)
		if !ok || !c.Immediate {
			t.Errorf("/%s is not immediate", name)
		}
	}
	for _, name := range []string{"clear", "compact", "help", "config", "resume", "init", "diff"} {
		if c, ok := commands.Lookup(name); ok && c.Immediate {
			t.Errorf("/%s runs mid-turn; CC makes it wait", name)
		}
	}
	f.command("/status")
	f.mustContain("Session ID:")
	f.key("esc")
	f.command("/help")
	if f.topID() == "help" {
		t.Fatal("/help opened mid-turn")
	}
	f.mustContain("/help", "⎿  Queued")
	completeTurn(f, "turn-1")
	f.advance(100 * time.Millisecond)
	if f.topID() != "help" {
		t.Fatalf("/help did not run at the turn end (top %q):\n%s", f.topID(), f.screen())
	}
	if strings.Contains(f.screen(), "⎿  Queued") {
		t.Fatal("the waiting row stayed")
	}
}

// CMD-05: the Provider row is followed by the provider's base URL when
// model.list reports it (providers[].base_url).
func TestStatusShowsProviderBaseURL(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		scriptModels(l)
		l.Respond("model.list", map[string]any{
			"default":   map[string]any{"provider": "gateway", "model": "gpt-6-luna"},
			"models":    []map[string]any{{"provider": "gateway", "model": "gpt-6-luna", "default": true}},
			"providers": []map[string]any{{"name": "openai", "base_url": "https://api.openai.com/v1"}, {"name": "gateway", "base_url": "http://localhost:4000/v1"}},
			"session":   map[string]any{"provider": "gateway", "model": "gpt-6-luna"},
		})
	}, "model_switch")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 50})
	f.command("/status")
	f.mustContain("Provider:", "gateway", "Base URL:", "http://localhost:4000/v1")
	if strings.Contains(f.screen(), "api.openai.com") {
		t.Fatalf("another provider's URL:\n%s", f.screen())
	}
	scr := f.screen()
	if strings.Index(scr, "Provider:") > strings.Index(scr, "Base URL:") || strings.Index(scr, "Base URL:") > strings.Index(scr, "Model:") {
		t.Fatalf("rows out of order:\n%s", scr)
	}
}

// CMD-06: Enter saves the pick as the user's default for new sessions
// (settings.update user "model" and "effortLevel"); `s` uses it for this
// session only; a model of another provider than the daemon default can
// only be used for this session (Enter says so).
func TestModelPickerSavesUserDefault(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("model.list", map[string]any{
			"default": map[string]any{"provider": "gateway", "model": "gpt-6-luna"},
			"models": []map[string]any{
				{"provider": "gateway", "model": "gpt-6-luna", "supports_effort": true, "default": true},
				{"provider": "gateway", "model": "gpt-6-mini", "supports_effort": true},
				{"provider": "anthropic", "model": "claude-opus-5-5", "supports_effort": true},
			},
			"effort_levels": []string{"low", "medium", "high"},
			"session":       map[string]any{"provider": "gateway", "model": "gpt-6-luna", "effort": "high"},
		})
		l.Respond("settings.update", map[string]any{"changed": true})
	}, "model_switch", "turn_effort", "settings")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/model")
	f.mustContain("Your pick is the default for new sessions. For other models, use --model.", "s to use this session only · Enter to save · Esc to cancel")
	if strings.Contains(f.screen(), "mid-conversation") {
		t.Fatal("cache warning on an empty session or the current model")
	}
	f.key("down") // gpt-6-mini
	f.key("left") // high -> medium
	f.key("enter")
	ch := configureChanges(t, f.link)
	if ch["model"] != "gpt-6-mini" || ch["effort"] != "medium" {
		t.Fatalf("configure %v", ch)
	}
	ups := f.link.CallsTo("settings.update")
	if len(ups) != 2 {
		t.Fatalf("settings.update calls %+v", ups)
	}
	p0, _ := ups[0].Args[0].(map[string]any)
	p1, _ := ups[1].Args[0].(map[string]any)
	if p0["scope"] != "user" || p0["key"] != "model" || p0["value"] != "gpt-6-mini" || p1["key"] != "effortLevel" || p1["value"] != "medium" {
		t.Fatalf("settings.update %v / %v", p0, p1)
	}
	if !strings.Contains(f.toast(), "Set model to gpt-6-mini with medium effort and saved as your default for new sessions") {
		t.Fatalf("toast %q", f.toast())
	}

	// s: this session only, nothing saved. With a conversation, another
	// model warns about the prompt cache.
	user := f.ev("message.created", map[string]any{"item_id": "u1", "turn_id": "t1", "type": state.ItemUser})
	user.Item = item("u1", "t1", state.ItemUser, 1, map[string]any{"text": "hello"})
	f.emit(user)
	f.command("/model")
	f.key("down") // gpt-6-mini (the fake daemon still reports gpt-6-luna)
	f.mustContain("Switching models mid-conversation re-sends the whole conversation to gpt-6-mini")
	f.key("s")
	if n := len(f.link.CallsTo("settings.update")); n != 2 {
		t.Fatalf("s saved the default (%d updates)", n)
	}
	if !strings.Contains(f.toast(), "for this session only") {
		t.Fatalf("toast %q", f.toast())
	}

	// Another provider: Enter uses it for this session only.
	f.command("/model")
	for i := 0; i < 3 && !strings.Contains(f.screen(), "❯ 3. claude-opus-5-5"); i++ {
		f.key("down")
	}
	f.mustContain("Enter to use this session only · Esc to cancel")
	f.key("enter")
	if n := len(f.link.CallsTo("settings.update")); n != 2 {
		t.Fatalf("another provider was saved (%d updates)", n)
	}
	if ch := configureChanges(t, f.link); ch["provider"] != "anthropic" {
		t.Fatalf("configure %v", ch)
	}
}

// CMD-19: /rename without a name asks the model for one (Claude Code's
// kebab-case prompt over session.side_query) and renames the session;
// with no conversation yet it says so, as CC does.
func TestRenameGeneratesAName(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("session.side_query", map[string]any{"query_id": "q", "answer": "```json\n{\"name\": \"Fix Login Bug\"}\n```"})
		l.Respond("session.update", map[string]any{"session_id": "ses-1", "name": "fix-login-bug"})
	}, "session_rename", "side_query")
	f.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	f.command("/rename")
	if !strings.Contains(f.toastText(), "Couldn't generate a name: no conversation yet. Usage: /rename <name>") || len(f.link.CallsTo("session.side_query")) != 0 {
		t.Fatalf("empty session: toast %q", f.toastText())
	}
	user := f.ev("message.created", map[string]any{"item_id": "u1", "turn_id": "t1", "type": state.ItemUser})
	user.Item = item("u1", "t1", state.ItemUser, 1, map[string]any{"text": "the login form rejects valid passwords"})
	f.emit(user)
	f.command("/rename")
	q := f.link.CallsTo("session.side_query")
	if len(q) != 1 {
		t.Fatalf("side_query calls %d", len(q))
	}
	if p, _ := q[0].Args[0].(map[string]any); !strings.Contains(fmt.Sprint(p["question"]), "kebab-case name (2-4 words)") {
		t.Fatalf("question %v", p)
	}
	var p struct {
		Name string `json:"name"`
	}
	lastParams(t, f.link, "session.update", &p)
	if p.Name != "fix-login-bug" {
		t.Fatalf("renamed to %q", p.Name)
	}
	f.mustContain("Session renamed to: fix-login-bug")
	for in, want := range map[string]string{`{"name":"add-auth-feature"}`: "add-auth-feature", "no json": "", `{"name": "  Debug: Test Failures!! "}`: "debug-test-failures"} {
		if got := parseGeneratedName(in); got != want {
			t.Errorf("parse %q = %q, want %q", in, got, want)
		}
	}
}

// CMD-53: --disable-slash-commands leaves custom commands and skills out
// of the / menu; built-in commands stay.
func TestDisableSlashCommands(t *testing.T) {
	link := newScriptLink("commands")
	link.on("commands.list", func(map[string]any) (any, error) {
		return map[string]any{"commands": []map[string]any{{"name": "deploy", "description": "Deploy the app", "source": "project", "kind": "command"}}}, nil
	})
	f := newFixtureWith(t, fixtureOpts{link: link, opts: func(o *Options) { o.DisableSlashCommands = true }})
	f.typeText("/dep")
	if strings.Contains(f.screen(), "/deploy") || len(link.CallsTo("commands.list")) != 0 {
		t.Fatalf("custom command listed:\n%s", f.screen())
	}
	f.m.comp.SetValue("")
	f.typeText("/hel")
	f.mustContain("/help")
}
