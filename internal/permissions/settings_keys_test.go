package permissions

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
)

// writeQuery is a file tool's write to p (outside the working
// directories when outside is set).
func writeQuery(mode Mode, tool, p string, outside bool) Query {
	query := q(mode, tool, writeFx, p)
	query.Path = &tools.PathInfo{Given: p, Abs: p, Real: p, Write: true, Outside: outside}
	query.BlockOutsideWrites = true
	return query
}

// permissions.blockWritesOutsideWorkingDirectories: the file tools refuse
// writes outside the working directories in every mode, whatever the
// allow rules; the session's own files and writes inside pass; settings
// files are refused inside the working directories too (Claude Code
// 2.1.337).
func TestEvaluateBlockOutsideWrites(t *testing.T) {
	rs := defaultRules()
	rs.Settings = append(rs.Settings, mustParse(t, "Edit(//etc/**)", Allow)...)
	rs.Session = []PolicyRule{{ID: "g1", Source: SourceSession, ToolPattern: "Write", ResourcePattern: "*", Effect: Allow}}
	want := "/etc/hosts is outside /work/proj; the permissions.blockWritesOutsideWorkingDirectories setting blocks writes outside the working directories. Ask the user to add the directory with /add-dir, or to remove that setting."
	for _, m := range []Mode{ModeDefault, ModeAcceptEdits, ModePlan, ModeAuto, ModeBypass, ModeDontAsk} {
		for _, tool := range []string{"Write", "Edit", "NotebookEdit"} {
			v := Evaluate(writeQuery(m, tool, "/etc/hosts", true), rs)
			if v.Effect != Deny || v.Reason != want || v.Classify {
				t.Errorf("%s %s: %+v", m, tool, v)
			}
		}
	}
	// Without the setting the allow rule decides.
	off := writeQuery(ModeDefault, "Edit", "/etc/hosts", true)
	off.BlockOutsideWrites = false
	if v := Evaluate(off, rs); v.Effect != Allow {
		t.Errorf("without the setting: %+v", v)
	}
	// A link inside that leads outside.
	link := writeQuery(ModeBypass, "Write", "/work/proj/out", true)
	link.Path.Real = "/srv/out"
	if v := Evaluate(link, rs); v.Effect != Deny || !strings.HasPrefix(v.Reason, "/work/proj/out resolves through a symlink to /srv/out, which is outside /work/proj; the permissions.blockWritesOutsideWorkingDirectories setting") {
		t.Errorf("link: %+v", v)
	}
	// The working directories are listed.
	multi := writeQuery(ModeBypass, "Write", "/etc/hosts", true)
	multi.WorkingDirs = []string{"/work/proj", "/work/lib"}
	if v := Evaluate(multi, rs); !strings.HasPrefix(v.Reason, "/etc/hosts is outside /work/proj, /work/lib;") {
		t.Errorf("working dirs: %+v", v)
	}
	// Inside, and a read outside: not the block's business.
	if v := Evaluate(writeQuery(ModeBypass, "Write", "/work/proj/a.go", false), rs); v.Effect != Allow {
		t.Errorf("inside: %+v", v)
	}
	read := q(ModeBypass, "Read", readFx, "/etc/hosts")
	read.Path, read.BlockOutsideWrites = outsideInfo("/etc/hosts"), true
	if v := Evaluate(read, rs); v.Effect != Allow {
		t.Errorf("read outside: %+v", v)
	}
	// A shell command is not limited.
	sh := q(ModeBypass, "Bash", shellFx, "echo x > /etc/hosts")
	sh.BlockOutsideWrites = true
	if v := Evaluate(sh, rs); v.Effect != Allow {
		t.Errorf("shell: %+v", v)
	}
	// The session's own files pass the block (and then ask as usual).
	plan := writeQuery(ModeDefault, "Write", "/home/u/.sxh/plans/ses_1.md", true)
	plan.Session.WriteExempt = []string{"/home/u/.sxh/plans/ses_1.md", "/home/u/.sxh/projects/-work-proj/memory"}
	if v := Evaluate(plan, defaultRules()); v.Effect != Ask {
		t.Errorf("plan file: %+v", v)
	}
	mem := writeQuery(ModeBypass, "Write", "/home/u/.sxh/projects/-work-proj/memory/MEMORY.md", true)
	mem.Session = plan.Session
	if v := Evaluate(mem, rs); v.Effect != Allow {
		t.Errorf("memory: %+v", v)
	}
	// A deny rule still speaks first.
	denied := defaultRules()
	denied.Settings = mustParse(t, "Edit(//etc/**)", Deny)
	if v := Evaluate(writeQuery(ModeDefault, "Edit", "/etc/hosts", true), denied); v.Effect != Deny || !strings.HasPrefix(v.Reason, "denied by") {
		t.Errorf("deny rule: %+v", v)
	}
	// Settings files, inside the working directories too.
	sp := SessionPaths{SettingsFiles: []string{"/home/u/.sxh/settings.json"}, SettingsDirs: []string{"/etc/sxh", "/etc/sxh/managed-settings.d"},
		DropInDirs: []string{"/etc/sxh/managed-settings.d"}}
	for _, p := range []string{"/work/proj/.sxh/settings.json", "/work/proj/.sxh/settings.local.json", "/work/proj/sub/.claude/settings.json",
		"/work/proj/.claude/settings.local.json", "/work/proj/.claude", "/work/proj/.sxh"} {
		query := writeQuery(ModeBypass, "Write", p, false)
		query.Session = sp
		if v := Evaluate(query, rs); v.Effect != Deny || v.Reason != p+": "+BlockedSettingsWriteReason {
			t.Errorf("settings file %s: %+v", p, v)
		}
	}
	for _, p := range []string{"/home/u/.sxh/settings.json", "/etc/sxh/managed-settings.d/10-x.json", "/etc/sxh"} {
		query := writeQuery(ModeBypass, "Write", p, true)
		query.Session = sp
		query.Session.WriteExempt = []string{"/"} // only the settings check is left
		if v := Evaluate(query, rs); v.Effect != Deny || !strings.HasSuffix(v.Reason, BlockedSettingsWriteReason) {
			t.Errorf("settings path %s: %+v", p, v)
		}
	}
	for _, p := range []string{"/work/proj/settings.json", "/work/proj/.sxh/other.json", "/work/proj/x.json"} {
		query := writeQuery(ModeBypass, "Write", p, false)
		query.Session = sp
		if v := Evaluate(query, rs); v.Effect != Allow {
			t.Errorf("not a settings file %s: %+v", p, v)
		}
	}
	// While a drop-in folder cannot be resolved every .json file counts.
	anyJSON := writeQuery(ModeBypass, "Write", "/work/proj/x.json", false)
	anyJSON.Session.AnyJSON = true
	if v := Evaluate(anyJSON, rs); v.Effect != Deny {
		t.Errorf("any json: %+v", v)
	}
}

