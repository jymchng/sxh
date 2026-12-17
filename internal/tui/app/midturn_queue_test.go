package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// Mid-turn queue parity with Claude Code 2.1.336
// (docs/cc-parity/midturn-queue.md).

var probeRuns []string

func init() {
	commands.Register(&commands.Command{
		Name: "midturn-probe", Hidden: true, Description: "test: a command that is not immediate",
		Run: func(_ commands.Host, args string) tea.Cmd { probeRuns = append(probeRuns, args); return nil },
	})
	// A command that answers later, as one that calls the daemon first.
	commands.Register(&commands.Command{
		Name: "midturn-async", Hidden: true, Description: "test: a command that finishes after a daemon call",
		Run: func(_ commands.Host, args string) tea.Cmd {
			return func() tea.Msg {
				return callMsg{then: func(*Model) tea.Cmd { probeRuns = append(probeRuns, "async:"+args); return nil }}
			}
		},
	})
}

// midTurnFixture: one running turn, nothing queued.
func midTurnFixture(t *testing.T) (*fixture, *scriptLink) {
	t.Helper()
	probeRuns = nil
	link := newScriptLink("turn_queue", "queue_mid_turn", "turn_send_now", "turn_steer", "goals", "user_shell")
	link.on("turn.queue.remove", ok(nil))
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.turnStarted("t1", "work")
	return f, link
}

func endTurn(f *fixture, id string) {
	f.emit(f.ev("turn.completed", map[string]any{"turn_id": id, "status": state.TurnCompleted}))
}

// CMD-MT-01: a command that is not immediate, typed while a turn runs,
// is queued (`❯ /name args` with the Queued row) and runs when the turn
// has ended; it is never sent to the daemon as a prompt.
func TestMidTurnCommandIsQueuedUntilTurnEnd(t *testing.T) {
	f, link := midTurnFixture(t)
	f.typeText("/midturn-probe some args")
	f.key("enter")
	if len(probeRuns) != 0 {
		t.Fatalf("ran mid-turn: %v", probeRuns)
	}
	if n := len(link.CallsTo("turn.submit")); n != 0 {
		t.Fatalf("sent as a prompt: %d submits", n)
	}
	scr := f.screen()
	if !strings.Contains(scr, f.m.g.Prompt+" /midturn-probe some args") || !strings.Contains(scr, "Queued") {
		t.Fatalf("queued command not shown:\n%s", scr)
	}
	if f.m.comp.Placeholder() != queuedPlaceholder {
		t.Fatalf("placeholder %q", f.m.comp.Placeholder())
	}
	endTurn(f, "t1")
	if strings.Join(probeRuns, "|") != "some args" {
		t.Fatalf("after the turn: runs %v", probeRuns)
	}
	if scr := f.screen(); strings.Contains(scr, "Queued") {
		t.Fatalf("queue view after the run:\n%s", scr)
	}
}

// CMD-MT-01: an immediate command (Claude Code `immediate: true`, here
// /goal) runs at once while a turn runs.
func TestMidTurnImmediateCommandRunsAtOnce(t *testing.T) {
	f, link := midTurnFixture(t)
	link.on("session.goal.set", ok(map[string]any{"condition": "tests pass"}))
	f.typeText("/goal tests pass")
	f.key("enter")
	if calls := link.callsTo("session.goal.set"); len(calls) != 1 || calls[0].params["condition"] != "tests pass" {
		t.Fatalf("session.goal.set = %+v", calls)
	}
	if len(f.m.queue) != 0 {
		t.Fatalf("queued: %+v", f.m.queue)
	}
	// Claude Code's fullscreen renderer runs /config at once with or
	// without arguments, /help only without.
	if c, _ := commands.Lookup("config"); !runsMidTurn(c, "") || !runsMidTurn(c, "theme=dark") {
		t.Fatal("config: immediate")
	}
	if c, _ := commands.Lookup("help"); !runsMidTurn(c, "") || runsMidTurn(c, "model") {
		t.Fatal("help: immediate without arguments only")
	}
	for _, name := range []string{"model", "status", "btw", "tasks", "interrupt", "unqueue", "steer", "help", "theme", "add-dir", "fast"} {
		if c, ok := commands.Lookup(name); ok && !runsMidTurn(c, "") {
			t.Fatalf("/%s must run mid-turn", name)
		}
	}
	for _, name := range []string{"clear", "compact", "context", "init", "plan", "resume", "rewind", "memory"} {
		if c, ok := commands.Lookup(name); ok && runsMidTurn(c, "") {
			t.Fatalf("/%s must wait for the turn's end", name)
		}
	}
}

