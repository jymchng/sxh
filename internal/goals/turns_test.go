package goals

import (
	"errors"
	"strings"
	"testing"
)

// D352-33: every check tells the evaluator how many turns were worked
// since the goal was set, in Claude Code 2.1.353's words (live capture
// docs/cc-parity/captures/cc-2.1.353/goal-turns/), so that "or stop
// after 3 turns" is met at the third check and not before.
func TestEvaluatorToldTurnsWorked(t *testing.T) {
	if got, want := TurnsWorkedLine(2), `Turns worked since the goal was set: 2. A limit such as "stop after 20 turns" is met only once this number reaches it, whatever the assistant says. Judge any other limit from the transcript.`; got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	h := newHarness(t, Config{})
	h.answers = []string{`{"ok": false, "reason": "not yet"}`}
	h.set("the file done.txt exists or stop after 3 turns", 0)
	for i, id := range []string{"trn_1", "trn_2"} {
		if out := h.end(id); out != OutcomeContinued {
			t.Fatalf("check %d: %s", i+1, out)
		}
	}
	// A check that fails is a turn worked too.
	h.mu.Lock()
	h.evalErr = errors.New("boom")
	h.mu.Unlock()
	h.end("trn_3")
	h.mu.Lock()
	h.evalErr = nil
	h.answers = []string{`{"ok": true, "reason": "the limit of 3 turns is passed"}`}
	h.mu.Unlock()
	if out := h.end("trn_4"); out != OutcomeAchieved {
		t.Fatalf("last check: %s", out)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.evalSeen) != 4 {
		t.Fatalf("%d checks", len(h.evalSeen))
	}
	for i, user := range h.evalSeen {
		want := "Based on the conversation transcript above, has the following stopping condition been satisfied? Answer based on transcript evidence only.\n\n" + TurnsWorkedLine(i+1) + "\n\nCondition: the file done.txt exists or stop after 3 turns\n\nARGUMENTS: {"
		if !strings.HasPrefix(user, want) {
			t.Errorf("check %d:\n%q", i+1, user)
		}
		if strings.Count(user, "Turns worked since the goal was set: ") != 1 {
			t.Errorf("check %d: the line is not there once", i+1)
		}
	}
}
