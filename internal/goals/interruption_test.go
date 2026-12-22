package goals

import (
	"context"
	"strings"
	"testing"
	"time"
)

type timerRec struct {
	delays []time.Duration
	fns    []func()
	stops  int
}

func interruptionHarness(t *testing.T, cfg Config) (*harness, *timerRec) {
	h := newHarness(t, cfg)
	rec := &timerRec{}
	h.svc.deps.AfterFunc = func(d time.Duration, f func()) func() {
		rec.delays = append(rec.delays, d)
		rec.fns = append(rec.fns, f)
		return func() { rec.stops++ }
	}
	h.svc.deps.Go = func(fn func(context.Context)) { fn(context.Background()) }
	h.svc.deps.Rand = func() float64 { return 0.5 }
	return h, rec
}

func (h *harness) fail(turnID, code string) Outcome {
	return h.svc.OnTurnEnd(context.Background(), TurnEnd{SessionID: "ses_1", TurnID: turnID, Failed: true, Error: "boom", ErrorCode: code})
}

// TestGoalRepromptAfterAPIError: Claude Code's y_ for a retry cause: the
// goal stays active, a re-prompt is armed after 1, 5 and 15 min (up to
// 20 % later), each with the "Goal still active" notice; after three
// re-prompts the goal pauses with "Goal paused after 3 automatic
// retries".
func TestGoalRepromptAfterAPIError(t *testing.T) {
	h, rec := interruptionHarness(t, Config{})
	h.set("ship it", 0)
	cause := "the API was unavailable or the connection dropped"
	for i, want := range []struct {
		delay  time.Duration
		notice string
	}{
		{66 * time.Second, "Goal still active · " + cause + " · retrying in 1 min (1/3) · send a message to retry now"},
		{330 * time.Second, "Goal still active · " + cause + " · retrying in 5 min (2/3) · send a message to retry now"},
		{990 * time.Second, "Goal still active · " + cause + " · retrying in 15 min (3/3) · send a message to retry now"},
	} {
		if out := h.fail("trn_x", CodeOverloaded); out != OutcomeRetry {
			t.Fatalf("attempt %d: outcome %s", i+1, out)
		}
		if g, _ := h.svc.Get(context.Background(), "ses_1"); g == nil || g.Paused() {
			t.Fatalf("attempt %d: the goal must stay active", i+1)
		}
		if got := rec.delays[len(rec.delays)-1]; got != want.delay {
			t.Fatalf("attempt %d: delay %s, want %s", i+1, got, want.delay)
		}
		p := h.store.last(EventRetry)
		if p["notice"] != want.notice || p["attempt"] != i+1 || p["cause"] != "api_unavailable" {
			t.Fatalf("attempt %d: goal.retry %v", i+1, p)
		}
		// A second failure while the re-prompt waits arms nothing more.
		if out := h.fail("trn_y", CodeOverloaded); out != OutcomeSkipped {
			t.Fatalf("attempt %d: a pending re-prompt: %s", i+1, out)
		}
		before := len(h.inputs)
		rec.fns[len(rec.fns)-1]() // the timer fires
		if len(h.inputs) != before+1 {
			t.Fatalf("attempt %d: no re-prompt delivered", i+1)
		}
		in := h.inputs[len(h.inputs)-1]
		if !strings.Contains(in, "<summary>Goal check-in: continuing after the last turn ended early</summary>") ||
			!strings.Contains(in, "Goal check-in: «ship it» is still active. The last turn ended before the goal could be evaluated: "+cause+". Continue toward the goal.") {
			t.Fatalf("re-prompt input: %q", in)
		}
		if h.kinds[len(h.kinds)-1] != KindGoalCheckin {
			t.Fatalf("re-prompt trigger %q", h.kinds[len(h.kinds)-1])
		}
	}
	if out := h.fail("trn_z", CodeOverloaded); out != OutcomePaused {
		t.Fatalf("fourth failure: %s", out)
	}
	p := h.store.last(EventPaused)
	if p["notice"] != "Goal paused after 3 automatic retries · "+cause+" · send a message to continue" || p["cause"] != PausedRetriesExhausted {
		t.Fatalf("goal.paused: %v", p)
	}
	// The user's message resumes the goal and ends the streak.
	h.answers = []string{`{"ok": false, "reason": "x"}`}
	if out := h.svc.OnTurnEnd(context.Background(), TurnEnd{SessionID: "ses_1", TurnID: "trn_u", ByUser: true, FinalText: "ok"}); out != OutcomeContinued {
		t.Fatalf("user turn: %s", out)
	}
	if out := h.fail("trn_w", CodeServer); out != OutcomeRetry || h.store.last(EventRetry)["attempt"] != 1 {
		t.Fatalf("after the user's message the streak starts again: %s %v", out, h.store.last(EventRetry))
	}
}

