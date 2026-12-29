package permissions

import (
	"strings"
	"testing"
)

// TestBashSecondAnswerAsClaudeCode: the second answer of a Bash prompt
// is the one Claude Code 2.1.358 offers for the same command, measured
// side by side (docs/cc-parity/captures/cc-2.1.358/terminal-3/
// bash-second-answer.txt); never a wider one.
func TestBashSecondAnswerAsClaudeCode(t *testing.T) {
	const cwd = "/work/proj"
	for _, c := range []struct {
		cmd, label string
		rules      string // the settings rules, joined with "|"
		addDir     string
		readRule   string // the session Read rule's pattern
	}{
		// A path right under "/": reading from / is never offered.
		{cmd: "ls /nonexistent-dir-x"},
		{cmd: "cat /nonexistent-file-x"},
		{cmd: "ls /nonexistent-dir-x && echo ok"},
		{cmd: "cat /vmlinuz-x /etc/hostname"},
		{cmd: "ls /nonexistent-dir-x 2>&1"},
		{cmd: "ls /nonexistent-dir-x; exit 3", label: "Yes, and don't ask again for ls /nonexistent-dir-x and exit 3 commands in " + cwd,
			rules: "Bash(ls /nonexistent-dir-x)|Bash(exit 3)"},
		{cmd: "ls / ; exit 3", label: "Yes, and don't ask again for ls / and exit 3 commands in " + cwd, rules: "Bash(ls /)|Bash(exit 3)"},
		{cmd: "ls /nonexistent-dir-x; touch q.txt", label: "Yes, and don't ask again for ls /nonexistent-dir-x and touch q.txt commands in " + cwd,
			rules: "Bash(ls /nonexistent-dir-x)|Bash(touch q.txt)"},
		// One command: a number as its second word stays in the rule.
		{cmd: "kill 12345", label: "Yes, and don’t ask again for: kill 12345 *", rules: "Bash(kill 12345 *)"},
		{cmd: "exit 3", label: "Yes, and don’t ask again for: exit 3 *", rules: "Bash(exit 3 *)"},
		{cmd: "make 7", label: "Yes, and don’t ask again for: make 7 *", rules: "Bash(make 7 *)"},
		{cmd: "make -C sub test", label: "Yes, and don’t ask again for: make *", rules: "Bash(make *)"},
		// The redirections 2>&1, 2>/dev/null and < file are left out.
		{cmd: "make test 2>&1", label: "Yes, and don’t ask again for: make test *", rules: "Bash(make test *)"},
		{cmd: "npm run build 2>/dev/null", label: "Yes, and don’t ask again for: npm run *", rules: "Bash(npm run *)"},
		{cmd: "npm run build < a.txt", label: "Yes, and don’t ask again for: npm run *", rules: "Bash(npm run *)"},
		{cmd: "python3 -c 'print(1)' 2>&1", label: "Yes, and don’t ask again for: python3 *", rules: "Bash(python3 *)"},
		{cmd: "make -C sub test 2>&1", label: "Yes, and don’t ask again for: make *", rules: "Bash(make *)"},
		{cmd: "make test 2>&1 | tail -5", label: "Yes, and don’t ask again for: make test *", rules: "Bash(make test *)"},
		{cmd: `git commit -m "x" 2>&1 | tail -3`, label: "Yes, and don’t ask again for: git commit *", rules: "Bash(git commit *)"},
		{cmd: "npm run build 2>&1 | grep -i err | head -3", label: "Yes, and don’t ask again for: npm run *", rules: "Bash(npm run *)"},
		{cmd: "npm run build; npm run test 2>&1", label: "Yes, and don’t ask again for: npm run *", rules: "Bash(npm run *)"},
		{cmd: "make test 2>&1; make install 2>&1", label: "Yes, and don't ask again for make test * and make install * commands in " + cwd,
			rules: "Bash(make test *)|Bash(make install *)"},
		// A part of a compound command with no subcommand: the part
		// itself, not "<cmd> *".
		{cmd: "make -C sub test | tail -5", label: "Yes, and don’t ask again for: make -C sub test", rules: "Bash(make -C sub test)"},
		{cmd: "make -C sub test 2>&1 | tail -5", label: "Yes, and don’t ask again for: make -C sub test", rules: "Bash(make -C sub test)"},
		{cmd: "exit 3; exit 4", label: "Yes, and don't ask again for exit 3 and exit 4 commands in " + cwd, rules: "Bash(exit 3)|Bash(exit 4)"},
		{cmd: "git -C sub status 2>&1; make test", label: "Yes, and don't ask again for git -C sub status and make test * commands in " + cwd,
			rules: "Bash(git -C sub status)|Bash(make test *)"},
		{cmd: "touch q1.txt; make test", label: "Yes, and don't ask again for touch q1.txt and make test * commands in " + cwd,
			rules: "Bash(touch q1.txt)|Bash(make test *)"},
		{cmd: "mkdir -p sub/dir && cp a.txt sub/dir/", label: "Yes, and don't ask again for mkdir -p sub/dir and cp a.txt sub/dir/ commands in " + cwd,
			rules: "Bash(mkdir -p sub/dir)|Bash(cp a.txt sub/dir/)"},
		{cmd: "make test; tee out2.log", label: "Yes, and don't ask again for make test * and tee out2.log commands in " + cwd,
			rules: "Bash(make test *)|Bash(tee out2.log)"},
		// A write outside in a sequence: the command, not its folder.
		{cmd: "touch /tmp/zz1.txt; make test", label: "Yes, and don't ask again for touch /tmp/zz1.txt and make test * commands in " + cwd,
			rules: "Bash(touch /tmp/zz1.txt)|Bash(make test *)"},
		{cmd: "touch /zz-root.txt; make test", label: "Yes, and don't ask again for touch /zz-root.txt and make test * commands in " + cwd,
			rules: "Bash(touch /zz-root.txt)|Bash(make test *)"},
		// A variable in a part that only reads.
		{cmd: "echo $HOME/x; make test", label: "Yes, and don’t ask again for: make test *", rules: "Bash(make test *)"},
		// One part left that needs an answer: as that command alone.
		{cmd: "true || touch ../up.txt", label: "Yes, and always allow access to /work from this project", addDir: "/work"},
		{cmd: "cat /etc/hostname /usr/lib/os-release", label: "Yes, allow reading from /etc from this project", readRule: "/etc/*"},
		{cmd: "head -1 /etc/passwd | tr a b", label: "Yes, allow reading from /etc from this project", readRule: "/etc/*"},
		// A redirection to a file: its folder alone.
		{cmd: "npm run build > /tmp/xx-b.log 2>&1", label: "Yes, and always allow access to /tmp from this project", addDir: "/tmp"},
		{cmd: "cat /etc/hostname > h.txt", label: "Yes, and always allow access to " + cwd + " from this project", addDir: cwd},
		// A directory read and commands: saved together.
		{cmd: "ls /etc; exit 3", label: "Yes, and allow access to /etc and exit 3 commands", rules: "Read(//etc/**)|Bash(exit 3)"},
		{cmd: "ls /etc/nonexistent-x; exit 3", label: "Yes, and allow access to /etc and exit 3 commands", rules: "Read(//etc/**)|Bash(exit 3)"},
		{cmd: "cat /etc/hostname && make test", label: "Yes, and allow access to /etc and make test * commands", rules: "Read(//etc/**)|Bash(make test *)"},
		{cmd: "cat /etc/hostname /usr/lib/os-release; make test", label: "Yes, and allow access to /etc and make test * commands",
			rules: "Read(//etc/**)|Bash(make test *)"},
		{cmd: "cat /nonexistent-file-x; cat /etc/hostname; make test",
			label: "Yes, and allow /etc access and cat /nonexistent-file-x and make test * commands",
			rules: "Read(//etc/**)|Bash(cat /nonexistent-file-x)|Bash(make test *)"},
		{cmd: "cat /etc/hostname; cat /usr/lib/os-release; make test", label: "Yes, and allow /etc and /usr/lib access and make test * commands",
			rules: "Read(//etc/**)|Read(//usr/lib/**)|Bash(make test *)"},
		// A stage of a pipeline that writes: its folder.
		{cmd: "make test 2>&1 | tee out.log", label: "Yes, and allow access to " + cwd + " and make test * commands", rules: "Bash(make test *)", addDir: cwd},
		{cmd: "make test 2>&1 | tee /tmp/xx-out.log", label: "Yes, and allow access to /tmp and make test * commands", rules: "Bash(make test *)", addDir: "/tmp"},
		{cmd: "touch q1.txt | make test", label: "Yes, and allow access to " + cwd + " and make test * commands", rules: "Bash(make test *)", addDir: cwd},
		{cmd: "cat /etc/hostname | make test | tee o.log", label: "Yes, and allow " + cwd + " and /etc access and make test * commands",
			rules: "Read(//etc/**)|Bash(make test *)", addDir: cwd},
		{cmd: "cat /etc/hostname | tee h.txt", label: "Yes, and always allow access to " + cwd + " and /etc from this project", addDir: cwd, readRule: "/etc/*"},
		// Two folders to add: Claude Code names both ("Yes, and allow
		// <cwd> and /tmp access and make test * commands"); one answer of
		// sxh adds one folder, so it offers none.
		{cmd: "make test 2>&1 | tee out.log | tee /tmp/xx2.log"},
	} {
		qq := q(ModeDefault, "Bash", shellFx, c.cmd)
		qq.Cwd = cwd
		opts := GrantOptions(qq)
		if c.label == "" {
			if len(opts) != 1 {
				t.Errorf("%q: a second answer is offered: %+v", c.cmd, opts[1:])
			}
			continue
		}
		if len(opts) != 2 {
			t.Errorf("%q: options %+v", c.cmd, opts)
			continue
		}
		o := opts[1]
		rule := ""
		if o.Rule != nil {
			rule = o.Rule.ResourcePattern
			if o.Rule.ToolPattern != "Read" {
				t.Errorf("%q: session rule on %q", c.cmd, o.Rule.ToolPattern)
			}
		}
		if o.Label != c.label || strings.Join(o.SettingsRules, "|") != c.rules || o.AddDir != c.addDir || rule != c.readRule {
			t.Errorf("%q:\n got  %q rules %q dir %q read %q\n want %q rules %q dir %q read %q", c.cmd,
				o.Label, strings.Join(o.SettingsRules, "|"), o.AddDir, rule, c.label, c.rules, c.addDir, c.readRule)
		}
		wantScope := ScopeSession
		if c.rules != "" {
			wantScope = ScopeLocal
		}
		if o.Scope != wantScope {
			t.Errorf("%q: scope %q, want %q", c.cmd, o.Scope, wantScope)
		}
	}
}
