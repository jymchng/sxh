package interactions

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// testCommitter is the Committer the application provides in production:
// state change and events in one transaction.
type testCommitter struct {
	db *sqlite.DB
	mu sync.Mutex
	// log records committed event types in order.
	log []Event
}

func (c *testCommitter) Commit(ctx context.Context, sessionID string, fn func(tx *sqlite.Tx) error, evs ...Event) error {
	err := c.db.WithTx(ctx, func(tx *sqlite.Tx) error {
		if fn != nil {
			if err := fn(tx); err != nil {
				return err
			}
		}
		for _, ev := range evs {
			raw, err := json.Marshal(ev.Payload)
			if err != nil {
				return err
			}
			if _, err := (sqlite.EventRepo{}).AppendTx(ctx, tx, sessionID, events.NewEvent{Type: ev.Type, Version: 1, Payload: raw}); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		c.mu.Lock()
		c.log = append(c.log, evs...)
		c.mu.Unlock()
	}
	return err
}

func (c *testCommitter) types() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, 0, len(c.log))
	for _, e := range c.log {
		out = append(out, e.Type)
	}
	return out
}

func (c *testCommitter) last(typ string) map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := len(c.log) - 1; i >= 0; i-- {
		if c.log[i].Type == typ {
			return c.log[i].Payload
		}
	}
	return nil
}

type fixture struct {
	t      *testing.T
	db     *sqlite.DB
	ev     *testCommitter
	svc    *Service
	sessID string
	hooks  chan string
}

func newFixture(t *testing.T, timeout time.Duration) *fixture {
	t.Helper()
	var b [6]byte
	_, _ = rand.Read(b[:])
	db, err := sqlite.Open(context.Background(), fmt.Sprintf("file:sxh_int_%s?mode=memory&cache=shared", hex.EncodeToString(b[:])), time.Second, 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := sqlite.Migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	sess := session.New("s", t.TempDir())
	if err := (sqlite.SessionRepo{}).InsertTx(context.Background(), db.SQL(), sess); err != nil {
		t.Fatal(err)
	}
	ev := &testCommitter{db: db}
	f := &fixture{t: t, db: db, ev: ev, sessID: sess.ID, hooks: make(chan string, 16)}
	f.svc = NewService(db, ev, NewPlanStore(filepath.Join(t.TempDir(), "plans")), timeout)
	f.svc.SetTurnHook(func(_ context.Context, _, _ string, waiting bool, reason string) error {
		f.hooks <- fmt.Sprintf("%v:%s", waiting, reason)
		return nil
	})
	return f
}

var twoQuestions = QuestionPayload{Questions: []Question{
	{Question: "Which database?", Header: "DB", Options: []Option{{Label: "SQLite", Description: "embedded"}, {Label: "Postgres"}}},
	{Question: "Which features?", Options: []Option{{Label: "auth"}, {Label: "search"}, {Label: "export"}}, MultiSelect: true},
}}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

type askResult struct {
	out Outcome
	err error
}

// ask starts Ask in the background and returns once the interaction is
// pending.
func (f *fixture) ask(ctx context.Context, kind Kind, payload any) (string, chan askResult) {
	f.t.Helper()
	res := make(chan askResult, 1)
	go func() {
		out, err := f.svc.Ask(ctx, Request{SessionID: f.sessID, TurnID: "trn_1", CallID: "call_1", Kind: kind, Payload: mustJSON(f.t, payload)})
		res <- askResult{out, err}
	}()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		list, err := f.svc.List(context.Background(), f.sessID, sqlite.InteractionPending)
		if err != nil {
			f.t.Fatal(err)
		}
		if len(list) == 1 {
			return list[0].ID, res
		}
		select {
		case r := <-res:
			f.t.Fatalf("Ask returned early: %+v", r)
		case <-time.After(5 * time.Millisecond):
		}
	}
	f.t.Fatal("interaction never became pending")
	return "", nil
}

func (f *fixture) wait(res chan askResult) askResult {
	f.t.Helper()
	select {
	case r := <-res:
		return r
	case <-time.After(5 * time.Second):
		f.t.Fatal("Ask did not return")
		return askResult{}
	}
}

func (f *fixture) hook() string {
	f.t.Helper()
	select {
	case h := <-f.hooks:
		return h
	case <-time.After(5 * time.Second):
		f.t.Fatal("turn hook not called")
		return ""
	}
}

