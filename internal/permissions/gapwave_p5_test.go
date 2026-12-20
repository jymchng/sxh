package permissions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/tools"
)

// D345-03: with the managed permissions.webFetchAllowRulesSkipAsk, a
// WebFetch(domain:…) allow rule answers before an ask rule on every
// site; deny rules still win, and a tool-wide allow lifts nothing.
func TestWebFetchAllowRulesSkipAsk(t *testing.T) {
	rs := RuleSet{Default: Ask}
	rs.Settings = append(rs.Settings, mustParse(t, "WebFetch", Ask)...)
	rs.Settings = append(rs.Settings, mustParse(t, "WebFetch(domain:docs.example.com)", Allow)...)
	rs.Settings = append(rs.Settings, mustParse(t, "WebFetch(domain:bad.example.com)", Allow)...)
	rs.Settings = append(rs.Settings, mustParse(t, "WebFetch(domain:bad.example.com)", Deny)...)
	fetch := func(url string, on bool) Verdict {
		qq := q(ModeDefault, "WebFetch", netFx, url)
		qq.WebFetchAllowSkipAsk = on
		return Evaluate(qq, rs)
	}
	if v := fetch("https://docs.example.com/a", false); v.Effect != Ask {
		t.Fatalf("setting off, allowed site: %+v", v)
	}
	if v := fetch("https://docs.example.com/a", true); v.Effect != Allow {
		t.Fatalf("setting on, allowed site: %+v", v)
	}
	if v := fetch("https://other.example.com/a", true); v.Effect != Ask {
		t.Fatalf("setting on, other site: %+v", v)
	}
	if v := fetch("https://bad.example.com/a", true); v.Effect != Deny {
		t.Fatalf("setting on, denied site: %+v", v)
	}
	// A tool-wide allow names no site.
	wide := RuleSet{Default: Ask}
	wide.Settings = append(wide.Settings, mustParse(t, "WebFetch", Ask)...)
	wide.Settings = append(wide.Settings, mustParse(t, "WebFetch", Allow)...)
	qq := q(ModeDefault, "WebFetch", netFx, "https://docs.example.com/a")
	qq.WebFetchAllowSkipAsk = true
	if v := Evaluate(qq, wide); v.Effect != Ask {
		t.Fatalf("tool-wide allow: %+v", v)
	}
	// Other tools are not touched.
	bq := q(ModeDefault, "Bash", shellFx, "make")
	bq.WebFetchAllowSkipAsk = true
	if v := Evaluate(bq, defaultRules()); v.Effect != Ask {
		t.Fatalf("Bash: %+v", v)
	}
}

// D345-37: in auto mode (and in plan mode that uses the classifier) a
// sandboxed command is checked like any other: autoAllowBashIfSandboxed
// allows nothing there, and a blanket Bash ask rule asks.
func TestSandboxAutoAllowNotInAutoMode(t *testing.T) {
	sandboxed := SandboxCall{Sandboxed: true, AutoAllow: true}
	for _, mode := range []Mode{ModeAuto} {
		qq := q(mode, "Bash", shellFx, "make build")
		v := adjustForSandbox(qq, defaultRules(), Evaluate(qq, defaultRules()), sandboxed)
		if v.Effect != Ask || !v.Classify || v.Source == SourceSandbox {
			t.Fatalf("%s: sandboxed command skipped the classifier: %+v", mode, v)
		}
	}
	// A blanket Bash ask rule of the settings asks the user in auto mode.
	ask := defaultRules()
	ask.Settings = mustParse(t, "Bash", Ask)
	qq := q(ModeAuto, "Bash", shellFx, "make build")
	if v := adjustForSandbox(qq, ask, Evaluate(qq, ask), sandboxed); v.Effect != Ask || v.Classify || !v.UserAsk {
		t.Fatalf("blanket Bash ask rule in auto mode: %+v", v)
	}
	// Default mode keeps the auto-allow.
	dq := q(ModeDefault, "Bash", shellFx, "make build")
	if v := adjustForSandbox(dq, defaultRules(), Evaluate(dq, defaultRules()), sandboxed); v.Effect != Allow || v.Source != SourceSandbox {
		t.Fatalf("default mode: %+v", v)
	}
	// Plan mode with the classifier: no sandbox auto-allow either.
	pq := q(ModePlan, "Bash", shellFx, "make build")
	pq.PlanAuto = true
	if v := adjustForSandbox(pq, defaultRules(), Evaluate(pq, defaultRules()), sandboxed); v.Source == SourceSandbox {
		t.Fatalf("plan+auto: %+v", v)
	}
}

