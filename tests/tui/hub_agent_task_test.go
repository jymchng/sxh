package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// OWN-129: "@rev task" typed in the agents view starts the session as
// the agent rev (Claude Code 2.1.358, live, captures
// cc-2.1.358/session-marks: the job's template is rev, its prompt the
// task without the mention, its header `@rev · <folder>`).
//
// The new session gets what `sxh --agent rev` gets and nothing else: its
// flag settings are {"agent":"rev"} alone, though the sxh the view runs
// in was started with --settings that allow a command; and the
// permissionMode of the agent's file (bypassPermissions here) is not
// taken, as under --agent: the session is in the view's mode.
func TestHubTaskForAnAgentRunsAsIt(t *testing.T) {
	f := newFixture(t)
	// The person's own agent, in the daemon's home.
	dir := filepath.Join(f.d.Dir, "home", ".sxh", "agents")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	def := "---\nname: rev\ndescription: Reviews things.\npermissionMode: bypassPermissions\n---\nYou review things.\n"
	if err := os.WriteFile(filepath.Join(dir, "rev.md"), []byte(def), 0o644); err != nil {
		t.Fatal(err)
	}
	term := f.start(normal, "--settings", `{"permissions":{"allow":["Bash(rm:*)"]}}`)
	first := f.sessionID()
	term.Type("/hub")
	term.WaitFor("/hub")
	term.Send(harness.KeyEnter)
	term.WaitFor(hubPlaceholder)
	term.Type("@")
	term.WaitFor("* rev") // the view's menu has the agent
	term.Type("rev look at this")
	term.WaitFor("@rev look at this")
	term.Send(harness.KeyEnter)

	var job map[string]any
	eventually(t, "the session of the task", func() bool {
		for _, s := range f.sessions() {
			if s["id"] != first {
				job = f.do("session.get", map[string]any{"session_id": s["id"]})
				cfg, _ := job["config"].(map[string]any)
				return cfg["settings"] != nil
			}
		}
		return false
	})
	id, _ := job["id"].(string)
	cfg, _ := job["config"].(map[string]any)
	var flag map[string]any
	text, _ := cfg["settings"].(string)
	if err := json.Unmarshal([]byte(text), &flag); err != nil {
		t.Fatalf("the session's flag settings %q: %v", text, err)
	}
	if !reflect.DeepEqual(flag, map[string]any{"agent": "rev"}) {
		t.Fatalf("the session's flag settings are %v, want the agent alone", flag)
	}
	eventually(t, "the task without its mention", func() bool {
		return strings.Contains(f.historyJSON(id), `"look at this"`)
	})
	// The turn was sent after the view set its mode: the session never
	// ran in the agent file's.
	// ("": no mode of its own, the configured default, which is the
	// manual mode in these scenarios.)
	if mode := f.daemonMode(id); mode != "" && mode != "default" {
		t.Fatalf("the session is in %q mode, want the view's (default)", mode)
	}
	if text, _ := cfg["permission_mode"].(string); text != "" && text != "default" {
		t.Fatalf("the session was configured with the mode %q", text)
	}
	if h := f.historyJSON(id); strings.Contains(h, "@rev") || strings.Contains(h, "@agent-rev") {
		t.Fatalf("the mention was sent with the task:\n%s", h)
	}
	// Opened, it is marked as the agent's session.
	// The view marks the new row itself once its own request is answered,
	// which may be after an overview listed the session: a key pressed
	// before that would move the mark off it.
	eventually(t, "the new row marked", func() bool {
		// Not the input line, which a screen drawn before the task was
		// sent still shows ("❯ @rev look at this").
		row := rowWith(term.Screen(), "look at this")
		return strings.HasPrefix(row, "❯ ") && !strings.Contains(row, "@rev")
	})
	term.Send(harness.KeyEnter)
	term.WaitFor("@rev · ")
	term.Checkpoint("hub-agent-task-opened")
}
