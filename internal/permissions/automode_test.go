package permissions

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
)

// PERM-23: what auto mode decides without the classifier, what it sends
// to the classifier and what stays a prompt.
func TestEvaluateAutoMode(t *testing.T) {
	type want struct {
		effect   Effect
		classify bool
	}
	run, review, prompt, deny := want{Allow, false}, want{Ask, true}, want{Ask, false}, want{Deny, false}
	rs := defaultRules() // shipped shape: allow by default, shell asks
	rs.Settings = append(rs.Settings, mustParse(t, "Bash(go version)", Allow)...)
	rs.Settings = append(rs.Settings, mustParse(t, "Bash(git add:*)", Allow)...)
	rs.Settings = append(rs.Settings, mustParse(t, "Bash(python3:*)", Allow)...)
	rs.Settings = append(rs.Settings, mustParse(t, "Bash(git stash:*)", Ask)...)
	rs.Settings = append(rs.Settings, mustParse(t, "Bash(git push --force:*)", Deny)...)
	rs.Config = append(rs.Config, PolicyRule{ID: "config:net", Source: SourceConfig, ToolPattern: "*", ToolEffects: []string{EffectClassNetwork}, Effect: Ask})
	outside := &tools.PathInfo{Given: "/etc/hosts", Abs: "/etc/hosts", Real: "/etc/hosts", Outside: true}
	cases := []struct {
		name     string
		tool     string
		fx       []string
		resource string
		path     *tools.PathInfo
		want     want
	}{
		{"read-only command", "Bash", shellFx, "ls -la", nil, run},
		{"read-only git", "Bash", shellFx, "git status", nil, run},
		{"edit in the workspace", "Edit", writeFx, "a.go", nil, run},
		{"file command in the workspace", "Bash", shellFx, "mkdir -p out && touch out/x", nil, run},
		{"exact allow rule", "Bash", shellFx, "go version", nil, run},
		{"prefix allow rule", "Bash", shellFx, "git add -A", nil, run},
		{"interpreter allow rule is ignored", "Bash", shellFx, "python3 -c 'print(1)'", nil, review},
		{"other command", "Bash", shellFx, "git commit -m x", nil, review},
		{"read-only command outside", "Bash", shellFx, "cat /etc/hostname", nil, review},
		{"network", "WebFetch", netFx, "https://example.com", nil, review},
		{"ask rule", "Bash", shellFx, "git stash", nil, prompt},
		{"deny rule", "Bash", shellFx, "git push --force origin main", nil, deny},
		// Claude Code 2.1.346: the classifier answers a protected-path
		// ask (classifierApprovable); OWN-066 R2.
		{"protected path", "Edit", writeFx, ".git/config", nil, review},
		{"critical command", "Bash", shellFx, "rm -rf .", nil, prompt},
		{"write outside", "Write", writeFx, "/etc/hosts", outside, review},
		{"read outside", "Read", readFx, "/etc/hosts", outside, prompt},
		{"question", "AskUserQuestion", agentFx, "", nil, run},
		{"subagent", SubagentTool, agentFx, "", nil, review},
		{"message", MessageTool, agentFx, "", nil, review},
		{"other agent tool", "ListAgents", agentFx, "", nil, run},
		{"enter plan mode", EnterPlanModeTool, agentFx, "", nil, prompt},
	}
	for _, c := range cases {
		query := q(ModeAuto, c.tool, c.fx, c.resource)
		query.Path = c.path
		v := Evaluate(query, rs)
		if v.Effect != c.want.effect || v.Classify != c.want.classify {
			t.Errorf("%s: got %s classify=%v (%s), want %s classify=%v", c.name, v.Effect, v.Classify, v.Reason, c.want.effect, c.want.classify)
		}
	}
	// The ask rule's prompt says so, in Claude Code's words.
	if v := Evaluate(q(ModeAuto, "Bash", shellFx, "git stash"), rs); !strings.HasPrefix(v.Reason, "Rule Bash(git stash:*) overrides auto mode.") {
		t.Errorf("ask rule reason: %q", v.Reason)
	}
	// classify_all_shell: no allow rule answers for a command; read-only
	// commands still run.
	all := q(ModeAuto, "Bash", shellFx, "go version")
	all.ClassifyAllShell = true
	if v := Evaluate(all, rs); v.Effect != Ask || !v.Classify {
		t.Errorf("classify_all_shell: %+v", v)
	}
	all.Resource = "git status"
	if v := Evaluate(all, rs); v.Effect != Allow {
		t.Errorf("classify_all_shell read-only: %+v", v)
	}
	// default_effect allow and a rule on the whole tool do not answer
	// for a command.
	open := RuleSet{Default: Allow, Config: []PolicyRule{{ID: "c", Source: SourceConfig, ToolPattern: "Bash", Effect: Allow}}}
	if v := Evaluate(q(ModeAuto, "Bash", shellFx, "make deploy"), open); v.Effect != Ask || !v.Classify {
		t.Errorf("tool-wide allow: %+v", v)
	}
	if v := Evaluate(q(ModeDefault, "Bash", shellFx, "make deploy"), open); v.Effect != Allow {
		t.Errorf("default mode keeps the tool-wide allow: %+v", v)
	}
	// The other modes never ask the classifier; plan mode does only with
	// PlanAuto, and still denies writers.
	for _, m := range []Mode{ModeDefault, ModeAcceptEdits, ModePlan, ModeDontAsk, ModeBypass} {
		if v := Evaluate(q(m, "WebFetch", netFx, "https://example.com"), rs); v.Classify {
			t.Errorf("%s: classify set", m)
		}
	}
	plan := q(ModePlan, "WebFetch", netFx, "https://example.com")
	plan.PlanAuto = true
	if v := Evaluate(plan, rs); v.Effect != Ask || !v.Classify {
		t.Errorf("plan with auto: %+v", v)
	}
	plan.Tool, plan.Effects, plan.Resource = "Write", writeFx, "a.go"
	if v := Evaluate(plan, rs); v.Effect != Deny {
		t.Errorf("plan with auto must deny a write: %+v", v)
	}
}

