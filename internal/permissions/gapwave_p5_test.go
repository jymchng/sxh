package permissions

import (
	"testing"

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
		"cp .claude/skills/x/SKILL.md notes.md",
		"cp -r .claude/agents backup",
		"cp .claude/commands/a.md .claude/skills/x/ref.md out/",
		"cp -t out .claude/skills/x/SKILL.md",
		"sed -n 1,5p .claude/skills/x/SKILL.md",
		"sed s/a/b/ .claude/commands/a.md",
		"sed -e s/a/b/ .claude/agents/r.md",
	} {
		if got := protectedShellTarget(c, root); got != "" {
			t.Errorf("%q: read operand %q taken as a write", c, got)
		}
	}
	for _, c := range []string{
		"cp notes.md .claude/skills/x/SKILL.md",
		"cp -t .claude/skills/x notes.md",
		"cp a b .claude/commands/",
		"sed -i s/a/b/ .claude/skills/x/SKILL.md",
		"sed -i.bak -e s/a/b/ .claude/agents/r.md",
		"sed --in-place s/a/b/ .claude/commands/a.md",
		"rm .claude/skills/x/SKILL.md",
		"sed -n p a.txt > .claude/skills/x/SKILL.md",
	} {
		if got := protectedShellTarget(c, root); got == "" {
			t.Errorf("%q: write to a protected folder not found", c)
		}
	}
	// The copy is an edit inside the workspace: acceptEdits runs it.
	if !WorkspaceFileCommand("cp .claude/skills/x/SKILL.md notes.md", root) {
		t.Error("cp out of a skill folder is a workspace file command")
	}
	if WorkspaceFileCommand("cp notes.md .claude/skills/x/SKILL.md", root) {
		t.Error("cp into a skill folder is not")
	}
	if WorkspaceFileCommand("cp /etc/passwd notes.md", root) {
		t.Error("cp from outside the workspace is not")
	}
	// Default mode: such a read asks as any Bash command does, with no
	// "always confirmed" floor.
	if v := Evaluate(q(ModeDefault, "Bash", shellFx, "cp .claude/skills/x/SKILL.md notes.md"), defaultRules()); v.Floor != "" {
		t.Errorf("floor on a read: %+v", v)
	}
	if v := Evaluate(q(ModeAcceptEdits, "Bash", shellFx, "cp .claude/skills/x/SKILL.md notes.md"), defaultRules()); v.Effect != Allow {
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
