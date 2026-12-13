//go:build linux

package sandbox

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// D346-40: the system's bwrap is started whatever PATH says; a bwrap
// found only on PATH serves with a warning.
func TestFindBwrapPrefersSystemDirs(t *testing.T) {
	sys, user := t.TempDir(), t.TempDir()
	for _, d := range []string{sys, user} {
		if err := os.WriteFile(filepath.Join(d, "bwrap"), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	oldDirs, oldLook := SystemBinDirs, lookPath
	defer func() { SystemBinDirs, lookPath = oldDirs, oldLook }()
	lookPath = func(string) (string, error) { return filepath.Join(user, "bwrap"), nil }

	SystemBinDirs = []string{filepath.Join(sys, "missing"), sys}
	if p, system := findBwrap(); p != filepath.Join(sys, "bwrap") || !system {
		t.Fatalf("system bwrap: %q %v", p, system)
	}
	SystemBinDirs = []string{filepath.Join(sys, "missing")}
	if p, system := findBwrap(); p != filepath.Join(user, "bwrap") || system {
		t.Fatalf("PATH fallback: %q %v", p, system)
	}
	lookPath = func(string) (string, error) { return "", errors.New("not found") }
	if p, _ := findBwrap(); p != "" {
		t.Fatalf("no bwrap: %q", p)
	}
}
