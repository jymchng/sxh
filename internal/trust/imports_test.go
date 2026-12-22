package trust

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The answer about external imports (Claude Code 2.1.354, live, captures
// cc-2.1.354/external-imports): kept for the repository, so a folder in it
// and a linked worktree share it; outside a repository for the folder
// alone; a project cannot answer with a file it ships.
func TestExternalImportsAnswer(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo, plain := mkdir(t, base, "repo"), mkdir(t, base, "plain")
	mkdir(t, repo, "sub")
	mkdir(t, plain, "sub")
	for _, a := range [][]string{{"init", "-q"}, {"-c", "user.name=a", "-c", "user.email=a@b", "commit", "-q", "--allow-empty", "-m", "x"}, {"worktree", "add", "-q", filepath.Join(base, "wt")}} {
		c := exec.Command("git", append([]string{"-C", repo}, a...)...)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
	}
	global := filepath.Join(mkdir(t, base, "home"), ".sxh.json")
	s := New(testDB(t))
	s.SetHome(filepath.Join(base, "home"))
	s.SetGlobalFile(global)
	want := func(path string, approved, asked bool) {
		t.Helper()
		if a, q := s.ExternalImports(path); a != approved || q != asked {
			t.Errorf("%s: approved %v asked %v, want %v %v", path, a, q, approved, asked)
		}
	}
	want(repo, false, false)
	if err := s.SetExternalImports(filepath.Join(repo, "sub"), true); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{repo, filepath.Join(repo, "sub"), filepath.Join(base, "wt")} {
		want(p, true, true)
	}
	want(plain, false, false)
	if err := s.SetExternalImports(repo, false); err != nil {
		t.Fatal(err)
	}
	want(repo, false, true)
	if err := s.SetExternalImports(plain, true); err != nil {
		t.Fatal(err)
	}
	want(plain, true, true)
	want(filepath.Join(plain, "sub"), false, false)
	data, err := os.ReadFile(global)
	if err != nil || !strings.Contains(string(data), `"hasClaudeMdExternalIncludesApproved": true`) {
		t.Fatalf("the file: %v\n%s", err, data)
	}

	// A state file inside the project does not count.
	inner := filepath.Join(plain, "h", ".sxh.json")
	mkdir(t, plain, "h")
	if err := os.WriteFile(inner, data, 0o600); err != nil {
		t.Fatal(err)
	}
	s.SetGlobalFile(inner)
	want(plain, false, false)
	s.SetGlobalFile("")
	if err := s.SetExternalImports(plain, true); err == nil {
		t.Error("an answer without a place to keep it")
	}
}
