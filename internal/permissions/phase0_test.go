package permissions

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/permission"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
)

// wakeSink is a sink that also implements Wake (B16).
type wakeSink struct {
	sink
	n atomic.Int64
}

func (w *wakeSink) Wake()        { w.n.Add(1) }
func (w *wakeSink) wakes() int64 { return w.n.Load() }

func newWakeService(t *testing.T, ttl time.Duration, rules []config.RuleConfig, hook TurnHook) (*Service, *sqlite.DB, *wakeSink) {
	t.Helper()
	svc, db, _ := newTestService(t, ttl, rules, hook)
	ws := &wakeSink{}
	svc.broker = ws
	return svc, db, ws
}

func waitPending(t *testing.T, svc *Service, sid string) *permission.Request {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		pending, err := svc.List(context.Background(), sid, "PENDING")
		if err == nil && len(pending) == 1 {
			return pending[0]
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("approval request not created")
	return nil
}

var askShell = []config.RuleConfig{{Tools: []string{"execute_shell"}, Effect: "ask"}}

func waitFor(t *testing.T, msg string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal(msg)
}

// B9 + B16: the approval carries the call context, the requested payload
// exposes it, and the dispatcher is woken after each service transaction.
func TestApprovalCarriesCallContextAndWakes(t *testing.T) {
	svc, db, ws := newWakeService(t, 5*time.Second, askShell, nil)
	sid, tid := "ses_"+hexStr(), "trn_"+hexStr()
	res := make(chan bool, 1)
	go func() {
		ok, _, _ := svc.Check(context.Background(), tools.CheckRequest{
			SessionID: sid, TurnID: tid, Tool: "execute_shell", Operation: "execute",
			Resource: "rm -rf build", RequestedBy: "agent",
			CallID: "toolu_42", Input: json.RawMessage(`{"command":"rm -rf build"}`),
			Summary: "rm -rf build", Effects: []tools.Effect{tools.EffectShell},
		})
		res <- ok
	}()
	p := waitPending(t, svc, sid)
	if p.CallID != "toolu_42" || p.Summary != "rm -rf build" || string(p.Input) != `{"command":"rm -rf build"}` {
		t.Fatalf("approval context not stored: call=%q summary=%q input=%s", p.CallID, p.Summary, p.Input)
	}
	waitFor(t, "approval insert must wake the dispatcher", func() bool { return ws.wakes() >= 1 })
	evs := storeTypes(t, db, sid, event.PermissionRequested)
	if len(evs) != 1 {
		t.Fatalf("requested events: %d", len(evs))
	}
	var req map[string]any
	if err := json.Unmarshal(evs[0].Payload, &req); err != nil {
		t.Fatal(err)
	}
	in, _ := req["input"].(map[string]any)
	effects, _ := req["effects"].([]any)
	if req["call_id"] != "toolu_42" || req["summary"] != "rm -rf build" || in["command"] != "rm -rf build" ||
		len(effects) != 1 || effects[0] != "shell" || req["approval_id"] != p.ID || req["turn_id"] != tid ||
		req["resource"] != "rm -rf build" || req["expires_at"] == nil {
		t.Fatalf("requested payload: %v", req)
	}

	before := ws.wakes()
	if _, err := svc.Decide(context.Background(), p.ID, "alice", true, "fine"); err != nil {
		t.Fatal(err)
	}
	if ws.wakes() <= before {
		t.Fatal("decide must wake the dispatcher")
	}
	if ok := <-res; !ok {
		t.Fatal("approved check must return true")
	}
	evs = storeTypes(t, db, sid, event.PermissionApproved)
	var dec map[string]any
	_ = json.Unmarshal(evs[0].Payload, &dec)
	if dec["resolved_by"] != "alice" || dec["note"] != "fine" || dec["call_id"] != "toolu_42" || dec["state"] != "APPROVED" {
		t.Fatalf("approved payload: %v", dec)
	}
	// Stored and reloaded with the context intact.
	got, err := svc.Get(context.Background(), p.ID)
	if err != nil || got.CallID != "toolu_42" || got.State != permission.Approved {
		t.Fatalf("reload: %+v %v", got, err)
	}
}

func TestTimeoutWakesAndExpires(t *testing.T) {
	svc, db, ws := newWakeService(t, 60*time.Millisecond, askShell, nil)
	sid := "ses_" + hexStr()
	ok, reason, err := svc.Check(context.Background(), tools.CheckRequest{SessionID: sid, TurnID: "trn_t", Tool: "execute_shell"})
	if ok || err != nil || reason != "approval timed out" {
		t.Fatalf("timeout: %v %v %q", ok, err, reason)
	}
	if ws.wakes() < 2 {
		t.Fatalf("insert and expiry must both wake: %d", ws.wakes())
	}
	if n := len(storeTypes(t, db, sid, event.PermissionExpired)); n != 1 {
		t.Fatalf("expired events: %d", n)
	}
}

// A system resolution never overwrites a decision committed first.
func TestSystemResolutionDoesNotOverwriteDecision(t *testing.T) {
	svc, db, _ := newWakeService(t, time.Hour, askShell, nil)
	sid := "ses_" + hexStr()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_, _, _ = svc.Check(ctx, tools.CheckRequest{SessionID: sid, TurnID: "trn_o", Tool: "execute_shell"})
	}()
	p := waitPending(t, svc, sid)
	if _, err := svc.Decide(context.Background(), p.ID, "alice", false, "no"); err != nil {
		t.Fatal(err)
	}
	cur, resolved, err := svc.resolveSystem(context.Background(), p.ID, permission.Expired, "approval timeout", event.PermissionExpired, nil)
	if err != nil || resolved || cur.State != permission.Denied {
		t.Fatalf("system resolution overwrote decision: resolved=%v state=%v err=%v", resolved, cur.State, err)
	}
	if n := len(storeTypes(t, db, sid, event.PermissionExpired)); n != 0 {
		t.Fatalf("no expiry event expected: %d", n)
	}
}

