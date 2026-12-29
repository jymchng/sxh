package parity

import (
	"os"
	"path/filepath"
	"testing"
)

// A run in which Claude Code did not start does not empty a recording.
func TestToldLost(t *testing.T) {
	dir := t.TempDir()
	full, empty := filepath.Join(dir, "full.json"), filepath.Join(dir, "empty.json")
	for f, s := range map[string]string{full: `{"conversations":[{"opening":"go"}]}`, empty: `{"conversations":[]}`} {
		if err := os.WriteFile(f, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	some := &Told{}
	some.Conversations = append(some.Conversations, ToldTexts{})
	if !ToldLost(full, &Told{}) {
		t.Error("an empty run replaces a recording")
	}
	if ToldLost(full, some) || ToldLost(empty, &Told{}) || ToldLost(filepath.Join(dir, "new.json"), &Told{}) {
		t.Error("a recording that loses nothing is refused")
	}
}