// The write block latches for the session and its subagents.
func TestWritesBlockedLatches(t *testing.T) {
	svc, db, _ := newTestService(t, time.Minute, nil, nil)
	ctx := context.Background()
	parent := session.New("p", "/work/proj")
	child := session.New("c", "/work/proj")
	child.ParentSessionID = parent.ID
	for _, s := range []*session.Session{parent, child} {
		if err := (sqlite.SessionRepo{}).InsertTx(ctx, db.SQL(), s); err != nil {
			t.Fatal(err)
		}
	}
	if svc.WritesBlocked(ctx, parent.ID, false) || svc.WritesBlocked(ctx, child.ID, false) {
		t.Fatal("blocked before the setting")
	}
	if !svc.WritesBlocked(ctx, parent.ID, true) {
		t.Fatal("not blocked with the setting")
	}
	if !svc.WritesBlocked(ctx, parent.ID, false) || !svc.WritesBlocked(ctx, child.ID, false) {
		t.Fatal("the block did not latch")
	}
}

// settingsService is a test service whose settings view is fixed.
func settingsService(t *testing.T, view SettingsView) (*Service, func(cfg map[string]string) tools.CheckRequest) {
	t.Helper()
	svc, db, _ := newTestService(t, 5*time.Second, config.DefaultPermissionRules(), nil)
	svc.SetSettingsSource(func(context.Context, string, string) SettingsView { return view })
	ctx := context.Background()
	return svc, func(cfg map[string]string) tools.CheckRequest {
		sess := session.New("s", "/work/proj")
		sess.Config = cfg
		if err := (sqlite.SessionRepo{}).InsertTx(ctx, db.SQL(), sess); err != nil {
			t.Fatal(err)
		}
		return tools.CheckRequest{SessionID: sess.ID, TurnID: "trn_" + hexStr(), Tool: "Bash", Resource: "make deploy",
			Effects: []tools.Effect{tools.EffectShell}, CallID: "c1"}
	}
}