func (f *fixture) item(id string) map[string]any {
	f.t.Helper()
	it, err := (sqlite.ItemRepo{}).GetTx(context.Background(), f.db.SQL(), id)
	if err != nil {
		f.t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(it.Content, &m); err != nil {
		f.t.Fatal(err)
	}
	m["_type"] = string(it.Type)
	return m
}

func TestQuestionRoundTrip(t *testing.T) {
	f := newFixture(t, 0)
	ctx := context.Background()
	id, res := f.ask(ctx, KindQuestion, twoQuestions)
	if h := f.hook(); h != "true:question" {
		t.Fatalf("hook = %s", h)
	}
	in, err := f.svc.Get(ctx, id)
	if err != nil || in.State != sqlite.InteractionPending || in.ExpiresAt != nil || in.CallID != "call_1" {
		t.Fatalf("pending: %+v %v", in, err)
	}
	// The transcript item exists while the question is pending.
	it := f.item(in.ItemID)
	if it["_type"] != "question" || it["state"] != "PENDING" || it["interaction_id"] != id || it["questions"] == nil {
		t.Fatalf("pending item: %+v", it)
	}
	req := f.ev.last(EventRequested)
	if req["required_role"] != "controller" || req["item_id"] != in.ItemID || req["kind"] != "question" {
		t.Fatalf("requested payload: %+v", req)
	}

	// Invalid answers are rejected and leave the interaction pending.
	bad := []string{
		`{}`, `{"answers":{}}`, `not json`,
		`{"answers":{"Which database?":"SQLite"}}`,                                      // second question missing
		`{"answers":{"Which database?":"Oracle","Which features?":["auth"]}}`,           // unknown label
		`{"answers":{"Which database?":["SQLite","Postgres"],"Which features?":[]}}`,    // single-select with two
		`{"answers":{"Which database?":"SQLite","Which features?":[]}}`,                 // empty selection
		`{"answers":{"Which database?":"SQLite","Which features?":["auth","auth"]}}`,    // duplicate
		`{"answers":{"Which database?":"SQLite","Which features?":["auth"],"Else?":1}}`, // unknown question
		`{"answers":{"Which database?":{"other":"  "},"Which features?":["auth"]}}`,     // blank free text
		`{"answers":{"Which database?":"SQLite","Which features?":["auth"]},"extra":1}`, // unknown field
		`{"answers":{"Which database?":{"text":"x"},"Which features?":["auth"]}}`,       // wrong object
	}
	for _, raw := range bad {
		if _, err := f.svc.Answer(ctx, id, "cli-1", json.RawMessage(raw), AnswerOptions{}); !errors.Is(err, ErrInvalid) {
			t.Errorf("answer %s: %v", raw, err)
		}
	}
	if _, err := f.svc.Answer(ctx, id, "", json.RawMessage(`{}`), AnswerOptions{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("anonymous answer: %v", err)
	}
	if _, err := f.svc.Answer(ctx, "int_missing", "cli-1", json.RawMessage(`{}`), AnswerOptions{}); !errors.Is(err, ErrUnknown) {
		t.Fatalf("unknown id: %v", err)
	}

	raw := `{"answers":{"Which database?":{"other":"DuckDB"},"Which features?":["auth","export"]}}`
	got, err := f.svc.Answer(ctx, id, "cli-1", json.RawMessage(raw), AnswerOptions{IdempotencyKey: "k1"})
	if err != nil || got.State != sqlite.InteractionAnswered || got.AnsweredBy != "cli-1" {
		t.Fatalf("answer: %+v %v", got, err)
	}
	r := f.wait(res)
	if r.err != nil || r.out.State != sqlite.InteractionAnswered || r.out.By != "cli-1" {
		t.Fatalf("outcome: %+v", r)
	}
	if h := f.hook(); h != "false:question" {
		t.Fatalf("hook = %s", h)
	}
	a, _, err := ParseQuestionAnswer(twoQuestions, r.out.Answer)
	if err != nil {
		t.Fatal(err)
	}
	text := QuestionResult(twoQuestions, a)
	if !strings.Contains(text, "Which database?") || !strings.Contains(text, "DuckDB") || !strings.Contains(text, "auth, export") {
		t.Fatalf("result text: %s", text)
	}
	// The item now carries the answer.
	it = f.item(in.ItemID)
	if it["state"] != "ANSWERED" || it["answered_by"] != "cli-1" || it["answer"] == nil {
		t.Fatalf("answered item: %+v", it)
	}
	// Second answer: conflict. Same idempotency key: replay.
	if _, err := f.svc.Answer(ctx, id, "cli-2", json.RawMessage(raw), AnswerOptions{}); !errors.Is(err, ErrAlreadyResolved) {
		t.Fatalf("second answer: %v", err)
	}
	if _, err := f.svc.Answer(ctx, id, "cli-2", json.RawMessage(raw), AnswerOptions{IdempotencyKey: "other"}); !errors.Is(err, ErrAlreadyResolved) {
		t.Fatalf("second answer, other key: %v", err)
	}
	if again, err := f.svc.Answer(ctx, id, "cli-1", json.RawMessage(raw), AnswerOptions{IdempotencyKey: "k1"}); err != nil || again.AnsweredBy != "cli-1" {
		t.Fatalf("idempotent retry: %+v %v", again, err)
	}
	if _, err := f.svc.Cancel(ctx, id, "cli-2", ""); !errors.Is(err, ErrAlreadyResolved) {
		t.Fatalf("cancel after answer: %v", err)
	}
	want := []string{"message.created", EventRequested, EventAnswered, "message.updated"}
	if got := f.ev.types(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("events = %v", got)
	}
}

func TestConcurrentAnswersFirstWins(t *testing.T) {
	f := newFixture(t, 0)
	ctx := context.Background()
	id, res := f.ask(ctx, KindQuestion, twoQuestions)
	raw := json.RawMessage(`{"answers":{"Which database?":"SQLite","Which features?":["auth"]}}`)
	const n = 8
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = f.svc.Answer(ctx, id, fmt.Sprintf("cli-%d", i), raw, AnswerOptions{})
		}(i)
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, ErrAlreadyResolved):
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if ok != 1 {
		t.Fatalf("%d answers succeeded, want exactly 1", ok)
	}
	if r := f.wait(res); r.err != nil || r.out.State != sqlite.InteractionAnswered {
		t.Fatalf("outcome: %+v", r)
	}
	n2 := 0
	for _, typ := range f.ev.types() {
		if typ == EventAnswered {
			n2++
		}
	}
	if n2 != 1 {
		t.Fatalf("%d interaction.answered events", n2)
	}
}