// PERM-23: the allow rules auto mode ignores.
func TestBypassesClassifier(t *testing.T) {
	for pat, want := range map[string]bool{
		"":                 true,
		"*":                true,
		"python3 *":        true,
		"python*":          true,
		"pyth*":            true,
		"python3 -c *":     true,
		"npm run *":        true,
		"npm *":            true,
		"npm r*":           true,
		"bash -c *":        true,
		"sudo *":           true,
		"env *":            true,
		"go version":       false,
		"python3 build.py": false,
		"git add *":        false,
		"go test *":        false,
		"npm test *":       false,
		"make *":           false,
	} {
		if got := BypassesClassifier(PolicyRule{ToolPattern: "Bash", ResourcePattern: pat, Effect: Allow}); got != want {
			t.Errorf("BypassesClassifier(%q) = %v, want %v", pat, got, want)
		}
	}
	if BypassesClassifier(PolicyRule{ToolPattern: "Bash", Effect: Ask}) {
		t.Error("an ask rule is not a bypass")
	}
}

func autoService(t *testing.T) (*Service, *sqlite.DB, *sink, tools.CheckRequest) {
	t.Helper()
	svc, db, sk := newTestService(t, 5*time.Second, config.DefaultPermissionRules(), nil)
	sess := session.New("s", "/work/proj")
	sess.Config = map[string]string{SessionConfigKey: string(ModeAuto)}
	if err := (sqlite.SessionRepo{}).InsertTx(context.Background(), db.SQL(), sess); err != nil {
		t.Fatal(err)
	}
	return svc, db, sk, tools.CheckRequest{SessionID: sess.ID, TurnID: "trn_" + hexStr(), Tool: "Bash",
		Resource: "git push --force origin main", Effects: []tools.Effect{tools.EffectShell}, CallID: "c1"}
}

