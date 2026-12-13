package application

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// OWN-022: the commands whose diff Claude Code skips (2.1.337 sOr): the
// whole command is one git command that moves the working tree, with at
// most 16 plain arguments.
func TestEditDiffPlainGit(t *testing.T) {
	for cmd, want := range map[string]bool{
		"git stash":                                      true,
		"git checkout main":                              true,
		"  sudo git reset --hard HEAD~1 ":                false, // "--hard" starts with "-"
		"git reset HEAD~1":                               true,
		"sudo git pull":                                  true,
		"git pull origin main\n":                         true,
		"git switch feature/x":                           true,
		"git merge origin/main":                          true,
		"git rebase main":                                true,
		"git restore .":                                  true,
		"git clean":                                      true,
		"git cherry-pick abc123":                         true,
		"git revert HEAD":                                true,
		"git checkout -b other":                          false,
		"git stash && echo ok":                           false,
		"echo x > a.txt; git stash":                      false,
		"git status":                                     false,
		"git commit -m x":                                false,
		"git -C sub checkout main":                       false,
		"git checkout 'a b'":                             false,
		"gitk checkout":                                  false,
		"git checkout a b c d e f g h i j k l m n o p":   true,  // 16 arguments
		"git checkout a b c d e f g h i j k l m n o p q": false, // 17
	} {
		if got := editDiffPlainGit.MatchString(cmd); got != want {
			t.Errorf("%q: skipped %v, want %v", cmd, got, want)
		}
	}
}

// OWN-022: commands that run in one repository at the same time are all
// marked shared (Claude Code's dZs and L6o); a command alone is not, and
// another repository does not count.
func TestEditDiffSharedRuns(t *testing.T) {
	a := editDiffEnter("/repo")
	if editDiffLeave("/repo", a) {
		t.Fatal("a command alone is shared")
	}
	a = editDiffEnter("/repo")
	other := editDiffEnter("/other")
	b := editDiffEnter("/repo")
	if !editDiffLeave("/repo", a) {
		t.Fatal("the first of two is not shared")
	}
	c := editDiffEnter("/repo") // overlaps b only
	if !editDiffLeave("/repo", b) || !editDiffLeave("/repo", c) {
		t.Fatal("overlapping commands are not shared")
	}
	if editDiffLeave("/other", other) {
		t.Fatal("a command in another repository is shared")
	}
	d := editDiffEnter("/repo")
	if editDiffLeave("/repo", d) {
		t.Fatal("a later command alone is shared")
	}
	if len(editDiffRuns.byRepo) != 0 {
		t.Fatalf("runs left: %v", editDiffRuns.byRepo)
	}
}

func editDiffRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "-m", "init"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

// EditDiffSharedJSON and EditDiffSkippedJSON are what the daemon puts
// in a result; internal/tui/transcript decodes the same texts
// (TestBashEditDiffDaemonSharedSkipped).
const (
	editDiffSkippedJSON     = `{"files":[],"moreFiles":0,"skipped":true}`
	editDiffSharedEmptyJSON = `{"files":[],"moreFiles":0,"shared":true}`
)

// OWN-022: the daemon sets skipped and shared as Claude Code does.
func TestEditDiffSkippedAndShared(t *testing.T) {
	dir := editDiffRepo(t)
	ctx := context.Background()
	diffOf := func(res *tools.Result) (EditDiff, string, bool) {
		d, ok := res.Data[BashEditDiffKey].(EditDiff)
		raw, _ := json.Marshal(d)
		return d, string(raw), ok
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// A plain tree-moving git command: skipped, no diff taken.
	editDiffStart(ctx, "c1", dir, "git checkout .")
	write("a.txt", "changed\n")
	res := &tools.Result{}
	editDiffFinish(ctx, "c1", res)
	if _, raw, ok := diffOf(res); !ok || raw != editDiffSkippedJSON {
		t.Fatalf("plain git command: %v %s", ok, raw)
	}
	// One that failed says nothing.
	editDiffStart(ctx, "c2", dir, "git stash")
	res = &tools.Result{IsError: true}
	editDiffFinish(ctx, "c2", res)
	if _, ok := res.Data[BashEditDiffKey]; ok {
		t.Fatalf("failed git command: %v", res.Data)
	}

	// A command alone: the diff, not shared.
	editDiffStart(ctx, "c3", dir, "echo two >> a.txt")
	write("a.txt", "changed\ntwo\n")
	res = &tools.Result{}
	editDiffFinish(ctx, "c3", res)
	if d, raw, ok := diffOf(res); !ok || d.Shared || d.Skipped || len(d.Files) != 1 {
		t.Fatalf("command alone: %v %s", ok, raw)
	}

	// Two commands at the same time in the repository: both shared, the
	// one that saw a change with its diff, the other with the bare note.
	editDiffStart(ctx, "c4", dir, "echo new > b.txt")
	write("b.txt", "new\n")
	editDiffStart(ctx, "c5", dir, "sleep 1") // starts after the change
	res4, res5 := &tools.Result{}, &tools.Result{}
	editDiffFinish(ctx, "c4", res4)
	editDiffFinish(ctx, "c5", res5)
	if d, raw, ok := diffOf(res4); !ok || !d.Shared || len(d.ChangedFiles) != 1 || filepath.Base(d.ChangedFiles[0]) != "b.txt" {
		t.Fatalf("first of two: %v %s", ok, raw)
	}
	if _, raw, ok := diffOf(res5); !ok || raw != editDiffSharedEmptyJSON {
		t.Fatalf("second of two: %v %s", ok, raw)
	}

	// A skipped command is never marked shared, but makes the other so.
	editDiffStart(ctx, "c6", dir, "git stash")
	editDiffStart(ctx, "c7", dir, "true")
	res6, res7 := &tools.Result{}, &tools.Result{}
	editDiffFinish(ctx, "c6", res6)
	editDiffFinish(ctx, "c7", res7)
	if _, raw, _ := diffOf(res6); raw != editDiffSkippedJSON {
		t.Fatalf("skipped beside another: %s", raw)
	}
	if _, raw, _ := diffOf(res7); raw != editDiffSharedEmptyJSON {
		t.Fatalf("beside a skipped one: %s", raw)
	}

	// Moved to the background or interrupted: no bashEditDiff.
	editDiffStart(ctx, "c8", dir, "echo x >> a.txt")
	write("a.txt", "x\n")
	res = &tools.Result{Data: map[string]any{"backgrounded": true}}
	editDiffFinish(ctx, "c8", res)
	if _, ok := res.Data[BashEditDiffKey]; ok {
		t.Fatal("backgrounded command has a diff")
	}
	editDiffStart(ctx, "c9", dir, "echo y >> a.txt")
	write("a.txt", "y\n")
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	res = &tools.Result{}
	editDiffFinish(cctx, "c9", res)
	if _, ok := res.Data[BashEditDiffKey]; ok {
		t.Fatal("interrupted command has a diff")
	}
	if len(editDiffRuns.byRepo) != 0 {
		t.Fatalf("runs left: %v", editDiffRuns.byRepo)
	}

	// Nothing changed, nobody else: no bashEditDiff.
	editDiffStart(ctx, "c10", dir, "true")
	res = &tools.Result{}
	editDiffFinish(ctx, "c10", res)
	if _, ok := res.Data[BashEditDiffKey]; ok {
		t.Fatalf("unchanged tree: %v", res.Data)
	}
}
