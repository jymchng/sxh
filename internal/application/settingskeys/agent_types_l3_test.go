package settingskeys_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// A main-thread agent's `tools: Agent(worker), Read` grants the Agent tool
// and limits the types it launches, as Claude Code 2.1.337: another type
// answers "Agent type 'X' not found. Available agents: worker", and an
// omitted type (general-purpose not allowed) answers "subagent_type is
// required: the general-purpose agent is not available in this session".
func TestMainThreadAgentTypesAllowlist(t *testing.T) {
	h := startKeys(t, "")
	dir := filepath.Join(h.dir, "agents")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"lead.md":   "---\nname: lead\ndescription: Leads\ntools: Agent(worker), Read\n---\nYou lead.\n",
		"worker.md": "---\nname: worker\ndescription: Works\n---\nYou work.\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sid := h.session(map[string]any{"agent": "lead"})
	explore, _ := json.Marshal(map[string]any{"description": "look", "prompt": "look around", "subagent_type": "Explore"})
	untyped, _ := json.Marshal(map[string]any{"description": "look", "prompt": "look around"})
	r := h.turn(sid, "go",
		fake.MultiToolCallStep{Calls: []fake.ToolCall{
			{ID: "a1", Name: "Agent", Args: explore},
			{ID: "a2", Name: "Agent", Args: untyped},
		}},
		fake.TextStep{Chunks: []string{"done"}})
	if names := toolNames(r); !names["Agent"] || !names["Read"] || names["Bash"] {
		t.Fatalf("tools: %v", names)
	}
	reqs := h.d.Fake().Requests()
	var results []string
	for _, b := range reqs[len(reqs)-1].Messages[len(reqs[len(reqs)-1].Messages)-1].Blocks {
		if tr, ok := b.(providers.ToolResultBlock); ok {
			results = append(results, tr.Content)
		}
	}
	got := strings.Join(results, "\n")
	if !strings.Contains(got, "Agent type 'Explore' not found. Available agents: worker") ||
		!strings.Contains(got, "subagent_type is required: the general-purpose agent is not available in this session. Available agents: worker") {
		t.Fatalf("results:\n%s", got)
	}
}
