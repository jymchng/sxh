package permissions

import (
	"encoding/json"
	"testing"
)

func TestSandboxAutoAllow(t *testing.T) {
	sandboxed := SandboxCall{Sandboxed: true, AutoAllow: true}
	eval := func(mode Mode, cmd string, rs RuleSet, c SandboxCall) Verdict {
		qq := q(mode, "Bash", shellFx, cmd)
		return adjustForSandbox(qq, rs, Evaluate(qq, rs), c)
	}

	// The shipped "Bash asks" rule is what auto-allow replaces.
	if v := eval(ModeDefault, "make build", defaultRules(), sandboxed); v.Effect != Allow || v.Source != SourceSandbox {
		t.Fatalf("sandboxed command: %+v", v)
	}
	// A read-only command in the sandbox is auto-allow's too (Claude
	// Code's reason_type "other"); outside it stays the read-only check's.
	if v := eval(ModeDefault, "ls", defaultRules(), sandboxed); v.Effect != Allow || v.Source != SourceSandbox || v.Reason != sandboxAllowReason {
		t.Fatalf("sandboxed read-only command: %+v", v)
	}
	if v := eval(ModeDefault, "ls", defaultRules(), SandboxCall{AutoAllow: true}); v.Effect != Allow || v.Source == SourceSandbox {
		t.Fatalf("unsandboxed read-only command: %+v", v)
	}

	if v := eval(ModeDefault, "make build", defaultRules(), SandboxCall{Sandboxed: true}); v.Effect != Ask {
		t.Fatalf("auto_allow off: %+v", v)
	}
	if v := eval(ModeDefault, "make build", defaultRules(), SandboxCall{AutoAllow: true}); v.Effect != Ask {
		t.Fatalf("unsandboxed command: %+v", v)
	}

	// An explicit deny rule always wins.
	deny := defaultRules()
	deny.Config = append(deny.Config, PolicyRule{ID: "config:1", Source: SourceConfig, ToolPattern: "Bash", ResourcePattern: "make *", Effect: Deny})
	if v := eval(ModeDefault, "make build", deny, sandboxed); v.Effect != Deny {
		t.Fatalf("deny rule: %+v", v)
	}
	// So does an ask rule that names the command.
	ask := defaultRules()
	ask.Config = append(ask.Config, PolicyRule{ID: "config:1", Source: SourceConfig, ToolPattern: "Bash", ResourcePattern: "make *", Effect: Ask})
	if v := eval(ModeDefault, "make build", ask, sandboxed); v.Effect != Ask {
		t.Fatalf("specific ask rule: %+v", v)
	}
	// Plan mode keeps denying writers; a critical path keeps asking.
	if v := eval(ModePlan, "make build", defaultRules(), sandboxed); v.Effect != Deny {
		t.Fatalf("plan mode: %+v", v)
	}
	if v := eval(ModeDefault, "rm -rf .", defaultRules(), sandboxed); v.Effect != Ask || v.Floor == "" {
		t.Fatalf("critical removal: %+v", v)
	}
	// Other tools are not touched.
	wq := q(ModeDefault, "Write", writeFx, "a.txt")
	if v := adjustForSandbox(wq, askRules(), Evaluate(wq, askRules()), sandboxed); v.Effect != Ask {
		t.Fatalf("Write: %+v", v)
	}
}

