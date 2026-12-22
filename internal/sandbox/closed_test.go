package sandbox

import (
	"strings"
	"testing"
)

// The macOS profile keeps the folders above a closed path in place.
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