// D346-27: cp and sed that only read a skill, agent or command folder
// do not count as writing it; writing there still does.
func TestCpSedReadProtectedFolders(t *testing.T) {
	root := "/work/proj"
	for _, c := range []string{
		"cp .sxh/skills/x/SKILL.md notes.md",
		"cp -r .sxh/agents backup",
		"cp .sxh/commands/a.md .sxh/skills/x/ref.md out/",
		"cp -t out .sxh/skills/x/SKILL.md",
		"sed -n 1,5p .sxh/skills/x/SKILL.md",
		"sed s/a/b/ .sxh/commands/a.md",
		"sed -e s/a/b/ .sxh/agents/r.md",
	} {
		if got := protectedShellTarget(c, root, ""); got != "" {
			t.Errorf("%q: read operand %q taken as a write", c, got)
		}
	}
	for _, c := range []string{
		"cp notes.md .sxh/skills/x/SKILL.md",
		"cp -t .sxh/skills/x notes.md",
		"cp a b .sxh/commands/",
		"sed -i s/a/b/ .sxh/skills/x/SKILL.md",
		"sed -i.bak -e s/a/b/ .sxh/agents/r.md",
		"sed --in-place s/a/b/ .sxh/commands/a.md",
		"rm .sxh/skills/x/SKILL.md",
		"sed -n p a.txt > .sxh/skills/x/SKILL.md",
	} {
		if got := protectedShellTarget(c, root, ""); got == "" {
			t.Errorf("%q: write to a protected folder not found", c)
		}
	}
	// The copy is an edit inside the workspace: acceptEdits runs it.
	if !WorkspaceFileCommand("cp .sxh/skills/x/SKILL.md notes.md", root) {
		t.Error("cp out of a skill folder is a workspace file command")
	}
	if WorkspaceFileCommand("cp notes.md .sxh/skills/x/SKILL.md", root) {
		t.Error("cp into a skill folder is not")
	}
	if WorkspaceFileCommand("cp /etc/passwd notes.md", root) {
		t.Error("cp from outside the workspace is not")
	}
	// Default mode: such a read asks as any Bash command does, with no
	// "always confirmed" floor.
	if v := Evaluate(q(ModeDefault, "Bash", shellFx, "cp .sxh/skills/x/SKILL.md notes.md"), defaultRules()); v.Floor != "" {
		t.Errorf("floor on a read: %+v", v)
	}
	if v := Evaluate(q(ModeAcceptEdits, "Bash", shellFx, "cp .sxh/skills/x/SKILL.md notes.md"), defaultRules()); v.Effect != Allow {
		t.Errorf("acceptEdits: %+v", v)
	}
}

// D346-34: auto mode sends an edit of a PreToolUse or PermissionRequest
// hook script to the classifier; other files keep the fast path, and
// the other modes do not change.
func TestAutoModeChecksHookScriptEdits(t *testing.T) {
	hook := "/work/proj/.hooks/guard.sh"
	with := func(mode Mode, tool string, fx []string, res string) Verdict {
		qq := q(mode, tool, fx, res)
		qq.HookScripts = []string{hook}
		return Evaluate(qq, defaultRules())
	}
	for _, c := range []struct {
		tool string
		fx   []string
		res  string
	}{
		{"Edit", writeFx, ".hooks/guard.sh"},
		{"Write", writeFx, hook},
		{"Bash", shellFx, "rm .hooks/guard.sh"},
		{"Bash", shellFx, "rm -rf .hooks"},
		{"Bash", shellFx, "cp other.sh .hooks/guard.sh"},
	} {
		if v := with(ModeAuto, c.tool, c.fx, c.res); v.Effect != Ask || !v.Classify {
			t.Errorf("auto %s %q: %+v, want the classifier", c.tool, c.res, v)
		}
	}
	if v := with(ModeAuto, "Edit", writeFx, "main.go"); v.Effect != Allow {
		t.Errorf("auto edit of another file: %+v", v)
	}
	if v := with(ModeAuto, "Bash", shellFx, "touch notes.txt"); v.Effect != Allow {
		t.Errorf("auto touch of another file: %+v", v)
	}
	if v := with(ModeAcceptEdits, "Edit", writeFx, ".hooks/guard.sh"); v.Effect != Allow {
		t.Errorf("acceptEdits: %+v", v)
	}
	// Without hook scripts nothing changes.
	if v := Evaluate(q(ModeAuto, "Edit", writeFx, ".hooks/guard.sh"), defaultRules()); v.Effect != Allow {
		t.Errorf("no hook scripts: %+v", v)
	}
}

