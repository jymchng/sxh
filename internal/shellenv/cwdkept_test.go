package shellenv

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Claude Code 2.1.358 (live, 2026-12-30) keeps the folder a command ends
// in only when the command succeeded and did not end the shell itself.
func TestDirectoryKeptOnlyAfterSuccess(t *testing.T) {
	root := canonical(t.TempDir())
	for _, d := range []string{"sub", "other"} {
		if err := os.Mkdir(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, sh := range []Shell{bashOrSkip(t), {Path: "/bin/sh", Kind: Posix}} {
		for _, c := range []struct {
			cmd, dir, out string
			code          int
		}{
			{"cd sub", "sub", "", 0},
			{"false; cd sub", "sub", "", 0},
			{"cd sub && false", "", "", 1},
			{"cd sub; false", "", "", 1},
			{"cd sub && exit 3", "", "", 3},
			{"cd sub; exit 0", "", "", 0},
			{"(cd sub); true", ".", "", 0},
			{"trap 'cd " + root + "/other' EXIT; cd sub", "sub", "", 0},
			{"trap 'echo bye' EXIT; false", "", "bye", 1},
			{"cd sub # a comment", "sub", "", 0},
			{"set -e; false; echo after", ".", "after", 0},
		} {
			p, err := Prepare(PrepareOptions{Shell: sh, Command: c.cmd, Primary: root, Track: true, TmpDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			out, code := run(t, p.Argv, p.Dir, testEnv(root))
			dir, _, ok := p.Finish()
			want := ""
			if c.dir != "" {
				want = filepath.Join(root, c.dir)
			}
			if ok != (c.dir != "") || dir != want || code != c.code || strings.TrimSpace(out) != c.out {
				t.Errorf("%s: %q: dir %q %v, code %d, out %q", sh.Path, c.cmd, dir, ok, code, out)
			}
		}
	}
}
