package application

import (
	"path/filepath"
	"reflect"
	"testing"
)

// OWN-122: the settings' additional directories that exist are named in
// the environment text with the session's roots (Claude Code 2.1.358,
// live, parity run oddsettings/add-dirs).
func TestSettingsDirsInTheEnvironmentText(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	missing := filepath.Join(a, "nope")
	got := withSettingsDirs([]string{a}, []string{b, missing, a})
	if !reflect.DeepEqual(got, []string{a, b}) {
		t.Fatalf("roots %v", got)
	}
	if got := withSettingsDirs(nil, []string{missing}); len(got) != 0 {
		t.Fatalf("a missing directory: %v", got)
	}
	text := environmentBody(false, false, "/w", withSettingsDirs(nil, []string{b}), "bash")
	if want := " - Additional working directories:\n  - " + b + "\n"; !containsText(text, want) {
		t.Fatalf("text:\n%s", text)
	}
}

func containsText(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
