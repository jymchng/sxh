package goals

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

type memStore struct {
	mu     sync.Mutex
	goals  map[string]Goal
	events []Event
}

func (m *memStore) Get(_ context.Context, sessionID string) (*Goal, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	g, ok := m.goals[sessionID]
	if !ok {
		return nil, ErrNotFound
	}
	return &g, nil
}

func (m *memStore) Put(_ context.Context, g *Goal, evs ...Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.goals[g.SessionID] = *g
	m.events = append(m.events, evs...)
	return nil
}

func (m *memStore) Delete(_ context.Context, sessionID string, evs ...Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.goals, sessionID)
	m.events = append(m.events, evs...)
	return nil
}

func (m *memStore) types() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.events))
	for _, e := range m.events {
		out = append(out, e.Type)
	}
	return out
}

func (m *memStore) last(typ string) map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.events) - 1; i >= 0; i-- {
		if m.events[i].Type == typ {
			return m.events[i].Payload
		}
	}
	return nil
}

type harness struct {
	t     *testing.T
	svc   *Service
	store *memStore

	mu       sync.Mutex
	answers  []string // evaluator answers, consumed in order; the last repeats
	evalErr  error
	evalSeen []string // user prompts given to the evaluator
	inputs   []string
	kinds    []string
	queued   map[string]bool
	enqErr   error
}

