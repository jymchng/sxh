package tui

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// CFG-15: `sxh --profile <name>` starts the session on a settings profile;
// /status names it among the setting sources and /profile lists it as
// active. An unknown profile ends the launch with an error.
func TestLaunchWithProfile(t *testing.T) {
	f := newFixture(t)
	if !f.hasFeature("profiles") {
		todo(t, "CFG-1 profiles", "the daemon does not advertise the profiles feature")
	}
	// The daemon's user profiles live next to its user settings file,
	// under the daemon's private home.
	dir := filepath.Join(f.d.Dir, "home", ".config", "sxh", "profiles")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "review.json"), []byte(`{"description": "Review only", "effortLevel": "low"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	bad := f.openLabelled("bad", normal, "--profile", "nope")
	if code := bad.WaitExit(); code != 1 {
		t.Fatalf("sxh --profile nope: exit code %d, want 1:\n%s", code, bad.Screen().Framed())
	}
	bad.WaitFor(regexp.MustCompile(`--profile "nope": `))
	bad.Close()

	term := f.start(normal, "--profile", "review", "--setting-sources", "user")
	id := f.sessionID()
	eventually(t, "the session to use the profile", func() bool {
		cfg, _ := f.do("session.get", map[string]any{"session_id": id})["config"].(map[string]any)
		return cfg["profile"] == "review" && cfg["setting_sources"] == "user"
	})

	submit(term, "/status")
	s := term.WaitFor(harness.Flat("Profile review (user)"))
	term.Checkpoint("status-profile")
	if !s.ContainsFlat("Setting sources:") {
		t.Fatalf("the profile is not among the setting sources:\n%s", s.Framed())
	}
	term.Send(harness.KeyEsc)
	waitIdle(term)

	submit(term, "/profile")
	term.WaitFor(harness.Flat("User profiles"))
	s = term.WaitFor(harness.Flat("active · Review only"))
	term.Checkpoint("profile-picker")
	if !s.ContainsFlat("No profile") {
		t.Fatalf("the picker lacks the No profile row:\n%s", s.Framed())
	}
	// "No profile" is above the active row: Up, Enter clears it.
	term.Send(harness.KeyUp)
	term.Send(harness.KeyEnter)
	term.WaitFor(harness.Flat("Stopped using a profile"))
	eventually(t, "the daemon to clear the profile", func() bool {
		cfg, _ := f.do("session.get", map[string]any{"session_id": id})["config"].(map[string]any)
		p, _ := cfg["profile"].(string)
		return p == ""
	})
}
