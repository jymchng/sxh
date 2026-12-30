package permissions

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// What Claude Code 2.1.358 answered to each command of an agent isolated
// in W/.claude/worktrees/own (live, 2026-12-30, bypassPermissions): "out
// <path>" refused for that path, "ref" for its update-ref, "run" not
// refused. own/link leads to W.
func TestGitUsesAsRecorded(t *testing.T) {
	const w, own = "/w/ws", "/w/ws/.claude/worktrees/own"
	f, err := os.Open("testdata/gituses-2.1.358.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	n := 0
	for sc := bufio.NewScanner(f); sc.Scan(); n++ {
		var row [2]string
		if err := json.Unmarshal(sc.Bytes(), &row); err != nil {
			t.Fatal(err)
		}
		// The tables spell the shared checkout W; its folder is "ws".
		put := func(s string) string {
			for _, end := range []string{"/", " ", "'", "\"", ")", "\n", ";", "}"} {
				s = strings.ReplaceAll(s, "W"+end, w+end)
			}
			if strings.HasSuffix(s, "W") {
				s = strings.TrimSuffix(s, "W") + w
			}
			return s
		}
		want, cmd := put(row[0]), put(row[1])
		got := "run"
	uses:
		for _, u := range GitUses(cmd, own, "/home/u") {
			for _, d := range u.Dirs {
				in := func(dir string) bool { return d == dir || strings.HasPrefix(d, dir+"/") }
				if in(own+"/link") || in(w) && !in(own) {
					got = "out " + d
					break uses
				}
			}
			if u.MovesBranch {
				got = "ref"
				break
			}
		}
		if got != want {
			t.Errorf("%q: %s, want %s", cmd, got, want)
		}
	}
	if n < 100 {
		t.Errorf("only %d commands", n)
	}
}

// What the recordings do not hold.
func TestGitUses(t *testing.T) {
	for cmd, want := range map[string]string{
		"git -C ~/p status": "/home/u/p", "cd ~ && git log": "/home/u", "cd sub/ && git log": "/o/sub",
		"git log 2>&1 | cat": "/o", "cat >x <<-'E'\n\tgit -C /a log\n\tE\ngit log": "/o", "echo \"$(git -C /a log)\"": "/a",
		"case x in a) git -C /a log;; esac": "/a", "cd $NOWHERE; git log": "", "git": "/o", "git -C": "/o", "echo 'git": "-", "$(": "-",
		"FOO=1 env BAR=2 git -C /a log": "/a", "timeout -k 5 10 git -C /a log": "/a", "sudo -u me git -C /a log": "/a",
	} {
		got := "-"
		if u := GitUses(cmd, "/o", "/home/u"); len(u) > 0 {
			got = strings.Join(u[0].Dirs, " ")
		}
		if got != want {
			t.Errorf("%q: %q, want %q", cmd, got, want)
		}
	}
}
