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

func TestAcquireBadPath(t *testing.T) {
	if _, err := Acquire(filepath.Join(t.TempDir(), "missing", "dir", "x.lock")); err == nil || errors.Is(err, ErrLocked) {
		t.Fatalf("bad path: %v", err)
	}
}
