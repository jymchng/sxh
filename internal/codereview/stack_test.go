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
	if got, want := Prompt("medium", p), capture351(t, "stack-print-medium.prompt.txt"); got != want {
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
	if s := DetectStack(ctx, dir); s != nil {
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
