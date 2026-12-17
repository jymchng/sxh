package market

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// D348-29 (Claude Code 2.1.348): a marketplace update keeps the user's
// own changes in plugins/.trash instead of deleting them.
func TestMarketplaceUpdateKeepsLocalChanges(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	root := t.TempDir()
	m := &Market{Dir: filepath.Join(root, "plugins")}
	ctx := context.Background()
	run := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	origin := filepath.Join(root, "origin")
	_ = os.MkdirAll(origin, 0o755)
	run(origin, "init", "-q", "-b", "main")
	_ = os.WriteFile(filepath.Join(origin, "a.txt"), []byte("a"), 0o644)
	run(origin, "add", "a.txt")
	run(origin, "-c", "user.name=a", "-c", "user.email=a@b", "commit", "-qm", "a")
	clone := func(name string) string {
		dir := filepath.Join(m.Dir, "marketplaces", name)
		_ = os.MkdirAll(filepath.Dir(dir), 0o755)
		run(filepath.Dir(dir), "clone", "-q", origin, name)
		return dir
	}
	trashed := func() []string {
		e, _ := os.ReadDir(m.trashDir())
		var out []string
		for _, x := range e {
			out = append(out, x.Name())
		}
		return out
	}

	clean := clone("clean")
	if m.keepLocalChanges(ctx, clean, "clean") || len(trashed()) != 0 {
		t.Fatal("a clean clone went to the trash")
	}
	edited := clone("edited")
	_ = os.WriteFile(filepath.Join(edited, "mine.txt"), []byte("mine"), 0o644)
	if !m.keepLocalChanges(ctx, edited, "edited") {
		t.Fatal("an edited clone was not kept")
	}
	committed := clone("committed")
	_ = os.WriteFile(filepath.Join(committed, "b.txt"), []byte("b"), 0o644)
	run(committed, "add", "b.txt")
	run(committed, "-c", "user.name=a", "-c", "user.email=a@b", "commit", "-qm", "b")
	if !m.keepLocalChanges(ctx, committed, "committed") {
		t.Fatal("an unpushed commit was not kept")
	}
	plain := filepath.Join(m.Dir, "marketplaces", "plain")
	_ = os.MkdirAll(plain, 0o755)
	_ = os.WriteFile(filepath.Join(plain, "x"), []byte("x"), 0o644)
	if !m.keepLocalChanges(ctx, plain, "plain") {
		t.Fatal("a folder that is no clone was not kept")
	}
	got := strings.Join(trashed(), ",")
	for _, n := range []string{"edited-", "committed-", "plain-"} {
		if !strings.Contains(got, n) {
			t.Errorf("trash %s lacks %s", got, n)
		}
	}
	if _, err := os.Stat(edited); !os.IsNotExist(err) {
		t.Error("the edited folder is still in place")
	}
	// After the retention the trash is emptied.
	old := time.Now().Add(-TrashRetention - time.Hour)
	for _, n := range trashed() {
		_ = os.Chtimes(filepath.Join(m.trashDir(), n), old, old)
	}
	m.pruneTrash()
	if n := trashed(); len(n) != 0 {
		t.Fatalf("trash after the retention: %v", n)
	}
}
