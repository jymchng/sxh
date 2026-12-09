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
	// A command that reads outside the working directories offers the
	// session answer "Yes, allow reading from /etc from this project".
	req := tools.CheckRequest{SessionID: sess.ID, TurnID: "trn_" + hexStr(), Tool: "Bash",
		Resource: "cat /etc/hosts", Effects: []tools.Effect{tools.EffectShell}, CallID: "c1"}

	// A rejected in-transaction step rolls the whole decision back.
	id, done := askFor(t, svc, req)
	boom := errors.New("boom")
	if _, err := svc.DecideWith(ctx, id, "alice", DecideOptions{Approved: true, Scope: ScopeSession,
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
	if _, err := svc.DecideWith(ctx, id, "alice", DecideOptions{Approved: true, Rule: &RuleSpec{ToolPattern: "Bash"}}); !errors.Is(err, ErrInvalidDecision) {
		t.Fatalf("rule with scope once: %v", err)
	}
	if _, err := svc.DecideWith(ctx, id, "alice", DecideOptions{Approved: false, Scope: ScopeSession}); !errors.Is(err, ErrInvalidDecision) {
		t.Fatalf("scoped denial: %v", err)
	}
	if _, err := svc.DecideWith(ctx, id, "alice", DecideOptions{Approved: true, Scope: ScopeSession,
		Rule: &RuleSpec{ToolPattern: "Bash", ResourcePattern: "make *"}}); !errors.Is(err, ErrInvalidDecision) {
		t.Fatalf("rule not covering the call: %v", err)
	}

	// A scope the request does not offer.
	for _, scope := range []string{ScopeWorkspace, ScopeLocal} {
		if _, err := svc.DecideWith(ctx, id, "alice", DecideOptions{Approved: true, Scope: scope}); !errors.Is(err, ErrInvalidDecision) {
			t.Fatalf("scope %s not offered: %v", scope, err)
		}
	}

	// A session approval with the offered rule writes the grant and
	// the InTx step in the decision's transaction.
	ranInTx := false
	p, err := svc.DecideWith(ctx, id, "alice", DecideOptions{Approved: true, Scope: ScopeSession, ThenMode: "acceptEdits",
		InTx: func(context.Context, *sqlite.Tx, *permission.Request) error { ranInTx = true; return nil }})
	if err != nil || !ranInTx || p.State != permission.Approved {
		t.Fatalf("decide: %v ran=%v %+v", err, ranInTx, p)
	}
	if ok := <-done; !ok {
		t.Fatal("approved call was not allowed")
	}
	grants, _ := (sqlite.GrantRepo{}).ActiveForTx(ctx, db.SQL(), sess.ID, sess.WorkspacePath)
	if len(grants) != 1 || grants[0].Scope != ScopeSession || grants[0].ToolPattern != "Read" || grants[0].ResourcePattern != "/etc/*" || grants[0].SourceApprovalID != id {
		t.Fatalf("grants = %+v", grants)
	}
	d, err := svc.Detail(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var applied map[string]any
	_ = json.Unmarshal(d.Applied, &applied)
	if applied["scope"] != "session" || applied["grant_id"] != grants[0].ID || applied["then_mode"] != "acceptEdits" {
		t.Fatalf("applied = %s", d.Applied)
	}
	if evs := storeTypes(t, db, sess.ID, event.PermissionGrantAdded); len(evs) != 1 {
		t.Fatalf("grant_added events = %d", len(evs))
	}

	// The grant now covers reads in that directory: the next command
	// there is asked about as any command is, with the rule answer.
	req.Resource, req.CallID = "cat /etc/passwd", "c2"
	id, done = askFor(t, svc, req)
	d, err = svc.Detail(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if o := offeredOption(d, ScopeLocal); o == nil || o.Label != "Yes, and don’t ask again for: cat *" || offeredOption(d, ScopeSession) != nil {
		t.Fatalf("offered after the grant: %s", d.GrantOptions)
	}
	if _, err := svc.Decide(ctx, id, "alice", true, ""); err != nil {
		t.Fatal(err)
	}
	<-done

	// "Yes, and don't ask again for: npm test *": the decision records
	// the rules for the project's local settings file (the application
	// writes them) and adds no grant to the database.
	req.Resource, req.CallID = "npm test --watch", "c3"
	id, done = askFor(t, svc, req)
	d, err = svc.Detail(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if o := offeredOption(d, ScopeLocal); o == nil || o.Label != "Yes, and don’t ask again for: npm test *" {
		t.Fatalf("offered %s", d.GrantOptions)
	}
	if _, err := svc.DecideWith(ctx, id, "alice", DecideOptions{Approved: true, Scope: ScopeLocal}); err != nil {
		t.Fatal(err)
	}
	if ok := <-done; !ok {
		t.Fatal("approved call was not allowed")
	}
	d, _ = svc.Detail(ctx, id)
	var local struct {
		Scope string   `json:"scope"`
		Rules []string `json:"settings_rules"`
		Grant string   `json:"grant_id"`
	}
	_ = json.Unmarshal(d.Applied, &local)
	if local.Scope != "local" || len(local.Rules) != 1 || local.Rules[0] != "Bash(npm test *)" || local.Grant != "" {
		t.Fatalf("applied = %s", d.Applied)
	}
	if g, _ := (sqlite.GrantRepo{}).ActiveForTx(ctx, db.SQL(), sess.ID, sess.WorkspacePath); len(g) != 1 {
		t.Fatalf("a local answer added a grant: %+v", g)
	}
}

func TestConfigRulesByEffectAndResource(t *testing.T) {
	rules := append(config.DefaultPermissionRules(),
		config.RuleConfig{Tools: []string{"Bash"}, Resources: []string{"git status *", "ls *"}, Effect: "allow"},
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
	if v := check("Write", "a.txt", tools.EffectWrite); v.Effect != Ask {
		t.Fatalf("Write = %+v", v)
	}
	if v := check("git_commit", "", tools.EffectWrite); v.Effect != Ask {
		t.Fatalf("git_commit = %+v", v)
	}
	if v := check("Read", "a.txt", tools.EffectRead); v.Effect != Allow {
		t.Fatalf("Read = %+v", v)
	}
	if v := check("Bash", "git status -s", tools.EffectShell); v.Effect != Allow {
		t.Fatalf("git status = %+v", v)
	}
	if v := check("Bash", "git push", tools.EffectShell); v.Effect != Ask {
		t.Fatalf("git push = %+v", v)
	}
	if v := check("WebFetch", "https://x", tools.EffectNetwork); v.Effect != Deny {
		t.Fatalf("network = %+v", v)
	}
	// The name-only engine view skips effect- and resource-scoped rules.
	if d := svc.Engine().Evaluate("Write", "a.txt"); d.Effect != Allow {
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
	ok, reason, err := svc.Check(ctx, tools.CheckRequest{SessionID: child.ID, Tool: "Write", Resource: "a.go", Effects: []tools.Effect{tools.EffectWrite}})
	if err != nil || ok || reason != PlanDenyReason("Write") {
		t.Fatalf("child write: %v %v %q", ok, err, reason)
	}
	// Reads still run, without a prompt.
	if ok, _, err := svc.Check(ctx, tools.CheckRequest{SessionID: child.ID, Tool: "Read", Resource: "a.go", Effects: []tools.Effect{tools.EffectRead}}); err != nil || !ok {
		t.Fatalf("child read: %v %v", ok, err)
	}
}