func TestPlanApprovalAndEditedPlan(t *testing.T) {
	f := newFixture(t, 0)
	ctx := context.Background()
	if _, err := f.svc.Plans().Write(f.sessID, "1. do it"); err != nil {
		t.Fatal(err)
	}
	path, _ := f.svc.Plans().Path(f.sessID)
	id, res := f.ask(ctx, KindPlan, PlanPayload{Plan: "1. do it", PlanPath: path})
	if h := f.hook(); h != "true:plan" {
		t.Fatalf("hook = %s", h)
	}
	if req := f.ev.last(EventRequested); req["required_role"] != "approver" {
		t.Fatalf("requested: %+v", req)
	}
	for _, raw := range []string{`{}`, `{"approved":true,"next_mode":"bypassPermissions"}`, `{"approved":false,"next_mode":"default"}`, `{"approved":"yes"}`, `{"approved":true,"x":1}`} {
		if _, err := f.svc.Answer(ctx, id, "cli-1", json.RawMessage(raw), AnswerOptions{}); !errors.Is(err, ErrInvalid) {
			t.Errorf("answer %s: %v", raw, err)
		}
	}
	// The user edits the plan before approving.
	if _, err := f.svc.Plans().Write(f.sessID, "1. do it better"); err != nil {
		t.Fatal(err)
	}
	// A failing Prepare rejects the answer and leaves it pending.
	boom := errors.New("not allowed")
	if _, err := f.svc.Answer(ctx, id, "cli-1", json.RawMessage(`{"approved":true}`), AnswerOptions{
		Prepare: func(*sqlite.Interaction, *PlanAnswer) (TxExtra, error) { return TxExtra{}, boom },
	}); !errors.Is(err, boom) {
		t.Fatalf("prepare error: %v", err)
	}
	// A failing transaction hook rolls the answer back.
	if _, err := f.svc.Answer(ctx, id, "cli-1", json.RawMessage(`{"approved":true}`), AnswerOptions{
		Prepare: func(*sqlite.Interaction, *PlanAnswer) (TxExtra, error) {
			return TxExtra{InTx: func(context.Context, *sqlite.Tx) error { return boom }}, nil
		},
	}); !errors.Is(err, boom) {
		t.Fatalf("tx error: %v", err)
	}
	if in, _ := f.svc.Get(ctx, id); in.State != sqlite.InteractionPending {
		t.Fatalf("rolled back answer left state %s", in.State)
	}
	var seen *PlanAnswer
	inTx := false
	got, err := f.svc.Answer(ctx, id, "cli-1", json.RawMessage(`{"approved":true,"next_mode":"acceptEdits","feedback":"go"}`), AnswerOptions{
		Prepare: func(_ *sqlite.Interaction, p *PlanAnswer) (TxExtra, error) {
			seen = p
			return TxExtra{
				InTx:   func(context.Context, *sqlite.Tx) error { inTx = true; return nil },
				Events: []Event{{Type: "session.config_changed", Payload: map[string]any{"changed": map[string]any{"permission_mode": "acceptEdits"}}}},
			}, nil
		},
	})
	if err != nil || seen == nil || !seen.Approved || seen.NextMode != "acceptEdits" || !inTx {
		t.Fatalf("answer: %+v %v seen=%+v inTx=%v", got, err, seen, inTx)
	}
	r := f.wait(res)
	if r.err != nil || r.out.State != sqlite.InteractionAnswered {
		t.Fatalf("outcome: %+v", r)
	}
	a, _, _ := ParsePlanAnswer(r.out.Answer)
	if text := PlanResult(a, "1. do it better", "/p.md", true); text != "User has approved your plan. You can now start coding. Start with updating your todo list if applicable\nYour plan has been saved to: /p.md\nYou can refer back to it if needed during implementation.\nThe user added:\ngo\n## Approved Plan (edited by user):\n1. do it better" {
		t.Fatalf("result: %s", text)
	}
	it := f.item(got.ItemID)
	if it["_type"] != "plan" || it["plan"] != "1. do it better" || it["state"] != "ANSWERED" {
		t.Fatalf("plan item must hold the decided plan: %+v", it)
	}
	types := strings.Join(f.ev.types(), ",")
	if !strings.HasSuffix(types, EventAnswered+",message.updated,session.config_changed") {
		t.Fatalf("events = %s", types)
	}
	// Defaults and rejection text.
	if a, _, err := ParsePlanAnswer(json.RawMessage(`{"approved":true}`)); err != nil || a.NextMode != NextModeDefault {
		t.Fatalf("default next mode: %+v %v", a, err)
	}
	rej, _, err := ParsePlanAnswer(json.RawMessage(`{"approved":false,"feedback":"smaller steps"}`))
	if err != nil {
		t.Fatal(err)
	}
	if text := PlanResult(rej, "", "", false); text != PlanRejectedSaid+"smaller steps" {
		t.Fatalf("rejection: %s", text)
	}
	if text := PlanResult(PlanAnswer{}, "", "", false); text != PlanRejected {
		t.Fatalf("bare rejection: %s", text)
	}
	if text := PlanResult(PlanAnswer{Approved: true, NextMode: "default"}, "p", "", false); text != "User has approved your plan. You can now start coding. Start with updating your todo list if applicable\n## Approved Plan:\np" {
		t.Fatalf("approval: %s", text)
	}
	if text := PlanResult(PlanAnswer{Approved: true}, " ", "", false); text != "User has approved exiting plan mode. You can now proceed." {
		t.Fatalf("approval: %s", text)
	}
}

