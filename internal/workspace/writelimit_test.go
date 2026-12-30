package workspace

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Claude Code 2.1.358 (live, 2026-12-30): what the write limit of a
// worktree closes, by which text, and what it leaves open.
func TestWriteLimitRefusal(t *testing.T) {
	base := RealPath(t.TempDir())
	repo := filepath.Join(base, "w")
	git := func(dir string, args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	mk := func(dirs ...string) {
		t.Helper()
		for _, d := range dirs {
			if err := os.MkdirAll(d, 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	link := func(target, at string) {
		t.Helper()
		if err := os.Symlink(target, at); err != nil {
			t.Fatal(err)
		}
	}
	mk(repo, base+"/out", base+"/wx")
	git(repo, "init", "-q", "-b", "main")
	git(repo, "commit", "-q", "--allow-empty", "-m", "x")
	kept := repo + "/.sxh-worktrees"
	own, other, far, stale := kept+"/own", kept+"/other", base+"/far", kept+"/stale"
	for i, p := range []string{own, other, far, stale} {
		git(repo, "worktree", "add", "-q", "-b", string(rune('a'+i)), p)
	}
	if err := os.RemoveAll(repo + "/.git/worktrees/stale"); err != nil {
		t.Fatal(err)
	}
	mk(repo+"/nested", kept+"/plain", kept+"/fake", own+"/dir")
	git(repo+"/nested", "init", "-q")
	for p, s := range map[string]string{kept + "/fake/.git": "gitdir: /nonexist/worktrees/q\n", repo + "/a.txt": "a"} {
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for at, target := range map[string]string{
		own + "/tochk": repo, own + "/tofile": repo + "/a.txt", own + "/toother": other, own + "/tofar": far,
		own + "/toout": base + "/out", own + "/dangling": repo + "/not/yet", own + "/up": "../../..", own + "/inner": "./dir",
		own + "/loopa": "loopb", own + "/loopb": "loopa", base + "/chk": repo, base + "/back": own, base + "/out/up": "../out",
		own + "/net": "/net/h",
	} {
		link(target, at)
	}

	const (
		shared = "Edit the worktree copy of this file instead of the shared-checkout path."
		spell  = "This write was blocked because the path is spelled in a form that cannot be safely resolved"
		net    = "This write was blocked because the path is network-shaped"
	)
	elsewhere := func(w string) string {
		return ", so its writes are limited to that folder. This path is in a different worktree (" + w + "). Edit the copy of this file under " + own + " instead."
	}
	l := WriteLimit{Own: own, Agent: true, Closed: []string{repo}}
	for p, want := range map[string]string{
		// The shared checkout: files there or not yet, the folder of the
		// worktrees, what only looks like a worktree, another repository
		// in it, git's own folder, another letter case.
		repo + "/a.txt": shared, repo + "/new/x.txt": shared, repo: shared, kept: shared, kept + "/loose.txt": shared,
		kept + "/none/x": shared, kept + "/plain/x": shared, kept + "/fake/x": shared, stale + "/x": shared,
		repo + "/nested/x": shared, repo + "/.git/config": shared, strings.ToUpper(repo) + "/a.txt": shared,
		// Another worktree.
		other: elsewhere(other), other + "/x": elsewhere(other), other + "/no/such/x": elsewhere(other),
		// Links into them, and links in the worktree that lead out.
		own + "/tochk/x": shared, own + "/tofile": shared, own + "/dangling": shared, base + "/chk/x": shared,
		own + "/toother/x": elsewhere(other), own + "/tofar/x": elsewhere(far), own + "/toout/x": shared,
		// Links that cannot be judged, wherever they lead.
		own + "/up/x": spell, own + "/loopa": spell, own + "/net/x": spell, base + "/out/up/x": spell, repo + "/a.txt/x": spell,
		"/net/h/x": net, "/Network/Servers/h/x": net,
		// Open: the worktree itself, whatever the way to it, and the rest.
		own + "/x": "", own + "/no/such/x": "", own + "/inner/x": "", base + "/back/x": "",
		base + "/out/x": "", base + "/none/x": "", far + "/x": "", base + "/wx/x": "", "/tmp/x": "",
	} {
		got := l.Refusal(p)
		if want == "" && got != "" || want != "" && !strings.Contains(got, want) {
			t.Errorf("%s\n got  %q\n want %q", p, got, want)
		}
		if (want == shared || strings.HasPrefix(want, ",")) && !strings.HasPrefix(got, "This agent is isolated in the worktree "+own) {
			t.Errorf("%s: %q", p, got)
		}
	}
	l.Agent = false
	if got, want := l.Refusal(strings.ToUpper(own)+"/x"), "This session is isolated in the worktree "+own+". "+shared+" (this path differs from the registered spelling only by letter case — respell it to match "+own+" exactly)"; got != want {
		t.Errorf("letter case: %q", got)
	}
	// A worktree outside the repository: the folders beside it are open,
	// but not the one it was entered from.
	l = WriteLimit{Own: far, Closed: []string{repo, other}}
	if l.Refusal(base+"/out/x") != "" || l.Refusal(repo+"/x") == "" || l.Refusal(other+"/x") == "" {
		t.Error("a worktree outside the repository")
	}

	for dir, want := range map[string]string{repo: repo, own: repo, own + "/dir": repo, far: repo, repo + "/nested": repo + "/nested", base: ""} {
		if got := MainFolder(dir); got != want {
			t.Errorf("MainFolder(%s) = %q, want %q", dir, got, want)
		}
	}
	bare := base + "/r.git"
	git(base, "clone", "-q", "--bare", repo, bare)
	git(bare, "worktree", "add", "-q", base+"/m", "main")
	if got := MainFolder(base + "/m"); got != bare {
		t.Errorf("a bare repository: %q", got)
	}
	if !SameRepositoryWorktree(repo, other) || SameRepositoryWorktree(repo, repo) || SameRepositoryWorktree(repo, kept+"/plain") || SameRepositoryWorktree(repo, base+"/m") {
		t.Error("SameRepositoryWorktree")
	}
}
