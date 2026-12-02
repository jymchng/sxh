package permissions

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/permission"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
)

// askFor starts a gated call that asks and returns its approval id and
// a channel with the outcome.
func askFor(t *testing.T, svc *Service, req tools.CheckRequest) (string, <-chan bool) {
	t.Helper()
	out := make(chan bool, 1)
	go func() {
		ok, _, _ := svc.Check(context.Background(), req)
		out <- ok
	}()
	var id string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && id == "" {
		if list, err := svc.List(context.Background(), req.SessionID, "PENDING"); err == nil && len(list) > 0 {
			id = list[0].ID
		}
		time.Sleep(5 * time.Millisecond)
	}
	if id == "" {
		t.Fatal("no approval")
	}
	return id, out
}

func storedSession(t *testing.T, db *sqlite.DB, ws string) *session.Session {
	t.Helper()
	sess := session.New("s", ws)
	if err := (sqlite.SessionRepo{}).InsertTx(context.Background(), db.SQL(), sess); err != nil {
		t.Fatal(err)
	}
	return sess
}

func TestDecideWithScopesGrantsAndInTx(t *testing.T) {
	svc, db, _ := newTestService(t, 10*time.Second, config.DefaultPermissionRules(), nil)
	ctx := context.Background()
	sess := storedSession(t, db, "/work/proj")
	req := tools.CheckRequest{SessionID: sess.ID, TurnID: "trn_" + hexStr(), Tool: "execute_shell",
		Resource: "npm test --watch", Effects: []tools.Effect{tools.EffectShell}, CallID: "c1"}

	// A rejected in-transaction step rolls the whole decision back.
	id, done := askFor(t, svc, req)
	boom := errors.New("boom")
	if _, err := svc.DecideWith(ctx, id, "alice", DecideOptions{Approved: true, Scope: ScopeWorkspace,
		InTx: func(context.Context, *sqlite.Tx, *permission.Request) error { return boom }}); !errors.Is(err, boom) {
		t.Fatalf("InTx error: %v", err)
	}
	if p, _ := svc.Get(ctx, id); p.State != permission.Pending {
		t.Fatalf("state after rollback = %s", p.State)
	}
	if g, _ := (sqlite.GrantRepo{}).ActiveForTx(ctx, db.SQL(), sess.ID, sess.WorkspacePath); len(g) != 0 {
		t.Fatalf("grant survived the rollback: %+v", g)
	}

	// Invalid decisions.
	if _, err := svc.DecideWith(ctx, id, "alice", DecideOptions{Approved: true, Scope: "forever"}); !errors.Is(err, ErrInvalidDecision) {
		t.Fatalf("bad scope: %v", err)
	}
	if _, err := svc.DecideWith(ctx, id, "alice", DecideOptions{Approved: true, Rule: &RuleSpec{ToolPattern: "execute_shell"}}); !errors.Is(err, ErrInvalidDecision) {
		t.Fatalf("rule with scope once: %v", err)
	}
	if _, err := svc.DecideWith(ctx, id, "alice", DecideOptions{Approved: false, Scope: ScopeSession}); !errors.Is(err, ErrInvalidDecision) {
		t.Fatalf("scoped denial: %v", err)
	}
	if _, err := svc.DecideWith(ctx, id, "alice", DecideOptions{Approved: true, Scope: ScopeSession,
		Rule: &RuleSpec{ToolPattern: "execute_shell", ResourcePattern: "make *"}}); !errors.Is(err, ErrInvalidDecision) {
		t.Fatalf("rule not covering the call: %v", err)
	}

	// A workspace approval with the offered rule writes the grant and
	// the InTx step in the decision's transaction.
	ranInTx := false
	p, err := svc.DecideWith(ctx, id, "alice", DecideOptions{Approved: true, Scope: ScopeWorkspace, ThenMode: "acceptEdits",
		InTx: func(context.Context, *sqlite.Tx, *permission.Request) error { ranInTx = true; return nil }})
	if err != nil || !ranInTx || p.State != permission.Approved {
		t.Fatalf("decide: %v ran=%v %+v", err, ranInTx, p)
	}
	if ok := <-done; !ok {
		t.Fatal("approved call was not allowed")
	}
	grants, _ := (sqlite.GrantRepo{}).ActiveForTx(ctx, db.SQL(), sess.ID, sess.WorkspacePath)
	if len(grants) != 1 || grants[0].Scope != ScopeWorkspace || grants[0].ResourcePattern != "npm test *" || grants[0].SourceApprovalID != id {
		t.Fatalf("grants = %+v", grants)
	}
	d, err := svc.Detail(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var applied map[string]any
	_ = json.Unmarshal(d.Applied, &applied)
	if applied["scope"] != "workspace" || applied["grant_id"] != grants[0].ID || applied["then_mode"] != "acceptEdits" {
		t.Fatalf("applied = %s", d.Applied)
	}
	if evs := storeTypes(t, db, sess.ID, event.PermissionGrantAdded); len(evs) != 1 {
		t.Fatalf("grant_added events = %d", len(evs))
	}

	// The grant now covers the same command family without asking.
	req.Resource, req.CallID = "npm test", "c2"
	if ok, reason, err := svc.Check(ctx, req); err != nil || !ok {
		t.Fatalf("granted call: %v %v %s", ok, err, reason)
	}
}

func TestConfigRulesByEffectAndResource(t *testing.T) {
	rules := append(config.DefaultPermissionRules(),
		config.RuleConfig{Tools: []string{"execute_shell"}, Resources: []string{"git status *", "ls *"}, Effect: "allow"},
		config.RuleConfig{Effects: []string{"network"}, Effect: "deny"},
	)
	svc, _, _ := newTestService(t, time.Minute, rules, nil)
	ctx := context.Background()
	sid := "ses_" + hexStr()
	check := func(tool, resource string, fx ...tools.Effect) Verdict {
		_, v, err := svc.evaluate(ctx, tools.CheckRequest{SessionID: sid, Tool: tool, Resource: resource, Effects: fx})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if v := check("write_file", "a.txt", tools.EffectWrite); v.Effect != Ask {
		t.Fatalf("write_file = %+v", v)
	}
	if v := check("git_commit", "", tools.EffectWrite); v.Effect != Ask {
		t.Fatalf("git_commit = %+v", v)
	}
	if v := check("read_file", "a.txt", tools.EffectRead); v.Effect != Allow {
		t.Fatalf("read_file = %+v", v)
	}
	if v := check("execute_shell", "git status -s", tools.EffectShell); v.Effect != Allow {
		t.Fatalf("git status = %+v", v)
	}
	if v := check("execute_shell", "git push", tools.EffectShell); v.Effect != Ask {
		t.Fatalf("git push = %+v", v)
	}
	if v := check("web_fetch", "https://x", tools.EffectNetwork); v.Effect != Deny {
		t.Fatalf("network = %+v", v)
	}
	// The name-only engine view skips effect- and resource-scoped rules.
	if d := svc.Engine().Evaluate("write_file", "a.txt"); d.Effect != Allow {
		t.Fatalf("engine view = %+v", d)
	}
}

// PLAN-05: a child session of a session in plan mode is in plan mode
// itself, whatever its own setting, and cannot leave it.
func TestChildInheritsPlanMode(t *testing.T) {
	svc, db, _ := newTestService(t, time.Minute, config.DefaultPermissionRules(), nil)
	ctx := context.Background()
	parent := session.New("parent", "/work/proj")
	parent.Config[SessionConfigKey] = string(ModePlan)
	if err := (sqlite.SessionRepo{}).InsertTx(ctx, db.SQL(), parent); err != nil {
		t.Fatal(err)
	}
	child := session.New("child", "/work/proj")
	child.Lineage = session.Lineage{Kind: session.KindSubagent, ParentSessionID: parent.ID}
	child.Config[SessionConfigKey] = string(ModeBypass)
	if err := (sqlite.SessionRepo{}).InsertTx(ctx, db.SQL(), child); err != nil {
		t.Fatal(err)
	}
	if m, src := svc.ModeOf(ctx, db.SQL(), child); m != ModePlan || src != ModeSourceParent {
		t.Fatalf("child mode = %s (%s)", m, src)
	}
	ok, reason, err := svc.Check(ctx, tools.CheckRequest{SessionID: child.ID, Tool: "write_file", Resource: "a.go", Effects: []tools.Effect{tools.EffectWrite}})
	if err != nil || ok || reason != PlanDenyReason("write_file") {
		t.Fatalf("child write: %v %v %q", ok, err, reason)
	}
	// Reads still run, without a prompt.
	if ok, _, err := svc.Check(ctx, tools.CheckRequest{SessionID: child.ID, Tool: "read_file", Resource: "a.go", Effects: []tools.Effect{tools.EffectRead}}); err != nil || !ok {
		t.Fatalf("child read: %v %v", ok, err)
	}
}
