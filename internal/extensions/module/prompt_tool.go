package extmodule

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/tools"
)

// Permission prompt tool (Claude Code's --permission-prompt-tool): a
// session whose config names an MCP tool (permission_prompt_tool,
// "mcp__<server>__<tool>") has each permission prompt answered by that
// tool instead of a person, after the PermissionRequest hooks. The tool
// gets {tool_name, input, tool_use_id} and answers with a text block
// holding {"behavior": "allow"} or {"behavior": "deny", "message": …}.
// A tool that cannot be called or answers anything else denies the
// request with the reason. Feature "permission_prompt_tool".

// PromptToolMissing is the denial note when the named tool is not an
// MCP tool of a connected server: Claude Code's error text, which
// sxh -p prints before it exits with status 1.
const PromptToolMissing = "Error: MCP tool %s (passed via --permission-prompt-tool) not found. Available MCP tools: %s"

// ConfigPermissionPromptTool names the MCP tool.
const ConfigPermissionPromptTool = "permission_prompt_tool"

// PromptToolHost is the permission_prompt_tool value of Claude Code's
// "--permission-prompt-tool stdio": the client that started the session
// (an SDK host behind `sxh -p`) answers the prompts, questions and plan
// approvals itself, so the daemon asks no tool and leaves them pending
// for it; the session is offered AskUserQuestion, EnterPlanMode and
// ExitPlanMode as with a prompt tool (docs/protocol/sdk-control.md).
const PromptToolHost = "stdio"

// promptToolAnswer is the tool's answer.
type promptToolAnswer struct {
	Behavior     string          `json:"behavior"`
	Message      string          `json:"message"`
	UpdatedInput json.RawMessage `json:"updatedInput"`
}

// answerByPromptTool answers a permission prompt with the session's
// permission prompt tool. It reports whether the request was answered.
func (m *Module) answerByPromptTool(ctx context.Context, snap *snapshot, sessionID, approvalID, tool, callID string, input json.RawMessage) bool {
	if approvalID == "" {
		return false
	}
	sess, err := m.app.SessionGet(ctx, sessionID)
	if err != nil {
		return false
	}
	name := m.promptToolOf(ctx, sess.ID, sess.Config)
	if name == "" || name == PromptToolHost {
		return false
	}
	if m.requiresUserInteraction(ctx, sessionID, tool) {
		// A tool marked anthropic/requiresUserInteraction needs a
		// person: the permission prompt tool cannot answer for it
		// (Claude Code), so the prompt stays for the session's clients.
		return false
	}
	approved, note, updated := m.askPromptTool(ctx, snap, name, tool, callID, input)
	_, _, err = m.app.ApprovalDecideWith(context.WithoutCancel(ctx), approvalID, "tool:"+name,
		application.ApprovalDecision{Approved: approved, Note: note, UpdatedInput: updated})
	return err == nil
}

// promptToolOf is the session's permission_prompt_tool, else its
// nearest ancestor's (subagents ask the same tool).
func (m *Module) promptToolOf(ctx context.Context, id string, cfg map[string]string) string {
	if v := cfg[ConfigPermissionPromptTool]; v != "" {
		return v
	}
	sess, err := m.app.SessionGet(ctx, id)
	if err != nil {
		return ""
	}
	id = sess.ParentSessionID
	for depth := 0; id != "" && depth < 16; depth++ {
		parent, err := m.app.SessionGet(ctx, id)
		if err != nil {
			return ""
		}
		if v := parent.Config[ConfigPermissionPromptTool]; v != "" {
			return v
		}
		id = parent.ParentSessionID
	}
	return ""
}

// askPromptTool calls the tool and reads its decision.
// updated is the answer's updatedInput when it is a JSON object (the
// tool then runs with it, as in Claude Code).
func (m *Module) askPromptTool(ctx context.Context, snap *snapshot, name, tool, callID string, input json.RawMessage) (approved bool, note string, updated json.RawMessage) {
	m.connectAll(ctx, snap)
	server, mcpTool := "", ""
	var available []string
	for _, st := range m.pool.States(snap.key) {
		if st.Status != mcp.StatusConnected {
			continue
		}
		for _, t := range st.Tools {
			available = append(available, MCPName(st.Name, t.Name))
			if MCPName(st.Name, t.Name) == name {
				server, mcpTool = st.Name, t.Name
			}
		}
	}
	if server == "" {
		// Claude Code's error, which ends a print-mode run (status 1):
		// the client prints this note and exits (PromptToolMissing).
		list := "none"
		if len(available) > 0 {
			list = strings.Join(available, ", ")
		}
		return false, fmt.Sprintf(PromptToolMissing, name, list), nil
	}
	if len(input) == 0 || !json.Valid(input) {
		input = json.RawMessage(`{}`)
	}
	args, _ := json.Marshal(map[string]any{"tool_name": tool, "input": input, "tool_use_id": callID})
	cctx, cancel := context.WithTimeout(ctx, m.pool.CallTimeout())
	defer cancel()
	res, err := m.pool.CallTool(cctx, snap.key, server, mcpTool, args)
	if err != nil {
		return false, fmt.Sprintf("<tool_use_error>Error calling tool (%s): %v</tool_use_error>", tool, err), nil
	}
	var text []string
	for _, c := range res.Content {
		if c.Type == "text" {
			text = append(text, c.Text)
		}
	}
	if res.IsError {
		// Claude Code reports a failed call as the error of the call
		// it was asked about.
		return false, fmt.Sprintf("<tool_use_error>Error calling tool (%s): %s</tool_use_error>", tool, strings.Join(text, "\n")), nil
	}
	var ans promptToolAnswer
	if len(text) != 1 || len(res.Content) != 1 || json.Unmarshal([]byte(strings.TrimSpace(text[0])), &ans) != nil {
		return false, promptToolInvalid, nil
	}
	switch {
	case ans.Behavior == "allow" && (len(ans.UpdatedInput) == 0 || string(ans.UpdatedInput) == "null" || tools.IsJSONObject(ans.UpdatedInput)):
		note := "approved by " + name
		if ans.Message != "" {
			note = ans.Message
		}
		if tools.IsJSONObject(ans.UpdatedInput) {
			updated = ans.UpdatedInput
		}
		return true, note, updated
	case ans.Behavior == "deny" && ans.Message != "":
		// The model reads the tool's message as it stands.
		return false, ans.Message, nil
	}
	return false, promptToolInvalid, nil
}

// promptToolInvalid is Claude Code's denial for an answer that is not
// {behavior: "allow", updatedInput?} or {behavior: "deny", message}.
const promptToolInvalid = "The permission prompt tool returned an invalid permission result. Expected {behavior: 'allow', updatedInput?: object} or {behavior: 'deny', message: string}. updatedPermissions may hold at most 4096 updates, rules and directories in all."

// validatePromptTool vets a permission_prompt_tool value.
func validatePromptTool(_ context.Context, c application.ConfigCheck) error {
	if c.Value == "" {
		return nil
	}
	// Any name is kept: as in Claude Code, a name that is no MCP tool of
	// a connected server is reported when a prompt is asked
	// (PromptToolMissing), with the tools there are.
	return nil
}
