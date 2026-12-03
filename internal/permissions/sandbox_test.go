package permissions

import "testing"

func TestSandboxAutoAllow(t *testing.T) {
	sandboxed := SandboxCall{Sandboxed: true, AutoAllow: true}
	eval := func(mode Mode, cmd string, rs RuleSet, c SandboxCall) Verdict {
		qq := q(mode, "execute_shell", shellFx, cmd)
		return adjustForSandbox(qq, rs, Evaluate(qq, rs), c)
	}

	// The shipped "execute_shell asks" rule is what auto-allow replaces.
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
	deny.Config = append(deny.Config, PolicyRule{ID: "config:1", Source: SourceConfig, ToolPattern: "execute_shell", ResourcePattern: "make *", Effect: Deny})
	if v := eval(ModeDefault, "make build", deny, sandboxed); v.Effect != Deny {
		t.Fatalf("deny rule: %+v", v)
	}
	// So does an ask rule that names the command.
	ask := defaultRules()
	ask.Config = append(ask.Config, PolicyRule{ID: "config:1", Source: SourceConfig, ToolPattern: "execute_shell", ResourcePattern: "make *", Effect: Ask})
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
	wq := q(ModeDefault, "write_file", writeFx, "a.txt")
	if v := adjustForSandbox(wq, askRules(), Evaluate(wq, askRules()), sandboxed); v.Effect != Ask {
		t.Fatalf("write_file: %+v", v)
	}
}

func TestSandboxEscapeAlwaysAsks(t *testing.T) {
	escape := SandboxCall{Escape: true}
	allowAll := RuleSet{Default: Allow}
	for _, mode := range []Mode{ModeDefault, ModeAcceptEdits, ModeBypass} {
		qq := q(mode, "execute_shell", shellFx, "curl https://example.com")
		v := adjustForSandbox(qq, allowAll, Evaluate(qq, allowAll), escape)
		if v.Effect != Ask || v.Source != SourceSandbox || v.Risk == RiskLow {
			t.Fatalf("%s: escape verdict %+v", mode, v)
		}
	}
	// dontAsk turns the prompt into a denial; a deny rule stays a deny.
	qq := q(ModeDontAsk, "execute_shell", shellFx, "ls")
	if v := adjustForSandbox(qq, allowAll, Evaluate(qq, allowAll), escape); v.Effect != Deny {
		t.Fatalf("dontAsk: %+v", v)
	}
	deny := RuleSet{Default: Allow, Config: []PolicyRule{{ID: "c", Source: SourceConfig, ToolPattern: "execute_shell", Effect: Deny}}}
	qq = q(ModeDefault, "execute_shell", shellFx, "ls")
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