// A call that leaves the sandbox asks, with Claude Code 2.1.351's
// reason, whatever rule allows the command; bypass mode alone runs it
// (live, -p: docs/cc-parity/captures/cc-2.1.351/sandbox/print/runs.txt).
func TestSandboxEscapeAsks(t *testing.T) {
	escape := SandboxCall{Escape: true}
	allowAll := RuleSet{Default: Allow}
	for _, mode := range []Mode{ModeDefault, ModeAcceptEdits} {
		qq := q(mode, "Bash", shellFx, "curl https://example.com")
		v := adjustForSandbox(qq, allowAll, Evaluate(qq, allowAll), escape)
		if v.Effect != Ask || v.Source != SourceSandbox || v.Risk == RiskLow || v.Reason != "Run outside of the sandbox" {
			t.Fatalf("%s: escape verdict %+v", mode, v)
		}
	}
	// The default policy's question becomes the sandbox's.
	qq := q(ModeDefault, "Bash", shellFx, "make build")
	if v := adjustForSandbox(qq, defaultRules(), Evaluate(qq, defaultRules()), escape); v.Effect != Ask || v.Source != SourceSandbox || v.Reason != "Run outside of the sandbox" {
		t.Fatalf("default rules: %+v", v)
	}
	// Its prompt is titled as Claude Code's.
	d := promptDetail("a", qq, adjustForSandbox(qq, defaultRules(), Evaluate(qq, defaultRules()), escape), defaultRules(), nil)
	if d.Title != "Bash command · unsandboxed" {
		t.Fatalf("title %q", d.Title)
	}
	// The reason is Claude Code's decision reason, then why the command
	// needs approval where it names a path.
	if d.Reason != "Run outside of the sandbox" {
		t.Fatalf("reason %q", d.Reason)
	}
	wq := q(ModeDefault, "Bash", shellFx, "touch a.txt")
	wq.WorkspaceRoot, wq.WorkingDirs, wq.Cwd = "/work/proj", []string{"/work/proj"}, "/work/proj"
	wd := promptDetail("a", wq, adjustForSandbox(wq, defaultRules(), Evaluate(wq, defaultRules()), escape), defaultRules(), nil)
	if want := "Run outside of the sandbox\ntouch in '/work/proj/a.txt' needs approval. The path is inside the working directories for this session ('/work/proj'), and sxh asks before a shell command creates, changes or removes files there."; wd.Reason != want {
		t.Fatalf("reason with a path:\n got %q\nwant %q", wd.Reason, want)
	}
	// No rule is offered for it: Yes (and the mode switches) only.
	var opts []GrantOption
	if err := json.Unmarshal(d.GrantOptions, &opts); err != nil || len(opts) == 0 {
		t.Fatalf("grant options %s: %v", d.GrantOptions, err)
	}
	for _, o := range opts {
		if o.Scope != ScopeOnce {
			t.Fatalf("an escape offers %+v", o)
		}
	}
	if d := promptDetail("a", qq, Evaluate(qq, defaultRules()), defaultRules(), nil); d.Title != "Bash command" {
		t.Fatalf("sandboxed title %q", d.Title)
	}
	// Bypass mode runs it.
	qq = q(ModeBypass, "Bash", shellFx, "curl https://example.com")
	if v := adjustForSandbox(qq, allowAll, Evaluate(qq, allowAll), escape); v.Effect != Allow {
		t.Fatalf("bypass: %+v", v)
	}
	// dontAsk turns the prompt into a denial; a deny rule stays a deny.
	qq = q(ModeDontAsk, "Bash", shellFx, "ls")
	if v := adjustForSandbox(qq, allowAll, Evaluate(qq, allowAll), escape); v.Effect != Deny {
		t.Fatalf("dontAsk: %+v", v)
	}
	deny := RuleSet{Default: Allow, Config: []PolicyRule{{ID: "c", Source: SourceConfig, ToolPattern: "Bash", Effect: Deny}}}
	qq = q(ModeDefault, "Bash", shellFx, "ls")
	if v := adjustForSandbox(qq, deny, Evaluate(qq, deny), escape); v.Effect != Deny {
		t.Fatalf("deny rule: %+v", v)
	}
}

// dontAsk refuses what would ask; a sandboxed command that auto-allow
// covers does not ask, so it runs (Claude Code 2.1.351, live).
// A sandboxed Monitor command that auto-allow lets run says so in its
// own check (Claude Code 2.1.351 -p, live: permission_decision
// accept/other for Monitor as for Bash).
func TestSandboxAutoAllowMonitor(t *testing.T) {
	mq := q(ModeDefault, "Monitor", shellFx, "echo tick > mon.txt; cat mon.txt")
	v := Evaluate(mq, defaultRules())
	if v.Effect != Allow || v.Source != SourceDefault {
		t.Skipf("the Monitor call is not allowed by default here: %+v", v)
	}
	if a := adjustForSandbox(mq, defaultRules(), v, SandboxCall{Sandboxed: true, AutoAllow: true}); a.Source != SourceSandbox || a.Reason != sandboxAllowReason {
		t.Fatalf("sandboxed with auto-allow: %+v", a)
	}
	if a := adjustForSandbox(mq, defaultRules(), v, SandboxCall{Sandboxed: true}); a.Source != SourceDefault {
		t.Fatalf("sandboxed without auto-allow: %+v", a)
	}
	if a := adjustForSandbox(mq, defaultRules(), v, SandboxCall{}); a.Source != SourceDefault {
		t.Fatalf("not sandboxed: %+v", a)
	}
}