// PERM-25: the classifier allows or blocks in place of the prompt; a
// block is recorded with its reason and told to the model.
func TestCheckAutoModeClassifier(t *testing.T) {
	svc, _, sk, req := autoService(t)
	ctx := context.Background()
	var seen []ClassifyRequest
	block := false
	svc.SetClassifier(func(_ context.Context, r ClassifyRequest) (ClassifyResult, error) {
		seen = append(seen, r)
		if block {
			return ClassifyResult{Block: true, Category: "Git Destructive", Reason: "[Git Destructive] force push to main", Stage: 2, Model: "m"}, nil
		}
		return ClassifyResult{}, nil
	})

	// A read-only command never reaches the classifier.
	ro := req
	ro.Resource = "git status"
	if ok, _, err := svc.Check(ctx, ro); err != nil || !ok || len(seen) != 0 {
		t.Fatalf("read-only: ok=%v err=%v classifier calls=%d", ok, err, len(seen))
	}
	// Allowed: runs without an approval.
	ok, reason, err := svc.Check(ctx, req)
	if err != nil || !ok || len(seen) != 1 || seen[0].Query.Mode != ModeAuto || seen[0].Check.Resource != req.Resource {
		t.Fatalf("allow: ok=%v reason=%q err=%v seen=%+v", ok, reason, err, seen)
	}
	if list, _ := svc.List(ctx, req.SessionID, "PENDING"); len(list) != 0 || sk.durableTypes()[event.PermissionBlocked] != 0 {
		t.Fatalf("an allowed call left an approval or a blocked event")
	}
	// Blocked: denied, recorded, explained.
	block = true
	ok, reason, err = svc.Check(ctx, req)
	if err != nil || ok || !strings.HasPrefix(reason, tools.AutoDenialPrefix) || tools.AutoDenialReason(reason) != "[Git Destructive] force push to main" {
		t.Fatalf("block: ok=%v reason=%q err=%v", ok, reason, err)
	}
	var payload struct {
		Reason, Source, Mode, Tool string
		Classifier                 struct {
			Category string
			Stage    int
			Model    string
		}
	}
	sk.mu.Lock()
	for _, e := range sk.durable {
		if e.Type == event.PermissionBlocked {
			_ = json.Unmarshal(e.Payload, &payload)
		}
	}
	sk.mu.Unlock()
	if payload.Source != "classifier" || payload.Mode != "auto" || payload.Reason != "[Git Destructive] force push to main" ||
		payload.Classifier.Category != "Git Destructive" || payload.Classifier.Stage != 2 || payload.Classifier.Model != "m" {
		t.Fatalf("permission.blocked payload: %+v", payload)
	}
}

// PERM-25: a classifier that gives no usable answer blocks the call, as
// Claude Code does ("fails closed"); the model gets Claude Code's text.
// Such blocks count towards the denial limits, so the third in a row
// becomes the confirmation prompt: a person decides, nothing runs before.
func TestCheckAutoModeNoAnswerBlocks(t *testing.T) {
	for name, tc := range map[string]struct {
		install func(*Service)
		want    string
	}{
		"no classifier": {func(*Service) {}, "Auto mode is unavailable: its safety check does not run for this session, so Bash was not run."},
		"unreadable answer": {func(s *Service) {
			s.SetClassifier(func(context.Context, ClassifyRequest) (ClassifyResult, error) {
				return ClassifyResult{Model: "m1"}, errors.New("stage 2 gave no verdict")
			})
		}, "stop and tell the user that auto mode got no usable answer from m1."},
		"call failed": {func(s *Service) {
			s.SetClassifier(func(context.Context, ClassifyRequest) (ClassifyResult, error) {
				return ClassifyResult{Model: "m1", CallFailed: true}, errors.New("provider\n down")
			})
		}, "m1 is temporarily unavailable (server error), so auto mode cannot determine the safety of Bash command right now."},
	} {
		svc, _, sk, req := autoService(t)
		tc.install(svc)
		ctx := context.Background()
		for i := 1; i < MaxConsecutiveDenials; i++ {
			ok, reason, err := svc.Check(ctx, req)
			if err != nil || ok || !strings.Contains(reason, tc.want) {
				t.Fatalf("%s: check %d = %v %q %v", name, i, ok, reason, err)
			}
		}
		if n := sk.durableTypes()[event.PermissionBlocked]; n != MaxConsecutiveDenials-1 {
			t.Fatalf("%s: %d permission.blocked events", name, n)
		}
		// Over the limit: a prompt.
		id, done := askFor(t, svc, req)
		d, err := svc.Detail(ctx, id)
		if err != nil || !strings.HasPrefix(d.Reason, AutoConfirmPrefix) || !strings.Contains(d.Reason, "Latest blocked action: "+AutoUnavailableLatest) {
			t.Fatalf("%s: prompt reason %q, %v", name, d.Reason, err)
		}
		if _, err := svc.Decide(ctx, id, "alice", false, ""); err != nil {
			t.Fatal(err)
		}
		if ok := <-done; ok {
			t.Fatalf("%s: a denied call ran", name)
		}
	}
}