// permissions.denyInsteadOfPrompting: a call that would prompt is denied
// at once with Claude Code's text; allow rules and the mode decide
// first; a PermissionRequest hook may still answer; a run of refusals
// ends the turn.
func TestCheckDenyInsteadOfPrompting(t *testing.T) {
	ctx := context.Background()
	svc, newReq := settingsService(t, SettingsView{DenyInsteadOfPrompting: true,
		Rules: mustParse(t, "Bash(git status)", Allow)})
	req := newReq(nil)
	ok, reason, err := svc.Check(ctx, req)
	if err != nil || ok || !strings.HasPrefix(reason, tools.NoPromptPrefix) ||
		!strings.HasSuffix(reason, "What required approval: sxh requested permissions to use Bash, but you haven't granted it yet.") ||
		!strings.Contains(reason, ": the setting permissions.denyInsteadOfPrompting is on, so calls that would ask are denied instead. The action was NOT performed;") {
		t.Fatalf("refusal: %v %q %v", ok, reason, err)
	}
	if pending, _ := svc.List(ctx, req.SessionID, "PENDING"); len(pending) != 0 {
		t.Fatalf("a prompt was raised: %+v", pending)
	}
	// Allow rules and the mode decide first.
	allowed := req
	allowed.Resource = "git status"
	if ok, _, _ := svc.Check(ctx, allowed); !ok {
		t.Fatal("allow rule did not decide")
	}
	bypass := newReq(map[string]string{SessionConfigKey: string(ModeBypass)})
	if ok, _, _ := svc.Check(ctx, bypass); !ok {
		t.Fatal("bypassPermissions did not decide")
	}
	// A PermissionRequest hook answers first.
	var asked int
	svc.SetPromptHooks(func(_ context.Context, r tools.CheckRequest) (bool, bool, string) {
		asked++
		if r.Resource == "make deploy" {
			return true, true, "approved by a PermissionRequest hook"
		}
		if r.Resource == "rm x" {
			return true, false, "no removals"
		}
		return false, false, ""
	})
	if ok, _, _ := svc.Check(ctx, req); !ok || asked != 1 {
		t.Fatalf("hook allow: %v (asked %d)", ok, asked)
	}
	rm := req
	rm.Resource = "rm x"
	if ok, reason, _ := svc.Check(ctx, rm); ok || reason != "no removals" {
		t.Fatalf("hook deny: %v %q", ok, reason)
	}
	// A run of refusals ends the turn.
	var stopped []string
	svc.SetStopTurn(func(sessionID, turnID string) { stopped = append(stopped, turnID) })
	other := req
	other.Resource = "make test"
	for i := 1; i <= MaxRefusedStreak; i++ {
		if ok, _, _ := svc.Check(ctx, other); ok {
			t.Fatal("allowed")
		}
		if i == MaxRefusedStreak-1 && len(stopped) != 0 {
			t.Fatalf("stopped after %d", i)
		}
		if i == 10 {
			// A call that goes through starts the count again.
			if ok, _, _ := svc.Check(ctx, allowed); !ok {
				t.Fatal("allowed call")
			}
		}
	}
	if len(stopped) != 0 {
		t.Fatalf("stopped too early: %v", stopped)
	}
	for i := 0; i < 10; i++ {
		_, _, _ = svc.Check(ctx, other)
	}
	if len(stopped) != 1 || stopped[0] != req.TurnID {
		t.Fatalf("turn not stopped once: %v", stopped)
	}
}

