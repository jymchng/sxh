package app

import (
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// Ctrl+X Ctrl+S with slash commands and `!` input (Claude Code 2.1.341,
// live 2026-12-11; docs/cc-parity/knowledge/14-tui.md "Send now with
// slash commands"; captures/cc-2.1.341/sendnow-commands/).

// sendNowFixture: a running turn, a daemon with send_now_held and one
// skill and one custom command (skillLink).
func sendNowFixture(t *testing.T, features ...string) (*fixture, *scriptLink) {
	t.Helper()
	probeRuns = nil
	link := skillLink(t, append([]string{"turn_queue", "queue_mid_turn", "turn_send_now", "turn_steer", "user_shell", gateCommandInvocation}, features...)...)
	link.on("turn.queue.remove", ok(nil))
	link.on("turn.send_now", ok(map[string]any{"outcome": "delivering"}))
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.turnStarted("t1", "work")
	return f, link
}

func sendNowKey(f *fixture) {
	f.key("ctrl+x")
	f.key("ctrl+s")
}

// A queued command (typed, or queued with Enter first) is not sent to
// the model: it stays queued and send now pushes the turn to its end
// (turn.send_now {held: true}) so that it runs at once.
func TestSendNowTypedCommandPushesTurn(t *testing.T) {
	f, link := sendNowFixture(t, string(daemonlink.GateSendNowHeld))
	f.typeText("/midturn-probe x")
	sendNowKey(f)
	if n := len(link.CallsTo("turn.submit")); n != 0 {
		t.Fatalf("sent as a prompt: %d submits", n)
	}
	if len(f.m.queue) != 1 || f.m.queue[0].kind != inputCommand || f.m.queue[0].text != "/midturn-probe x" {
		t.Fatalf("local queue = %+v", f.m.queue)
	}
	calls := link.callsTo("turn.send_now")
	if len(calls) != 1 || calls[0].params["held"] != true || calls[0].params["interrupt"] != nil {
		t.Fatalf("turn.send_now = %+v", calls)
	}
	if len(probeRuns) != 0 {
		t.Fatalf("ran before the turn ended: %v", probeRuns)
	}
	endTurn(f, "t1")
	if len(probeRuns) != 1 || probeRuns[0] != "x" {
		t.Fatalf("after the turn: %v", probeRuns)
	}
}

func TestSendNowQueuedCommandPushesTurn(t *testing.T) {
	f, link := sendNowFixture(t, string(daemonlink.GateSendNowHeld))
	f.typeText("/midturn-probe y")
	f.key("enter")
	sendNowKey(f)
	calls := link.callsTo("turn.send_now")
	if len(calls) != 1 || calls[0].params["held"] != true || calls[0].params["interrupt"] != nil {
		t.Fatalf("turn.send_now = %+v", calls)
	}
	if len(f.m.queue) != 1 {
		t.Fatalf("local queue = %+v", f.m.queue)
	}
}

// A custom command or a skill sent now is delivered into the running
// turn: rendered, submitted as a command turn with delivery "mid_turn",
// then raised.
func TestSendNowCustomCommandIsDeliveredMidTurn(t *testing.T) {
	for _, queued := range []bool{false, true} {
		f, link := sendNowFixture(t, string(daemonlink.GateSendNowHeld))
		f.typeText("/x hello world")
		if queued {
			f.key("enter")
			if len(f.m.queue) != 1 {
				t.Fatalf("not queued: %+v", f.m.queue)
			}
		}
		sendNowKey(f)
		if len(f.m.queue) != 0 {
			t.Fatalf("queued=%v: local queue = %+v", queued, f.m.queue)
		}
		subs := link.CallsTo("turn.submit")
		if len(subs) != 1 || subs[0].Args[1] != "/x hello world" {
			t.Fatalf("queued=%v: turn.submit = %+v", queued, subs)
		}
		o := subs[0].Args[2].(daemonlink.SubmitOptions)
		if !o.Queue || o.Delivery != "mid_turn" || o.Command == nil || o.Command.Name != "x" || o.Command.Prompt != "Reply XMARK hello world\n" {
			t.Fatalf("queued=%v: submit options = %+v (command %+v)", queued, o, o.Command)
		}
		calls := link.callsTo("turn.send_now")
		if len(calls) != 1 || calls[0].params["held"] != nil || calls[0].params["interrupt"] != nil {
			t.Fatalf("queued=%v: turn.send_now = %+v", queued, calls)
		}
	}
}

// A skill sent now with another command queued: the skill is delivered,
// the other command stays held (its own send now carries held).
func TestSendNowSkillWithHeldCommand(t *testing.T) {
	f, link := sendNowFixture(t, string(daemonlink.GateSendNowHeld))
	f.typeText("/midturn-probe z")
	f.key("enter")
	f.typeText("/my-skill now")
	f.key("enter")
	sendNowKey(f)
	subs := link.CallsTo("turn.submit")
	if len(subs) != 1 || subs[0].Args[2].(daemonlink.SubmitOptions).Delivery != "mid_turn" {
		t.Fatalf("turn.submit = %+v", subs)
	}
	calls := link.callsTo("turn.send_now")
	if len(calls) != 1 || calls[0].params["held"] != true {
		t.Fatalf("turn.send_now = %+v", calls)
	}
	if len(f.m.queue) != 1 || f.m.queue[0].text != "/midturn-probe z" {
		t.Fatalf("local queue = %+v", f.m.queue)
	}
}

// An immediate command runs at once, and the queued prompts are then
// sent now (Claude Code: /color with a queued prompt).
func TestSendNowImmediateCommandSendsQueue(t *testing.T) {
	f, link := sendNowFixture(t, string(daemonlink.GateSendNowHeld), "goals")
	link.on("session.goal.set", ok(map[string]any{"condition": "done"}))
	f.turnQueued("q1", "queued words")
	f.typeText("/goal done")
	sendNowKey(f)
	if n := len(link.callsTo("session.goal.set")); n != 1 {
		t.Fatalf("session.goal.set calls = %d", n)
	}
	calls := link.callsTo("turn.send_now")
	if len(calls) != 1 || calls[0].params["held"] != nil || calls[0].params["interrupt"] != nil {
		t.Fatalf("turn.send_now = %+v", calls)
	}
	if len(f.m.queue) != 0 {
		t.Fatalf("local queue = %+v", f.m.queue)
	}
}

// An immediate command with nothing queued sends nothing now.
func TestSendNowImmediateCommandAlone(t *testing.T) {
	f, link := sendNowFixture(t, string(daemonlink.GateSendNowHeld), "goals")
	link.on("session.goal.set", ok(map[string]any{"condition": "done"}))
	f.typeText("/goal done")
	sendNowKey(f)
	if n := len(link.callsTo("turn.send_now")); n != 0 {
		t.Fatalf("turn.send_now calls = %d", n)
	}
}

// `!` input typed: queued as Enter queues it; nothing is sent now.
func TestSendNowTypedShellIsQueued(t *testing.T) {
	f, link := sendNowFixture(t, string(daemonlink.GateSendNowHeld))
	f.typeText("!")
	f.typeText("echo hi")
	sendNowKey(f)
	if len(f.m.queue) != 1 || f.m.queue[0].kind != inputShell || f.m.queue[0].text != "echo hi" {
		t.Fatalf("local queue = %+v", f.m.queue)
	}
	if n := len(link.callsTo("turn.send_now")); n != 0 {
		t.Fatalf("turn.send_now calls = %d", n)
	}
	if f.m.comp.Value() != "" {
		t.Fatalf("draft kept: %q", f.m.comp.Value())
	}
}

// Only `!` input queued: nothing can be raised, the turn is interrupted
// and the input runs next.
func TestSendNowQueuedShellInterrupts(t *testing.T) {
	f, link := sendNowFixture(t, string(daemonlink.GateSendNowHeld))
	f.typeText("!")
	f.typeText("echo hi")
	f.key("enter")
	sendNowKey(f)
	calls := link.callsTo("turn.send_now")
	if len(calls) != 1 || calls[0].params["interrupt"] != true || calls[0].params["held"] != true {
		t.Fatalf("turn.send_now = %+v", calls)
	}
	if len(f.m.queue) != 1 {
		t.Fatalf("local queue = %+v", f.m.queue)
	}
}

// `!` input queued before a prompt: Claude Code raises nothing behind
// it and interrupts; the draft waits behind the `!` input.
func TestSendNowShellBeforePromptInterrupts(t *testing.T) {
	f, link := sendNowFixture(t, string(daemonlink.GateSendNowHeld))
	f.typeText("!")
	f.typeText("echo hi")
	f.key("enter")
	f.typeText("then this")
	sendNowKey(f)
	calls := link.callsTo("turn.send_now")
	if len(calls) != 1 || calls[0].params["interrupt"] != true {
		t.Fatalf("turn.send_now = %+v", calls)
	}
	if n := len(link.CallsTo("turn.submit")); n != 0 {
		t.Fatalf("draft submitted: %d", n)
	}
	if len(f.m.queue) != 2 || f.m.queue[0].kind != inputShell || f.m.queue[1].kind != inputPrompt || f.m.queue[1].text != "then this" {
		t.Fatalf("local queue = %+v", f.m.queue)
	}
	// A prompt queued before the `!` input does not block it.
	f2, link2 := sendNowFixture(t, string(daemonlink.GateSendNowHeld))
	f2.turnQueued("q1", "earlier")
	f2.typeText("!")
	f2.typeText("echo hi")
	f2.key("enter")
	sendNowKey(f2)
	calls = link2.callsTo("turn.send_now")
	if len(calls) != 1 || calls[0].params["interrupt"] != nil {
		t.Fatalf("prompt before `!`: turn.send_now = %+v", calls)
	}
}

// A daemon without send_now_held: commands keep waiting for the turn's
// end and send now only sends prompts, as before.
func TestSendNowCommandsNeedFeature(t *testing.T) {
	f, link := sendNowFixture(t)
	f.typeText("/midturn-probe x")
	sendNowKey(f)
	if n := len(link.callsTo("turn.send_now")); n != 0 {
		t.Fatalf("turn.send_now calls = %d", n)
	}
	f.typeText("/x a")
	f.key("enter")
	sendNowKey(f)
	if n := len(link.CallsTo("turn.submit")); n != 0 {
		t.Fatalf("custom command sent: %d", n)
	}
	if len(f.m.queue) != 2 {
		t.Fatalf("local queue = %+v", f.m.queue)
	}
}
