package application

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sxh-io/sxh/internal/sandbox"
)

// Which closed path a command was about (Claude Code 2.1.354, live:
// captures cc-2.1.354/sandbox-ask/NOTES.md, the table of commands).
func TestClosedPathOf(t *testing.T) {
	const home, cwd = "/home/me", "/home/me/ws"
	closed := []closedPath{
		{path: "/home/me/priv", names: []string{"/home/me/priv", "/home/me/linked"}, targets: []string{"/home/me/priv"}, readable: []string{"/home/me/priv/open"}},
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
		{"echo x > ~/priv/open/f", "bash: /home/me/priv/open/f: Read-only file system", "/home/me/priv"},
		// Not about one of them.
		{"cat ~/priv/open/f", "text", ""},
		{"cat ~/priv/open/none", "cat: /home/me/priv/open/none: No such file or directory", ""},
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
	// The project inside a path of the user's (run p7): what is open there
	// is no reason to ask, and the user's entry is named before one of the
	// project's.
	closed = []closedPath{
		{path: "/home/me/ws/a", names: []string{"/home/me/ws/a"}, targets: []string{"/home/me/ws/a"}, project: true},
		{path: "/home/me", names: []string{"/home/me"}, targets: []string{"/home/me"}, readable: []string{cwd}},
	}
	for _, c := range []struct{ cmd, out, want string }{
		{"cat f; make -C sub", "", ""},
		{"cat none", "cat: none: No such file or directory", ""},
		{"echo q > new", "bash: new: Read-only file system", "/home/me"},
		{"ls ..", "ws", "/home/me"},
		{"cat a/x", "cat: a/x: No such file or directory", "/home/me/ws/a"},
		{"cat a/x; cat ../f", "cat: a/x: No such file or directory\ncat: ../f: No such file or directory", "/home/me"},
	} {
		got := ""
		if p := closedPathOf(closed, c.cmd, c.out, cwd, home); p != nil {
			got = p.path
		}
		if got != c.want {
			t.Errorf("project inside: %q with %q: %q, want %q", c.cmd, c.out, got, c.want)
		}
	}
}

// A folder opened again inside a closed one is writable, so the folders
// above a closed path in it are kept in their place too.
func TestClosedPathPinsReopenedFolders(t *testing.T) {
	root := t.TempDir()
	mid := filepath.Join(root, "a", "open", "mid")
	if err := os.MkdirAll(mid, 0o755); err != nil {
		t.Fatal(err)
	}
	spec := &sandbox.Spec{WriteDirs: []string{root}, DenyRead: []string{filepath.Join(root, "a")},
		AllowRead: []string{filepath.Join(root, "a", "open")}}
	pinFolders(spec, filepath.Join(mid, "x"))
	if !slices.Contains(spec.PinDirs, mid) {
		t.Fatalf("pinned: %v", spec.PinDirs)
	}
	spec.PinDirs, spec.ReadOnly = nil, []string{filepath.Join(root, "a", "open")}
	if pinFolders(spec, filepath.Join(mid, "x")); len(spec.PinDirs) != 0 {
		t.Fatalf("pinned in a read-only folder: %v", spec.PinDirs)
	}
}