// allowManagedPermissionRulesOnly: only managed settings add allow rules;
// grants and configuration allow rules are listed but not in effect; no
// prompt offers "don't ask again" or a mode switch.
func TestManagedRulesOnly(t *testing.T) {
	rules := func(scope string, effect Effect, text string) []PolicyRule {
		out := mustParse(t, text, effect)
		for i := range out {
			out[i].Scope = scope
		}
		return out
	}
	var settingsRules []PolicyRule
	settingsRules = append(settingsRules, rules("user", Allow, "Bash(make *)")...)
	settingsRules = append(settingsRules, rules("project", Deny, "Bash(rm *)")...)
	// The command line's rules (scope cli) keep their deny rules; the
	// --settings rules (scope flag) are ignored like any settings file's.
	settingsRules = append(settingsRules, rules(CLIScope, Allow, "Bash(npx *)")...)
	settingsRules = append(settingsRules, rules(CLIScope, Deny, "Bash(curl *)")...)
	settingsRules = append(settingsRules, rules("flag", Deny, "Bash(wget *)")...)
	settingsRules = append(settingsRules, rules("managed", Allow, "Bash(git *)")...)
	rs := managedRulesOnly(RuleSet{Default: Ask, Settings: settingsRules,
		Session:   []PolicyRule{{ID: "g1", Source: SourceSession, ToolPattern: "Bash", ResourcePattern: "npm *", Effect: Allow}, {ID: "g2", Source: SourceSession, ToolPattern: "Bash", ResourcePattern: "dd *", Effect: Deny}},
		Workspace: []PolicyRule{{ID: "g3", Source: SourceWorkspace, ToolPattern: "Bash", ResourcePattern: "go *", Effect: Allow}},
		Config:    []PolicyRule{{ID: "config:0", Source: SourceConfig, ToolPattern: "Bash", ResourcePattern: "touch *", Effect: Allow}},
	})
	cases := []struct {
		cmd  string
		want Effect
	}{
		{"make build", Ask}, {"rm -rf x", Ask}, {"npx x", Ask}, {"curl x", Deny}, {"wget x", Ask}, {"git push", Allow},
		{"npm test", Ask}, {"dd if=x", Deny}, {"go test", Ask}, {"touch hi", Ask},
		// A read-only command needs no rule (Claude Code allows it
		// without one, managed rules only or not).
		{"ls", Allow}, {"echo hi", Allow},
	}
	for _, c := range cases {
		query := q(ModeDefault, "Bash", shellFx, c.cmd)
		query.ManagedRulesOnly = true
		if v := Evaluate(query, rs); v.Effect != c.want {
			t.Errorf("%s: %+v", c.cmd, v)
		}
	}
	notInEffect := 0
	for _, r := range rs.All() {
		if r.NotInEffect {
			notInEffect++
		}
	}
	if notInEffect != 7 {
		t.Errorf("rules not in effect: %d", notInEffect)
	}
	query := q(ModeDefault, "Bash", shellFx, "make build")
	query.ManagedRulesOnly = true
	if opts := GrantOptions(query); len(opts) != 1 || opts[0].Scope != ScopeOnce {
		t.Errorf("grant options: %+v", opts)
	}
	edit, _ := json.Marshal([]GrantOption{{Scope: ScopeOnce, Label: "Yes"}})
	if m := ThenModes("Edit", &sqlite.ApprovalDetail{Risk: string(RiskLow), GrantOptions: edit}); len(m) != 0 {
		t.Errorf("then modes: %v", m)
	}

	// Through the service: the rule set of a session.
	svc, newReq := settingsService(t, SettingsView{ManagedRulesOnly: true, Rules: settingsRules})
	ctx := context.Background()
	req := newReq(nil)
	if _, err := svc.AddGrant(ctx, GrantSpec{Scope: ScopeSession, SessionID: req.SessionID, WorkspacePath: "/work/proj",
		ToolPattern: "Bash", ResourcePattern: "npm *", Effect: Allow, CreatedBy: "alice"}); err != nil {
		t.Fatal(err)
	}
	got, _, err := svc.RuleSetFor(ctx, svc.db.SQL(), req.SessionID, "/work/proj")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Session) != 1 || !got.Session[0].NotInEffect {
		t.Fatalf("session grant: %+v", got.Session)
	}
	npm := req
	npm.Resource = "npm test"
	go func() { _, _, _ = svc.Check(ctx, npm) }()
	p := waitPending(t, svc, req.SessionID)
	d, _ := svc.Detail(ctx, p.ID)
	var opts []GrantOption
	_ = json.Unmarshal(d.GrantOptions, &opts)
	if len(opts) != 1 || opts[0].Scope != ScopeOnce {
		t.Fatalf("prompt options: %+v", opts)
	}
	if _, err := svc.Decide(ctx, p.ID, "alice", false, ""); err != nil {
		t.Fatal(err)
	}
}