// PERM-25: the third block in a row asks the user, with the classifier's
// reason; an approval starts the count again; calls auto mode runs
// without review do not.
func TestCheckAutoModeDenialLimit(t *testing.T) {
	svc, _, sk, req := autoService(t)
	ctx := context.Background()
	svc.SetClassifier(func(context.Context, ClassifyRequest) (ClassifyResult, error) {
		return ClassifyResult{Block: true, Reason: "[Code from External] runs a downloaded script"}, nil
	})
	blockedEvents := func() int { return sk.durableTypes()[event.PermissionBlocked] }
	for i := 1; i < MaxConsecutiveDenials; i++ {
		if ok, _, err := svc.Check(ctx, req); err != nil || ok {
			t.Fatalf("block %d: ok=%v err=%v", i, ok, err)
		}
		// A fast-path call in between does not end the run of blocks.
		ro := req
		ro.Resource = "ls"
		if ok, _, _ := svc.Check(ctx, ro); !ok {
			t.Fatal("read-only command asked")
		}
	}
	if blockedEvents() != MaxConsecutiveDenials-1 {
		t.Fatalf("blocked events: %d", blockedEvents())
	}
	id, done := askFor(t, svc, req)
	d, err := svc.Detail(ctx, id)
	want := "Auto mode needs your confirmation for this command.\n3 consecutive actions were blocked. Please review the transcript before continuing.\n\nLatest blocked action: [Code from External] runs a downloaded script"
	if err != nil || d.Reason != want {
		t.Fatalf("limit prompt reason:\n%q\nwant\n%q (%v)", d.Reason, want, err)
	}
	if _, err := svc.Decide(ctx, id, "alice", true, ""); err != nil {
		t.Fatal(err)
	}
	if ok := <-done; !ok {
		t.Fatal("the approved call did not run")
	}
	if blockedEvents() != MaxConsecutiveDenials-1 {
		t.Fatalf("the prompted block was also recorded as a denial")
	}
	// The count starts again: the next block is a plain denial.
	if ok, reason, err := svc.Check(ctx, req); err != nil || ok || !strings.HasPrefix(reason, tools.AutoDenialPrefix) {
		t.Fatalf("after approval: ok=%v reason=%q err=%v", ok, reason, err)
	}
	// The session total has its own limit and text.
	c := denialCount{consecutive: 1, total: MaxTotalDenials}
	if !c.overLimit() || c.limitText() != "20 actions were blocked this session. Please review the transcript before continuing." {
		t.Fatalf("total limit: %v %q", c.overLimit(), c.limitText())
	}
}