// D345-36 (OWN-027): where the auto mode classifier decides, the allow
// of a settings or plugin hook approves; the allow of a skill, command
// or agent hook is ignored. Ask rules of the user and safety floors
// hold against every hook.
func TestHookAllowInAutoMode(t *testing.T) {
	qq := q(ModeAuto, "Bash", shellFx, "make deploy")
	v := Evaluate(qq, defaultRules())
	if v.Effect != Ask || !v.Classify {
		t.Fatalf("setup: %+v", v)
	}
	for _, src := range []string{"settings", "plugin:guard"} {
		got := applyHookDecision(&tools.HookDecision{Decision: "allow", Source: src}, qq, v)
		if got.Effect != Allow || got.Classify || got.Reason != HookAllowReason {
			t.Errorf("%s hook: %+v, want the call approved", src, got)
		}
	}
	for _, src := range []string{"skill:deploy", "settings", "plugin:guard"} {
		// Frontmatter hooks, whatever their label (a command's or an
		// agent's hook has no skill name; a plugin's skill has both).
		got := applyHookDecision(&tools.HookDecision{Decision: "allow", Source: src, Frontmatter: true}, qq, v)
		if got.Effect != Ask || !got.Classify {
			t.Errorf("frontmatter hook (%s): %+v, want the classifier", src, got)
		}
	}
	// Outside auto mode a frontmatter hook's allow still answers.
	dq := q(ModeDefault, "Bash", shellFx, "make deploy")
	if got := applyHookDecision(&tools.HookDecision{Decision: "allow", Frontmatter: true}, dq, Evaluate(dq, defaultRules())); got.Effect != Allow {
		t.Errorf("default mode, frontmatter hook: %+v", got)
	}
	// The user's ask rule and a safety floor hold.
	ask := defaultRules()
	ask.Settings = mustParse(t, "Bash(make deploy)", Ask)
	if got := applyHookDecision(&tools.HookDecision{Decision: "allow", Source: "settings"}, qq, Evaluate(qq, ask)); got.Effect != Ask {
		t.Errorf("ask rule: %+v", got)
	}
	rq := q(ModeAuto, "Bash", shellFx, "rm -rf .")
	if got := applyHookDecision(&tools.HookDecision{Decision: "allow", Source: "settings"}, rq, Evaluate(rq, defaultRules())); got.Effect != Ask {
		t.Errorf("critical removal: %+v", got)
	}
	deny := defaultRules()
	deny.Settings = mustParse(t, "Bash(make deploy)", Deny)
	if got := applyHookDecision(&tools.HookDecision{Decision: "allow", Source: "settings"}, qq, Evaluate(qq, deny)); got.Effect != Deny {
		t.Errorf("deny rule: %+v", got)
	}
}