func TestCancelByUserAndByTurn(t *testing.T) {
	f := newFixture(t, 0)
	ctx := context.Background()

	// A client declines: the tool resumes, the turn goes back to running.
	id, res := f.ask(ctx, KindQuestion, twoQuestions)
	f.hook()
	if _, err := f.svc.Cancel(ctx, id, "", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("anonymous cancel: %v", err)
	}
	in, err := f.svc.Cancel(ctx, id, "cli-1", "")
	if err != nil || in.State != sqlite.InteractionCancelled || in.Note != ReasonDeclined {
		t.Fatalf("cancel: %+v %v", in, err)
	}
	r := f.wait(res)
	if r.err != nil || r.out.State != sqlite.InteractionCancelled || r.out.By != "cli-1" {
		t.Fatalf("outcome: %+v", r)
	}
	if h := f.hook(); h != "false:question" {
		t.Fatalf("hook = %s", h)
	}
	if ev := f.ev.last(EventCancelled); ev["reason"] != ReasonDeclined || ev["cancelled_by"] != "cli-1" || ev["state"] != "CANCELLED" {
		t.Fatalf("cancelled event: %+v", ev)
	}
	if _, err := f.svc.Answer(ctx, id, "cli-1", json.RawMessage(`{}`), AnswerOptions{}); !errors.Is(err, ErrAlreadyResolved) {
		t.Fatalf("answer after cancel: %v", err)
	}
	if _, err := f.svc.Cancel(ctx, "int_nope", "cli-1", ""); !errors.Is(err, ErrUnknown) {
		t.Fatalf("cancel unknown: %v", err)
	}

	// The turn is cancelled through its context.
	tctx, cancel := context.WithCancel(ctx)
	id, res = f.ask(tctx, KindQuestion, twoQuestions)
	f.hook()
	cancel()
	if r := f.wait(res); !errors.Is(r.err, context.Canceled) {
		t.Fatalf("ctx cancel: %+v", r)
	}
	if in, _ := f.svc.Get(ctx, id); in.State != sqlite.InteractionCancelled || in.Note != ReasonExecutionCancelled || in.AnsweredBy != "system" {
		t.Fatalf("after ctx cancel: %+v", in)
	}

	// The application cancels the turn's interactions explicitly.
	id, res = f.ask(ctx, KindQuestion, twoQuestions)
	f.hook()
	if n, err := f.svc.CancelPendingForTurn(ctx, "trn_other", ""); err != nil || n != 0 {
		t.Fatalf("other turn: %d %v", n, err)
	}
	if n, err := f.svc.CancelPendingForTurn(ctx, "trn_1", "turn cancelled"); err != nil || n != 1 {
		t.Fatalf("cancel for turn: %d %v", n, err)
	}
	if r := f.wait(res); r.err != nil || r.out.State != sqlite.InteractionCancelled || r.out.Note != "turn cancelled" {
		t.Fatalf("outcome: %+v", r)
	}
	select {
	case h := <-f.hooks:
		t.Fatalf("a system cancellation must not move the turn: %s", h)
	case <-time.After(50 * time.Millisecond):
	}
	_ = id
}

