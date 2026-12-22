package application

import "testing"

// TestEnvironmentRootsDelta (CMD-116): after /add-dir, Claude Code
// 2.1.341 tells the model only "# Environment update\n - Additional
// working directories added:\n  - <dir>", not the whole environment.
func TestEnvironmentRootsDelta(t *testing.T) {
	ws := t.TempDir()
	before := EnvironmentText(ws, []string{"/srv/a"}, "bash")
	got, ok := environmentDelta(ws, ws, "bash", before, []string{"/srv/a", "/srv/b"})
	if want := "# Environment update\n - Additional working directories added:\n  - /srv/b"; !ok || got != want {
		t.Fatalf("added: %q %v", got, ok)
	}
	got, ok = environmentDelta(ws, ws, "bash", before, nil)
	if want := "# Environment update\n - Additional working directories removed:\n  - /srv/a"; !ok || got != want {
		t.Fatalf("removed: %q %v", got, ok)
	}
	// Anything else changed: the whole environment again.
	if _, ok := environmentDelta(ws, ws, "zsh", before, []string{"/srv/a", "/srv/b"}); ok {
		t.Fatal("a changed shell made a roots delta")
	}
	if _, ok := environmentDelta(ws, ws, "bash", "", []string{"/srv/b"}); ok {
		t.Fatal("a first announcement made a roots delta")
	}
	// A `cd` that lasts: the new directory and the old one (Claude Code
	// 2.1.354, live, yfiles/bash).
	got, ok = environmentDelta(ws, ws+"/sub", "bash", before, []string{"/srv/a"})
	if want := "# Environment update\n - Primary working directory: " + ws + "/sub (was " + ws + ")"; !ok || got != want {
		t.Fatalf("cd: %q %v", got, ok)
	}
	back := environmentText(ws, ws+"/sub", []string{"/srv/a"}, "bash")
	if got, ok = environmentDelta(ws, ws, "bash", back, []string{"/srv/a"}); !ok || got != "# Environment update\n - Primary working directory: "+ws+" (was "+ws+"/sub)" {
		t.Fatalf("cd back: %q %v", got, ok)
	}
}
