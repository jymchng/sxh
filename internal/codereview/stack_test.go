package codereview

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// D347-62 (live 2.1.351): with no target, a branch that is one layer of
// a git-town or Graphite stack is reviewed alone.
func TestStackPromptCC351(t *testing.T) {
	st := &Stack{Parent: "420304693b49297c7c68c4792d30c71b15fee2b8", Base: "main"}
	p := opus55(false)
	p.Stack = st
	// 2.1.352 adds the filter's paragraphs under -p (TestPromptsCC353).
	if got, want := before352(Prompt("medium", p)), capture351(t, "stack-print-medium.prompt.txt"); got != want {
		t.Errorf("-p:\n got %q\nwant %q", got, want)
	}
	tm := opus55(true)
	tm.Stack = st
	if got, want := Prompt("medium", tm), capture351(t, "stack-terminal-medium.prompt.txt"); got != want {
		t.Errorf("terminal:\n got %q\nwant %q", got, want)
	}
	if got := Prompt("medium feat1", tm); strings.Contains(got, "one layer of a stack") {
		t.Error("a typed target is reviewed as a stack layer")
	}
}

func TestDetectStack(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	commit := func(name string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
		run("add", name)
		run("-c", "user.name=a", "-c", "user.email=a@b", "commit", "-qm", name)
	}
	run("init", "-q", "-b", "main")
	commit("a")
	run("checkout", "-qb", "feat1")
	commit("b")
	run("checkout", "-qb", "feat2")
	commit("c")
	ctx := context.Background()
	// No stack record: no single layer, but --stack finds the two
	// branches on main (D352-01).
	base, tip1, tip2 := run("rev-parse", "main"), run("rev-parse", "feat1"), run("rev-parse", "feat2")
	if s := DetectStack(ctx, dir); s == nil || s.Parent != "" || s.Trunk != base || strings.Join(s.Tips, " ") != tip1+" "+tip2 || s.More {
		t.Fatalf("no stack metadata: %+v", s)
	}
	run("config", "git-town-branch.feat1.parent", "main")
	run("config", "git-town-branch.feat2.parent", "feat1")
	tip := run("rev-parse", "feat1")
	if s := DetectStack(ctx, dir); s == nil || s.Parent != tip || s.Base != "main" {
		t.Fatalf("git-town: %+v", s)
	}
	run("checkout", "-q", "feat1")
	if s := DetectStack(ctx, dir); s != nil {
		t.Fatalf("a branch on the trunk: %+v", s)
	}
	run("checkout", "-q", "main")
	if s := DetectStack(ctx, dir); s != nil {
		t.Fatalf("the trunk: %+v", s)
	}
	// Graphite: the branch's metadata record and the repo's trunk.
	run("checkout", "-q", "feat2")
	run("config", "--unset", "git-town-branch.feat2.parent")
	blob := filepath.Join(t.TempDir(), "meta.json")
	_ = os.WriteFile(blob, []byte(`{"parentBranchName":"feat1"}`), 0o644)
	h := run("hash-object", "-w", blob)
	run("update-ref", "refs/branch-metadata/feat2", h)
	_ = os.WriteFile(filepath.Join(dir, ".git", ".graphite_repo_config"), []byte(`{"trunk":"main"}`), 0o644)
	if s := DetectStack(ctx, dir); s == nil || s.Parent != tip || s.Base != "main" {
		t.Fatalf("graphite: %+v", s)
	}
}

// D352-01 (live 2.1.353, captures cc-2.1.353/code-review/NOTES.md):
// the layers --stack finds.
func TestDetectLayers(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	root := t.TempDir()
	env := append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	gitIn := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=a", "-c", "user.email=a@b", "-c", "init.defaultBranch=main"}, args...)...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	bare, dir := filepath.Join(root, "o.git"), filepath.Join(root, "w")
	gitIn(root, "init", "-q", "--bare", bare)
	gitIn(root, "clone", "-q", bare, dir)
	run := func(args ...string) string { t.Helper(); return gitIn(dir, args...) }
	commit := func(name string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
		run("add", name)
		run("commit", "-qm", name)
		return run("rev-parse", "HEAD")
	}
	base := commit("base")
	run("push", "-q", "origin", "main")
	run("remote", "set-head", "origin", "main")
	run("checkout", "-qb", "la")
	a := commit("a")
	run("push", "-q", "origin", "la")
	run("checkout", "-qb", "lb")
	commit("b0") // a commit with no branch belongs to the layer above
	b := commit("b")
	run("checkout", "-qb", "lc")
	c := commit("c")
	ctx := context.Background()
	check := func(what string, tips []string, more bool) {
		t.Helper()
		s := DetectStack(ctx, dir)
		if tips == nil {
			if s != nil {
				t.Fatalf("%s: %+v", what, s)
			}
			return
		}
		if s == nil || s.Trunk != base || strings.Join(s.Tips, " ") != strings.Join(tips, " ") || s.More != more {
			t.Fatalf("%s: %+v, want %v more=%v", what, s, tips, more)
		}
	}
	check("three branches", []string{a, b, c}, false)
	run("tag", "v1", "HEAD~1")
	run("branch", "twin", "la") // two branches on one commit are one layer
	check("a tag and a twin", []string{a, b, c}, false)
	run("checkout", "-q", "lb")
	check("the middle one checked out", []string{a, b}, true)
	run("checkout", "-q", "--detach", "lc")
	check("a detached HEAD", []string{a, b, c}, false)
	run("checkout", "-q", "lc")
	// A lower branch that only origin has is a layer; one that is
	// checked out elsewhere and diverged counts by origin's tip.
	run("branch", "-q", "-D", "la", "twin")
	check("a lower branch only on origin", []string{a, b, c}, false)
	// The remote copy of a branch whose local tip is in the stack is no
	// layer of its own.
	run("push", "-q", "origin", "lb~1:refs/heads/lb")
	check("a stale remote copy", []string{a, b, c}, false)
	// The default branch is no layer, also when it is ahead locally.
	run("branch", "-f", "main", a)
	run("push", "-q", "origin", ":la")
	run("fetch", "-q", "--prune", "origin")
	check("the default branch ahead locally", []string{b, c}, false)
	run("checkout", "-q", "lb")
	run("branch", "-q", "-D", "lc")
	check("one branch", nil, false)
}