// Claude Code's print mode (-p) refuses a call that would prompt with
// the reason alone: for a command that writes inside the working
// directories, the path and the working directories (parity harness
// bash/denied, 2026-12-10); else the generic question.
func TestPrintModeRefusalIsTheReason(t *testing.T) {
	ctx := context.Background()
	svc, newReq := settingsService(t, SettingsView{DenyInsteadOfPrompting: true, DenyByPrintMode: true, NoApprovalSurface: true})
	req := newReq(map[string]string{configEntrypoint: entrypointPrint})
	req.Resource = "touch parity-marker.txt && echo created"
	ok, reason, err := svc.Check(ctx, req)
	want := "touch in '/work/proj/parity-marker.txt' needs approval. The path is inside the working directories for this session ('/work/proj'), and sxh asks before a shell command creates, changes or removes files there."
	if err != nil || ok || reason != tools.Bare(want) {
		t.Fatalf("refusal: %v %q %v", ok, reason, err)
	}
	// One operation with nothing to name: "This command requires
	// approval" since Claude Code 2.1.358 (the generic sentence before).
	req = newReq(map[string]string{configEntrypoint: entrypointPrint})
	if _, reason, _ := svc.Check(ctx, req); reason != tools.BarePrefix+"This command requires approval" {
		t.Fatalf("generic refusal: %q", reason)
	}
}

// D347-13 (Claude Code 2.1.351, live 2026-12-17, capture
// cc-2.1.351/r2-probe-dmn/webfetch-agent.txt): in print mode an ask
// rule's call is refused with the generic sentence, not the rule's own
// "Rule … says to ask." line of the prompt.
func TestPrintModeAskRuleRefusalIsGeneric(t *testing.T) {
	ctx := context.Background()
	rules := mustParse(t, "Bash(echo:*)", Ask)
	for i := range rules {
		rules[i].Scope = "user"
	}
	svc, newReq := settingsService(t, SettingsView{DenyInsteadOfPrompting: true, DenyByPrintMode: true, NoApprovalSurface: true, Rules: rules})
	req := newReq(map[string]string{configEntrypoint: entrypointPrint})
	req.Resource = "echo hi"
	if _, reason, _ := svc.Check(ctx, req); reason != tools.BarePrefix+"sxh requested permissions to use Bash, but you haven't granted it yet." {
		t.Fatalf("print-mode refusal: %q", reason)
	}
	for _, r := range []string{"Rule Bash(echo:*) from user settings says to ask.\n/permissions to update rules", "Rule Agent from user settings overrides auto mode.\n/permissions to let auto mode decide", "Rule Bash(rm:*) from enterprise managed settings says to ask."} {
		if !askRuleText(r) {
			t.Errorf("not an ask rule's text: %q", r)
		}
	}
	if askRuleText("Rule-free reason") {
		t.Error("a plain reason taken for a rule's")
	}
}

