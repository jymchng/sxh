package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// gitWorkspace makes the scenario's workspace a git repository with one
// commit, then leaves a change to calc.go and an untracked file.
func gitWorkspace(t *testing.T, dir string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid",
			"-c", "commit.gpgsign=false", "-c", "init.defaultBranch=main"}, args...)...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-q")
	write("calc.go", "package calc\n\nfunc Add(a, b int) int { return a - b }\n")
	run("add", ".")
	run("commit", "-q", "-m", "first")
	write("calc.go", "package calc\n\n// Add returns a+b.\nfunc Add(a, b int) int { return a + b }\n")
	write("notes.md", "todo\n")
}

// REND-20: /diff shows the diff panel beside the conversation, as
// Claude Code 2.1.339 (a `│` divider, the files and their diffs, the
// composer under both at the terminal's width); ctrl+x b walks the
// modes; /diff again hides it. Under 110 columns it is refused.
func TestDiffPanelBesideTheConversation(t *testing.T) {
	f := newFixture(t)
	gitWorkspace(t, f.workspace)
	term := f.start(normal)

	submit(term, "/diff")
	s := term.WaitFor(harness.All("/diff to close", "2 files changed +2 -1", "[ ask ]"))
	for _, want := range []string{"Diff panel shown", "│calc.go", "notes.md (untracked)", "New file not yet staged.",
		"  3 -func Add(a, b int) int { return a - b }", "  3 +// Add returns a+b.", "  4 +func Add(a, b int) int { return a + b }"} {
		if !s.Contains(want) {
			t.Fatalf("the panel lacks %q:\n%s", want, s.Framed())
		}
	}
	// The dock is 50 of 120 columns: its divider stands at column 70 on
	// the first row, and the composer's rule spans the terminal.
	rows := strings.Split(s.String(), "\n")
	if r := []rune(rows[0]); len(r) <= 70 || r[70] != '│' {
		t.Fatalf("no divider at column 70:\n%s", s.Framed())
	}
	term.Checkpoint("diff-dock")

	// The composer keeps the keys.
	term.Type("hello")
	term.WaitFor("❯ hello")
	for i := 0; i < 5; i++ {
		term.Send(harness.KeyBackspace)
	}

	// ctrl+x b: uncommitted, then the branch (no base branch here).
	term.Send(harness.Ctrl('x'))
	term.Type("b")
	term.WaitFor("uncommitted (vs HEAD)")
	term.Send(harness.Ctrl('x'))
	term.Type("b")
	term.WaitFor("vs HEAD (no base branch)")
	term.Send(harness.Ctrl('x'))
	term.Type("b")
	term.WaitFor(harness.Not("vs HEAD"))

	submit(term, "/diff")
	term.WaitFor(harness.All("Diff panel hidden", harness.Not("/diff to close")))
}

func TestDiffPanelRefusedWhenNarrow(t *testing.T) {
	f := newFixture(t)
	gitWorkspace(t, f.workspace)
	term := f.start(classic)
	submit(term, "/diff")
	s := term.WaitFor("Resize your terminal to at least 110 columns to show the diff panel")
	if s.Contains("/diff to close") {
		t.Fatalf("the panel shows at 80 columns:\n%s", s.Framed())
	}
}