func TestShutdownLeavesPendingAndRecoverCancels(t *testing.T) {
	f := newFixture(t, 0)
	ctx := context.Background()
	tctx, cancel := context.WithCancel(ctx)
	id, res := f.ask(tctx, KindPlan, PlanPayload{Plan: "p"})
	f.hook()
	f.svc.SetShutdown(true)
	if n, _ := f.svc.CancelPendingForTurn(ctx, "trn_1", ""); n != 0 {
		t.Fatal("no cancellation during shutdown")
	}
	cancel()
	if r := f.wait(res); r.err == nil {
		t.Fatalf("shutdown: %+v", r)
	}
	if in, _ := f.svc.Get(ctx, id); in.State != sqlite.InteractionPending {
		t.Fatalf("shutdown must leave the interaction pending, got %s", in.State)
	}

	// "Restart": a fresh service over the same database.
	svc2 := NewService(f.db, f.ev, nil, 0)
	n, err := svc2.Recover(ctx)
	if err != nil || n != 1 {
		t.Fatalf("recover: %d %v", n, err)
	}
	in, _ := svc2.Get(ctx, id)
	if in.State != sqlite.InteractionCancelled || in.Note != ReasonDaemonRestart {
		t.Fatalf("after recover: %+v", in)
	}
	if it := f.item(in.ItemID); it["state"] != "CANCELLED" || it["note"] != ReasonDaemonRestart {
		t.Fatalf("item after recover: %+v", it)
	}
	if n, err := svc2.Recover(ctx); err != nil || n != 0 {
		t.Fatalf("second recover: %d %v", n, err)
	}
	// An answer after the restart is a conflict, never a silent success.
	if _, err := svc2.Answer(ctx, id, "cli-1", json.RawMessage(`{"approved":true}`), AnswerOptions{}); !errors.Is(err, ErrAlreadyResolved) {
		t.Fatalf("answer after restart: %v", err)
	}
}

func TestTimeoutExpires(t *testing.T) {
	f := newFixture(t, 60*time.Millisecond)
	ctx := context.Background()
	// Ask blocks until the interaction expires (called directly: under
	// load the expiry can come before a poll sees it pending).
	out, err := f.svc.Ask(ctx, Request{SessionID: f.sessID, TurnID: "trn_1", CallID: "call_1", Kind: KindQuestion, Payload: mustJSON(t, twoQuestions)})
	if err != nil || out.State != sqlite.InteractionExpired || len(out.Answer) != 0 || out.Interaction == nil {
		t.Fatalf("a timeout never answers: %+v %v", out, err)
	}
	in, _ := f.svc.Get(ctx, out.Interaction.ID)
	if in.State != sqlite.InteractionExpired || in.ExpiresAt == nil || in.Note != ReasonTimeout {
		t.Fatalf("expired: %+v", in)
	}
	if ev := f.ev.last(EventCancelled); ev["state"] != "EXPIRED" || ev["reason"] != ReasonTimeout {
		t.Fatalf("event: %+v", ev)
	}
	if req := f.ev.last(EventRequested); req["expires_at"] == nil {
		t.Fatalf("requested lacks expires_at: %+v", req)
	}
}