// OWN-122: plan mode of a print-mode session (Claude Code 2.1.358,
// live, parity run oddsettings/mode-plan): a Write is refused with
// "Cannot write to <path> while in plan mode."; a shell command and
// every call outside print mode keep sxh's own plan-mode sentence.
func TestPrintModePlanRefusals(t *testing.T) {
	ctx := context.Background()
	svc, newReq := settingsService(t, SettingsView{DenyInsteadOfPrompting: true, DenyByPrintMode: true, NoApprovalSurface: true})
	req := newReq(map[string]string{configEntrypoint: entrypointPrint, "permission_mode": "plan"})
	if ok, reason, err := svc.Check(ctx, req); err != nil || ok || !strings.Contains(reason, PlanDenyReason("Bash")) {
		t.Fatalf("shell command: %v %q %v", ok, reason, err)
	}
	req = newReq(map[string]string{configEntrypoint: entrypointPrint, "permission_mode": "plan"})
	req.Tool, req.Resource, req.Effects = "Write", "new.txt", []tools.Effect{tools.EffectWrite}
	req.Path = &tools.PathInfo{Given: "new.txt", Abs: "/work/proj/new.txt", Write: true}
	if ok, reason, err := svc.Check(ctx, req); err != nil || ok || reason != tools.Bare("Cannot write to /work/proj/new.txt while in plan mode.") {
		t.Fatalf("write: %v %q %v", ok, reason, err)
	}
	req = newReq(map[string]string{"permission_mode": "plan"})
	if _, reason, _ := svc.Check(ctx, req); !strings.Contains(reason, PlanDenyReason("Bash")) {
		t.Fatalf("not print mode: %q", reason)
	}
}

// Claude Code 2.1.358 (live: -p, SDK mode and a terminal session; the
// main conversation, a subagent and a teammate; with and without the
// setting): what the model is told about a call refused for want of a
// prompt. Only the words follow the source: the refusal is the same.
func TestNoPromptTextBySource(t *testing.T) {
	const ask = "rm in '/w/build0' needs approval."
	nobody := tools.NoPromptPrefix + " — nobody can answer a permission prompt here — so it was denied automatically. The action was NOT performed; do not claim it succeeded, and do not retry it: this action, and anything else that requires approval, will be denied the same way for the rest of this session. Tell the user what was blocked and why you needed it, then continue with the parts of the task that do not require approval. What required approval: " + ask
	setting := tools.NoPromptPrefix + ": the setting permissions.denyInsteadOfPrompting is on, so calls that would ask are denied instead. The action was NOT performed; do not claim it succeeded. Do not retry it unless the user says that they changed the permission mode, a permission rule or that setting. Tell the user what was blocked and why you needed it, then continue with the parts of the task that do not require approval. What required approval: " + ask
	child := "Permission to use Bash has been denied. IMPORTANT: You *may* attempt to accomplish this action using other tools that might naturally be used to accomplish this goal, e.g. using head instead of cat. But you *should not* attempt to work around this denial in malicious ways, e.g. do not use your ability to run tests to execute non-test actions. You should only try to work around this restriction in reasonable ways that do not attempt to bypass the intent behind this denial. If you believe this capability is essential to complete the user's request, STOP and explain to the user what you were trying to do and why you need this permission. Let the user decide how to proceed."
	for _, c := range []struct {
		name string
		q    Query
		want string
	}{
		{"-p", Query{PrintMode: true, NoApprovalSurface: true, DenyByPrintMode: true}, tools.Bare(ask)},
		{"-p, a subagent or teammate", Query{PrintMode: true, NoApprovalSurface: true, DenyByPrintMode: true, Child: true}, tools.Bare(child)},
		{"-p with the setting", Query{PrintMode: true, NoApprovalSurface: true}, nobody},
		{"-p with the setting, a child", Query{PrintMode: true, NoApprovalSurface: true, Child: true}, nobody},
		{"SDK host with the setting", Query{PrintMode: true, HostPrompts: true}, setting},
		{"SDK host with the setting, a child", Query{PrintMode: true, HostPrompts: true, Child: true}, setting},
		{"terminal with the setting", Query{}, setting},
		{"terminal with the setting, a child", Query{Child: true}, setting},
	} {
		c.q.DenyInsteadOfPrompting = true
		if got := noPromptText(c.q, "Bash", ask); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}
