package builtin

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/tools"
)

// ListAgentsToolName is the name of the messaging discovery tool.
const ListAgentsToolName = "ListAgents"

// AgentLister lists the sessions the calling session (ids in
// tools.CallFrom(ctx)) can message, from the page cursor names ("": from
// the start). The agents module implements it.
type AgentLister func(ctx context.Context, cursor string) (tools.Result, error)

// NewListAgentsTool builds the `ListAgents` tool.
func NewListAgentsTool(list AgentLister) tools.Tool { return &listAgentsTool{list: list} }

type listAgentsTool struct{ list AgentLister }

// Definition is Claude Code 2.1.337's ListAgents, word for word: sxh's
// sessions of one daemon are the "other local Claude sessions on this
// machine", and the cloud and Remote Control clauses name their own
// conditions.
func (t *listAgentsTool) Definition() tools.Definition {
	return tools.Definition{
		Name:        ListAgentsToolName,
		Description: ClaudeCodeDescription(ListAgentsToolName),
		InputSchema: ClaudeCodeSchema(ListAgentsToolName),
		Effects:     []tools.Effect{tools.EffectAgent},
	}
}

// Summary implements the approval summary.
func (t *listAgentsTool) Summary(json.RawMessage) string {
	return "list the agents this session can message"
}

func (t *listAgentsTool) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	if t.list == nil {
		return tools.Result{Output: "messaging is not available in this daemon", IsError: true}, nil
	}
	var a struct {
		Cursor string `json:"cursor"`
	}
	_ = json.Unmarshal(input, &a)
	return t.list(ctx, a.Cursor)
}
