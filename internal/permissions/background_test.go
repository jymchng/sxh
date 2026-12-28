package permissions

import "testing"

// OWN-122: the commands Claude Code 2.1.358 asks about for their
// background job, and the ones it leaves to the rules (live, parity
// runs oddbg, oddbg5, oddbg7 under --allowedTools Bash).
func TestBackgroundFloor(t *testing.T) {
	asks := []string{
		"sleep 0.2 & echo started", "echo a & echo b", "echo a &", "sleep 0.1 &", "echo a && echo b &", "true & true & true",
		"sleep 0.1 >/dev/null 2>&1 &", "sleep 0.1 &\necho next", "cat notes.txt & cat notes.txt", "ls & pwd",
		"sleep 0.1 & sleep 0.1; echo end", "timeout 1 sleep 0.1 &", "echo wait & echo b", "command sleep 0.1 &", "echo a | cat &",
		"echo a & echo disown", "echo a & echo b &", "sleep 0.1 & # wait", "sleep 0.1 & echo 'wait'", "git status &",
		"sleep 0.1 & echo $HOME", "sleep 0.1 & echo ~", "echo \"a b\" &", "test 1 &", "printf x &", "echo a & true",
		"true &", "echo wait &", "sleep 0.1 & echo \"$HOME\"", "sleep 0.1 & echo '$!'",
		// Second round (same runs): assignments alone, `[`, xargs.
		"sleep 0.1 & pid=$!", "A=1 &", "[ 1 ] &", "xargs echo < /dev/null &",
	}
	runs := []string{
		"echo a & wait", "sleep 0.1 & wait $!", "echo a; echo b", "(sleep 0.1 &)", "{ sleep 0.1 & }", "echo a &> /dev/null",
		"echo a 2>&1", "echo 'a & b'", "echo a \\& b", "nohup sleep 0.1 &", "sleep 0.1 & disown", "echo a |& cat",
		"sleep 0.1 & echo $!", "bash -c 'sleep 0.1 &'", "if true; then sleep 0.1 & fi", "for i in 1 2; do echo $i & done; wait",
		"echo $(sleep 0.1 & echo x)", "sleep 0.1 & jobs", "sleep 0.1 & kill %1", "echo a & echo b & wait", "setsid sleep 0.1 &",
		"sleep 0.1 & echo done; wait", "sleep 0.1 & fg", "env sleep 0.1 &", "sleep 0.1 & echo \"$!\"", "sleep 0.1 & true; kill $!",
		"nohup echo a & echo b", "echo a & nohup echo b", "time sleep 0.1 &", "FOO=1 sleep 0.1 &", "(sleep 0.1) &", "{ sleep 0.1; } &",
		"sleep 0.1 & exit", "wait; sleep 0.1 &", "kill -0 $$ & echo x", "f() { sleep 0.1; }; f &", "make -n &", "python3 -c 1 &",
		"./run.sh &", "nosuchcmd-xyz &", "echo a > f.txt &", "nice sleep 0.1 &", "cd /tmp & ls", "export A=1 &", ": &", "eval ls &",
		"sh -c ls &", "stdbuf -o0 ls &", "echo a & echo $(date +%Y)", "echo a & echo `date +%Y`", "echo a & echo ${X}",
		"echo a & echo $X", "echo a & echo $?", "unset A &", "set -e; sleep 0.1 &", "sleep 0.1 & trap '' INT", "sleep 0.1 & exec true",
		"sleep 0.1 & source /dev/null", "ls", "ls; pwd", "sleep 0.1 & A=1 echo x", "A=1", "sleep 0.1 & A=$(date) echo x", "make & A=1",
		"xargs rm < /dev/null &",
	}
	q := func(cmd string, mode Mode) Query {
		return Query{Tool: "Bash", Resource: cmd, Effects: []string{"shell"}, WorkspaceRoot: "/w", Mode: mode}
	}
	for _, cmd := range asks {
		if got := backgroundFloor(q(cmd, ModeDefault)); got != backgroundText {
			t.Errorf("%q: no question", cmd)
		}
	}
	for _, cmd := range runs {
		if got := backgroundFloor(q(cmd, ModeDefault)); got != "" {
			t.Errorf("%q: asked", cmd)
		}
	}
	if backgroundFloor(q("ls & pwd", ModeBypass)) != "" {
		t.Error("asked in bypassPermissions mode")
	}
	// No allow rule lifts it, not one naming the whole command.
	for _, pattern := range []string{"", "*", "ls & pwd"} {
		rs := RuleSet{Session: []PolicyRule{{ID: "r", ToolPattern: "Bash", ResourcePattern: pattern, Effect: Allow, Source: SourceSession}}}
		for _, mode := range []Mode{ModeDefault, ModeAcceptEdits} {
			if v := Evaluate(q("ls & pwd", mode), rs); v.Effect != Ask || v.Reason != backgroundText {
				t.Errorf("rule Bash(%s), mode %s: %s %q", pattern, mode, v.Effect, v.Reason)
			}
		}
		if v := Evaluate(q("make & wait", ModeDefault), rs); pattern != "ls & pwd" && v.Effect != Allow {
			t.Errorf("rule Bash(%s) on make & wait: %s %q", pattern, v.Effect, v.Reason)
		}
	}
	if v := Evaluate(q("ls & pwd", ModeDontAsk), RuleSet{}); v.Effect != Deny {
		t.Errorf("dontAsk: %s", v.Effect)
	}
}