// PERM-26: a session whose auto mode is disabled runs in default mode.
func TestAutoModeDisabled(t *testing.T) {
	svc, db, _, req := autoService(t)
	ctx := context.Background()
	called := false
	svc.SetClassifier(func(context.Context, ClassifyRequest) (ClassifyResult, error) {
		called = true
		return ClassifyResult{}, nil
	})
	svc.SetAutoSettings(func(context.Context, *session.Session) AutoSettings {
		return AutoSettings{Disabled: true, Source: "config"}
	})
	sess, err := (sqlite.SessionRepo{}).GetTx(ctx, db.SQL(), req.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if m, src := svc.ModeOf(ctx, db.SQL(), sess); m != ModeDefault || src != ModeSourceSettings {
		t.Fatalf("mode %s from %s", m, src)
	}
	id, done := askFor(t, svc, req)
	if _, err := svc.Decide(ctx, id, "alice", false, ""); err != nil {
		t.Fatal(err)
	}
	if <-done || called {
		t.Fatalf("disabled auto mode used the classifier (called=%v)", called)
	}
}

// PERM-32: the first prompt after a run of classifier blocks waits only
// AutoBlockWindow (Claude Code 2.1.337: "will automatically block this
// request in 2:00, to avoid holding up an unattended session"); nobody
// answering, the call stays blocked as the classifier decided. A later
// such prompt waits as any other.
func TestCheckAutoModeLimitPromptAutoBlocks(t *testing.T) {
	svc, db, sk, req := autoService(t)
	svc.autoWindow = 150 * time.Millisecond
	ctx := context.Background()
	svc.SetClassifier(func(context.Context, ClassifyRequest) (ClassifyResult, error) {
		return ClassifyResult{Block: true, Reason: "[Code from External] runs a downloaded script"}, nil
	})
	for i := 1; i < MaxConsecutiveDenials; i++ {
		if ok, _, err := svc.Check(ctx, req); err != nil || ok {
			t.Fatalf("block %d: ok=%v err=%v", i, ok, err)
		}
	}
	start := time.Now()
	ok, reason, err := svc.Check(ctx, req)
	if err != nil || ok || !strings.HasPrefix(reason, tools.AutoDenialPrefix) ||
		!strings.Contains(reason, "[Code from External] runs a downloaded script") {
		t.Fatalf("unanswered limit prompt: ok=%v reason=%q err=%v", ok, reason, err)
	}
	if d := time.Since(start); d < 100*time.Millisecond || d > 3*time.Second {
		t.Fatalf("the prompt waited %s", d)
	}
	stored := func(typ string) int { return len(storeTypes(t, db, req.SessionID, typ)) }
	if stored(event.PermissionRequested) != 1 || stored(event.PermissionExpired) != 1 || sk.durableTypes()[event.PermissionBlocked] != MaxConsecutiveDenials {
		t.Fatalf("events: requested %d expired %d, %v", stored(event.PermissionRequested), stored(event.PermissionExpired), sk.durableTypes())
	}
	// The next prompt of the kind has no deadline of its own.
	id, done := askFor(t, svc, req)
	list, err := svc.List(ctx, req.SessionID, "PENDING")
	if err != nil || len(list) != 1 || list[0].ExpiresAt.Sub(list[0].CreatedAt) < time.Second {
		t.Fatalf("second limit prompt: %+v (%v)", list, err)
	}
	if _, err := svc.Decide(ctx, id, "alice", false, ""); err != nil {
		t.Fatal(err)
	}
	<-done
}

// PERM-32: the confirmation of a critical removal waits only
// AutoBlockWindow; unanswered, the model is told that no person approved
// it; after MaxUnansweredRemovalPrompts unanswered prompts it is refused
// without asking. That holds in auto and bypassPermissions; in the modes
// that prompt anyway, and with SXH_DISABLE_DANGEROUS_RM_TIMEOUT set, the
// prompt has no deadline of its own.
func TestCriticalRemovalPromptAutoBlocks(t *testing.T) {
	svc, db, sk := newTestService(t, 5*time.Second, config.DefaultPermissionRules(), nil)
	svc.autoWindow = 80 * time.Millisecond
	ctx := context.Background()
	sess := session.New("s", "/work/proj")
	sess.Config = map[string]string{SessionConfigKey: string(ModeBypass)}
	if err := (sqlite.SessionRepo{}).InsertTx(ctx, db.SQL(), sess); err != nil {
		t.Fatal(err)
	}
	req := tools.CheckRequest{SessionID: sess.ID, TurnID: "trn_" + hexStr(), Tool: "Bash",
		Resource: "rm -rf .", Effects: []tools.Effect{tools.EffectShell}, CallID: "c1"}
	for i := 0; i < MaxUnansweredRemovalPrompts; i++ {
		ok, reason, err := svc.Check(ctx, req)
		if err != nil || ok || !strings.Contains(reason, "Only a person may approve such a removal, and no person did") ||
			!strings.Contains(reason, "What was flagged: rm -rf .") || strings.Contains(reason, "gone unanswered") {
			t.Fatalf("unanswered prompt %d: ok=%v reason=%q err=%v", i+1, ok, reason, err)
		}
	}
	prompts := func() int { return len(storeTypes(t, db, sess.ID, event.PermissionRequested)) }
	if n := prompts(); n != MaxUnansweredRemovalPrompts {
		t.Fatalf("%d prompts", n)
	}
	ok, reason, err := svc.Check(ctx, req)
	if err != nil || ok || !strings.Contains(reason, "has already gone unanswered 3 times in this session, so it was not shown again") {
		t.Fatalf("after three unanswered prompts: ok=%v reason=%q err=%v", ok, reason, err)
	}
	if n := prompts(); n != MaxUnansweredRemovalPrompts {
		t.Fatalf("a fourth prompt was shown (%d)", n)
	}
	if sk.durableTypes()[event.PermissionBlocked] != 1 {
		t.Fatalf("the refusal was not recorded: %v", sk.durableTypes())
	}
	waits := func(name, mode string) {
		t.Helper()
		o := session.New(name, "/work/proj")
		o.Config = map[string]string{SessionConfigKey: mode}
		if err := (sqlite.SessionRepo{}).InsertTx(ctx, db.SQL(), o); err != nil {
			t.Fatal(err)
		}
		r := req
		r.SessionID = o.ID
		id, done := askFor(t, svc, r)
		list, err := svc.List(ctx, o.ID, "PENDING")
		d, _ := svc.Detail(ctx, id)
		if err != nil || len(list) != 1 || list[0].ExpiresAt.Sub(list[0].CreatedAt) < time.Second || d == nil || d.AutoBlock {
			t.Fatalf("%s prompt: %+v %+v (%v)", name, list, d, err)
		}
		if _, err := svc.Decide(ctx, id, "alice", false, ""); err != nil {
			t.Fatal(err)
		}
		<-done
	}
	waits("default", string(ModeDefault))
	t.Setenv(EnvDisableRemovalTimeout, "1")
	waits("auto with the timeout disabled", string(ModeAuto))
}

// PERM-32: one timed prompt per run of blocks; the prompt of the session
// total waits, and the counts start again after it (Claude Code 2.1.337).
func TestDenialLimitPromptRules(t *testing.T) {
	var d denials
	for i := 0; i < MaxConsecutiveDenials; i++ {
		d.blocked("s", "")
	}
	if !d.limitPrompt("s") || d.limitPrompt("s") {
		t.Fatal("the first prompt of a run is timed, the second is not")
	}
	d.passed("s")
	for i := 0; i < MaxConsecutiveDenials; i++ {
		d.blocked("s", "")
	}
	if !d.limitPrompt("s") {
		t.Fatal("a new run of blocks has its timed prompt again")
	}
	for d.blocked("s", "").total < MaxTotalDenials {
	}
	if d.limitPrompt("s") {
		t.Fatal("the prompt of the session total is not timed")
	}
	if c := d.blocked("s", ""); c.total != 1 || c.consecutive != 1 || c.overLimit() {
		t.Fatalf("counts after the session total prompt: %+v", c)
	}
}

// PERM-36: an ask rule's prompt says which rule asked, in Claude Code 2.1.337's
// words: the settings source by its name there, "overrides auto mode" in
// auto mode, and no hint for a rule of the managed settings.
func TestAskRuleReason(t *testing.T) {
	for _, c := range []struct {
		scope string
		mode  Mode
		want  string
	}{
		{"local", ModeDefault, "Rule Bash(git status:*) from project local settings says to ask.\n/permissions to update rules"},
		{"local", ModeBypass, "Rule Bash(git status:*) from project local settings says to ask.\n/permissions to update rules"},
		{"project", ModeAcceptEdits, "Rule Bash(git status:*) from shared project settings says to ask.\n/permissions to update rules"},
		{"flag", ModeDefault, "Rule Bash(git status:*) from command line arguments says to ask.\n/permissions to update rules"},
		{"user", ModeAuto, "Rule Bash(git status:*) from user settings overrides auto mode.\n/permissions to let auto mode decide"},
		{"managed", ModeAuto, "Rule Bash(git status:*) from enterprise managed settings says to ask."},
		{"managed", ModeDefault, "Rule Bash(git status:*) from enterprise managed settings says to ask."},
	} {
		rs := RuleSet{Settings: []PolicyRule{{ID: "s1", Source: SourceSettings, ToolPattern: "Bash", ResourcePattern: "git status*",
			Effect: Ask, Text: "Bash(git status:*)", Scope: c.scope}}}
		v := Evaluate(q(c.mode, "Bash", shellFx, "git status"), rs)
		if v.Effect != Ask || v.Reason != c.want {
			t.Errorf("%s/%s: %s %q, want ask %q", c.scope, c.mode, v.Effect, v.Reason, c.want)
		}
	}
}

// Claude Code's provisional blocks (lastRewriteMessageId,
// lastRewriteFingerprint, rewriteDenials): a classifier without a verdict
// counts once per model response, and the count is taken back when the
// call it was made for is blocked with a verdict, or allowed.
func TestDenialsWithoutVerdictAreProvisional(t *testing.T) {
	var d denials
	// Three calls of one response count once; the next response counts.
	for _, fp := range []string{"a", "b", "c"} {
		d.noVerdict("s", "m1", fp)
	}
	if c := d.by["s"]; c.consecutive != 1 || c.total != 0 || c.rewriteDenials != 1 || c.lastRewriteFingerprint != "a" {
		t.Fatalf("one response: %+v", c)
	}
	if c := d.noVerdict("s", "m2", "a"); c.consecutive != 2 || c.rewriteDenials != 2 {
		t.Fatalf("two responses: %+v", c)
	}
	// Another call's block leaves them; the same call's verdict replaces
	// them.
	if c := d.blocked("s", "other"); c.consecutive != 3 || c.total != 1 || c.rewriteDenials != 2 {
		t.Fatalf("another call blocked: %+v", c)
	}
	if c := d.blocked("s", "a"); c.consecutive != 2 || c.total != 2 || c.rewriteDenials != 0 || c.lastRewriteFingerprint != "" {
		t.Fatalf("the call blocked with a verdict: %+v", c)
	}
	// Allowed by a rule: the provisional blocks go, the real ones stay.
	d.noVerdict("s", "m3", "z")
	d.allowed("s", "y")
	if c := d.by["s"]; c.consecutive != 3 {
		t.Fatalf("another call allowed: %+v", c)
	}
	d.allowed("s", "z")
	if c := d.by["s"]; c.consecutive != 2 || c.rewriteDenials != 0 {
		t.Fatalf("the call allowed: %+v", c)
	}
	// A response that is not known always counts; a pass clears all.
	d.noVerdict("s", "", "q")
	d.noVerdict("s", "", "q")
	if c := d.by["s"]; c.consecutive != 4 {
		t.Fatalf("unknown responses: %+v", c)
	}
	d.passed("s")
	if c := d.by["s"]; c.consecutive != 0 || c.rewriteDenials != 0 || c.lastRewriteFingerprint != "" || c.total != 2 {
		t.Fatalf("after a pass: %+v", c)
	}
}

// OWN-120: what a Claude Desktop host makes of its `builtinToolPolicy`
// ("ask") is a managed `permissions.ask` rule with the bare tool name:
// the tool then asks in every mode that would allow it, bypassPermissions
// too. (Claude Code has no builtinToolPolicy setting of its own:
// docs/cc-parity/knowledge/03-tools.md.)
func TestManagedBareAskRuleAsksInEveryMode(t *testing.T) {
	for _, tool := range []string{"WebSearch", "WebFetch"} {
		rs := RuleSet{Settings: []PolicyRule{{ID: "m1", Source: SourceSettings, ToolPattern: tool, Effect: Ask, Text: tool, Scope: "managed"}}}
		for _, mode := range []Mode{ModeDefault, ModeAcceptEdits, ModeBypass, ModeAuto} {
			if v := Evaluate(q(mode, tool, netFx, "https://example.com"), rs); v.Effect != Ask {
				t.Errorf("%s in %s: %s, want ask", tool, mode, v.Effect)
			}
		}
	}
}
