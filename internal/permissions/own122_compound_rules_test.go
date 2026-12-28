package permissions

import "testing"

// TestCompoundCommandUnderSeveralRules: a compound command runs without
// asking when each of its commands is read-only or has an allow rule of
// its own, as in Claude Code 2.1.358 (live): the rules its prompt saves
// for a compound command then cover that command.
func TestCompoundCommandUnderSeveralRules(t *testing.T) {
	var rules []PolicyRule
	for _, r := range []string{"Read(//etc/**)", "Bash(exit 3)", "Bash(make test *)", "Bash(make install *)", "Bash(touch /tmp/zz1.txt)"} {
		p, err := ParseRule(r, Allow, RuleContext{WorkspaceRoot: "/work/proj"})
		if err != nil {
			t.Fatal(err)
		}
		rules = append(rules, p...)
	}
	for cmd, want := range map[string]Effect{
		"ls /etc; exit 3":             Allow,
		"cat /etc/hostname; exit 3":   Allow,
		"make test && make install":   Allow,
		"make test 2>&1 | tail -3":    Allow,
		"ls; make test; exit 3":       Allow,
		"timeout 5 make test; exit 3": Allow,
		// A part with no rule, a path no rule covers, a variable, a
		// redirection to a file, a cd, a substitution: it asks.
		"make test; make clean":              Ask,
		"ls /usr/lib; exit 3":                Ask,
		"make test; exit 4":                  Ask,
		"make test $X; exit 3":               Ask,
		"make test > out.log; exit 3":        Ask,
		"cd /tmp && make test":               Ask,
		"make test; exit 3 &":                Ask,
		"make test `id`; exit 3":             Ask,
		"touch /tmp/zz1.txt; make test":      Ask, // a write outside the working directories still asks
		"make test; echo 'x; rm -rf /tmp/q'": Ask, // quoted text that would read as two commands
		"make test; rm -rf /tmp/q":           Ask,
	} {
		qq := q(ModeDefault, "Bash", shellFx, cmd)
		qq.Cwd = "/work/proj"
		if v := Evaluate(qq, RuleSet{Default: Ask, Settings: rules}); v.Effect != want {
			t.Errorf("%q: %s (%s), want %s", cmd, v.Effect, v.Reason, want)
		}
	}
	// A deny or an ask rule that names one part, in any layer (the
	// daemon configuration's included): the line does not run without
	// asking. Without it the line is allowed.
	qq := q(ModeDefault, "Bash", shellFx, "make test; exit 3")
	qq.Cwd = "/work/proj"
	wholeAsk := PolicyRule{ID: "shell", Source: SourceConfig, ToolPattern: "Bash", Effect: Ask}
	if v := Evaluate(qq, RuleSet{Default: Ask, Settings: rules, Config: []PolicyRule{wholeAsk}}); v.Effect != Allow {
		t.Errorf("under the configuration's ask rule on the whole tool: %s (%s)", v.Effect, v.Reason)
	}
	for _, c := range []struct {
		rule   string
		effect Effect
	}{
		{"exit 3", Deny}, {"make test", Deny}, {"make test *", Deny},
		{"exit 3", Ask}, {"make test", Ask}, {"make test *", Ask},
	} {
		parsed, err := ParseRule("Bash("+c.rule+")", c.effect, RuleContext{WorkspaceRoot: "/work/proj"})
		if err != nil {
			t.Fatal(err)
		}
		conf := PolicyRule{ID: "c", Source: SourceConfig, ToolPattern: "Bash", ResourcePattern: c.rule, Effect: c.effect}
		for layer, rs := range map[string]RuleSet{
			"settings":  {Default: Ask, Settings: append(append([]PolicyRule{}, rules...), parsed...)},
			"session":   {Default: Ask, Settings: rules, Session: parsed},
			"workspace": {Default: Ask, Settings: rules, Workspace: parsed},
			"config":    {Default: Ask, Settings: rules, Config: []PolicyRule{conf, wholeAsk}},
		} {
			if v := Evaluate(qq, rs); v.Effect == Allow {
				t.Errorf("%s rule %q in the %s layer: %s (%s)", c.effect, c.rule, layer, v.Effect, v.Reason)
			}
		}
	}
	// A deny rule of the configuration on the whole tool.
	if v := Evaluate(qq, RuleSet{Default: Ask, Settings: rules, Config: []PolicyRule{{ID: "d", Source: SourceConfig, ToolPattern: "Bash", Effect: Deny}}}); v.Effect == Allow {
		t.Errorf("under the configuration's deny rule on the tool: %s (%s)", v.Effect, v.Reason)
	}
	// A first command that changes what the next one means: it asks.
	for _, pre := range []string{
		"export PATH=/tmp/x:$PATH", "export PATH=/tmp/x", "PATH=/tmp/x", "printf -v PATH /tmp/x", "read PATH",
		"alias make=/tmp/x", "trap 'rm -rf /tmp/q' EXIT", "source /tmp/x.sh", ". /tmp/x.sh", "eval make",
		"hash -p /tmp/x make", "command cd /tmp", "builtin cd /tmp",
	} {
		pq := q(ModeDefault, "Bash", shellFx, pre+"; make test")
		pq.Cwd = "/work/proj"
		if v := Evaluate(pq, RuleSet{Default: Ask, Settings: rules, Config: []PolicyRule{wholeAsk}}); v.Effect == Allow {
			t.Errorf("%q: %s (%s)", pq.Resource, v.Effect, v.Reason)
		}
	}
}