func TestSandboxAutoAllowInDontAsk(t *testing.T) {
	qq := q(ModeDontAsk, "Bash", shellFx, "make build")
	v := Evaluate(qq, defaultRules())
	if v.Effect != Deny {
		t.Fatalf("dontAsk without the sandbox: %+v", v)
	}
	if got := adjustForSandbox(qq, defaultRules(), v, SandboxCall{Sandboxed: true, AutoAllow: true}); got.Effect != Allow || got.Source != SourceSandbox {
		t.Fatalf("sandboxed, auto-allow: %+v", got)
	}
	for name, c := range map[string]SandboxCall{"auto-allow off": {Sandboxed: true}, "not sandboxed": {AutoAllow: true}, "escape": {Escape: true, AutoAllow: true}} {
		if got := adjustForSandbox(qq, defaultRules(), v, c); got.Effect != Deny {
			t.Fatalf("%s: %+v", name, got)
		}
	}
	// A deny rule is not the mode's refusal.
	deny := defaultRules()
	deny.Config = append(deny.Config, PolicyRule{ID: "config:1", Source: SourceConfig, ToolPattern: "Bash", ResourcePattern: "make *", Effect: Deny})
	if got := adjustForSandbox(qq, deny, Evaluate(qq, deny), SandboxCall{Sandboxed: true, AutoAllow: true}); got.Effect != Deny {
		t.Fatalf("deny rule: %+v", got)
	}
}

func TestCommandExcluded(t *testing.T) {
	pats := []string{"docker *", "npm run build"}
	for cmd, want := range map[string]bool{
		"docker ps":                     true,
		"docker build . && docker push": true,
		"npm run build":                 true,
		"npm run test":                  false,
		"docker ps && rm -rf x":         false,
		"docker ps > out.txt":           false, // a redirect keeps it sandboxed
		"docker $(echo ps)":             false,
		"docker run $IMAGE":             true, // a plain variable does not keep it sandboxed (Claude Code 2.1.351, live)
		"docker ps; docker inspect $?":  true,
		"docker run ${IMAGE:-$(id)}":    false,
		"docker run \"$(id)\"":          false,
		"docker run `id`":               false,
		"IMAGE=x docker run $IMAGE":     false,
		"cd /tmp && docker ps":          false,
		"":                              false,
	} {
		if got := CommandExcluded(pats, cmd); got != want {
			t.Errorf("CommandExcluded(%q) = %v, want %v", cmd, got, want)
		}
	}
	if CommandExcluded(nil, "docker ps") {
		t.Error("no patterns excluded a command")
	}
}

// The sandbox proxy's question about a host (Claude Code 2.1.337 `Ako`):
// the mode decides it, whatever the rules allow.
func TestSandboxNetworkRequest(t *testing.T) {
	netFx := []string{EffectClassNetwork}
	allowAll := RuleSet{Default: Allow, Config: []PolicyRule{{ID: "config:0", Source: SourceConfig, ToolPattern: "*", Effect: Allow}}}
	for mode, want := range map[Mode]Effect{
		ModeDefault: Ask, ModeAcceptEdits: Ask, ModePlan: Ask, ModeAuto: Ask,
		ModeBypass: Allow, ModeDontAsk: Deny,
	} {
		qq := q(mode, SandboxNetworkTool, netFx, "example.com")
		if v := Evaluate(qq, allowAll); v.Effect != want {
			t.Errorf("%s: %+v, want %s", mode, v, want)
		}
	}
	// Plan mode with bypass available does not ask.
	qq := q(ModePlan, SandboxNetworkTool, netFx, "example.com")
	qq.BypassStarted = true
	if v := Evaluate(qq, allowAll); v.Effect != Allow {
		t.Errorf("plan mode with bypass available: %+v", v)
	}
	if got := TitleFor(qq); got != "Network request outside of sandbox" {
		t.Errorf("title = %q", got)
	}
	// "Yes" and "Yes, and don't ask again for <host>" (the rule Claude
	// Code writes); no saved answer for a host that is no plain name.
	opts := GrantOptionsWith(qq, allowAll)
	if len(opts) != 2 || opts[0].Label != "Yes" || opts[1].Scope != ScopeLocal ||
		opts[1].Label != "Yes, and don't ask again for example.com" ||
		len(opts[1].SettingsRules) != 1 || opts[1].SettingsRules[0] != "WebFetch(domain:example.com)" {
		t.Errorf("grant options: %+v", opts)
	}
	qq.Resource = "*.example.com"
	if opts := GrantOptionsWith(qq, allowAll); len(opts) != 1 {
		t.Errorf("grant options of a pattern host: %+v", opts)
	}
}
