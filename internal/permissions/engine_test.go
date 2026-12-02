package permissions

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
)

func TestEngineEvaluation(t *testing.T) {
	e, err := NewEngine(config.Permissions{
		DefaultEffect: "deny",
		Rules: []config.RuleConfig{
			{Tools: []string{"read_file", "list_directory"}, Effect: "allow"},
			{Tools: []string{"execute_shell"}, Effect: "ask"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if d := e.Evaluate("read_file", ""); d.Effect != Allow {
		t.Fatalf("read_file: %v", d)
	}
	if d := e.Evaluate("execute_shell", "ls"); d.Effect != Ask {
		t.Fatalf("shell: %v", d)
	}
	if d := e.Evaluate("unknown_tool", ""); d.Effect != Deny {
		t.Fatalf("default: %v", d)
	}
	def := DefaultEngine()
	if def.Evaluate("execute_shell", "").Effect != Ask || def.Evaluate("read_file", "").Effect != Allow {
		t.Fatal("default engine policy wrong")
	}
}

func TestEngineConfigErrors(t *testing.T) {
	if _, err := NewEngine(config.Permissions{DefaultEffect: "maybe"}); err == nil {
		t.Fatal("bad default must fail")
	}
	if _, err := NewEngine(config.Permissions{DefaultEffect: "allow", Rules: []config.RuleConfig{{Tools: []string{"x"}, Effect: "zap"}}}); err == nil {
		t.Fatal("bad rule effect must fail")
	}
	if _, err := NewEngine(config.Permissions{DefaultEffect: "allow", Rules: []config.RuleConfig{{Tools: []string{"[bad"}, Effect: "allow"}}}); err == nil {
		t.Fatal("bad glob must fail")
	}
	if _, err := ParseEffect("nope"); err == nil {
		t.Fatal("ParseEffect must reject")
	}
}

// sink records published events for assertions.
type sink struct {
	mu        sync.Mutex
	durable   []events.Envelope
	ephemeral []string
}

func (s *sink) Durable(_ context.Context, sessionID, typ string, payload json.RawMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.durable = append(s.durable, events.Envelope{SessionID: sessionID, Type: typ, Payload: payload})
	return nil
}

func (s *sink) Ephemeral(_ context.Context, _, typ string, _ map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ephemeral = append(s.ephemeral, typ)
}

func (s *sink) durableTypes() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]int{}
	for _, e := range s.durable {
		out[e.Type]++
	}
	return out
}

// newTestService builds a service over a fresh in-memory SQLite database.
// storeTypes counts durable events of one type in the store.
func storeTypes(t *testing.T, db *sqlite.DB, sessionID, typ string) []events.Envelope {
	t.Helper()
	evs, err := sqlite.NewEventStore(db).Replay(context.Background(), sessionID, 0, 0, []string{typ})
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	return evs
}

func newTestService(t *testing.T, ttl time.Duration, rules []config.RuleConfig, hook TurnHook) (*Service, *sqlite.DB, *sink) {
	t.Helper()
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	dsn := fmt.Sprintf("file:sxh_perm_%s?mode=memory&cache=shared", hex.EncodeToString(b[:]))
	db, err := sqlite.Open(context.Background(), dsn, time.Second, 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := sqlite.Migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	repos := sqlite.NewRepos(db)
	engine, err := NewEngine(config.Permissions{DefaultEffect: "allow", Rules: rules})
	if err != nil {
		t.Fatal(err)
	}
	sk := &sink{}
	svc := NewService(engine, db, repos, sk, ttl)
	if hook != nil {
		svc.SetTurnHook(hook)
	}
	return svc, db, sk
}

func TestCheckAllowDenyFastPath(t *testing.T) {
	svc, _, _ := newTestService(t, time.Minute, []config.RuleConfig{
		{Tools: []string{"read_file"}, Effect: "allow"},
		{Tools: []string{"execute_shell"}, Effect: "deny"},
	}, nil)
	req := tools.CheckRequest{SessionID: "ses_" + hexStr(), TurnID: "trn_" + hexStr(), Tool: "read_file"}
	approved, reason, err := svc.Check(context.Background(), req)
	if err != nil || !approved || reason == "" {
		t.Fatalf("allow: %v %v %s", approved, err, reason)
	}
	req.Tool = "execute_shell"
	approved, reason, err = svc.Check(context.Background(), req)
	if err != nil || approved || !strings.Contains(reason, "rule") {
		t.Fatalf("deny: %v %v %s", approved, err, reason)
	}
}

func TestApprovalFlowHappyPath(t *testing.T) {
	var hookCalls []turn.Status
	svc, db, _ := newTestService(t, 5*time.Second, []config.RuleConfig{
		{Tools: []string{"execute_shell"}, Effect: "ask"},
	}, func(sessionID, turnID string, to turn.Status) error {
		hookCalls = append(hookCalls, to)
		return nil
	})

	sid, tid := "ses_"+hexStr(), "trn_"+hexStr()
	result := make(chan struct{ ok bool }, 1)
	go func() {
		ok, _, err := svc.Check(context.Background(), tools.CheckRequest{SessionID: sid, TurnID: tid, Tool: "execute_shell"})
		if err != nil {
			t.Errorf("check: %v", err)
		}
		result <- struct{ ok bool }{ok}
	}()

	// Wait for the approval to appear.
	var approvalID string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		pending, err := svc.List(context.Background(), sid, "PENDING")
		if err == nil && len(pending) == 1 {
			approvalID = pending[0].ID
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if approvalID == "" {
		t.Fatal("approval request not created")
	}
	// The requested event is durable (store + outbox), not sink-routed.
	if evs := storeTypes(t, db, sid, event.PermissionRequested); len(evs) != 1 {
		t.Fatalf("permission.requested not persisted: %d", len(evs))
	}

	// Duplicate decision before resolution must be... still pending; decide now.
	if _, err := svc.Decide(context.Background(), approvalID, "alice", true, "looks safe"); err != nil {
		t.Fatalf("decide: %v", err)
	}
	// Double decision rejected.
	if _, err := svc.Decide(context.Background(), approvalID, "bob", true, ""); !errors.Is(err, ErrAlreadyResolved) {
		t.Fatalf("duplicate decision must fail, got %v", err)
	}

	select {
	case r := <-result:
		if !r.ok {
			t.Fatal("approved check must return true")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("check did not resume after decision")
	}
	if len(hookCalls) != 2 || hookCalls[0] != turn.WaitingForApproval || hookCalls[1] != turn.Running {
		t.Fatalf("turn hooks wrong: %v", hookCalls)
	}
	if evs := storeTypes(t, db, sid, event.PermissionApproved); len(evs) != 1 {
		t.Fatalf("permission.approved missing: %d", len(evs))
	}
}

func TestApprovalDenyPath(t *testing.T) {
	svc, _, _ := newTestService(t, 5*time.Second, []config.RuleConfig{
		{Tools: []string{"execute_shell"}, Effect: "ask"},
	}, nil)
	sid, tid := "ses_"+hexStr(), "trn_"+hexStr()
	res := make(chan bool, 1)
	go func() {
		ok, _, _ := svc.Check(context.Background(), tools.CheckRequest{SessionID: sid, TurnID: tid, Tool: "execute_shell"})
		res <- ok
	}()
	var approvalID string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		pending, _ := svc.List(context.Background(), sid, "PENDING")
		if len(pending) == 1 {
			approvalID = pending[0].ID
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := svc.Decide(context.Background(), approvalID, "alice", false, "too risky"); err != nil {
		t.Fatal(err)
	}
	select {
	case ok := <-res:
		if ok {
			t.Fatal("denied check must return false")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("deny did not resume check")
	}
}

func TestApprovalTimeout(t *testing.T) {
	svc, db, _ := newTestService(t, 80*time.Millisecond, []config.RuleConfig{
		{Tools: []string{"execute_shell"}, Effect: "ask"},
	}, nil)
	sid := "ses_" + hexStr()
	start := time.Now()
	ok, reason, err := svc.Check(context.Background(), tools.CheckRequest{SessionID: sid, TurnID: "trn_" + hexStr(), Tool: "execute_shell"})
	if err != nil || ok || !strings.Contains(reason, "timed out") {
		t.Fatalf("timeout: %v %v %s", ok, err, reason)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("timeout took too long")
	}
	if evs := storeTypes(t, db, sid, event.PermissionExpired); len(evs) != 1 {
		t.Fatalf("expiry event missing: %d", len(evs))
	}
	// The approval is expired: a late decision must fail.
	pending, _ := svc.List(context.Background(), sid, "")
	if len(pending) != 1 || pending[0].State.String() != "EXPIRED" {
		t.Fatalf("expired state: %+v", pending)
	}
	if _, err := svc.Decide(context.Background(), pending[0].ID, "late", true, ""); err == nil {
		t.Fatal("deciding expired approval must fail")
	}
}

func TestApprovalCancelledByCaller(t *testing.T) {
	svc, db, _ := newTestService(t, time.Minute, []config.RuleConfig{
		{Tools: []string{"execute_shell"}, Effect: "ask"},
	}, nil)
	sid := "ses_" + hexStr()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, _ = svc.Check(ctx, tools.CheckRequest{SessionID: sid, TurnID: "trn_x", Tool: "execute_shell"})
	}()
	waitPending(t, svc, sid)
	cancel()
	<-done
	cancelled, _ := svc.List(context.Background(), sid, "CANCELLED")
	if len(cancelled) != 1 || cancelled[0].State.String() != "CANCELLED" {
		t.Fatalf("caller cancellation must cancel the approval: %+v", cancelled)
	}
	// Cancellation is reported as permission.cancelled, never as expiry.
	evs := storeTypes(t, db, sid, event.PermissionCancelled)
	if len(evs) != 1 {
		t.Fatalf("permission.cancelled missing: %d", len(evs))
	}
	var p map[string]any
	_ = json.Unmarshal(evs[0].Payload, &p)
	if p["reason"] != ReasonExecutionCancelled || p["state"] != "CANCELLED" || p["resolved_by"] != "system" {
		t.Fatalf("cancelled payload: %v", p)
	}
	if n := len(storeTypes(t, db, sid, event.PermissionExpired)); n != 0 {
		t.Fatalf("cancellation must not emit permission.expired: %d", n)
	}
}

// B4: after a restart no execution can be waiting, so Recover cancels
// every pending approval durably; a late decision is rejected.
func TestRecoverCancelsPendingApprovals(t *testing.T) {
	svc, db, _ := newTestService(t, time.Hour, []config.RuleConfig{
		{Tools: []string{"execute_shell"}, Effect: "ask"},
	}, nil)
	sid := "ses_" + hexStr()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, _ = svc.Check(ctx, tools.CheckRequest{SessionID: sid, TurnID: "trn_r", Tool: "execute_shell"})
	}()
	waitPending(t, svc, sid)
	// Daemon shutdown: the waiting execution goes away without touching
	// the durable record.
	svc.SetShutdown(true)
	cancel()
	<-done
	if pending, _ := svc.List(context.Background(), sid, "PENDING"); len(pending) != 1 {
		t.Fatalf("shutdown must leave the approval pending: %d", len(pending))
	}

	// "Restart": a fresh service over the same database recovers.
	repos := sqlite.NewRepos(db)
	ws := &wakeSink{}
	svc2 := NewService(svc.Engine(), db, repos, ws, time.Hour)
	if err := svc2.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if pending, _ := svc2.List(context.Background(), sid, "PENDING"); len(pending) != 0 {
		t.Fatalf("pending after recover: %d", len(pending))
	}
	evs := storeTypes(t, db, sid, event.PermissionCancelled)
	if len(evs) != 1 {
		t.Fatalf("permission.cancelled after recover: %d", len(evs))
	}
	var p map[string]any
	_ = json.Unmarshal(evs[0].Payload, &p)
	if p["reason"] != ReasonDaemonRestart || p["turn_id"] != "trn_r" {
		t.Fatalf("recover payload: %v", p)
	}
	if ws.wakes() == 0 {
		t.Fatal("recover must wake the dispatcher")
	}
	cancelledList, _ := svc2.List(context.Background(), sid, "CANCELLED")
	if len(cancelledList) != 1 {
		t.Fatalf("cancelled list: %d", len(cancelledList))
	}
	if _, err := svc2.Decide(context.Background(), cancelledList[0].ID, "admin", true, ""); !errors.Is(err, ErrAlreadyResolved) {
		t.Fatalf("deciding a cancelled approval must conflict: %v", err)
	}
	// Recover is idempotent.
	if err := svc2.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := len(storeTypes(t, db, sid, event.PermissionCancelled)); n != 1 {
		t.Fatalf("second recover must not re-cancel: %d", n)
	}
}

func TestUnknownApproval(t *testing.T) {
	svc, _, _ := newTestService(t, time.Minute, nil, nil)
	if _, err := svc.Decide(context.Background(), "apr_doesnotexist0000000000", "x", true, ""); !errors.Is(err, ErrUnknownApproval) {
		t.Fatalf("unknown approval: %v", err)
	}
	// Unknown approval via sqlite.ErrNotFound wraps correctly.
	if _, err := svc.Get(context.Background(), "apr_missing000000000000000"); err == nil {
		t.Fatal("get must fail")
	}
}

func TestEngineAccessors(t *testing.T) {
	svc, _, _ := newTestService(t, time.Minute, []config.RuleConfig{{Tools: []string{"a"}, Effect: "deny"}}, nil)
	if len(svc.Engine().Rules()) != 1 || svc.Engine().DefaultEffect() != Allow {
		t.Fatal("accessors")
	}
	_ = Decision{Effect: Allow, Reason: "x"}.String()
}

const hexChars = "0123456789abcdef0123456789abcdef0123456789abcdef"

func hexStr() string { return hexChars[:24] }
