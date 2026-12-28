package history_test

import (
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
)

// OWN-122, Claude Code 2.1.358 (live, -p --continue --fork-session): a
// fork made from the command line has no title of its own. session.fork
// {untitled: true} keeps the source's name and name source, and no fork
// copies the source's --session-id UUID or the commands an agents view
// keeps for it.
func TestL3ForkUntitled(t *testing.T) {
	e := setup(t, daemontest.Options{})
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	e.run(t, "fix the parser")
	if err := e.c.Do(ctx(t), "session.update", map[string]any{"session_id": e.sid,
		"metadata": map[string]string{"cli_session_id": "11111111-1111-4111-8111-111111111111", "hub_commands": `["/effort"]`}}, nil); err != nil {
		t.Fatal(err)
	}
	var src, fork struct {
		ID       string            `json:"id"`
		Name     string            `json:"name"`
		Metadata map[string]string `json:"metadata"`
	}
	if err := e.c.Do(ctx(t), "session.get", map[string]any{"session_id": e.sid}, &src); err != nil {
		t.Fatal(err)
	}
	if err := e.c.Do(ctx(t), "session.fork", map[string]any{"session_id": e.sid, "untitled": true}, &fork); err != nil {
		t.Fatal(err)
	}
	if fork.Name != src.Name || fork.Metadata["name_source"] != src.Metadata["name_source"] {
		t.Fatalf("fork %q (name_source %q), want the source's %q (%q)", fork.Name, fork.Metadata["name_source"], src.Name, src.Metadata["name_source"])
	}
	if fork.Metadata["cli_session_id"] != "" || fork.Metadata["hub_commands"] != "" {
		t.Fatalf("the fork copied the source's own metadata: %v", fork.Metadata)
	}
	// A name given wins; /branch keeps its title.
	if err := e.c.Do(ctx(t), "session.fork", map[string]any{"session_id": e.sid, "untitled": true, "name": "mine"}, &fork); err != nil || fork.Name != "mine" || fork.Metadata["name_source"] != "user" {
		t.Fatalf("named fork %q %v %v", fork.Name, fork.Metadata, err)
	}
	fork.Metadata = nil
	if err := e.c.Do(ctx(t), "session.fork", map[string]any{"session_id": e.sid}, &fork); err != nil || fork.Name != "fix the parser (Branch)" || fork.Metadata["cli_session_id"] != "" {
		t.Fatalf("/branch fork %q %v %v", fork.Name, fork.Metadata, err)
	}
}
