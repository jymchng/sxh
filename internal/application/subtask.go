package application

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// agent.fork (the TUI's /subtask, Claude Code 2.1.337's sWo): a
// background fork subagent with the session's whole conversation, its
// system prompt, tools, model and effort, given the user's task. Its
// result comes back as the task notification of a background subagent.
// It is the Agent tool's subagent_type "fork" started by the user
// instead of the model: no tool call of the parent, so the fork copies
// the whole visible conversation.

// SubtaskResult is the result of agent.fork.
type SubtaskResult struct {
	// Started is false when the conversation has nothing yet (Claude
	// Code's "Can't start a subtask yet").
	Started bool `json:"started"`
	// Refused is the daemon's refusal (a limit, an unavailable fork).
	Refused        string `json:"refused,omitempty"`
	Name           string `json:"name,omitempty"`
	Description    string `json:"description,omitempty"`
	ChildSessionID string `json:"child_session_id,omitempty"`
	ChildTurnID    string `json:"child_turn_id,omitempty"`
}

var subtaskNameJunk = regexp.MustCompile(`[^a-z0-9-]`)
var subtaskDashes = regexp.MustCompile(`-+`)

// SubtaskName is Claude Code's ne: the first three words, joined with
// dashes, lowercased, letters, digits and dashes only, at most 24
// characters, else "fork".
func SubtaskName(task string) string {
	words := strings.Fields(task)
	if len(words) > 3 {
		words = words[:3]
	}
	n := strings.ToLower(strings.Join(words, "-"))
	n = subtaskNameJunk.ReplaceAllString(n, "")
	n = subtaskDashes.ReplaceAllString(n, "-")
	n = strings.Trim(n, "-")
	if len(n) > 24 {
		n = n[:24]
	}
	if n == "" {
		return "fork"
	}
	return n
}

// SubtaskDescription is Claude Code's K: the task on one line, cut to 49
// characters and "…" when longer than 50.
func SubtaskDescription(task string) string {
	d := strings.Join(strings.Fields(task), " ")
	if utf8.RuneCountInString(d) > 50 {
		r := []rune(d)
		d = string(r[:49]) + "…"
	}
	return d
}

// subtaskTaken lists the names of the session's subagents.
func subtaskTaken(n *agents.Node, out map[string]bool) {
	if n == nil {
		return
	}
	for _, c := range n.Children {
		out[c.Name] = true
		subtaskTaken(c, out)
	}
}

// Subtask starts the fork.
func (s *Services) Subtask(ctx context.Context, sessionID, task string) (SubtaskResult, error) {
	task = strings.TrimSpace(task)
	if task == "" {
		return SubtaskResult{}, fmt.Errorf("%w: task is required", ErrInvalidConfig)
	}
	m, _ := s.Module(AgentsModuleName).(*AgentsModule)
	if m == nil || s.agentForkerFn() == nil {
		return SubtaskResult{}, NewCodedError(codeUnavailable, "unavailable", "forked subagents are not available in this daemon")
	}
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return SubtaskResult{}, err
	}
	items, err := s.ConversationList(ctx, sess.ID, 0, 0)
	if err != nil {
		return SubtaskResult{}, err
	}
	hasUser := false
	for _, it := range items {
		if it.Type == conversation.UserMessage {
			hasUser = true
			break
		}
	}
	if !hasUser {
		return SubtaskResult{}, nil
	}
	// Claude Code's allocateName: a name a subagent of the session
	// already has gets a number.
	name := SubtaskName(task)
	taken := map[string]bool{}
	if tree, err := m.Tree(ctx, sess.ID); err == nil {
		subtaskTaken(tree, taken)
	}
	for i, base := 2, name; taken[name]; i++ {
		name = fmt.Sprintf("%s-%d", base, i)
	}
	desc := SubtaskDescription(task)
	cctx := tools.WithCall(ctx, tools.CallContext{SessionID: sess.ID, Tool: "Agent"})
	res, err := s.RunSubagent(cctx, builtin.TaskRequest{
		Description: desc, Prompt: task, SubagentType: agents.Fork, Background: true, Name: name, UserStarted: true,
	})
	if err != nil {
		return SubtaskResult{}, err
	}
	if res.IsError {
		return SubtaskResult{Refused: res.Output}, nil
	}
	out := SubtaskResult{Started: true, Name: name, Description: desc}
	out.ChildSessionID, _ = res.Data["child_session_id"].(string)
	out.ChildTurnID, _ = res.Data["child_turn_id"].(string)
	return out, nil
}