func newHarness(t *testing.T, cfg Config) *harness {
	h := &harness{t: t, store: &memStore{goals: map[string]Goal{}}, queued: map[string]bool{}}
	svc, err := New(cfg, Deps{
		Store: h.store,
		Complete: func(_ context.Context, sessionID, system, user string) (Completion, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			if system != EvaluatorSystemPrompt {
				t.Errorf("unexpected evaluator system prompt")
			}
			h.evalSeen = append(h.evalSeen, user)
			if h.evalErr != nil {
				return Completion{}, h.evalErr
			}
			a := h.answers[0]
			if len(h.answers) > 1 {
				h.answers = h.answers[1:]
			}
			return Completion{Text: a, Provider: "fake", Model: "m", Usage: map[string]int64{"input_tokens": 7, "output_tokens": 3}}, nil
		},
		Transcript: func(_ context.Context, sessionID string, max int) (string, error) {
			return "user: do it\ntool_result: notes.txt written", nil
		},
		Enqueue: func(_ context.Context, sessionID, input, source string, meta map[string]string) (string, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.enqErr != nil {
				return "", h.enqErr
			}
			if source != SourceSystem {
				t.Errorf("source = %q", source)
			}
			h.inputs = append(h.inputs, input)
			h.kinds = append(h.kinds, meta[MetaKind])
			return fmt.Sprintf("trn_%d", len(h.inputs)), nil
		},
		TurnQueued: func(_ context.Context, id string) bool {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.queued[id]
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	h.svc = svc
	return h
}

func (h *harness) set(cond string, max uint64) *Goal {
	h.t.Helper()
	g, err := h.svc.Set(context.Background(), SetSpec{SessionID: "ses_1", Condition: cond, MaxIterations: max, SetBy: "cli_1"})
	if err != nil {
		h.t.Fatal(err)
	}
	return g
}

func (h *harness) end(turnID string) Outcome {
	return h.svc.OnTurnEnd(context.Background(), TurnEnd{SessionID: "ses_1", TurnID: turnID, FinalText: "done"})
}

func TestGoalAchieved(t *testing.T) {
	h := newHarness(t, Config{})
	h.answers = []string{`{"met": false, "reason": "notes.txt is missing"}`, `{"met": true, "reason": "ls shows notes.txt"}`}
	g := h.set("  the file notes.txt exists  ", 0)
	if g.Condition != "the file notes.txt exists" || g.MaxIterations != 0 || g.PendingTurnID != "trn_1" {
		t.Fatalf("goal: %+v", g)
	}
	// Setting a goal starts a turn at once.
	if len(h.inputs) != 1 || h.kinds[0] != KindGoalStart || !strings.Contains(h.inputs[0], "the file notes.txt exists") {
		t.Fatalf("initial turn: %v %v", h.inputs, h.kinds)
	}
	if out := h.end("trn_1"); out != OutcomeContinued {
		t.Fatalf("first evaluation: %s", out)
	}
	want := "Continue toward the goal: the file notes.txt exists. Evaluator: notes.txt is missing"
	if len(h.inputs) != 2 || !strings.HasPrefix(h.inputs[1], want) || h.kinds[1] != KindGoalContinue {
		t.Fatalf("continuation: %q", h.inputs[len(h.inputs)-1])
	}
	cur, _ := h.svc.Get(context.Background(), "ses_1")
	if cur.Iterations != 1 || cur.Evaluations != 1 || cur.LastReason != "notes.txt is missing" || cur.PendingTurnID != "trn_2" {
		t.Fatalf("after continuation: %+v", cur)
	}
	if p := h.store.last(EventEvaluated); p["model"] != "m" || p["usage"].(map[string]int64)["output_tokens"] != 3 {
		t.Fatalf("evaluator provenance and usage: %v", p)
	}
	if p := h.store.last(EventEvaluated); p["met"] != false || p["reason"] != "notes.txt is missing" || p["turn_id"] != "trn_1" {
		t.Fatalf("goal.evaluated: %v", p)
	}
	if out := h.end("trn_2"); out != OutcomeAchieved {
		t.Fatalf("second evaluation: %s", out)
	}
	if _, err := h.svc.Get(context.Background(), "ses_1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an achieved goal must be cleared: %v", err)
	}
	p := h.store.last(EventAchieved)
	if p["iterations"] != 1 || p["turns"] != 2 || p["reason"] != "ls shows notes.txt" || p["condition"] != "the file notes.txt exists" {
		t.Fatalf("goal.achieved: %v", p)
	}
	if got := strings.Join(h.store.types(), " "); got != "goal.set goal.evaluated goal.evaluated goal.achieved" {
		t.Fatalf("events: %s", got)
	}
	// The evaluator saw the condition and the transcript.
	if !strings.Contains(h.evalSeen[0], "the file notes.txt exists") || !strings.Contains(h.evalSeen[0], "notes.txt written") {
		t.Fatalf("evaluator prompt: %s", h.evalSeen[0])
	}
	// Later turns do nothing.
	if out := h.end("trn_3"); out != OutcomeNoGoal || len(h.inputs) != 2 {
		t.Fatalf("after achievement: %s, %d inputs", out, len(h.inputs))
	}
}

func TestGoalIterationCap(t *testing.T) {
	h := newHarness(t, Config{})
	h.answers = []string{`{"met": false, "reason": "tests still fail"}`}
	h.set("all tests pass", 3)
	outcomes := []Outcome{}
	for i := 1; i <= 10; i++ {
		out := h.end(fmt.Sprintf("trn_%d", i))
		outcomes = append(outcomes, out)
		if out != OutcomeContinued {
			break
		}
	}
	if fmt.Sprint(outcomes) != "[continued continued continued cleared]" {
		t.Fatalf("outcomes: %v", outcomes)
	}
	// 1 initial turn + exactly max_iterations continuations, never more.
	if len(h.inputs) != 4 {
		t.Fatalf("%d inputs sent, want 4", len(h.inputs))
	}
	if !strings.Contains(h.inputs[3], "Automatic continuation 3 of at most 3") {
		t.Fatalf("last continuation: %q", h.inputs[3])
	}
	p := h.store.last(EventCleared)
	if p["reason"] != ClearedMaxIterations || p["iterations"] != 3 || p["evaluations"] != 4 {
		t.Fatalf("goal.cleared: %v", p)
	}
	if _, err := h.svc.Get(context.Background(), "ses_1"); !errors.Is(err, ErrNotFound) {
		t.Fatal("the goal must be cleared at the cap")
	}
	if out := h.end("trn_9"); out != OutcomeNoGoal || len(h.inputs) != 4 {
		t.Fatalf("after the cap: %s, %d inputs", out, len(h.inputs))
	}
}

// Claude Code parity: an interrupted turn never clears the goal. It is
// not evaluated, no continuation is sent, and the goal stays active for
// the user's next turn.
func TestGoalSurvivesCancelledTurn(t *testing.T) {
	h := newHarness(t, Config{})
	h.answers = []string{`{"met": true, "reason": "done"}`}
	h.set("cond", 0)
	if out := h.svc.OnTurnEnd(context.Background(), TurnEnd{SessionID: "ses_1", TurnID: "trn_1", Cancelled: true}); out != OutcomeInterrupted {
		t.Fatalf("outcome %s", out)
	}
	if len(h.evalSeen) != 0 || len(h.inputs) != 1 {
		t.Fatalf("evaluator calls=%d inputs=%d (no evaluation, no continuation)", len(h.evalSeen), len(h.inputs))
	}
	if p := h.store.last(EventCleared); p != nil {
		t.Fatalf("a cancelled turn cleared the goal: %v", p)
	}
	g, err := h.svc.deps.Store.Get(context.Background(), "ses_1")
	if err != nil || g.Paused() || g.PendingTurnID != "" {
		t.Fatalf("goal after cancel: %+v %v", g, err)
	}
	// The user's next turn is evaluated as usual.
	if out := h.svc.OnTurnEnd(context.Background(), TurnEnd{SessionID: "ses_1", TurnID: "trn_2", ByUser: true, FinalText: "ok"}); out != OutcomeAchieved {
		t.Fatalf("next turn: %s", out)
	}
}

// A turn that could not finish pauses the goal ("Goal paused · the last
// turn could not finish · send a message to continue"); the user's next
// turn resumes it. Only the user unblocks it: automatic turns leave it.
func TestGoalPausesOnFailedTurn(t *testing.T) {
	h := newHarness(t, Config{})
	h.answers = []string{`{"met": false, "reason": "x"}`}
	h.set("cond", 0)
	if out := h.svc.OnTurnEnd(context.Background(), TurnEnd{SessionID: "ses_1", TurnID: "trn_1", Failed: true, Error: "provider 500"}); out != OutcomePaused {
		t.Fatalf("outcome %s", out)
	}
	if len(h.evalSeen) != 0 || len(h.inputs) != 1 {
		t.Fatalf("evaluator calls=%d inputs=%d", len(h.evalSeen), len(h.inputs))
	}
	if p := h.store.last(EventPaused); p["cause"] != PausedTurnError || p["reason"] != "provider 500" {
		t.Fatalf("goal.paused: %v", p)
	}
	if p := h.store.last(EventCleared); p != nil {
		t.Fatalf("a failed turn cleared the goal: %v", p)
	}
	if out := h.end("trn_auto"); out != OutcomePaused {
		t.Fatalf("automatic turn on a paused goal: %s", out)
	}
	if out := h.svc.OnTurnEnd(context.Background(), TurnEnd{SessionID: "ses_1", TurnID: "trn_2", ByUser: true, FinalText: "ok"}); out != OutcomeContinued {
		t.Fatalf("user turn: %s", out)
	}
	if h.store.last(EventResumed) == nil {
		t.Fatal("no goal.resumed")
	}
}

func TestGoalEvaluatorErrorSendsNothing(t *testing.T) {
	h := newHarness(t, Config{})
	h.evalErr = errors.New("rate limited")
	h.set("cond", 0)
	if out := h.end("trn_1"); out != OutcomeEvalFailed {
		t.Fatalf("outcome: %s", out)
	}
	if len(h.inputs) != 1 {
		t.Fatalf("an evaluator error must not send a continuation (%d inputs)", len(h.inputs))
	}
	p := h.store.last(EventEvaluated)
	if p["met"] != false || !strings.Contains(fmt.Sprint(p["error"]), "rate limited") {
		t.Fatalf("goal.evaluated: %v", p)
	}
	// The goal stays and is evaluated again at the next turn end.
	h.evalErr = nil
	h.answers = []string{"garbage, not a verdict"}
	if out := h.end("trn_x"); out != OutcomeEvalFailed || len(h.inputs) != 1 {
		t.Fatalf("an unparseable answer is an error, never 'met': %s", out)
	}
	h.answers = []string{`{"met": true, "reason": "ok"}`}
	if out := h.end("trn_y"); out != OutcomeAchieved {
		t.Fatalf("outcome: %s", out)
	}
}

func TestGoalAtMostOneContinuationWaits(t *testing.T) {
	h := newHarness(t, Config{})
	h.answers = []string{`{"met": false, "reason": "no"}`}
	h.set("cond", 0)
	if out := h.end("trn_1"); out != OutcomeContinued { // continuation trn_2
		t.Fatal(out)
	}
	// trn_2 is still queued behind turns the user queued; those ending
	// must not evaluate or stack more continuations.
	h.mu.Lock()
	h.queued["trn_2"] = true
	h.mu.Unlock()
	for _, id := range []string{"trn_user_a", "trn_user_b"} {
		if out := h.end(id); out != OutcomeSkipped {
			t.Fatalf("%s: %s", id, out)
		}
	}
	if len(h.inputs) != 2 || len(h.evalSeen) != 1 {
		t.Fatalf("inputs=%d evaluations=%d", len(h.inputs), len(h.evalSeen))
	}
	h.mu.Lock()
	h.queued = map[string]bool{}
	h.mu.Unlock()
	if out := h.end("trn_2"); out != OutcomeContinued {
		t.Fatal(out)
	}
}

func TestGoalSetReplaceClear(t *testing.T) {
	h := newHarness(t, Config{MaxIterations: 5})
	ctx := context.Background()
	for name, spec := range map[string]SetSpec{
		"no session":   {Condition: "c"},
		"no condition": {SessionID: "s", Condition: "  "},
		"long":         {SessionID: "s", Condition: strings.Repeat("x", 4001)},
	} {
		if _, err := h.svc.Set(ctx, spec); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: want ErrInvalid, got %v", name, err)
		}
	}
	g := h.set("first", 0)
	if g.MaxIterations != 5 {
		t.Fatalf("default cap: %+v", g)
	}
	g2, err := h.svc.Set(ctx, SetSpec{SessionID: "ses_1", Condition: "second", NoStart: true})
	if err != nil || g2.Condition != "second" || g2.Iterations != 0 || g2.PendingTurnID != "" {
		t.Fatalf("replace: %+v %v", g2, err)
	}
	if p := h.store.last(EventSet); p["replaced"] != true || p["condition"] != "second" {
		t.Fatalf("goal.set on replace: %v", p)
	}
	if len(h.inputs) != 1 {
		t.Fatalf("NoStart must not start a turn (%d inputs)", len(h.inputs))
	}
	had, err := h.svc.Clear(ctx, "ses_1", "")
	if err != nil || !had {
		t.Fatalf("clear: %v %v", had, err)
	}
	if p := h.store.last(EventCleared); p["reason"] != ClearedByUser || p["condition"] != "second" {
		t.Fatalf("goal.cleared: %v", p)
	}
	had, err = h.svc.Clear(ctx, "ses_1", "")
	if err != nil || had {
		t.Fatalf("second clear: %v %v", had, err)
	}
	if n := len(h.store.types()); n != 3 {
		t.Fatalf("events: %v", h.store.types())
	}
}

func TestGoalUndeliverable(t *testing.T) {
	h := newHarness(t, Config{})
	h.enqErr = errors.New("session is ARCHIVED")
	if _, err := h.svc.Set(context.Background(), SetSpec{SessionID: "ses_1", Condition: "c"}); err == nil {
		t.Fatal("want the enqueue error")
	}
	if _, err := h.svc.Get(context.Background(), "ses_1"); !errors.Is(err, ErrNotFound) {
		t.Fatal("a goal whose first turn cannot start must not linger")
	}
	// The session closes while the goal loop runs.
	h.enqErr = nil
	h.answers = []string{`{"met": false, "reason": "no"}`}
	h.set("c", 0)
	h.enqErr = errors.New("session is ARCHIVED")
	if out := h.end("trn_1"); out != OutcomeCleared {
		t.Fatal(out)
	}
	if p := h.store.last(EventCleared); p["reason"] != ClearedUndeliverable {
		t.Fatalf("goal.cleared: %v", p)
	}
}

func TestGoalConcurrentTurnEndsAreSerialized(t *testing.T) {
	h := newHarness(t, Config{})
	h.answers = []string{`{"met": false, "reason": "no"}`}
	h.set("c", 50)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			h.end(fmt.Sprintf("trn_c%d", i))
		}(i)
	}
	wg.Wait()
	g, err := h.svc.Get(context.Background(), "ses_1")
	if err != nil {
		t.Fatal(err)
	}
	// Every evaluation is counted exactly once and matches the inputs.
	if g.Iterations != 20 || g.Evaluations != 20 || len(h.inputs) != 21 {
		t.Fatalf("iterations=%d evaluations=%d inputs=%d", g.Iterations, g.Evaluations, len(h.inputs))
	}
}

