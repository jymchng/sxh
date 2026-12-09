package permissions

import "testing"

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
	// Off, or not sandboxed (excluded, unavailable): the prompt stays.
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

func TestSandboxEscapeAlwaysAsks(t *testing.T) {
	escape := SandboxCall{Escape: true}
	allowAll := RuleSet{Default: Allow}
	for _, mode := range []Mode{ModeDefault, ModeAcceptEdits, ModeBypass} {
		qq := q(mode, "Bash", shellFx, "curl https://example.com")
		v := adjustForSandbox(qq, allowAll, Evaluate(qq, allowAll), escape)
		if v.Effect != Ask || v.Source != SourceSandbox || v.Risk == RiskLow {
			t.Fatalf("%s: escape verdict %+v", mode, v)
		}
	}
	// dontAsk turns the prompt into a denial; a deny rule stays a deny.
	qq := q(ModeDontAsk, "Bash", shellFx, "ls")
	if v := adjustForSandbox(qq, allowAll, Evaluate(qq, allowAll), escape); v.Effect != Deny {
		t.Fatalf("dontAsk: %+v", v)
	}
	deny := RuleSet{Default: Allow, Config: []PolicyRule{{ID: "c", Source: SourceConfig, ToolPattern: "Bash", Effect: Deny}}}
	qq = q(ModeDefault, "Bash", shellFx, "ls")
	if v := adjustForSandbox(qq, deny, Evaluate(qq, deny), escape); v.Effect != Deny {
		t.Fatalf("deny rule: %+v", v)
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