func TestCancelPendingForTurn(t *testing.T) {
	var mu sync.Mutex
	var hooks []turn.Status
	svc, db, ws := newWakeService(t, time.Hour, askShell, func(_, _ string, to turn.Status) error {
		mu.Lock()
		hooks = append(hooks, to)
		mu.Unlock()
		return nil
	})
	sid := "ses_" + hexStr()
	type result struct {
		ok     bool
		reason string
		err    error
	}
	res := make(chan result, 1)
	go func() {
		ok, reason, err := svc.Check(context.Background(), tools.CheckRequest{SessionID: sid, TurnID: "trn_c", Tool: "execute_shell"})
		res <- result{ok, reason, err}
	}()
	waitPending(t, svc, sid)
	// Another turn's approval is untouched.
	go func() {
		_, _, _ = svc.Check(context.Background(), tools.CheckRequest{SessionID: sid, TurnID: "trn_other", Tool: "execute_shell"})
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if pending, _ := svc.List(context.Background(), sid, "PENDING"); len(pending) == 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	before := ws.wakes()
	n, err := svc.CancelPendingForTurn(context.Background(), "trn_c", "turn cancelled")
	if err != nil || n != 1 {
		t.Fatalf("cancel: n=%d err=%v", n, err)
	}
	if ws.wakes() <= before {
		t.Fatal("cancel must wake the dispatcher")
	}
	select {
	case r := <-res:
		if r.ok || r.err != nil || r.reason != "approval cancelled: turn cancelled" {
			t.Fatalf("waiter result: %+v", r)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waiting execution was not released")
	}
	mu.Lock()
	for _, h := range hooks {
		if h == turn.Running {
			mu.Unlock()
			t.Fatal("a cancelled approval must not move the turn back to RUNNING")
		}
	}
	mu.Unlock()
	evs := storeTypes(t, db, sid, event.PermissionCancelled)
	if len(evs) != 1 {
		t.Fatalf("cancelled events: %d", len(evs))
	}
	var p map[string]any
	_ = json.Unmarshal(evs[0].Payload, &p)
	if p["reason"] != "turn cancelled" || p["turn_id"] != "trn_c" {
		t.Fatalf("payload: %v", p)
	}
	if pending, _ := svc.List(context.Background(), sid, "PENDING"); len(pending) != 1 || pending[0].TurnID != "trn_other" {
		t.Fatalf("other turn's approval must stay pending: %+v", pending)
	}
	// Idempotent, and a no-op during shutdown.
	if n, err := svc.CancelPendingForTurn(context.Background(), "trn_c", ""); n != 0 || err != nil {
		t.Fatalf("second cancel: %d %v", n, err)
	}
	svc.SetShutdown(true)
	if n, err := svc.CancelPendingForTurn(context.Background(), "trn_other", ""); n != 0 || err != nil {
		t.Fatalf("shutdown cancel must be a no-op: %d %v", n, err)
	}
	if _, err := svc.Decide(context.Background(), evs[0].ID, "x", true, ""); err == nil {
		// evs[0].ID is an event id, not an approval id: must be unknown.
		t.Fatal("expected unknown approval")
	} else if !errors.Is(err, ErrUnknownApproval) {
		t.Fatalf("unexpected error: %v", err)
	}
}

// B18: the most specific matching rule wins regardless of order; ties go
// deny > ask > allow.
func TestEngineMostSpecificWins(t *testing.T) {
	mk := func(rules ...config.RuleConfig) *Engine {
		t.Helper()
		e, err := NewEngine(config.Permissions{DefaultEffect: "allow", Rules: rules})
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	r := func(effect string, tools ...string) config.RuleConfig {
		return config.RuleConfig{Tools: tools, Effect: effect}
	}
	cases := []struct {
		name  string
		e     *Engine
		tool  string
		want  Effect
		match string
	}{
		{"exact beats earlier glob", mk(r("deny", "*"), r("allow", "read_file")), "read_file", Allow, "read_file"},
		{"exact beats later glob", mk(r("allow", "read_file"), r("deny", "*")), "read_file", Allow, "read_file"},
		{"longer glob beats shorter", mk(r("deny", "g*"), r("allow", "git_*")), "git_status", Allow, "git_*"},
		{"longer glob beats shorter reversed", mk(r("allow", "git_*"), r("deny", "g*")), "git_status", Allow, "git_*"},
		{"tie deny beats allow", mk(r("allow", "*_file"), r("deny", "read_*")), "read_file", Deny, "read_*"},
		{"tie deny beats ask", mk(r("ask", "execute_shell"), r("deny", "execute_shell")), "execute_shell", Deny, "execute_shell"},
		{"tie ask beats allow", mk(r("allow", "*"), r("ask", "*")), "anything", Ask, "*"},
		{"class is not literal", mk(r("deny", "[rw]*"), r("allow", "r*")), "read_file", Allow, "r*"},
		{"no match uses default", mk(r("deny", "git_*")), "read_file", Allow, ""},
	}
	for _, c := range cases {
		d := c.e.Evaluate(c.tool, "")
		if d.Effect != c.want {
			t.Fatalf("%s: effect %s, want %s (%s)", c.name, d.Effect, c.want, d.Reason)
		}
		if c.match != "" && d.Reason != `matched rule "`+c.match+`"` {
			t.Fatalf("%s: reason %q, want rule %q", c.name, d.Reason, c.match)
		}
		if c.match == "" && d.Reason != "default policy" {
			t.Fatalf("%s: reason %q", c.name, d.Reason)
		}
	}
}

func TestSpecificity(t *testing.T) {
	cases := []struct {
		p     string
		exact bool
		lit   int
	}{
		{"read_file", true, 9},
		{"*", false, 0},
		{"git_*", false, 4},
		{"g?t", false, 2},
		{"[abc]x", false, 1},
		{"[]a]b", false, 1},
		{`a\*`, false, 2},
	}
	for _, c := range cases {
		exact, lit := specificity(c.p)
		if exact != c.exact || lit != c.lit {
			t.Fatalf("specificity(%q) = %v,%d want %v,%d", c.p, exact, lit, c.exact, c.lit)
		}
	}
}
