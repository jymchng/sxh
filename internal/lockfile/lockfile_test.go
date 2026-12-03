package lockfile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSingleInstance(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sxh-daemon.lock")
	first, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	if HolderPID(path) != os.Getpid() {
		t.Fatalf("holder pid = %d", HolderPID(path))
	}
	// A second acquisition (separate open file description) must fail
	// without blocking.
	if _, err := Acquire(path); !errors.Is(err, ErrLocked) {
		t.Fatalf("second Acquire: %v", err)
	}
	if err := first.Release(); err != nil {
		t.Fatal(err)
	}
	if err := first.Release(); err != nil {
		t.Fatalf("double release: %v", err)
	}
	again, err := Acquire(path)
	if err != nil {
		t.Fatalf("re-acquire after release: %v", err)
	}
	_ = again.Release()
}

// The lock file is private; one left 0644 by an older daemon is
// tightened.
func TestLockFileIsPrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sxh-daemon.lock")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	l, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("lock file mode %o, want 600", fi.Mode().Perm())
	}
}

func TestAcquireBadPath(t *testing.T) {
	if _, err := Acquire(filepath.Join(t.TempDir(), "missing", "dir", "x.lock")); err == nil || errors.Is(err, ErrLocked) {
		t.Fatalf("bad path: %v", err)
	}
}
