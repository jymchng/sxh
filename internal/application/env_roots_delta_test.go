package application

import "testing"

// TestEnvironmentRootsDelta (CMD-116): after /add-dir, Claude Code
// 2.1.341 tells the model only "# Environment update\n - Additional
// working directories added:\n  - <dir>", not the whole environment.
func TestEnvironmentRootsDelta(t *testing.T) {
	ws := t.TempDir()
	before := EnvironmentText(ws, []string{"/srv/a"}, "bash")
	got, ok := rootsDelta(ws, "bash", before, []string{"/srv/a", "/srv/b"})
	if want := "# Environment update\n - Additional working directories added:\n  - /srv/b"; !ok || got != want {
		t.Fatalf("added: %q %v", got, ok)
	}
	got, ok = rootsDelta(ws, "bash", before, nil)
	if want := "# Environment update\n - Additional working directories removed:\n  - /srv/a"; !ok || got != want {
		t.Fatalf("removed: %q %v", got, ok)
	}
	// Anything else changed: the whole environment again.
	if _, ok := rootsDelta(ws, "zsh", before, []string{"/srv/a", "/srv/b"}); ok {
		t.Fatal("a changed shell made a roots delta")
	}
	if _, ok := rootsDelta(ws, "bash", "", []string{"/srv/b"}); ok {
		t.Fatal("a first announcement made a roots delta")
	}
}
