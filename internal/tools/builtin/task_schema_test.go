package builtin

import (
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/tools/ccdefs"
)

// AGENT-30, REMOTE-01: the Agent tool's schema is Claude Code 2.1.337's,
// the model enum and both isolation modes included.
func TestAgentSchemaIsClaudeCodes(t *testing.T) {
	def := NewTaskTool("d", nil).Definition()
	if string(def.InputSchema) != string(ccdefs.Schema(TaskToolName)) {
		t.Fatalf("schema edited:\n%s\nwant\n%s", def.InputSchema, ccdefs.Schema(TaskToolName))
	}
	var sch struct {
		Properties map[string]struct {
			Description string   `json:"description"`
			Enum        []string `json:"enum"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(def.InputSchema, &sch); err != nil {
		t.Fatal(err)
	}
	if got := sch.Properties["model"].Enum; len(got) != 4 || got[0] != "sonnet" || got[1] != "opus" || got[2] != "haiku" || got[3] != "fable" {
		t.Fatalf("model enum: %v", got)
	}
	if got := sch.Properties["isolation"].Enum; len(got) != 2 || got[1] != "remote" {
		t.Fatalf("isolation enum: %v", got)
	}
	want := `Isolation mode. "worktree" creates a temporary git worktree so the agent works on an isolated copy of the repo. "remote" launches the agent in a remote cloud environment (always runs in background; availability is gated).`
	if d := sch.Properties["isolation"].Description; d != want {
		t.Fatalf("isolation description: %q", d)
	}
	if d := sch.Properties["model"].Description; d != "Optional model override for this agent. Takes precedence over the agent definition's model frontmatter and the configured default subagent model. If omitted, uses the agent definition's model, else the default (inherits from the parent unless a default subagent model is configured). Ignored for subagent_type: \"fork\" — forks always inherit the parent model. Name a costlier model than your own only when the user, or instructions such as CLAUDE.md or a skill, ask for that model." {
		t.Fatalf("model description: %q", d)
	}
}
