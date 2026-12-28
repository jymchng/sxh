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
	// A deny or an ask rule that names one part: the line does not run
	// without asking.
	deny, _ := ParseRule("Bash(exit 3)", Deny, RuleContext{WorkspaceRoot: "/work/proj"})
	qq := q(ModeDefault, "Bash", shellFx, "make test; exit 3")
	qq.Cwd = "/work/proj"
	if v := Evaluate(qq, RuleSet{Default: Ask, Settings: append(append([]PolicyRule{}, rules...), deny...)}); v.Effect == Allow {
		t.Errorf("with a deny rule on a part: %s (%s)", v.Effect, v.Reason)
	}
	ask, _ := ParseRule("Bash(make test *)", Ask, RuleContext{WorkspaceRoot: "/work/proj"})
	if v := Evaluate(qq, RuleSet{Default: Ask, Settings: append(append([]PolicyRule{}, rules...), ask...)}); v.Effect != Ask {
		t.Errorf("with an ask rule on a part: %s (%s)", v.Effect, v.Reason)
	}
}
