//go:build linux

package facts

import (
	"os"
	"path/filepath"
	"testing"
)

// D349-38: the cache never takes the user's file watches from other
// programs (Claude Code 2.1.349 reads max_user_watches and its own use):
// at most an eighth of the system's limit, 4096 at most, 64 at least.
func TestWatchBudget(t *testing.T) {
	for limit, want := range map[int]int{0: 4096, 8192: 1024, 65536: 4096, 193978: 4096, 100: 64, 1024: 128} {
		if got := watchBudget(limit); got != want {
			t.Errorf("watchBudget(%d) = %d, want %d", limit, got, want)
		}
	}
	if n := readMaxUserWatches(); n < 0 {
		t.Fatalf("max_user_watches %d", n)
	}
}

// The budget bounds the watches added; a refused watch is not retried
// until one is given back.
func TestWatcherStopsAtItsBudget(t *testing.T) {
	w, ok := newWatcher().(*inotify)
	if !ok || w == nil {
		t.Skip("no inotify")
	}
	defer w.close()
	w.budget = 2
	dir := t.TempDir()
	var added int
	for _, name := range []string{"a", "b", "c"} {
		p := filepath.Join(dir, name)
		if err := os.Mkdir(p, 0o755); err != nil {
			t.Fatal(err)
		}
		if w.add(p, true) {
			added++
		}
	}
	if added != 2 {
		t.Fatalf("added %d watches, budget 2", added)
	}
	w.mu.Lock()
	w.full = true
	w.unwatchLocked(filepath.Join(dir, "a"))
	full := w.full
	w.mu.Unlock()
	if full {
		t.Fatal("a watch given back leaves the watcher full")
	}
	if !w.add(filepath.Join(dir, "c"), true) {
		t.Fatal("no watch added after one was given back")
	}
}