func TestAskValidation(t *testing.T) {
	f := newFixture(t, 0)
	ctx := context.Background()
	opts := []Option{{Label: "a"}, {Label: "b"}}
	bad := []QuestionPayload{
		{},
		{Questions: []Question{{Question: " ", Options: opts}}},
		{Questions: []Question{{Question: "q", Options: opts[:1]}}},
		{Questions: []Question{{Question: "q", Options: []Option{{Label: "a"}, {Label: "a"}}}}},
		{Questions: []Question{{Question: "q", Options: []Option{{Label: "a"}, {Label: ""}}}}},
		{Questions: []Question{{Question: "q", Options: opts}, {Question: "q", Options: opts}}},
		{Questions: []Question{{Question: "q", Header: strings.Repeat("h", 50), Options: opts}}},
		{Questions: make([]Question, 5)},
	}
	for i, p := range bad {
		if _, err := f.svc.Ask(ctx, Request{SessionID: f.sessID, Kind: KindQuestion, Payload: mustJSON(t, p)}); !errors.Is(err, ErrInvalid) {
			t.Errorf("payload %d: %v", i, err)
		}
	}
	for _, req := range []Request{
		{SessionID: "nope", Kind: KindQuestion, Payload: mustJSON(t, twoQuestions)},
		{SessionID: f.sessID, Kind: "poll", Payload: json.RawMessage(`{}`)},
		// An empty plan is valid: Claude Code asks "Exit plan mode?".
		{SessionID: f.sessID, Kind: KindPlan, Payload: json.RawMessage(`[]`)},
		{SessionID: f.sessID, Kind: KindQuestion, Payload: json.RawMessage(`[]`)},
	} {
		if _, err := f.svc.Ask(ctx, req); !errors.Is(err, ErrInvalid) {
			t.Errorf("request %+v: %v", req, err)
		}
	}
	if list, _ := f.svc.List(ctx, "", ""); len(list) != 0 {
		t.Fatalf("invalid requests persisted: %d", len(list))
	}
	if _, err := f.svc.List(ctx, "", "WEIRD"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("list state: %v", err)
	}
	if _, err := f.svc.Get(ctx, "int_x"); !errors.Is(err, ErrUnknown) {
		t.Fatalf("get unknown: %v", err)
	}
	// A session that does not exist cannot hold an interaction.
	if _, err := f.svc.Ask(ctx, Request{SessionID: domain.NewSessionID(), Kind: KindPlan, Payload: json.RawMessage(`{"plan":"p"}`)}); err == nil {
		t.Fatal("unknown session accepted")
	}
	if RequiredRole(KindQuestion) != "controller" || RequiredRole(KindPlan) != "approver" {
		t.Fatal("required roles")
	}
}

func TestAnswerValueJSON(t *testing.T) {
	for _, raw := range []string{`"a"`, `["a","b"]`, `["a"]`, `[]`, `{"other":"text"}`} {
		var v AnswerValue
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		out, err := json.Marshal(v)
		if err != nil || string(out) != raw {
			t.Fatalf("round trip %s -> %s (%v)", raw, out, err)
		}
	}
	for _, raw := range []string{`1`, `{"x":1}`, `null`, `[1]`} {
		var v AnswerValue
		if err := json.Unmarshal([]byte(raw), &v); err == nil {
			t.Fatalf("%s accepted", raw)
		}
	}
}

