package application

import "testing"

// Which closed path a command was about (Claude Code 2.1.354, live:
// captures cc-2.1.354/sandbox-ask/NOTES.md, the table of commands).
func TestClosedPathOf(t *testing.T) {
	const home, cwd = "/home/me", "/home/me/ws"
	closed := []closedPath{
		{path: "/home/me/priv", names: []string{"/home/me/priv", "/home/me/linked"}, targets: []string{"/home/me/priv"}},
		{path: "/home/me/priv/in", names: []string{"/home/me/priv/in"}, targets: []string{"/home/me/priv/in"}},
		{path: "/home/me/w", names: []string{"/home/me/w"}, targets: []string{"/home/me/w"}, writeOnly: true},
		{path: "/home/me/k*", names: []string{"/home/me/k*"}, targets: []string{"/home/me/keys"}},
	}
	for _, c := range []struct{ cmd, out, want string }{
		{"cat ~/priv/f", "", "/home/me/priv"},
		{"cat $HOME/priv/f || true", "", "/home/me/priv"},
		{"cat ../priv/f", "", "/home/me/priv"},
		{"ls ~/linked", "", "/home/me/priv"},
		{"X=$HOME/priv; cat $X/f", "", "/home/me/priv"},
		{"cd ~/priv && cat f", "", "/home/me/priv"},
		{"cd .. && cat priv/f", "", "/home/me/priv"},
		{"echo hi > ~/priv/f", "", "/home/me/priv"},
		{"sort < ~/priv/f", "", "/home/me/priv"},
		{"tool --file=/home/me/priv/f", "", "/home/me/priv"},
		{"bash -c 'cat /home/me/priv/f'", "", "/home/me/priv"},
		{"cat ~/priv/in/x", "", "/home/me/priv/in"},
		{"cat ~/keys/x", "", "/home/me/k*"},
		{"make", "cp: cannot create '/home/me/priv/f': Read-only file system", "/home/me/priv"},
		{"make", "cat: ../priv/f: No such file or directory", "/home/me/priv"},
		{"cat ~/keys/x ~/priv/f", "cat: /home/me/priv/f: No such file or directory", "/home/me/priv"},
		{"echo x > ~/w/f", "bash: /home/me/w/f: Read-only file system", "/home/me/w"},
		// Not about one of them.
		{"cat ~/w/f", "", ""},
		{"cat ~/w/none", "cat: /home/me/w/none: No such file or directory", ""},
		{"echo ~/priv", "/home/me/priv", ""},
		{"ls ~", "priv\nws", ""},
		{"cat ~/privacy/f", "", ""},
		{"cat ~/privacy/f", "cat: /home/me/privacy/f: No such file or directory", ""},
		{"grep -r SECRET ~", "", ""},
		{"false", "", ""},
	} {
		got := ""
		if p := closedPathOf(closed, c.cmd, c.out, cwd, home); p != nil {
			got = p.path
		}
		if got != c.want {
			t.Errorf("%q with %q: %q, want %q", c.cmd, c.out, got, c.want)
		}
	}
}
