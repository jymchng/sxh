package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/tools"
)

// TaskToolName is the name of the subagent delegation tool.
const TaskToolName = "task"

// TaskRequest is one validated `task` tool call.
type TaskRequest struct {
	Description  string
	Prompt       string
	SubagentType string
	Model        string
	// Background: the call returns at once and the parent is notified
	// when the child finishes. True unless the call passes
	// run_in_background: false (Claude Code parity: background by
	// default; AGENT-02).
	Background bool
	// Effort is the child's effort level ("" = the agent definition's,
	// else agents.subagent_effort, else the parent's; AGENT-19).
	Effort string
	// Isolation is "worktree" (the child runs in a new git worktree,
	// removed when it ends unchanged; Claude Code's isolation) or "".
	Isolation string
	// Name, when set, is the child session's title, so that send_message
	// can address it by name (Claude Code's name parameter).
	Name string
}

// TaskRunner runs a task call for the calling session (the session, turn
// and call ids are in tools.CallFrom(ctx)). The agents module of the
// application implements it: it spawns the child session, and for a
// foreground call waits for the child's turn to end. A refusal (unknown
// type, depth or parallelism limit) is an IsError result, not an error.
type TaskRunner func(ctx context.Context, req TaskRequest) (tools.Result, error)

// NewTaskTool builds the `task` tool. description is the model-facing
// description (it lists the available agent types).
func NewTaskTool(description string, run TaskRunner) tools.Tool {
	return &taskTool{description: description, run: run}
}

type taskTool struct {
	description string
	run         TaskRunner
}

func (t *taskTool) Definition() tools.Definition {
	return tools.Definition{
		Name:        TaskToolName,
		Description: t.description,
		InputSchema: schema(`{
			"description":{"type":"string","description":"short label (3-8 words) shown to the user"},
			"prompt":{"type":"string","description":"the complete task; the subagent does not see this conversation"},
			"subagent_type":{"type":"string","description":"agent type to use (default general-purpose)"},
			"model":{"type":"string","description":"optional model override for the subagent"},
			"effort":{"type":["string","integer"],"description":"optional effort level for the subagent: a named level (low, medium, high, xhigh, max) or an integer"},
			"name":{"type":"string","description":"Name for the spawned agent. Makes it addressable via send_message({to: name}) while it is running."},
			"isolation":{"type":"string","enum":["worktree"],"description":"Isolation mode. \"worktree\" creates a temporary git worktree so the agent works on an isolated copy of the repo."},
			"run_in_background":{"type":"boolean","description":"Agents run in the background by default; you will be notified when one completes. Set to false only when your very next action depends on this agent's result and nothing else could usefully happen while it runs — otherwise leave it in the background so the user can hand you other work."}
		},"required":["description","prompt"]`),
		Effects:     []tools.Effect{tools.EffectAgent},
		ResourceKey: "subagent_type",
	}
}

// WaitsForUser opts out of the executor timeout (tools.UserWaiter): a
// foreground task lasts as long as the child's turn, which itself waits
// for humans (approvals, questions) and is bounded by its own limits.
// The call still ends when the parent turn is cancelled.
func (t *taskTool) WaitsForUser() bool { return true }

// Summary implements the approval summary.
func (t *taskTool) Summary(input json.RawMessage) string {
	var in struct {
		Description  string `json:"description"`
		SubagentType string `json:"subagent_type"`
	}
	_ = json.Unmarshal(input, &in)
	typ := in.SubagentType
	if typ == "" {
		typ = "general-purpose"
	}
	return fmt.Sprintf("delegate to %s: %s", typ, in.Description)
}

func (t *taskTool) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var in struct {
		Description     string          `json:"description"`
		Prompt          string          `json:"prompt"`
		SubagentType    string          `json:"subagent_type"`
		Model           string          `json:"model"`
		RunInBackground *bool           `json:"run_in_background"`
		Effort          json.RawMessage `json:"effort"`
		Name            string          `json:"name"`
		Isolation       string          `json:"isolation"`
	}
	if err := arg(input, &in); err != nil {
		return tools.Result{Output: "invalid input: " + err.Error(), IsError: true}, nil
	}
	in.Description = strings.Join(strings.Fields(in.Description), " ")
	if in.Description == "" {
		return tools.Result{Output: "description is required", IsError: true}, nil
	}
	if strings.TrimSpace(in.Prompt) == "" {
		return tools.Result{Output: "prompt is required", IsError: true}, nil
	}
	if len(in.Description) > 200 {
		in.Description = in.Description[:200]
	}
	switch in.Isolation = strings.TrimSpace(in.Isolation); in.Isolation {
	case "", "worktree":
	case "remote":
		return tools.Result{Output: `isolation "remote" is not available in sxh: agents run on this machine. Use isolation: "worktree" for an isolated copy of the repository, or leave isolation out.`, IsError: true}, nil
	default:
		return tools.Result{Output: fmt.Sprintf(`unknown isolation %q: use "worktree" or leave it out`, in.Isolation), IsError: true}, nil
	}
	in.Name = strings.Join(strings.Fields(in.Name), " ")
	if len(in.Name) > 200 {
		in.Name = in.Name[:200]
	}
	if t.run == nil {
		return tools.Result{Output: "subagents are not available in this daemon", IsError: true}, nil
	}
	return t.run(ctx, TaskRequest{
		Description: in.Description, Prompt: in.Prompt,
		SubagentType: strings.TrimSpace(in.SubagentType), Model: strings.TrimSpace(in.Model),
		Background: in.RunInBackground == nil || *in.RunInBackground, Effort: effortArg(in.Effort),
		Isolation: in.Isolation, Name: in.Name,
	})
}

// effortArg reads the effort parameter: a named level or an integer.
func effortArg(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.ToLower(strings.TrimSpace(s))
	}
	var n json.Number
	if json.Unmarshal(raw, &n) == nil {
		return n.String()
	}
	return ""
}
