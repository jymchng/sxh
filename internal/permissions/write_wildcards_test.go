package permissions

import "testing"

// Claude Code 2.1.354 (live: docs/cc-parity/captures/cc-2.1.354/
// write-wildcards): a rule on the command does not cover what a wildcard
// may change; a rule on the whole tool does.
func TestWriteWildcards(t *testing.T) {
	rule := func(texts ...string) RuleSet {
		rs := RuleSet{Default: Ask}
		for _, s := range texts {
			rs.Settings = append(rs.Settings, mustParse(t, s, Allow)...)
		}
		return rs
	}
	named := rule("Bash(touch:*)", "Bash(touch s/a?)", "Bash(mkdir *)", "Bash(rm q*)", "Bash(rmdir:*)", "Bash(mv:*)", "Bash(cp f s/*)", "Bash(sed:*)", "Bash(tee:*)", "Bash(chmod:*)")
	for cmd, want := range map[string]Effect{
		"touch *": Ask, "touch * q": Ask, "touch s/*": Ask, "touch [a]": Ask, "touch s/a?": Ask, "mkdir s/a*": Ask, "mkdir -p s/b* && ls": Ask,
		"rm q*": Ask, "rmdir s*": Ask, "mv f* s": Ask, "cp f s/*": Ask, "sed -i s/a/b/ f*": Ask, "tee s/* < f": Ask,
		"touch q": Allow, "mkdir s/a": Allow, "chmod 600 f*": Allow,
	} {
		if v := Evaluate(q(ModeDefault, "Bash", shellFx, cmd), named); v.Effect != want {
			t.Errorf("%q under rules on commands: %s (%s)", cmd, v.Effect, v.Reason)
		}
		if v := Evaluate(q(ModeDefault, "Bash", shellFx, cmd), rule("Bash")); v.Effect != Allow {
			t.Errorf("%q with Bash allowed: %s (%s)", cmd, v.Effect, v.Reason)
		}
	}
}

// echo of $HOME runs, but an SDK host is asked unless a rule names echo;
// $# and $! ask everywhere.
func TestEchoVariables(t *testing.T) {
	none, echo := RuleSet{Default: Ask}, RuleSet{Default: Ask, Settings: mustParse(t, "Bash(echo:*)", Allow)}
	for _, c := range []struct {
		cmd                   string
		terminal, host, ruled Effect
	}{
		{"echo $HOME", Allow, Ask, Allow},
		{`echo "$HOME(ls)"`, Allow, Ask, Allow},
		{"echo $HOME '(a)'", Allow, Ask, Allow},
		{"echo '$HOME'", Allow, Allow, Allow},
		{"echo $#", Ask, Ask, Ask},
		{`echo "$!"`, Ask, Ask, Ask},
	} {
		query := q(ModeDefault, "Bash", shellFx, c.cmd)
		a := Evaluate(query, none).Effect
		query.HostPrompts = true
		if b, d := Evaluate(query, none).Effect, Evaluate(query, echo).Effect; a != c.terminal || b != c.host || d != c.ruled {
			t.Errorf("%q: %s, host %s, host with a rule %s", c.cmd, a, b, d)
		}
	}
}
