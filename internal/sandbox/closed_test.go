package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Claude Code 2.1.354 (D354-19): a closed path inside a writable folder
// stays closed when a read-only path lies in it, and the folders above it
// cannot be moved away.
func TestBubblewrapClosedPathStays(t *testing.T) {
	b := backendOrSkip(t)
	root := t.TempDir()
	mid := filepath.Join(root, "mid")
	closed := filepath.Join(mid, "closed")
	kept := filepath.Join(closed, "kept")
	if err := os.MkdirAll(kept, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(kept, "f"), []byte("SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	w, err := b.Wrap(Spec{
		Argv:      []string{"/bin/sh", "-c", "cat " + kept + "/f; mv " + mid + " " + root + "/away; echo ok > " + mid + "/new; echo ran"},
		WriteDirs: []string{root}, DenyRead: []string{closed}, ReadOnly: []string{kept}, PinDirs: []string{mid},
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := run(t, w)
	if err != nil || !strings.Contains(out, "ran") || strings.Contains(out, "SECRET") {
		t.Fatalf("%v: %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(kept, "f")); err != nil {
		t.Fatalf("the folder above the closed path moved: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(mid, "new")); err != nil {
		t.Fatalf("the folder above the closed path is not writable: %v\n%s", err, out)
	}
}

func TestProfilePinsFolders(t *testing.T) {
	root := t.TempDir()
	text := profile(Spec{WriteDirs: []string{root}, DenyRead: []string{root + "/a/b"}, PinDirs: []string{root + "/a"}})
	pin := "(deny file-write-unlink (literal " + sbString(real(root+"/a")) + "))"
	if at := strings.Index(text, pin); at < 0 || at < strings.Index(text, "(allow file-read* file-write*") {
		t.Fatalf("no pin after the writable folder:\n%s", text)
	}
	if text := profile(Spec{NoFilesystem: true, PinDirs: []string{root}}); strings.Contains(text, "file-write-unlink") {
		t.Fatalf("a pin without file isolation:\n%s", text)
	}
}
