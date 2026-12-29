package app

import (
	"encoding/json"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

func afkFixture(t *testing.T) *fixture {
	f := newFixture(t, daemonlink.RoleApprover)
	withCaps(f, tui3Features...)
	f.link.CallFn = func(method string, params, result any) error { return nil }
	f.m.o.ConfigDir = t.TempDir()
	return f
}

// twoQuestions raises a two-question interaction: its item, and with call
// the AskUserQuestion tool call that raised it.
func twoQuestions(f *fixture, id string, call bool) {
	payload := map[string]any{"questions": []map[string]any{
		{"question": "Which colour do you prefer?", "header": "Colour", "options": []map[string]any{
			{"label": "Red", "description": "Choose red."}, {"label": "Blue", "description": "Choose blue."}}},
		{"question": "Which size do you prefer?", "header": "Size", "options": []map[string]any{
			{"label": "Small", "description": "Choose small."}, {"label": "Large", "description": "Choose large."}}},
	}}
	if call {
		c := f.ev("message.created", map[string]any{"item_id": "call-" + id, "turn_id": "turn-1", "type": state.ItemToolCall})
		c.Item = item("call-"+id, "turn-1", state.ItemToolCall, 20, map[string]any{"call_id": "cq-" + id, "name": "AskUserQuestion", "arguments": payload})
		f.emit(c)
	}
	q := f.ev("message.created", map[string]any{"item_id": "q-" + id, "turn_id": "turn-1", "type": state.ItemQuestion})
	q.Item = item("q-"+id, "turn-1", state.ItemQuestion, 21, map[string]any{"interaction_id": id, "call_id": "cq-" + id, "kind": "question",
		"state": "PENDING", "questions": payload["questions"]})
	f.emit(q, f.ev("interaction.requested", map[string]any{"interaction_id": id, "session_id": "ses-1", "turn_id": "turn-1", "item_id": "q-" + id,
		"call_id": "cq-" + id, "kind": "question", "state": "PENDING", "payload": payload, "required_role": "controller"}))
}

// afkAnswered delivers the daemon's events of an answer marked
// afk_timeout_ms (and, with call, the tool result).
func afkAnswered(f *fixture, id string, answers map[string]any, call bool) {
	f.emit(f.ev("interaction.answered", map[string]any{"interaction_id": id, "kind": "question", "state": "ANSWERED", "answered_by": f.link.ClientID(),
		"answer": map[string]any{"answers": answers, "afk_timeout_ms": 60000}}))
	if call {
		r := f.ev("message.created", map[string]any{"item_id": "res-" + id, "turn_id": "turn-1", "type": state.ItemToolResult})
		r.Item = item("res-"+id, "turn-1", state.ItemToolResult, 22, map[string]any{"call_id": "cq-" + id,
			"output": map[string]any{"output": "No response after 60s \u2014 the user may be away from keyboard. Proceed using your best judgment based on the context so far; you can re-ask this question later if it's still relevant.", "is_error": false}})
		f.emit(r)
	}
}

func answerOf(t *testing.T, f *fixture, n int) string {
	t.Helper()
	b, _ := json.Marshal(rpcParams(t, f, "interaction.answer", n)["answer"])
	return string(b)
}

// TOOL-81: by default a question waits for ever, as in Claude Code; with
// askUserQuestionTimeout (set through /config, kept in the user settings) the pane
// counts down the last 20 s of idle time, any key starts it again, and
// when it runs out the pane answers with what was selected so far, marked
// afk_timeout_ms.
func TestQuestionAutoContinue(t *testing.T) {
	f := afkFixture(t)
	twoQuestions(f, "int-1", false)
	f.mustContain("Ask  Colour ")
	for i := 0; i < 12; i++ {
		f.advance(time.Minute)
	}
	if s := f.screen(); strings.Contains(s, "auto-continue") || len(f.link.CallsTo("interaction.answer")) != 0 {
		t.Fatalf("a question timed out without the setting:\n%s", s)
	}
	f.key("esc")
	f.emit(f.ev("interaction.cancelled", map[string]any{"interaction_id": "int-1", "kind": "question", "state": "CANCELLED", "cancelled_by": "tui"}))

	r, _ := findRow(SettingQuestionTimeout)
	if msg := f.m.checkEnum(r, "2m"); msg != "Question auto-continue timeout takes one of: never, 60s, 5m, 10m." {
		t.Fatalf("2m: %q", msg)
	}
	setQuestionTimeout(f, "60s")
	if got := f.m.setting(r); got.Label+"="+got.Shown() != "Question auto-continue timeout=60s" {
		t.Fatalf("/config row: %+v", got)
	}

	twoQuestions(f, "int-2", true)
	f.advance(39 * time.Second)
	if s := f.screen(); strings.Contains(s, "auto-continue") {
		t.Fatalf("countdown before the last 20 s:\n%s", s)
	}
	f.advance(time.Second)
	f.mustContain("auto-continue in 20s · any key to stay")
	f.advance(7 * time.Second)
	f.mustContain("auto-continue in 13s · any key to stay")
	f.key("2") // answers the first question; the idle time starts again
	if s := f.screen(); strings.Contains(s, "auto-continue") || !strings.Contains(s, "Colour ✔") {
		t.Fatalf("after a key:\n%s", s)
	}
	f.advance(59 * time.Second)
	f.mustContain("auto-continue in 1s · any key to stay")
	if n := len(f.link.CallsTo("interaction.answer")); n != 0 {
		t.Fatalf("answered %d times before the timeout", n)
	}
	f.advance(time.Second)
	if got, want := answerOf(t, f, 0), `{"afk_timeout_ms":60000,"answers":{"Which colour do you prefer?":"Blue"}}`; got != want {
		t.Fatalf("answer = %s\nwant     %s", got, want)
	}
	f.advance(5 * time.Minute)
	if n := len(f.link.CallsTo("interaction.answer")); n != 1 {
		t.Fatalf("answered %d times", n)
	}
	afkAnswered(f, "int-2", map[string]any{"Which colour do you prefer?": "Blue"}, true)
	s := f.screen()
	for _, want := range []string{"● Question(Colour +1)", "⎿ \u00a0· Which colour do you prefer? → Blue", "     ● No response after 1m · continued with the answers selected so far"} {
		if !strings.Contains(s, want) {
			t.Fatalf("transcript lacks %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "Colour ✔") || strings.Contains(s, "away from keyboard") {
		t.Fatalf("the pane stayed open:\n%s", s)
	}
}

// TOOL-81: the idle time does not run while the terminal reports that it
// has the focus (Claude Code, live 2026-12-07), and starts at the blur;
// nothing selected gives an empty answer and the transcript lists the
// questions with their options.
func TestQuestionAutoContinueFocus(t *testing.T) {
	f := afkFixture(t)
	setQuestionTimeout(f, "60s")
	twoQuestions(f, "int-1", false)
	f.send(tea.FocusMsg{})
	for i := 0; i < 10; i++ {
		f.advance(30 * time.Second)
	}
	if s := f.screen(); strings.Contains(s, "auto-continue") || len(f.link.CallsTo("interaction.answer")) != 0 {
		t.Fatalf("timed out with the terminal focused:\n%s", s)
	}
	f.send(tea.BlurMsg{})
	if n := len(f.link.CallsTo("interaction.answer")); n != 0 {
		t.Fatal("fired at the blur")
	}
	f.advance(45 * time.Second)
	f.mustContain("auto-continue in 15s · any key to stay")
	f.advance(15 * time.Second)
	if got, want := answerOf(t, f, 0), `{"afk_timeout_ms":60000,"answers":{}}`; got != want {
		t.Fatalf("answer = %s\nwant     %s", got, want)
	}
	afkAnswered(f, "int-1", map[string]any{}, false)
	f.mustContain("● Question: Which colour do you prefer?", "· Which colour do you prefer? (Red / Blue)", "· Which size do you prefer? (Small / Large)",
		"● No response after 1m · continued without an answer")
}

// TOOL-81: CLAUDE_AFK_TIMEOUT_MS (SXH_AFK_TIMEOUT_MS) wins over the
// setting, "never" included, and CLAUDE_AFK_COUNTDOWN_MS sets the window.
func TestQuestionAutoContinueEnv(t *testing.T) {
	t.Setenv("CLAUDE_AFK_TIMEOUT_MS", "15000")
	f := afkFixture(t)
	setQuestionTimeout(f, "never")
	twoQuestions(f, "int-1", false)
	f.mustContain("auto-continue in 15s · any key to stay")
	f.advance(15 * time.Second)
	if got, want := answerOf(t, f, 0), `{"afk_timeout_ms":15000,"answers":{}}`; got != want {
		t.Fatalf("answer = %s\nwant     %s", got, want)
	}

	t.Setenv("SXH_AFK_TIMEOUT_MS", "30000")
	t.Setenv("CLAUDE_AFK_COUNTDOWN_MS", "5000")
	f = afkFixture(t)
	twoQuestions(f, "int-1", false)
	f.advance(24 * time.Second)
	if s := f.screen(); strings.Contains(s, "auto-continue") {
		t.Fatalf("countdown outside its 5 s window:\n%s", s)
	}
	f.advance(time.Second)
	f.mustContain("auto-continue in 5s · any key to stay")
}

// TOOL-81: the question pane during its countdown.
func TestGoldenQuestionCountdown(t *testing.T) {
	goldens(t, "question-countdown", func(t *testing.T) *fixture {
		f := afkFixture(t)
		setQuestionTimeout(f, "60s")
		return f
	}, func(f *fixture) {
		runningTurn(f)
		twoQuestions(f, "int-1", true)
		f.advance(48 * time.Second)
	})
}

// setQuestionTimeout sets askUserQuestionTimeout in the preference
// snapshot, as /config does before the write finishes.
func setQuestionTimeout(f *fixture, v string) {
	f.m.prefs = f.m.prefs.With(prefs.QuestionTimeout, v)
}

// TestTextDeltaBeforeTheAnswerEvent: sxh-daemon sends text deltas and
// durable events on two subscriptions that may interleave
// (internal/server/subscribe.go), so the text of the model's next
// response can reach the TUI before the event that resolves the
// question. The pane stays until that event and closes with it.
func TestTextDeltaBeforeTheAnswerEvent(t *testing.T) {
	f := afkFixture(t)
	f.turnStarted("turn-1", "pick a colour")
	twoQuestions(f, "int-1", true)
	f.mustContain("Choose red.")
	f.emit(f.eph("message.delta", map[string]any{"turn_id": "turn-1", "delta": "Using blue.\n"}))
	if s := f.screen(); !strings.Contains(s, "Using blue.") || !strings.Contains(s, "Choose red.") {
		t.Fatalf("the delta before the answer event: want the text and the pane:\n%s", s)
	}
	afkAnswered(f, "int-1", map[string]any{"Which colour do you prefer?": "Blue"}, true)
	if s := f.screen(); !strings.Contains(s, "Using blue.") || strings.Contains(s, "Choose red.") {
		t.Fatalf("after the answer event: want the text and no pane:\n%s", s)
	}
}
