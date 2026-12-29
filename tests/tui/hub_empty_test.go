package tui

import (
	"strings"
	"testing"
)

// OWN-129: the agents view lists no session of a terminal that nothing
// was typed in (Claude Code 2.1.358, live: `claude` started and left,
// then `claude agents`: no row). A background job that waits for its
// first prompt stays, as in Claude Code, and so does an empty session
// the person named.
func TestHubListsNoEmptyTerminalSession(t *testing.T) {
	f := newFixture(t)
	if !f.hasFeature("overview_background_job") {
		t.Fatal("the daemon does not advertise overview_background_job")
	}
	// Three sessions nobody is attached to and nothing ran in.
	empty := f.do("session.create", map[string]any{"name": "left-empty", "workspace_path": f.workspace})
	job := f.do("session.create", map[string]any{"name": "idle-job", "workspace_path": f.workspace})
	named := f.do("session.create", map[string]any{"name": "left-named", "workspace_path": f.workspace})
	f.do("session.update", map[string]any{"session_id": job["id"], "metadata": map[string]string{"background": "running"}})
	f.do("session.update", map[string]any{"session_id": named["id"], "name": "my plan"})
	if empty["id"] == nil {
		t.Fatalf("session.create: %v", empty)
	}

	term := f.open(normal, "agents")
	term.WaitFor(hubPlaceholder)
	s := term.WaitFor("my plan")
	rows := 0
	for _, line := range strings.Split(s.String(), "\n") {
		if strings.Contains(line, "send a prompt to start") {
			rows++
		}
	}
	if rows != 2 || !strings.Contains(s.String(), "2 awaiting input") {
		t.Fatalf("want the idle job and the named session alone (2 rows), got %d:\n%s", rows, s.Framed())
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
