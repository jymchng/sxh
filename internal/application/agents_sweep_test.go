package application

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

// PERF-DMN-21: the stale worktree sweep looks a session folder's
// repository up once per daemon run (it started two git processes at
// every session.create), and not at all in a folder outside any
// repository.
func TestSweepLooksAFolderUpOnce(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	sub := filepath.Join(repo, "sub")
	plain := filepath.Join(root, "plain")
	for _, d := range []string{filepath.Join(repo, ".git"), sub, plain} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var calls atomic.Int32
	old := sweepTopLevel
	sweepTopLevel = func(_ context.Context, dir string) (string, error) {
		calls.Add(1)
		return repo, nil
	}
	defer func() { sweepTopLevel = old }()
	// The repository counts as swept, so no sweep runs (it would need
	// the whole module): only the look-ups are counted.
	sweptRepos.Store(repo, true)
	defer func() {
		sweptRepos.Delete(repo)
		sweptDirs.Delete(repo)
		sweptDirs.Delete(sub)
	}()
	m := &AgentsModule{ctx: context.Background()}
	for i := 0; i < 3; i++ {
		m.sweepStaleWorktrees(repo)
		m.wg.Wait()
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("look-ups for one folder = %d, want 1", n)
	}
	m.sweepStaleWorktrees(sub) // another folder of the repository
	m.wg.Wait()
	if n := calls.Load(); n != 2 {
		t.Fatalf("look-ups after another folder = %d, want 2", n)
	}
	for i := 0; i < 3; i++ {
		m.sweepStaleWorktrees(plain) // no .git above it
		m.wg.Wait()
	}
	if n := calls.Load(); n != 2 {
		t.Fatalf("look-ups for a folder outside any repository = %d, want none", n-2)
	}
}