func TestParseVerdict(t *testing.T) {
	for _, c := range []struct {
		in     string
		met    bool
		reason string
	}{
		{`{"met": true, "reason": "file exists"}`, true, "file exists"},
		{"```json\n{\"met\": false, \"reason\": \"tests\\nfail\"}\n```", false, "tests fail"},
		{`Sure. {"note": 1} then {"met": true, "reason": "ok"} trailing`, true, "ok"},
		{`{"met": false}`, false, "no reason given"},
		{"Yes, the file exists.", true, "the file exists."},
		{"NO: build is red", false, "build is red"},
		{"**No**", false, "no reason given"},
	} {
		met, reason, err := ParseVerdict(c.in)
		if err != nil || met != c.met || reason != c.reason {
			t.Errorf("%q => (%v, %q, %v), want (%v, %q)", c.in, met, reason, err, c.met, c.reason)
		}
	}
	for _, bad := range []string{"", "maybe", "notable progress", "yesterday it worked", `{"met": "true"}`, `{"reason": "x"}`, "I think it is done"} {
		if met, _, err := ParseVerdict(bad); err == nil || met {
			t.Errorf("%q: want an error and met=false, got met=%v err=%v", bad, met, err)
		}
	}
}

func TestEvalTimeoutApplies(t *testing.T) {
	store := &memStore{goals: map[string]Goal{}}
	svc, err := New(Config{EvalTimeout: 30 * time.Millisecond}, Deps{
		Store: store,
		Complete: func(ctx context.Context, _, _, _ string) (Completion, error) {
			<-ctx.Done()
			return Completion{}, ctx.Err()
		},
		Enqueue: func(context.Context, string, string, string, map[string]string) (string, error) { return "trn_1", nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Set(context.Background(), SetSpec{SessionID: "s", Condition: "c"}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if out := svc.OnTurnEnd(context.Background(), TurnEnd{SessionID: "s", TurnID: "trn_1"}); out != OutcomeEvalFailed {
		t.Fatal(out)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("the evaluator call was not bounded")
	}
}

// With no cap configured (the default, 0) a goal keeps continuing until
// its condition holds: the cap check never clears it.
func TestGoalWithoutCapKeepsContinuing(t *testing.T) {
	h := newHarness(t, Config{})
	h.answers = []string{`{"met": false, "reason": "not yet"}`}
	if g := h.set("never met", 0); g.MaxIterations != 0 {
		t.Fatalf("default must be no limit: %+v", g)
	}
	for i := 1; i <= 40; i++ {
		if out := h.end(fmt.Sprintf("trn_%d", i)); out != OutcomeContinued {
			t.Fatalf("turn %d: %v (the goal must keep continuing)", i, out)
		}
	}
	if last := h.inputs[len(h.inputs)-1]; !strings.Contains(last, "Automatic continuation 40,") || strings.Contains(last, "at most") {
		t.Fatalf("continuation text without a cap: %q", last)
	}
	// Any per-goal cap is accepted, up to the largest uint64 (owner, 2026-12-03).
	big, err := h.svc.Set(context.Background(), SetSpec{SessionID: "ses_1", Condition: "big", MaxIterations: ^uint64(0), NoStart: true})
	if err != nil || big.MaxIterations != ^uint64(0) {
		t.Fatalf("u64 max cap: %+v %v", big, err)
	}
}

// BG-26: a "blocked" verdict pauses the goal: no continuation; turns not
// started by the user leave it paused; the user's next turn resumes it
// and is evaluated as usual.
func TestGoalPausesWhenBlockedOnTheUser(t *testing.T) {
	h := newHarness(t, Config{})
	h.answers = []string{`{"met": false, "blocked": true, "reason": "the agent asked for the deploy token"}`,
		`{"met": false, "reason": "deploy not run yet"}`}
	h.set("deployed", 0)
	if out := h.end("trn_1"); out != OutcomePaused {
		t.Fatalf("blocked verdict: %s", out)
	}
	g, _ := h.svc.Get(context.Background(), "ses_1")
	if !g.Paused() || g.PausedReason != "the agent asked for the deploy token" || g.PendingTurnID != "" || len(h.inputs) != 1 {
		t.Fatalf("paused goal: %+v, %d inputs", g, len(h.inputs))
	}
	if p := h.store.last(EventPaused); p["reason"] != "the agent asked for the deploy token" || p["turn_id"] != "trn_1" {
		t.Fatalf("goal.paused: %v", p)
	}
	if p := h.store.last(EventEvaluated); p["blocked"] != true {
		t.Fatalf("goal.evaluated without blocked: %v", p)
	}
	// A system turn (a monitor, a notice) leaves it paused, unevaluated.
	if out := h.end("trn_x"); out != OutcomePaused || len(h.evalSeen) != 1 {
		t.Fatalf("non-user turn: %s, %d evaluations", out, len(h.evalSeen))
	}
	// The user's reply resumes it.
	out := h.svc.OnTurnEnd(context.Background(), TurnEnd{SessionID: "ses_1", TurnID: "trn_u", FinalText: "ok", ByUser: true})
	if out != OutcomeContinued {
		t.Fatalf("user turn: %s", out)
	}
	if g, _ := h.svc.Get(context.Background(), "ses_1"); g.Paused() {
		t.Fatalf("still paused: %+v", g)
	}
	if got := strings.Join(h.store.types(), " "); got != "goal.set goal.evaluated goal.paused goal.resumed goal.evaluated" {
		t.Fatalf("events: %s", got)
	}
	// "blocked" never applies to a met verdict.
	if v, err := ParseVerdictFull(`{"met": true, "blocked": true, "reason": "x"}`); err != nil || !v.Met || v.Blocked {
		t.Fatalf("met+blocked: %+v %v", v, err)
	}
}

// PauseGoal: a goal the model paused is still evaluated (and ends when
// met) but sends no continuation until the user's next message.
func TestGoalPausedByModel(t *testing.T) {
	h := newHarness(t, Config{})
	h.answers = []string{`{"met": false, "reason": "tests still fail"}`, `{"met": false, "reason": "still failing"}`, `{"met": true, "reason": "done"}`}
	h.set("tests pass", 0)
	if _, err := h.svc.Pause(context.Background(), "ses_1", "need the API key"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Pause(context.Background(), "ses_1", "again"); !errors.Is(err, ErrAlreadyPaused) {
		t.Fatalf("second pause: %v", err)
	}
	if p := h.store.last(EventPaused); p["cause"] != PausedModel || p["reason"] != "need the API key" {
		t.Fatalf("goal.paused: %v", p)
	}
	inputs := len(h.inputs)
	if out := h.end("trn_1"); out != OutcomePaused || len(h.evalSeen) != 1 || len(h.inputs) != inputs {
		t.Fatalf("model-paused turn end: %s, %d evaluations, %d inputs", out, len(h.evalSeen), len(h.inputs))
	}
	// The user's reply resumes it: a continuation follows.
	if out := h.svc.OnTurnEnd(context.Background(), TurnEnd{SessionID: "ses_1", TurnID: "trn_u", FinalText: "ok", ByUser: true}); out != OutcomeContinued {
		t.Fatalf("user turn: %s", out)
	}
	if g, _ := h.svc.Get(context.Background(), "ses_1"); g.Paused() || g.PausedBy != "" {
		t.Fatalf("still paused: %+v", g)
	}
	if _, err := h.svc.Pause(context.Background(), "ses_2", "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no goal: %v", err)
	}
}
