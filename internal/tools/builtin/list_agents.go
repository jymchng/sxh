package builtin

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/tools"
)

// ListAgentsToolName is the name of the messaging discovery tool.
const ListAgentsToolName = "list_agents"

// AgentLister lists the sessions the calling session (ids in
// tools.CallFrom(ctx)) can message. The agents module implements it.
type AgentLister func(ctx context.Context) (tools.Result, error)

// NewListAgentsTool builds the `list_agents` tool.
func NewListAgentsTool(list AgentLister) tools.Tool { return &listAgentsTool{list: list} }

type listAgentsTool struct{ list AgentLister }

func (t *listAgentsTool) Definition() tools.Definition {
	return tools.Definition{
		Name: ListAgentsToolName,
		Description: "List the agent sessions you can message with send_message: your parent, your " +
			"subagents, the other sessions of your session tree, and every other live session on this " +
			"daemon (relation \"other\", any workspace). Each row leads with the name to use as " +
			"send_message `to` (with \" [ref]\" appended when two sessions share a name), then the " +
			"session id, relation to you, status, workspace, last activity and undelivered messages.",
		InputSchema: schema(`{},"required":[]`),
		Effects:     []tools.Effect{tools.EffectAgent},
	}
}

// Summary implements the approval summary.
func (t *listAgentsTool) Summary(json.RawMessage) string {
	return "list the agents this session can message"
}

func (t *listAgentsTool) Execute(ctx context.Context, _ json.RawMessage) (tools.Result, error) {
	if t.list == nil {
		return tools.Result{Output: "messaging is not available in this daemon", IsError: true}, nil
	}
	return t.list(ctx)
}
