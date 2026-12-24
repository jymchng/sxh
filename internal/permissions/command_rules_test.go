package permissions

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
)

// TestCommandAllowedTools: a command turn's allowedTools rules allow
// matching calls of the turn and of the subagents it starts, while the
// turn runs (Claude Code 2.1.337's command permissions, /statusline).
func TestCommandAllowedTools(t *testing.T) {
	svc, db, _ := newTestService(t, 10*time.Second, config.DefaultPermissionRules(), nil)
	ctx := context.Background()
	sess := storedSession(t, db, "/work/proj")
	tr := turn.New(sess.ID, "/statusline")
	tr.Metadata = map[string]string{turn.MetaCommandName: "statusline", turn.MetaCommandAllowedTools: "Read(~/**)\nEdit(~/.sxh/settings.json)"}
	tr.Status = turn.Running
	if err := (sqlite.TurnRepo{}).InsertTx(ctx, db.SQL(), tr); err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(svc.home, ".sxh", "settings.json")
	edit := func(sid, tid string) Verdict {
		t.Helper()
		_, v, err := svc.evaluate(ctx, tools.CheckRequest{SessionID: sid, TurnID: tid, Tool: "Edit", Resource: settings,
			Effects: []tools.Effect{tools.EffectWrite}, Path: &tools.PathInfo{Given: settings, Abs: settings, Real: settings}})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if v := edit(sess.ID, tr.ID); v.Effect != Allow {
		t.Fatalf("the command turn: %+v", v)
	}
	if v := edit(sess.ID, "trn_other"); v.Effect == Allow {
		t.Fatalf("another turn: %+v", v)
	}
	// A subagent started by the turn.
	child := session.New("c", "/work/proj")
	child.Kind, child.ParentSessionID, child.ParentTurnID = session.KindSubagent, sess.ID, tr.ID
	if err := (sqlite.SessionRepo{}).InsertTx(ctx, db.SQL(), child); err != nil {
		t.Fatal(err)
	}
	if v := edit(child.ID, "trn_child"); v.Effect != Allow {
		t.Fatalf("the subagent: %+v", v)
	}
	// Once the turn ended the rules no longer apply.
	tr.Status = turn.Completed
	if err := (sqlite.TurnRepo{}).UpdateTx(ctx, db.SQL(), tr); err != nil {
		t.Fatal(err)
	}
	if v := edit(sess.ID, tr.ID); v.Effect == Allow {
		t.Fatalf("after the turn: %+v", v)
	}
}

// TestCommandRulesManagedOnly: under allowManagedPermissionRulesOnly
// (OWN-119; Claude Code 2.1.337 frontmatterToolGrantWithheldReason
// "managed_rules_only") the allowed-tools of a command turn and of a
// turn's skills allow nothing unless the daemon recorded them as coming
// from a trusted source. A turn with no such record grants nothing, in
// its subagents too; deny rules stay; without the setting all of them
// allow.
func TestCommandRulesManagedOnly(t *testing.T) {
	svc, db, _ := newTestService(t, 10*time.Second, config.DefaultPermissionRules(), nil)
	ctx := context.Background()
	managedOnly := true
	svc.SetSettingsSource(func(context.Context, string, string) SettingsView {
		return SettingsView{ManagedRulesOnly: managedOnly}
	})
	sess := storedSession(t, db, "/work/proj")
	newTurn := func(meta map[string]string) *turn.Turn {
		t.Helper()
		tr := turn.New(sess.ID, "/x")
		tr.Metadata, tr.Status = meta, turn.Running
		if err := (sqlite.TurnRepo{}).InsertTx(ctx, db.SQL(), tr); err != nil {
			t.Fatal(err)
		}
		return tr
	}
	// A turn recorded before the change, or whose rules the client sent
	// alone: no trusted list.
	old := newTurn(map[string]string{turn.MetaCommandName: "deploy", turn.MetaCommandAllowedTools: "Bash(make deploy)\nBash(make lint)"})
	// One rule of two is the daemon's own finding.
	mixed := newTurn(map[string]string{turn.MetaCommandName: "deploy", turn.MetaCommandAllowedTools: "Bash(make deploy)\nBash(make lint)",
		turn.MetaCommandTrustedTools: "Bash(make lint)"})
	skill := newTurn(nil)
	svc.SetTurnRules(func(_ context.Context, _, turnID string) TurnRules {
		if turnID != skill.ID {
			return TurnRules{}
		}
		return TurnRules{Allow: []string{"Bash(make deploy)", "Bash(make lint)", "Bash(make secret)"}, Trusted: []string{"Bash(make lint)"},
			Deny: []string{"Bash(make secret)"}}
	})
	bash := func(sid, tid, cmd string) (Verdict, RuleSet) {
		t.Helper()
		_, v, rs, err := svc.evaluateRules(ctx, tools.CheckRequest{SessionID: sid, TurnID: tid, Tool: "Bash", Resource: cmd,
			Effects: []tools.Effect{tools.EffectShell}})
		if err != nil {
			t.Fatal(err)
		}
		return v, rs
	}
	child := session.New("c", "/work/proj")
	child.Kind, child.ParentSessionID, child.ParentTurnID = session.KindSubagent, sess.ID, old.ID
	if err := (sqlite.SessionRepo{}).InsertTx(ctx, db.SQL(), child); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, sid, tid, cmd string
		want                Effect
	}{
		{"a turn without a trusted list", sess.ID, old.ID, "make deploy", Ask},
		{"its subagent", child.ID, "trn_child", "make deploy", Ask},
		{"the rule the daemon did not find", sess.ID, mixed.ID, "make deploy", Ask},
		{"the rule the daemon found", sess.ID, mixed.ID, "make lint", Allow},
		{"a skill's untrusted rule", sess.ID, skill.ID, "make deploy", Ask},
		{"a skill's trusted rule", sess.ID, skill.ID, "make lint", Allow},
		{"a skill's deny rule", sess.ID, skill.ID, "make secret", Deny},
	} {
		if v, _ := bash(c.sid, c.tid, c.cmd); v.Effect != c.want {
			t.Errorf("%s: %s, want %s (%+v)", c.name, v.Effect, c.want, v)
		}
	}
	// The ignored rules are there, marked, for what explains the prompt.
	_, rs := bash(sess.ID, mixed.ID, "make deploy")
	marked := map[string]bool{}
	for _, r := range rs.Session {
		marked[r.ResourcePattern] = r.NotInEffect
	}
	if !marked["make deploy"] || marked["make lint"] {
		t.Errorf("NotInEffect marks: %v", marked)
	}
	// No "don't ask again" offer brings the rule back.
	q, _, rs, err := svc.evaluateRules(ctx, tools.CheckRequest{SessionID: sess.ID, TurnID: old.ID, Tool: "Bash", Resource: "make deploy",
		Effects: []tools.Effect{tools.EffectShell}})
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range GrantOptionsWith(q, rs) {
		if o.Scope != ScopeOnce {
			t.Errorf("offered under the setting: %+v", o)
		}
	}
	// Auto mode reads the same marks: the ignored rule does not answer.
	svc.SetClassifier(func(context.Context, ClassifyRequest) (ClassifyResult, error) { return ClassifyResult{}, nil })
	auto := session.New("a", "/work/proj")
	auto.Config = map[string]string{SessionConfigKey: string(ModeAuto)}
	if err := (sqlite.SessionRepo{}).InsertTx(ctx, db.SQL(), auto); err != nil {
		t.Fatal(err)
	}
	at := turn.New(auto.ID, "/x")
	at.Metadata, at.Status = map[string]string{turn.MetaCommandName: "deploy", turn.MetaCommandAllowedTools: "Bash(make deploy)"}, turn.Running
	if err := (sqlite.TurnRepo{}).InsertTx(ctx, db.SQL(), at); err != nil {
		t.Fatal(err)
	}
	if v, _ := bash(auto.ID, at.ID, "make deploy"); v.Effect == Allow && v.Source == SourceSession {
		t.Errorf("auto mode: allowed by the ignored rule: %+v", v)
	}
	// Without the setting every rule allows.
	managedOnly = false
	for _, c := range [][2]string{{old.ID, "make deploy"}, {mixed.ID, "make deploy"}, {skill.ID, "make deploy"}} {
		if v, _ := bash(sess.ID, c[0], c[1]); v.Effect != Allow {
			t.Errorf("without the setting, %s: %+v", c[1], v)
		}
	}
	if v, _ := bash(child.ID, "trn_child", "make deploy"); v.Effect != Allow {
		t.Errorf("without the setting, the subagent: %+v", v)
	}
}

// TestCommandGrantsManagedOnly: the allowed-tools added for a command's
// own shell commands (WithCommandGrants) are ignored under the setting
// unless they are named as trusted.
func TestCommandGrantsManagedOnly(t *testing.T) {
	svc, db, _ := newTestService(t, 10*time.Second, config.DefaultPermissionRules(), nil)
	svc.SetSettingsSource(func(context.Context, string, string) SettingsView { return SettingsView{ManagedRulesOnly: true} })
	sess := storedSession(t, db, "/work/proj")
	effect := func(ctx context.Context) Effect {
		t.Helper()
		_, v, _, err := svc.evaluateRules(ctx, tools.CheckRequest{SessionID: sess.ID, TurnID: "trn_x", Tool: "Bash", Resource: "make deploy",
			Effects: []tools.Effect{tools.EffectShell}})
		if err != nil {
			t.Fatal(err)
		}
		return v.Effect
	}
	rules := []string{"Bash(make deploy)"}
	if e := effect(WithCommandGrants(context.Background(), rules)); e == Allow {
		t.Errorf("untrusted grants allowed the call")
	}
	if e := effect(WithTrustedCommandGrants(context.Background(), rules, rules)); e != Allow {
		t.Errorf("trusted grants: %s", e)
	}
}
