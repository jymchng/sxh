package shellenv

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// PERF-DMN-15: the shell search through the fact cache finds what
// exec.LookPath finds, also after the files on PATH change.
func TestLookPathMatchesExec(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(filepath.Join(bin, "adir"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(filepath.ListSeparator)+os.Getenv("PATH"))
	same := func(when string) {
		t.Helper()
		for _, name := range []string{"sh", "bash", "zsh", "tool", "plain", "adir", "no-such-program", "", "a/b"} {
			got, gerr := lookPath(name)
			want, werr := exec.LookPath(name)
			if got != want || (gerr == nil) != (werr == nil) || errors.Is(gerr, exec.ErrDot) != errors.Is(werr, exec.ErrDot) {
				t.Fatalf("%s: lookPath(%q) = %q, %v; exec.LookPath = %q, %v", when, name, got, gerr, want, werr)
			}
		}
	}
	same("before")
	if err := os.WriteFile(filepath.Join(bin, "tool"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "plain"), []byte("text"), 0o644); err != nil {
		t.Fatal(err)
	}
	same("created")
	if err := os.Chmod(filepath.Join(bin, "plain"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(bin, "tool"), 0o644); err != nil {
		t.Fatal(err)
	}
	same("modes changed")
	if err := os.Remove(filepath.Join(bin, "plain")); err != nil {
		t.Fatal(err)
	}
	same("removed")
	t.Setenv("PATH", "relative-dir"+string(filepath.ListSeparator)+os.Getenv("PATH"))
	same("a relative folder on PATH")
}