// TestGoalInterruptionCauses: mR's table on sxh's error codes.
func TestGoalInterruptionCauses(t *testing.T) {
	for _, c := range []struct {
		code, kind, cause string
	}{
		{CodeRateLimit, interruptPause, "rate_limited"},
		{CodeUsageLimit, interruptPause, "usage_limit"},
		{CodeOverloaded, interruptRetry, "api_unavailable"},
		{CodeServer, interruptRetry, "api_unavailable"},
		{CodeTimeout, interruptRetry, "api_unavailable"},
		{CodeNetwork, interruptRetry, "api_unavailable"},
		{CodeProvider, interruptRetry, "unclassified"},
		{CodeOutputLimit, interruptRetry, "output_limit"},
		{CodeBadRequest, interruptPause, "request_rejected"},
		{CodeHook, interruptPause, "hook_stopped"},
		{CodeAuth, interruptStop, "auth"},
		{CodeContextLimit, interruptStop, "context_limit"},
		{CodeIterationLimit, interruptNone, ""},
		{"internal", interruptPause, PausedTurnError},
		{"", interruptPause, PausedTurnError},
	} {
		if k, cause := classifyInterruption(c.code); k != c.kind || cause != c.cause {
			t.Errorf("%q: %s %s, want %s %s", c.code, k, cause, c.kind, c.cause)
		}
	}
	for cause, want := range map[string]string{
		"rate_limited":     "Goal paused · the request was rate limited · send a message to retry",
		"request_rejected": "Goal paused · the API rejected the last request · send a message to continue, or run /goal clear",
		"hook_stopped":     "Goal paused · a hook ended the turn · send a message to continue",
		PausedTurnError:    "Goal paused · the last turn could not finish · send a message to continue",
	} {
		if pauseNotices[cause] != want {
			t.Errorf("%s: %q", cause, pauseNotices[cause])
		}
	}
}

// TestGoalPauseAndStopOnErrors: a pause cause pauses with its notice; an
// unrecoverable error clears the goal with Claude Code's warning.
func TestGoalPauseAndStopOnErrors(t *testing.T) {
	h, _ := interruptionHarness(t, Config{})
	h.set("cond", 0)
	if out := h.fail("trn_1", CodeRateLimit); out != OutcomePaused {
		t.Fatalf("rate limit: %s", out)
	}
	if p := h.store.last(EventPaused); p["cause"] != "rate_limited" || p["notice"] != "Goal paused · the request was rate limited · send a message to retry" {
		t.Fatalf("goal.paused: %v", p)
	}
	long := strings.Repeat("x", 100)
	h.set(long, 0)
	if out := h.fail("trn_2", CodeAuth); out != OutcomeCleared {
		t.Fatalf("auth: %s", out)
	}
	p := h.store.last(EventCleared)
	want := `Goal cleared after an unrecoverable error (authentication failed): "` + strings.Repeat("x", 79) + `…". Run /goal again to continue.`
	if p["reason"] != ClearedError || p["error_code"] != "cleared_auth" || p["notice"] != want {
		t.Fatalf("goal.cleared: %v", p)
	}
	if _, err := h.svc.Get(context.Background(), "ses_1"); err == nil {
		t.Fatal("the goal is still set")
	}
}

