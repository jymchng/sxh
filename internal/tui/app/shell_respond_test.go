package app

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// User "!" commands as Claude Code 2.1.336 runs them
// (docs/cc-parity/midturn-queue.md §6).

func shellFixture(t *testing.T, reply string) (*fixture, *scriptLink) {
	t.Helper()
	link := newScriptLink("user_shell", "shell_respond", "turn_queue", "queue_mid_turn")
	link.on("session.shell", func(p map[string]any) (any, error) {
		if p["respond"] != true {
			t.Errorf("session.shell without respond: %v", p)
		}
		return map[string]any{"shell_id": "sh1", "item_id": "it-sh", "exit_code": 0, "stdout": "IDLE-c\n", "reply_turn_id": reply}, nil
	})
	link.on("session.shell_cancel", ok(nil))
	return newFixtureWith(t, fixtureOpts{link: link}), link
}

func shellItem(f *fixture, id, command, out string, exit int) {
	ev := f.ev("message.created", map[string]any{"item_id": id, "type": state.ItemUserShell})
	ev.Item = item(id, "", state.ItemUserShell, 5, map[string]any{"shell_id": "sh-" + id, "command": command, "stdout": out, "exit_code": exit})
	f.emit(ev)
}

// COMP-19: with shell_respond the model answers the command in a turn of
// its own, with no prompt row; input typed before that turn starts waits
// for it.
func TestShellRespondTurnHasNoPromptRow(t *testing.T) {
	f, link := shellFixture(t, "t-reply")
	f.typeText("!")
	f.typeText("echo IDLE-c")
	f.key("enter")
	if len(link.callsTo("session.shell")) != 1 {
		t.Fatal("session.shell not called")
	}
	if !f.m.shellHolding() {
		t.Fatal("the answering turn has not started: input must wait")
	}
	f.typeText("next prompt")
	f.key("enter")
	if n := len(link.CallsTo("turn.submit")); n != 0 || len(f.m.queue) != 1 {
		t.Fatalf("a prompt typed before the answer was sent: %d submits, queue %+v", n, f.m.queue)
	}
	shellItem(f, "it-sh", "echo IDLE-c", "IDLE-c\n", 0)
	f.turnStarted("t-reply", "! echo IDLE-c")
	f.emit(f.ev("assistant.message", map[string]any{"turn_id": "t-reply", "text": "That one printed IDLE-c."}))
	scr := f.screen()
	if strings.Contains(scr, f.m.g.Prompt+" ! echo IDLE-c") || strings.Count(scr, "! echo IDLE-c") != 1 {
		t.Fatalf("the answering turn drew a prompt row:\n%s", scr)
	}
	if f.m.shellHolding() || !f.m.shellPending() {
		t.Fatal("holding/pending while the answer runs")
	}
	endTurn(f, "t-reply")
	f.send(toastMsg{})
	if subs := link.CallsTo("turn.submit"); len(subs) != 1 || subs[0].Args[1] != "next prompt" {
		t.Fatalf("the waiting prompt after the answer: %+v", subs)
	}
}

// COMP-19: Esc while the command runs stops it (session.shell_cancel);
// nothing is recorded and the command goes back to the composer.
func TestShellEscCancelsAndRestores(t *testing.T) {
	f, link := shellFixture(t, "")
	st := feature[shellRuns](f.m, "shell")
	st.runs = append(st.runs, &shellRun{key: "k-1", command: "sleep 8; echo SLEPT", started: f.m.now})
	if !strings.Contains(f.screen(), "esc to interrupt") {
		t.Fatalf("no interrupt hint while the command runs:\n%s", f.screen())
	}
	f.key("esc")
	calls := link.callsTo("session.shell_cancel")
	if len(calls) != 1 || calls[0].params["idempotency_key"] != "k-1" {
		t.Fatalf("session.shell_cancel = %+v", calls)
	}
	f.send(shellDoneMsg{key: "k-1", res: shellResult{ShellID: "sh9", Interrupted: true}})
	if !f.m.comp.ShellMode() || f.m.comp.Value() != "sleep 8; echo SLEPT" {
		t.Fatalf("composer after Esc: shell=%v %q", f.m.comp.ShellMode(), f.m.comp.Value())
	}
	if scr := f.screen(); strings.Contains(scr, "SLEPT") && !strings.Contains(composerLine(f), "SLEPT") {
		t.Fatalf("rows left after Esc:\n%s", scr)
	}
}

