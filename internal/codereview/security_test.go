package codereview

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TOOL-111: /security-review is Claude Code 2.1.337's command r4n: its
// template Ggs (testdata, copied from the bundle with its frontmatter),
// its reply rule and its text outside a git repository.
func TestSecurityReviewIsClaudeCodes(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "security-review.cc2.1.337.md"))
	if err != nil {
		t.Fatal(err)
	}
	front, body, ok := strings.Cut(strings.TrimPrefix(string(raw), "---\n"), "\n---\n")
	if !ok {
		t.Fatal("no frontmatter in the golden")
	}
	if body != SecurityTemplate {
		t.Fatalf("template differs from Claude Code's:\n%s", body)
	}
	if want := "allowed-tools: " + strings.Join(SecurityAllowedTools, ", ") + "\ndescription: " + SecurityDescription; front != want {
		t.Fatalf("frontmatter:\n%s\nwant\n%s", front, want)
	}
	if p := SecurityPrompt("X\n\n"); p != "X\n\nYour final reply must contain the markdown report and nothing else." {
		t.Fatalf("prompt end: %q", p)
	}
	if got := SecurityNotRepo("/tmp/x"); !strings.HasPrefix(got, "Tell the user: /security-review needs to run inside a git repository, but the current working directory (`/tmp/x`) is not one.\n\nIf the repository is in a subdirectory") {
		t.Fatalf("not a repo: %q", got)
	}
	dir := t.TempDir()
	if InGitRepo(dir) {
		t.Fatal("a temp dir is a repository")
	}
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if !InGitRepo(sub) {
		t.Fatal("a subdirectory of a repository")
	}
}