// CMD-MT-02: `!` input typed while a turn runs is queued (`! command`)
// and runs when the turn has ended.
func TestMidTurnShellInputIsQueued(t *testing.T) {
	f, link := midTurnFixture(t)
	link.on("session.shell", ok(map[string]any{"shell_id": "sh1", "exit_code": 0, "stdout": "bang"}))
	f.typeText("!")
	f.typeText("echo bang")
	f.key("enter")
	if n := len(link.callsTo("session.shell")); n != 0 {
		t.Fatalf("ran mid-turn: %d", n)
	}
	if scr := f.screen(); !strings.Contains(scr, "! echo bang") || !strings.Contains(scr, "Queued") {
		t.Fatalf("queued shell not shown:\n%s", scr)
	}
	endTurn(f, "t1")
	if calls := link.callsTo("session.shell"); len(calls) != 1 || calls[0].params["command"] != "echo bang" {
		t.Fatalf("session.shell after the turn = %+v", calls)
	}
}

// COMP-30: send now sends the queued prompts, never a queued command:
// it stays queued for the turn's end.
func TestSendNowLeavesQueuedCommands(t *testing.T) {
	f, link := midTurnFixture(t)
	link.on("turn.send_now", ok(map[string]any{"outcome": "delivering"}))
	f.typeText("/midturn-probe x")
	f.key("enter")
	f.typeText("and this")
	f.key("ctrl+x")
	f.key("ctrl+s")
	subs := link.CallsTo("turn.submit")
	if len(subs) != 1 || subs[0].Args[1] != "and this" {
		t.Fatalf("turn.submit = %+v", subs)
	}
	if len(f.m.queue) != 1 || f.m.queue[0].kind != inputCommand {
		t.Fatalf("local queue = %+v", f.m.queue)
	}
}

// COMP-28 (Claude Code 2.1.336): every queued prompt is drawn like a sent
// one, with its own pointer, a blank row between them, and the Queued
// row under the last. The glyph and the text are in the inactive grey
// (the subtle colour, 248 in the dark theme), not faint (knowledge 14
// "Queued view", capture footer-parity/claude-code/auto-turn-queued.ansi).
func TestQueueViewDrawsEachPrompt(t *testing.T) {
	f, _ := queueFixture(t)
	rows := f.m.queueRows(80)
	plain := make([]string, len(rows))
	for i, r := range rows {
		plain[i] = strings.TrimRight(ansi.Strip(r), " ")
	}
	want := []string{f.m.g.Prompt + " fix a", "", f.m.g.Prompt + " fix b"}
	if len(plain) < 4 || strings.Join(plain[:3], "\n") != strings.Join(want, "\n") || !strings.Contains(plain[3], "Queued") {
		t.Fatalf("queue rows:\n%s", strings.Join(plain, "\n"))
	}
	if strings.Contains(rows[0], "\x1b[2m") {
		t.Fatalf("queued prompt dimmed: %q", rows[0])
	}
	sent := transcript.UserPrompt("fix a", 80, f.m.trOptions(), transcript.UserPromptStyle{Glyph: true})[0]
	grey := transcript.UserPrompt("fix a", 80, f.m.trOptions(), transcript.UserPromptStyle{Glyph: true, Dim: true, MaxLines: 2})[0]
	if rows[0] != grey || (!f.m.th.NoColor && rows[0] == sent) {
		t.Fatalf("queued prompt not in the inactive colour: %q (sent %q)", rows[0], sent)
	}
}