// COMP-19: two "!" commands queued mid-turn run one after the other, each
// answered before the next starts (Claude Code's queue runs a bash entry
// alone, then its answer).
func TestQueuedShellCommandsWaitForTheirAnswers(t *testing.T) {
	link := newScriptLink("user_shell", "shell_respond", "turn_queue", "queue_mid_turn")
	n := 0
	link.on("session.shell", func(p map[string]any) (any, error) {
		n++
		id := []string{"", "t-r1", "t-r2"}[n]
		return map[string]any{"shell_id": "sh", "item_id": "it-" + id, "exit_code": 0, "stdout": "x\n", "reply_turn_id": id}, nil
	})
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.turnStarted("t1", "work")
	for _, c := range []string{"echo Q1", "echo Q2"} {
		f.typeText("!")
		f.typeText(c)
		f.key("enter")
	}
	if len(link.callsTo("session.shell")) != 0 || len(f.m.queue) != 2 {
		t.Fatalf("mid-turn ! must queue: %+v", f.m.queue)
	}
	endTurn(f, "t1")
	f.send(toastMsg{})
	if calls := link.callsTo("session.shell"); len(calls) != 1 || calls[0].params["command"] != "echo Q1" {
		t.Fatalf("first: %+v", calls)
	}
	shellItem(f, "it-t-r1", "echo Q1", "x\n", 0)
	f.send(toastMsg{})
	if len(link.callsTo("session.shell")) != 1 {
		t.Fatal("the second ! ran before the first was answered")
	}
	f.turnStarted("t-r1", "! echo Q1")
	endTurn(f, "t-r1")
	f.send(toastMsg{})
	if calls := link.callsTo("session.shell"); len(calls) != 2 || calls[1].params["command"] != "echo Q2" {
		t.Fatalf("second: %+v", calls)
	}
}

// COMP-19 rendering (Claude Code 2.1.336): `! cmd` on the bash band; a
// quiet success reads "(Bash completed with no output)"; a failed
// command's output is in the error colour and no exit code is shown.
func TestShellBlockRendering(t *testing.T) {
	f, _ := shellFixture(t, "")
	c := transcript.RenderCtx{S: f.m.s, W: 60, O: f.m.trOptions()}
	quiet := shellBlock(userShell{Command: "true"}, c, false)
	if len(quiet) != 2 || !strings.Contains(ansi.Strip(quiet[1]), "(Bash completed with no output)") {
		t.Fatalf("quiet success: %q", quiet)
	}
	if !strings.HasPrefix(ansi.Strip(quiet[0]), "! true") || len(ansi.Strip(quiet[0])) != 60 {
		t.Fatalf("header not on a full-width band: %q", ansi.Strip(quiet[0]))
	}
	failed := shellBlock(userShell{Command: "exit 3", Stdout: "OUT-1\nERR-1\n", ExitCode: 3}, c, false)
	plain := ansi.Strip(strings.Join(failed, "\n"))
	if strings.Contains(plain, "exit code") || !strings.Contains(plain, "⎿ \u00a0OUT-1") || !strings.Contains(plain, "ERR-1") {
		t.Fatalf("failed block: %q", plain)
	}
	if !strings.Contains(failed[1], "\x1b[") {
		t.Fatalf("failed output not coloured: %q", failed[1])
	}
	quietFail := ansi.Strip(strings.Join(shellBlock(userShell{Command: "false", ExitCode: 1}, c, false), "\n"))
	if !strings.Contains(quietFail, "(No output)") {
		t.Fatalf("quiet failure: %q", quietFail)
	}
}

// CONF-162: respondToBashCommands false: the command's output joins the
// context and no turn answers it (session.shell without respond).
func TestShellRespondFollowsRespondToBashCommands(t *testing.T) {
	link := newScriptLink("user_shell", "shell_respond")
	var params map[string]any
	link.on("session.shell", func(p map[string]any) (any, error) {
		params = p
		return map[string]any{"shell_id": "sh1", "item_id": "it-sh", "exit_code": 0, "stdout": "x\n"}, nil
	})
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.m.prefs = f.m.prefs.With(prefs.RespondToBash, false)
	f.typeText("!")
	f.typeText("echo x")
	f.key("enter")
	if params == nil {
		t.Fatal("session.shell not called")
	}
	if _, set := params["respond"]; set {
		t.Fatalf("respond sent with respondToBashCommands false: %v", params)
	}
}