// TestGoalNoRepromptWhenUnwatched: with check-ins off or in a session
// nobody watches, a failed turn arms nothing and writes no notice.
func TestGoalNoRepromptWhenUnwatched(t *testing.T) {
	h, rec := interruptionHarness(t, Config{CheckinInterval: -1})
	h.set("cond", 0)
	if out := h.fail("trn_1", CodeOverloaded); out != OutcomeInterrupted {
		t.Fatalf("check-ins off: %s", out)
	}
	h2, rec2 := interruptionHarness(t, Config{})
	h2.set("cond", 0)
	if out := h2.svc.OnTurnEnd(context.Background(), TurnEnd{SessionID: "ses_1", TurnID: "trn_1", Failed: true, ErrorCode: CodeOverloaded, NonInteractive: true}); out != OutcomeInterrupted {
		t.Fatalf("non-interactive: %s", out)
	}
	if len(rec.delays)+len(rec2.delays) != 0 || h.store.last(EventRetry) != nil || h2.store.last(EventPaused) != nil {
		t.Fatal("something was armed or announced")
	}
}

// TestGoalCheckFailureIsReprompted: pR: an evaluator error is a retry
// ("the goal check could not complete"); a time-out pauses.
func TestGoalCheckFailureIsReprompted(t *testing.T) {
	h, rec := interruptionHarness(t, Config{})
	h.evalErr = context.Canceled
	h.set("cond", 0)
	if out := h.end("trn_1"); out != OutcomeEvalFailed {
		t.Fatalf("outcome %s", out)
	}
	if p := h.store.last(EventRetry); p == nil || p["cause_text"] != "the goal check could not complete" || len(rec.delays) != 1 {
		t.Fatalf("goal.retry: %v", p)
	}
	h.set("cond", 0)
	h.evalErr = context.DeadlineExceeded
	h.end("trn_2")
	if p := h.store.last(EventPaused); p == nil || p["notice"] != "Goal paused · the goal check timed out · send a message to continue" {
		t.Fatalf("goal.paused: %v", p)
	}
}

// TestGoalImpossibleVerdict: the evaluator's "impossible" ends the goal
// as failed.
func TestGoalImpossibleVerdict(t *testing.T) {
	h, _ := interruptionHarness(t, Config{})
	h.answers = []string{`{"ok": false, "impossible": true, "reason": "7 is odd"}`}
	h.set("prove 7 is even", 0)
	if out := h.end("trn_1"); out != OutcomeFailed {
		t.Fatalf("outcome %s", out)
	}
	p := h.store.last(EventCleared)
	if p["reason"] != ClearedImpossible || p["detail"] != "7 is odd" || p["turns"] != 1 || p["turn_id"] != "trn_1" {
		t.Fatalf("goal.cleared: %v", p)
	}
	if e := h.store.last(EventEvaluated); e["impossible"] != true || e["met"] != false {
		t.Fatalf("goal.evaluated: %v", e)
	}
	if _, err := h.svc.Get(context.Background(), "ses_1"); err == nil {
		t.Fatal("the goal is still set")
	}
	if len(h.inputs) != 1 {
		t.Fatalf("a failed goal sent a continuation: %v", h.inputs)
	}
	// Claude Code's shape is read too; impossible is ignored when met.
	if v, err := ParseVerdict(`{"ok": false, "impossible": true, "reason": "r"}`); err != nil || !v.Impossible || v.Met {
		t.Fatalf("%+v %v", v, err)
	}
	if v, _ := ParseVerdict(`{"ok": true, "impossible": true, "reason": "r"}`); v.Impossible || !v.Met {
		t.Fatalf("%+v", v)
	}
	if !strings.Contains(EvaluatorSystemPrompt, `Only use {"ok": false, "impossible": true} when the condition is genuinely unachievable in this session`) {
		t.Fatal("the evaluator prompt does not offer the impossible verdict")
	}
}