// /goal typed mid-turn: the goal's first prompt waits in the queue view as
// `❯ Goal set: <condition>` and, once the running turn took it, shows
// there in the transcript (Claude Code 2.1.336, observed).
func TestGoalSetMidTurnRows(t *testing.T) {
	f, _ := midTurnFixture(t)
	q := f.ev("turn.queued", map[string]any{"turn_id": "g1"})
	q.Turn = &state.Turn{ID: "g1", SessionID: "ses-1", Status: state.TurnQueued, CreatedAt: f.clock.Now(),
		Input:    "Work toward this goal and stop when it is met: two is printed\n(The goal was set with /goal.)",
		Metadata: map[string]string{"source": "system", "trigger": "goal_start"}}
	f.emit(q)
	if scr := f.screen(); !strings.Contains(scr, f.m.g.Prompt+" Goal set: two is printed") || !strings.Contains(scr, "Queued") {
		t.Fatalf("queued goal prompt not shown:\n%s", scr)
	}
	if f.m.queuedCount() != 0 {
		t.Fatal("the goal prompt is not the user's to edit")
	}
	user := f.ev("message.created", map[string]any{"item_id": "it-g1", "turn_id": "t1", "type": state.ItemUser})
	user.Item = item("it-g1", "t1", state.ItemUser, 5, map[string]any{"text": q.Turn.Input, "delivered": "mid_turn",
		"queued_turn_id": "g1", "source": "system", "trigger": "goal_start"})
	f.emit(user, f.ev("turn.cancelled", map[string]any{"turn_id": "g1", "status": state.TurnCancelled, "error": "delivered_mid_turn"}))
	scr := f.screen()
	if !strings.Contains(scr, f.m.g.Prompt+" Goal set: two is printed") || strings.Contains(scr, "Queued") ||
		strings.Contains(scr, "/goal two") || strings.Contains(scr, "Work toward") {
		t.Fatalf("delivered goal prompt:\n%s", scr)
	}
}

// COMP-30: a turn send now cut (turn.cancelled {interrupted_by:
// "send_now"}) shows no "Interrupted · What should … do instead?" row: a
// cut response has no row, a cut tool call `⎿  Interrupted` alone.
func TestSendNowCutRows(t *testing.T) {
	f, _ := midTurnFixture(t)
	u1 := f.ev("message.created", map[string]any{"item_id": "u1", "turn_id": "t1", "type": state.ItemUser})
	u1.Item = item("u1", "t1", state.ItemUser, 3, map[string]any{"text": "write a story"})
	f.emit(u1)
	f.emit(f.ev("turn.cancelled", map[string]any{"turn_id": "t1", "status": state.TurnCancelled, "error": "cancelled", "interrupted_by": "send_now"}))
	if scr := f.screen(); strings.Contains(scr, "Interrupted") {
		t.Fatalf("cut response:\n%s", scr)
	}
	if tr := f.m.s.Turn("t1"); tr == nil || !tr.CutBySendNow() {
		t.Fatalf("turn not marked: %+v", tr)
	}

	f.turnStarted("t2", "run it")
	call := f.ev("message.created", map[string]any{"item_id": "c-it", "turn_id": "t2", "type": state.ItemToolCall})
	call.Item = item("c-it", "t2", state.ItemToolCall, 9, map[string]any{"call_id": "c9", "name": "Bash", "arguments": map[string]any{"command": "sleep 9"}})
	f.emit(call, f.ev("turn.cancelled", map[string]any{"turn_id": "t2", "status": state.TurnCancelled, "error": "cancelled", "interrupted_by": "send_now"}))
	scr := f.screen()
	if !strings.Contains(scr, "Interrupted") || strings.Contains(scr, "do instead") {
		t.Fatalf("cut tool call:\n%s", scr)
	}

	// An ordinary interrupt keeps the question.
	f.turnStarted("t3", "again")
	u := f.ev("message.created", map[string]any{"item_id": "u3", "turn_id": "t3", "type": state.ItemUser})
	u.Item = item("u3", "t3", state.ItemUser, 10, map[string]any{"text": "again"})
	f.emit(u)
	f.emit(f.ev("turn.cancelled", map[string]any{"turn_id": "t3", "status": state.TurnCancelled, "error": "cancelled"}))
	if scr := f.screen(); !strings.Contains(scr, "What should sxh do instead?") {
		t.Fatalf("plain interrupt:\n%s", scr)
	}
}