// S346-13: a classifier request that no longer fits its model puts the
// call to the person with Claude Code's reason; where nobody can be
// asked the call does not run, with the 2.1.346 text. Rules too large
// to send refuse the call.
func TestAutoModeTooLongAndTooLarge(t *testing.T) {
	svc, _, _, req := autoService(t)
	ctx := context.Background()
	fail := ErrClassifierTooLong
	svc.SetClassifier(func(context.Context, ClassifyRequest) (ClassifyResult, error) {
		return ClassifyResult{Model: "small"}, fmt.Errorf("%w: prompt is too long", fail)
	})
	id, done := askFor(t, svc, req)
	d, err := svc.Detail(ctx, id)
	if err != nil || d.Reason != AutoTooLongAsk {
		t.Fatalf("prompt reason %q (%v)", d.Reason, err)
	}
	if _, err := svc.Decide(ctx, id, "alice", true, ""); err != nil {
		t.Fatal(err)
	}
	if ok := <-done; !ok {
		t.Fatal("the approved call did not run")
	}
	// Nobody can be asked: the call does not run.
	ok, why, err := svc.Check(WithoutPrompt(ctx), req)
	if err != nil || ok || why != tools.AutoTooLongText {
		t.Fatalf("no prompt: ok=%v why=%q err=%v", ok, why, err)
	}
	fail = ErrAutoSettingsTooLarge
	ok, why, err = svc.Check(ctx, req)
	if err != nil || ok || why != tools.AutoSettingsTooLargeText {
		t.Fatalf("too large: ok=%v why=%q err=%v", ok, why, err)
	}
}

// S346-14: the denial the model reads is Claude Code 2.1.346's, with
// 2.1.351's sentence on how to ask (captures/cc-2.1.351/signedin).
func TestAutoDenialText346(t *testing.T) {
	got := tools.AutoDenialMessage("Bash", "[X] runs a script")
	want := "Permission for this action was denied by the sxh auto mode classifier. Reason: [X] runs a script. If you have other tasks that don't depend on this action, continue working on those. IMPORTANT: If another way does not do what was denied, take it. But do not get the denied action itself done with a different tool, in smaller steps or with a script. You can still ask the user to approve it, and still stop work that they asked you to stop. When you ask, say plainly that auto mode blocked the action and why, and show exactly what it would do and where. If you believe this capability is essential to complete the user's request, first try a safer method. Get as much of the rest of the task done as you can, then STOP and explain to the user what you were trying to do and why you need this permission. Let the user decide how to proceed. To allow this type of action in the future, the user can add a permission rule for Bash to their settings."
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if tools.AutoDenialReason(got) != "[X] runs a script" {
		t.Fatalf("reason: %q", tools.AutoDenialReason(got))
	}
}

// 15:125: a call auto mode refused without a safety check carries
// auto_mode_unchecked on its permission.blocked event (Claude Code's
// permission_denials[].auto_mode_unchecked); a judged block and a
// too-long refusal carry none.
func TestAutoModeUncheckedOnBlockedEvent(t *testing.T) {
	cases := []struct {
		name string
		res  ClassifyResult
		err  error
		want string
	}{
		{"no classifier", ClassifyResult{}, ErrNoClassifier, AutoUncheckedNoCheck},
		{"too large", ClassifyResult{Model: "m"}, ErrAutoSettingsTooLarge, AutoUncheckedNoCheck},
		{"outage", ClassifyResult{Model: "m", CallFailed: true}, errors.New("503 overloaded"), AutoUncheckedNoVerdict},
		{"too long", ClassifyResult{Model: "m"}, fmt.Errorf("%w: prompt is too long", ErrClassifierTooLong), ""},
		{"judged", ClassifyResult{Block: true, Reason: "[X] no", Model: "m"}, nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			svc, _, sk, req := autoService(t)
			svc.SetClassifier(func(context.Context, ClassifyRequest) (ClassifyResult, error) { return c.res, c.err })
			if ok, why, err := svc.Check(WithoutPrompt(context.Background()), req); err != nil || ok {
				t.Fatalf("ok=%v why=%q err=%v", ok, why, err)
			}
			var payload struct {
				Unchecked *string `json:"auto_mode_unchecked"`
			}
			n := 0
			sk.mu.Lock()
			for _, e := range sk.durable {
				if e.Type == event.PermissionBlocked {
					n++
					_ = json.Unmarshal(e.Payload, &payload)
				}
			}
			sk.mu.Unlock()
			if n != 1 {
				t.Fatalf("%d permission.blocked events", n)
			}
			got := ""
			if payload.Unchecked != nil {
				got = *payload.Unchecked
			}
			if got != c.want {
				t.Fatalf("auto_mode_unchecked = %q, want %q", got, c.want)
			}
		})
	}
}
