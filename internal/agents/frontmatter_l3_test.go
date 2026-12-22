package agents_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// AGENT-10: a definition's maxTurns, omitClaudeMd and hooks shape its
// runs as Claude Code's do: the run stops after maxTurns model calls, the
// instruction files are left out, and its Stop hook runs as SubagentStop.
func TestDefinitionKeysShapeTheRun(t *testing.T) {
	h := start(t)
	if err := os.WriteFile(filepath.Join(h.ws, "AGENTS.md"), []byte("Project rule: PROJECT-RULE-XYZ\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mark := filepath.Join(h.d.Dir, "stop-ran")
	def := "---\nname: brief\ndescription: Short runs\nmaxTurns: 1\nomitClaudeMd: true\nhooks:\n  Stop:\n    - hooks:\n        - type: command\n          command: touch " + mark + "\n---\nYou are brief.\n"
	if err := os.WriteFile(filepath.Join(h.userDir, "brief.md"), []byte(def), 0o644); err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]any{"description": "brief run", "prompt": "BRIEF-KID", "subagent_type": "brief", "run_in_background": false})
	read, _ := json.Marshal(map[string]any{"file_path": filepath.Join(h.ws, "AGENTS.md")})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^go$", Steps: []fake.ScriptStep{calls(fake.ToolCall{ID: "t1", Name: "Agent", Args: args}), text("done")}},
		{Name: "brief", Match: "^BRIEF-KID$", Steps: []fake.ScriptStep{
			calls(fake.ToolCall{ID: "r1", Name: "Read", Args: read}), text("never reached"),
		}},
	}})
	p := h.headlessSession("root", "controller")
	h.waitTurn(p, h.submit(p, "go"), "COMPLETED")
	if n := len(h.d.Fake().RequestsFor("brief")); n != 1 {
		t.Fatalf("maxTurns 1: the child made %d model calls", n)
	}
	// D346-19 (Claude Code 2.1.346): the result says that the agent
	// stopped at its turn limit; indented, as every note above a result
	// (Claude Code 2.1.354, captures/cc-2.1.354/subagent-results/max-turns.txt).
	note, found := "  NOTE: this agent stopped at its 1-turn limit before finishing. It was still calling tools and had produced no report. Send the agent a message (SendMessage) to let it continue from where it stopped.", false
	for _, m := range h.req("parent", 1).Messages {
		for _, b := range m.Blocks {
			if r, ok := b.(providers.ToolResultBlock); ok && r.CallID == "t1" {
				found = strings.HasPrefix(r.Content, note)
				if !found {
					t.Fatalf("the Agent result has no turn-limit note:\n%s", r.Content)
				}
			}
		}
	}
	if !found {
		t.Fatal("no Agent result in the parent's second request")
	}
	if strings.Contains(h.req("brief", 0).Messages[0].Text(), "PROJECT-RULE-XYZ") {
		t.Fatal("omitClaudeMd: the project instructions reached the child")
	}
	if !strings.Contains(h.req("parent", 0).Messages[0].Text(), "PROJECT-RULE-XYZ") {
		t.Fatal("the parent lost its instructions")
	}
	h.eventually("the agent's Stop hook ran as SubagentStop", func() bool {
		_, err := os.Stat(mark)
		return err == nil
	})
}