// Entries queued one after the other run one after the other once the
// turn has ended, each after the one before it (no turn change needed).
func TestMidTurnQueuedCommandsRunInOrder(t *testing.T) {
	f, _ := midTurnFixture(t)
	for _, a := range []string{"one", "two", "three"} {
		f.typeText("/midturn-probe " + a)
		f.key("enter")
	}
	endTurn(f, "t1")
	f.send(toastMsg{}) // any later message
	if got := strings.Join(probeRuns, ","); got != "one,two,three" {
		t.Fatalf("runs %q", got)
	}
	if len(f.m.queue) != 0 {
		t.Fatalf("left queued: %+v", f.m.queue)
	}
}

// COMP-31: Ctrl+X Enter (Claude Code chat:queueSubmit) queues the draft
// while a turn runs without interrupting it: a prompt goes to the
// daemon's queue (turn.submit with queue), so the running turn takes it
// at its next tool round; a command that is not immediate waits for the
// turn's end as with Enter.
func TestQueueSubmitMidTurn(t *testing.T) {
	f, link := midTurnFixture(t)
	f.typeText("later please")
	f.key("ctrl+x")
	f.key("enter")
	subs := link.CallsTo("turn.submit")
	if len(subs) != 1 || subs[0].Args[1] != "later please" || !subs[0].Args[2].(daemonlink.SubmitOptions).Queue {
		t.Fatalf("turn.submit = %+v", subs)
	}
	if n := len(link.callsTo("turn.cancel")) + len(link.callsTo("turn.send_now")); n != 0 {
		t.Fatalf("interrupted or sent now: %d calls", n)
	}
	f.typeText("/midturn-probe x")
	f.key("ctrl+x")
	f.key("enter")
	if len(probeRuns) != 0 || len(f.m.queue) != 1 || f.m.queue[0].kind != inputCommand {
		t.Fatalf("command: runs %v, queue %+v", probeRuns, f.m.queue)
	}
}

// Queued commands run one after the other (Claude Code's queue
// processor): an entry waits for the daemon calls of the command before
// it, even when other messages arrive meanwhile.
func TestQueuedCommandWaitsForAsyncCommand(t *testing.T) {
	f, _ := midTurnFixture(t)
	f.typeText("/midturn-async a")
	f.key("enter")
	f.typeText("/midturn-probe b")
	f.key("enter")
	_, pending := f.m.Update(daemonlink.EventsMsg{SessionID: "ses-1", Events: []state.Event{
		f.ev("turn.completed", map[string]any{"turn_id": "t1", "status": state.TurnCompleted})}})
	_, _ = f.m.Update(toastMsg{}) // an unrelated message before the answer
	if len(probeRuns) != 0 {
		t.Fatalf("ran before the first command finished: %v", probeRuns)
	}
	f.run(pending, 0)
	f.send(toastMsg{})
	if got := strings.Join(probeRuns, ","); got != "async:a,b" {
		t.Fatalf("runs %q", got)
	}
}

// sxhOnlyImmediate are sxh's own commands that Claude Code has no
// counterpart for; owner decision (2026-12-04): they keep running at
// once while a turn runs (docs/cc-parity/midturn-queue.md §4).
var sxhOnlyImmediate = []string{"steer", "msg", "approvals", "interrupt", "unqueue", "stop-agents", "agents", "todos", "hub", "back", "profile"}

// CMD-51 (owner decision): every sxh-only command runs at once during a
// running turn: typed and submitted, it never enters the queue.
func TestSxhOnlyCommandsRunMidTurn(t *testing.T) {
	for _, name := range sxhOnlyImmediate {
		c, ok := commands.Lookup(name)
		if !ok {
			t.Fatalf("/%s is not registered", name)
		}
		if !runsMidTurn(c, "") || !runsMidTurn(c, "x") {
			t.Fatalf("/%s must run at once mid-turn", name)
		}
	}
	for _, name := range sxhOnlyImmediate {
		f, _ := midTurnFixture(t)
		f.typeText("/" + name)
		f.key("enter")
		if len(f.m.queue) != 0 {
			t.Fatalf("/%s was queued mid-turn: %+v", name, f.m.queue)
		}
		if scr := f.screen(); strings.Contains(scr, f.m.g.Prompt+" /"+name) && strings.Contains(scr, "Queued") {
			t.Fatalf("/%s drawn as queued:\n%s", name, scr)
		}
	}
}