func TestPlanStore(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "plans")
	ps := NewPlanStore(dir)
	id := domain.NewSessionID()
	p, err := ps.Read(id)
	if err != nil || p.Exists || p.Content != "" || p.Path != filepath.Join(dir, id+".md") {
		t.Fatalf("missing plan: %+v %v", p, err)
	}
	p, err = ps.Write(id, "# Plan\n1. x\n")
	if err != nil || !p.Exists || p.Content != "# Plan\n1. x\n" || p.UpdatedAt.IsZero() {
		t.Fatalf("write: %+v %v", p, err)
	}
	if fi, err := os.Stat(p.Path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("plan file mode: %v %v", fi, err)
	}
	if p, _ = ps.Write(id, "v2"); p.Content != "v2" {
		t.Fatalf("rewrite: %+v", p)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("temporary files left behind: %v", entries)
	}
	for _, bad := range []string{"", "../x", "ses_../../etc/passwd", "abc"} {
		if _, err := ps.Path(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("Path(%q): %v", bad, err)
		}
		if _, err := ps.Write(bad, "x"); !errors.Is(err, ErrInvalid) {
			t.Errorf("Write(%q): %v", bad, err)
		}
		if _, err := ps.Read(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("Read(%q): %v", bad, err)
		}
	}
	if _, err := ps.Write(id, strings.Repeat("x", MaxPlanBytes+1)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("oversized plan: %v", err)
	}
	if err := os.WriteFile(p.Path, []byte(strings.Repeat("x", MaxPlanBytes+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ps.Read(id); !errors.Is(err, ErrInvalid) {
		t.Fatalf("oversized file: %v", err)
	}
	if err := ps.Remove(id); err != nil {
		t.Fatal(err)
	}
	if err := ps.Remove(id); err != nil {
		t.Fatalf("second remove: %v", err)
	}
	var none *PlanStore
	if _, err := none.Path(id); !errors.Is(err, ErrInvalid) {
		t.Fatalf("nil store: %v", err)
	}
	if err := none.Remove(id); err == nil {
		t.Fatal("nil store remove")
	}
}

// Claude Code's AskUserQuestion result texts and multiSelect (TOOL-35).
func TestQuestionResultTexts(t *testing.T) {
	p := QuestionPayload{Questions: []Question{{Question: "Which DB?"}, {Question: "Which cache?"}}}
	a := QuestionAnswer{Answers: map[string]AnswerValue{"Which DB?": {Labels: []string{"SQLite"}}, "Which cache?": {Labels: []string{"A", "B"}}}}
	if got := QuestionResult(p, a); got != `Your questions have been answered: "Which DB?"="SQLite", "Which cache?"="A, B". You can now continue with these answers in mind.` {
		t.Fatal(got)
	}
	// HEAD-44: the same result as an object, for print mode's
	// tool_use_result; with nobody to ask, every question is skipped.
	asked := json.RawMessage(`{"questions":[{"question":"Which DB?"},{"question":"Which cache?"}]}`)
	obj, _ := json.Marshal(questionResultObject(asked, p, &a))
	if string(obj) != `{"answers":{"Which DB?":"SQLite","Which cache?":"A, B"},"questions":[{"question":"Which DB?"},{"question":"Which cache?"}]}` {
		t.Fatalf("object: %s", obj)
	}
	obj, _ = json.Marshal(questionResultObject(asked, p, nil))
	if string(obj) != `{"annotations":{"Which DB?":{"unanswered":"skipped"},"Which cache?":{"unanswered":"skipped"}},"answers":{},"questions":[{"question":"Which DB?"},{"question":"Which cache?"}]}` {
		t.Fatalf("nobody to ask: %s", obj)
	}
	a.Answers["Which cache?"] = AnswerValue{Other: "none"}
	if got := QuestionResult(p, a); !strings.HasPrefix(got, `The user answered: "Which DB?"="SQLite", "Which cache?"="none". Read the answers carefully`) {
		t.Fatal(got)
	}
	in := json.RawMessage(`{"questions":[{"question":"Q?","header":"H","multiSelect":true,"options":[{"label":"a"},{"label":"b"}]}]}`)
	var out QuestionPayload
	if err := decodeStrict(builtin.NormalizeAskInput(in), &out); err != nil || !out.Questions[0].MultiSelect {
		t.Fatalf("multiSelect: %v %+v", err, out)
	}
}

// Option previews and answer annotations (TOOL-60, TOOL-61): the preview
// is accepted in the input, the annotations are checked against the
// questions, and the result text is Claude Code's.
func TestQuestionPreviewsAndAnnotations(t *testing.T) {
	in := json.RawMessage(`{"questions":[{"question":"Which layout?","header":"Layout","options":[` +
		`{"label":"Grid","description":"Cards","preview":"+--+--+\n|a |b |\n+--+--+"},` +
		`{"label":"List","preview":"- a\n- b"}]},` +
		`{"question":"Which DB?","header":"DB","options":[{"label":"SQLite"},{"label":"Postgres"}]}]}`)
	var p QuestionPayload
	if err := decodeStrict(builtin.NormalizeAskInput(in), &p); err != nil {
		t.Fatal(err)
	}
	if err := p.Validate(); err != nil || p.Questions[0].Options[1].Preview != "- a\n- b" {
		t.Fatalf("validate: %v %+v", err, p)
	}
	big := p
	big.Questions = append([]Question{}, p.Questions...)
	big.Questions[1].Options = []Option{{Label: "x", Preview: strings.Repeat("p", MaxPreviewText+1)}, {Label: "y"}}
	if err := big.Validate(); !errors.Is(err, ErrInvalid) {
		t.Fatalf("oversized preview: %v", err)
	}

	raw := json.RawMessage(`{"answers":{"Which layout?":"Grid","Which DB?":"SQLite"},` +
		`"annotations":{"Which layout?":{"preview":"+--+--+\n|a |b |\n+--+--+"},"Which DB?":{}}}`)
	a, norm, err := ParseQuestionAnswer(p, raw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(norm), `"annotations":{"Which layout?":{"preview":`) || strings.Contains(string(norm), `"Which DB?":{}`) {
		t.Fatalf("normalised: %s", norm)
	}
	want := "Your questions have been answered: \"Which layout?\"=\"Grid\" selected preview:\n+--+--+\n|a |b |\n+--+--+, \"Which DB?\"=\"SQLite\". You can now continue with these answers in mind."
	if got := QuestionResult(p, a); got != want {
		t.Fatalf("result:\n%s\nwant:\n%s", got, want)
	}
	// Notes make it "The user answered: …".
	a.Annotations["Which DB?"] = Annotation{Notes: "only for dev"}
	want = "The user answered: \"Which layout?\"=\"Grid\" selected preview:\n+--+--+\n|a |b |\n+--+--+, \"Which DB?\"=\"SQLite\" notes: only for dev. Read the answers carefully — they may request clarification, changes, or that you not proceed — and follow what they actually say."
	if got := QuestionResult(p, a); got != want {
		t.Fatalf("result with notes:\n%s", got)
	}

	for name, bad := range map[string]string{
		"unknown question":        `{"answers":{"Which layout?":"Grid","Which DB?":"SQLite"},"annotations":{"Nope?":{"notes":"x"}}}`,
		"foreign preview":         `{"answers":{"Which layout?":"Grid","Which DB?":"SQLite"},"annotations":{"Which layout?":{"preview":"made up"}}}`,
		"long notes":              `{"answers":{"Which layout?":"Grid","Which DB?":"SQLite"},"annotations":{"Which DB?":{"notes":"` + strings.Repeat("n", MaxNotesText+1) + `"}}}`,
		"answered and unanswered": `{"answers":{"Which layout?":"Grid","Which DB?":"SQLite"},"annotations":{"Which DB?":{"unanswered":"skipped"}}}`,
	} {
		if _, _, err := ParseQuestionAnswer(p, json.RawMessage(bad)); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Claude Code 2.1.351 (parity scenario sdk/unanswered and its
	// probes): a skipped question is named as skipped, a dismissed one
	// is not shown; with nothing answered the result says so.
	some, _, err := ParseQuestionAnswer(p, json.RawMessage(`{"answers":{"Which layout?":"Grid"},"annotations":{"Which DB?":{"unanswered":"skipped"}}}`))
	if err != nil {
		t.Fatalf("one question left open: %v", err)
	}
	if got, want := QuestionResult(p, some), `The user answered: "Which layout?"="Grid". Read the answers carefully — they may request clarification, changes, or that you not proceed — and follow what they actually say. The user skipped question 2; a skip is not a yes.`; got != want {
		t.Fatalf("result:\n%s\nwant:\n%s", got, want)
	}
	dismissed, _, err := ParseQuestionAnswer(p, json.RawMessage(`{"answers":{"Which layout?":"Grid"},"annotations":{"Which DB?":{"unanswered":"dismissed"}}}`))
	if err != nil {
		t.Fatalf("one question dismissed: %v", err)
	}
	if got, want := QuestionResult(p, dismissed), `Your questions have been answered: "Which layout?"="Grid". You can now continue with these answers in mind.`; got != want {
		t.Fatalf("dismissed:\n%s\nwant:\n%s", got, want)
	}
	chat, _, err := ParseQuestionAnswer(p, json.RawMessage(`{"answers":{"Which layout?":"Grid"},"annotations":{"Which DB?":{"unanswered":"replied_in_chat"}}}`))
	if err != nil {
		t.Fatalf("replied in chat: %v", err)
	}
	if got, want := QuestionResult(p, chat), `[From the app, not the user: a chat message closed these questions before their answers were submitted, nothing was refused. Chosen on the card so far: {"Which layout?":"Grid"}. The user's message follows this result. If you do not see it yet, end your turn now; it will start your next turn. Go by that message, and by these choices where it says nothing else. Do not ask the same questions again.]`; got != want {
		t.Fatalf("replied in chat:\n%s\nwant:\n%s", got, want)
	}
	none, _, err := ParseQuestionAnswer(p, json.RawMessage(`{"answers":{},"annotations":{"Which layout?":{"unanswered":"skipped"},"Which DB?":{"unanswered":"skipped"}}}`))
	if err != nil {
		t.Fatalf("nothing answered: %v", err)
	}
	if got := QuestionResult(p, none); got != "The user did not answer the questions." {
		t.Fatalf("result with nothing answered: %s", got)
	}
}
