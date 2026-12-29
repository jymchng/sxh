package tui

import (
	"strings"
	"testing"
)

// OWN-129: the agents view lists no session of a terminal that nothing
// was typed in (Claude Code 2.1.358, live: `claude` started and left,
// then `claude agents`: no row). A background job that waits for its
// first prompt stays, as in Claude Code.
func TestHubListsNoEmptyTerminalSession(t *testing.T) {
	f := newFixture(t)
	if !f.hasFeature("overview_background_job") {
		t.Fatal("the daemon does not advertise overview_background_job")
	}
	// A session nobody is attached to and nothing ran in, as a
	// terminal's session left without a prompt, and a background job
	// that waits for its first prompt.
	empty := f.do("session.create", map[string]any{"name": "left-empty", "workspace_path": f.workspace})
	if empty["id"] == nil {
		t.Fatalf("session.create: %v", empty)
	}
	bg := f.open(classic, "--bg")
	bg.WaitFor("idle — send a prompt to start")
	if code := bg.WaitExit(); code != 0 {
		t.Fatalf("sxh --bg: exit %d", code)
	}

	term := f.open(normal, "agents")
	term.WaitFor(hubPlaceholder)
	s := term.WaitFor("1 awaiting input")
	rows := 0
	for _, line := range strings.Split(s.String(), "\n") {
		if strings.Contains(line, "send a prompt to start") {
			rows++
		}
	}
	if rows != 1 {
		t.Fatalf("want the idle job's row alone, got %d:\n%s", rows, s.Framed())
	}
	// The unlisted session is still there.
	found := false
	for _, ss := range f.sessions() {
		found = found || ss["id"] == empty["id"]
	}
	if !found {
		t.Fatal("the empty session was removed")
	}
	term.Checkpoint("hub-no-empty-session")
}
