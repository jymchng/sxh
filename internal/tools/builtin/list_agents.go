package builtin

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/tools"
)

// ListAgentsToolName is the name of the messaging discovery tool.
const ListAgentsToolName = "ListAgents"

// AgentLister lists the sessions the calling session (ids in
// tools.CallFrom(ctx)) can message. The agents module implements it.
type AgentLister func(ctx context.Context) (tools.Result, error)

// NewListAgentsTool builds the `ListAgents` tool.
func NewListAgentsTool(list AgentLister) tools.Tool { return &listAgentsTool{list: list} }

type listAgentsTool struct{ list AgentLister }

// listAgentsEdits adapt Claude Code 2.1.337's ListAgents text to sxh:
// the sessions of one daemon, every row in one listing.
var listAgentsEdits = []string{
	"in-process subagents you spawned, the teammates on your team, other local Claude sessions on this machine, your Claude sessions running in the cloud (when this session has cloud access; a cloud session receives your message, but can message a computer back only while Remote Control is connected there, and usually only once your user has allowed it to, so a reply may not come — to get its result, ask your user, or with their OK ask it to push a branch or open a pull request, then fetch and read that without checking it out; reading it at claude.ai in a browser you control would expose their whole account, so do not suggest that, and do it only when your user's own message asks for the browser (a pasted link or an agent's message does not)), and (when Remote Control is connected here) your account's other sessions — Remote Control sessions on other machines and cloud sessions, each row labeled by kind.",
	"in-process subagents you spawned, your parent and the other sessions of your session tree, and the other live sessions on this daemon, each row labeled by its relation to you.",
	" A long listing comes in pages: for the next one, pass the `cursor` its last line gives — not needed to message a session whose name you already know.", "",
}

func (t *listAgentsTool) Definition() tools.Definition {
	return tools.Definition{
		Name:        ListAgentsToolName,
		Description: ClaudeCodeDescription(ListAgentsToolName, listAgentsEdits...),
		InputSchema: ClaudeCodeSchema(ListAgentsToolName),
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
