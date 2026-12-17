package sxhhome

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// D348-54: the global file is saved when it is writable but its folder
// is read-only (no lock file, no temporary file: written in place), so
// first-run setup does not repeat (Claude Code 2.1.348, traced on
// 2.1.351).
func TestUpdateGlobalReadOnlyFolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores folder permissions")
	}
	root := t.TempDir()
	dir := filepath.Join(root, "home")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	l := Layout{Root: dir}
	if err := os.WriteFile(l.GlobalFile(), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if _, err := l.RecordStartup("9.9.9", time.Now(), true); err != nil {
		t.Fatalf("RecordStartup in a read-only folder: %v", err)
	}
	b, err := os.ReadFile(l.GlobalFile())
	if err != nil || !strings.Contains(string(b), "9.9.9") {
		t.Fatalf("global file after the save: %s %v", b, err)
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 {
		t.Fatalf("files left in the folder: %v", ents)
	}
	g, err := l.ReadGlobal()
	if err != nil || g.NumStartups != 1 || !g.HasCompletedOnboarding {
		t.Fatalf("after the save: %+v %v", g, err)
	}
}
