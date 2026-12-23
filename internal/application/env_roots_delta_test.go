package application

import (
	"testing"

	"github.com/sxh-io/sxh/internal/ccprompt"
)

// TestEnvironmentRootsDelta (CMD-116): after /add-dir, Claude Code
// 2.1.341 tells the model only "# Environment update\n - Additional
// working directories added:\n  - <dir>", not the whole environment.
func TestEnvironmentRootsDelta(t *testing.T) {
	ws := t.TempDir()
	before := EnvironmentText(ws, []string{"/srv/a"}, "bash")
	got, ok := environmentDelta(false, false, ws, "bash", before, []string{"/srv/a", "/srv/b"})
	if want := "# Environment update\n - Additional working directories added:\n  - /srv/b"; !ok || got != want {
		t.Fatalf("added: %q %v", got, ok)
	}
	got, ok = environmentDelta(false, false, ws, "bash", before, nil)
	if want := "# Environment update\n - Additional working directories removed:\n  - /srv/a"; !ok || got != want {
		t.Fatalf("removed: %q %v", got, ok)
	}
	// Anything else changed: the whole environment again.
	if _, ok := environmentDelta(false, false, ws, "zsh", before, []string{"/srv/a", "/srv/b"}); ok {
		t.Fatal("a changed shell made a roots delta")
	}
	if _, ok := environmentDelta(false, false, ws, "bash", "", []string{"/srv/b"}); ok {
		t.Fatal("a first announcement made a roots delta")
	}
	// A `cd` that lasts: the new directory and the old one (Claude Code
	// 2.1.354, live, yfiles/bash).
	got, ok = environmentDelta(false, false, ws+"/sub", "bash", before, []string{"/srv/a"})
	if want := "# Environment update\n - Primary working directory: " + ws + "/sub (was " + ws + ")"; !ok || got != want {
		t.Fatalf("cd: %q %v", got, ok)
	}
	back := environmentText(ws, ws+"/sub", []string{"/srv/a"}, "bash")
	if got, ok = environmentDelta(false, false, ws, "bash", back, []string{"/srv/a"}); !ok || got != "# Environment update\n - Primary working directory: "+ws+" (was "+ws+"/sub)" {
		t.Fatalf("cd back: %q %v", got, ok)
	}
}

// The session enters a worktree and leaves it (2.1.354, live, zwt).
func TestEnvironmentWorktreeDelta(t *testing.T) {
	out := environmentBody(false, false, "/ws", nil, "bash")
	in := environmentBody(true, false, "/ws/hw/abc", nil, "bash")
	got, ok := environmentDelta(true, false, "/ws/hw/abc", "bash", out, nil)
	want := "# Environment update\n - Primary working directory: /ws/hw/abc (was /ws)\n - " + ccprompt.EnvWorktree + "\n - " + ccprompt.EnvGitStash
	if !ok || got != want {
		t.Fatalf("entered: %v %q", ok, got)
	}
	got, ok = environmentDelta(false, false, "/ws", "bash", in, nil)
	want = "# Environment update\n - Primary working directory: /ws (was /ws/hw/abc)\n - The primary working directory is no longer a git worktree."
	if !ok || got != want {
		t.Fatalf("left: %v %q", ok, got)
	}
}
