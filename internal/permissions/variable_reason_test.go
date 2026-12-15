package permissions

import "testing"

// The reason line of a Bash prompt for the variables of its command, as
// Claude Code 2.1.346 shows it (live probes, 2026-12-15, OWN-066): a
// skill's bundled script run through a variable set first gets the
// ordinary prompt, with no reason line.
func TestVariableReasonAsClaudeCode(t *testing.T) {
	for cmd, want := range map[string]string{
		"SK=/x && node $SK/a.mjs":            "",
		"SK=/x; node $SK/a.mjs":              "",
		"export SK=/x && node $SK/a.mjs":     "",
		"SK=/x && node $SK/a.mjs $HOME":      "",
		"SK=$HOME/x && node $SK/a.mjs":       "",
		"SK=/x && cd /tmp && node $SK/a.mjs": "",
		`SK=/x && node "$SK/a.mjs"`:          "",
		"node $HOME/a.mjs":                   "",
		"cd /tmp && node $HOME/a.mjs":        "",
		"cd /tmp && node a.mjs":              "",
		"node 'a$b'":                         "",
		"SK=/r/.sxh/skills/d && node $SK/scripts/start.mjs css --page software": "",
		"SK=~/x && node $SK/a.mjs":                    tildeAssignReason,
		"SK=/x && node ${SK}/a.mjs":                   braceVariableReason,
		"node ${HOME}/a.mjs":                          braceVariableReason,
		"node $SK/a.mjs":                              VariableReason,
		"SK=/x node $SK/a.mjs":                        VariableReason,
		"SK=$(pwd) && node $SK/a.mjs":                 VariableReason,
		"cd /tmp && SK=/x && node $SK/a.mjs css":      VariableReason,
		"node a.mjs && SK=/x && node $SK/a.mjs":       VariableReason,
		"node $HOME/a.mjs $1":                         VariableReason,
		"bash $SKILL_DIR/run.sh":                      VariableReason,
		"for i in $(seq 1 60); do echo tock $i; done": VariableReason,
	} {
		for _, name := range []string{"PWD", "USER", "TMPDIR", "PATH", "SHELL", "CLAUDE_PROJECT_DIR", "LANG"} {
			if got := variableReason("node $" + name + "/a.mjs"); got != VariableReason {
				t.Errorf("$%s: %q", name, got)
			}
		}
		if got := variableReason(cmd); got != want {
			t.Errorf("%q: %q, want %q", cmd, got, want)
		}
	}
}
