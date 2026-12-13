package history_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
)

// Daemon-level tests of the gap wave of 2026-12-13 (package P4): each
// runs a real daemon with the scripted provider.

func bashArgs(command string) json.RawMessage {
	b, _ := json.Marshal(map[string]string{"command": command})
	return b
}

// allowAll lets every tool run without approval.
func allowAll(c *config.Config) {
	c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"*"}, Effect: "allow"}}
}

// Knowledge 15:108 (Claude Code 2.1.337 and 2.1.346): when the working
// directory is deleted the session keeps running, and a shell command is
// refused with Claude Code's text until the directory is back.
func TestL3BashWhenWorkingDirectoryIsDeleted(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: allowAll})
	f := e.d.Fake()
	f.SetSteps(
		fake.ToolCallStep{CallID: "b1", Tool: "Bash", Args: bashArgs("echo one")},
		fake.TextStep{Chunks: []string{"gone"}},
		fake.ToolCallStep{CallID: "b2", Tool: "Bash", Args: bashArgs("echo two")},
		fake.TextStep{Chunks: []string{"back"}},
	)
	if err := os.RemoveAll(e.ws); err != nil {
		t.Fatal(err)
	}
	e.run(t, "run it")
	want := application.WorkingDirectoryGoneText(e.ws)
	if got := requestText(lastRequest(t, f)); !strings.Contains(got, want) {
		t.Fatalf("the Bash result lacks Claude Code's text:\n%s", got)
	}
	// Once the directory is back, commands run again.
	if err := os.MkdirAll(e.ws, 0o755); err != nil {
		t.Fatal(err)
	}
	e.run(t, "again")
	if got := requestText(lastRequest(t, f)); !hasLine(got, "two") {
		t.Fatalf("the command did not run after the directory came back:\n%s", got)
	}
}
