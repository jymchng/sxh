package sxhhome

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// D348-03: CLAUDE_CODE_RESTORE_CONFIG_FROM_BACKUP restores a damaged
// global file from its newest good backup (live 2.1.351 texts).
func TestRestoreGlobalFromBackup(t *testing.T) {
	l := Layout{Root: t.TempDir()}
	if !l.Valid() {
		t.Skip("layout not valid with Root only")
	}
	if msg, err := l.RestoreGlobalFromBackup(); err != nil || msg != "" {
		t.Fatalf("missing file: %q %v", msg, err)
	}
	if err := l.UpdateGlobal(func(g *Global) error { g.SetRaw("a", []byte(`1`)); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(l.Backups(), 0o700); err != nil {
		t.Fatal(err)
	}
	base := filepath.Base(l.GlobalFile())
	_ = os.WriteFile(filepath.Join(l.Backups(), base+".backup.100"), []byte(`{"old":1}`), 0o600)
	_ = os.WriteFile(filepath.Join(l.Backups(), base+".backup.200"), []byte(`{"good":`), 0o600)
	if msg, _ := l.RestoreGlobalFromBackup(); msg != "" {
		t.Fatalf("good file: %q", msg)
	}
	_ = os.WriteFile(l.GlobalFile(), []byte(`{"broken": `), 0o600)
	msg, err := l.RestoreGlobalFromBackup()
	if err != nil {
		t.Fatal(err)
	}
	want := "Restored " + l.GlobalFile() + " from " + filepath.Join(l.Backups(), base+".backup.100") + ". Changes made since that backup are lost."
	if !strings.Contains(msg, want) || !strings.Contains(msg, "is corrupted:") {
		t.Fatalf("msg = %q", msg)
	}
	b, _ := os.ReadFile(l.GlobalFile())
	if string(b) != `{"old":1}` {
		t.Fatalf("restored = %s", b)
	}
}
