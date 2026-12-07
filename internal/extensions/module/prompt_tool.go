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

// ConfigPermissionPromptTool names the MCP tool.
const ConfigPermissionPromptTool = "permission_prompt_tool"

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
	if name == "" {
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
	for _, st := range m.pool.States(snap.key) {
		if st.Status != mcp.StatusConnected {
			continue
		}
		for _, t := range st.Tools {
			if MCPName(st.Name, t.Name) == name {
				server, mcpTool = st.Name, t.Name
			}
		}
	}
	if server == "" {
		return false, fmt.Sprintf("denied: the permission prompt tool %s is not available", name), nil
	}
	if len(input) == 0 || !json.Valid(input) {
		input = json.RawMessage(`{}`)
	}
	args, _ := json.Marshal(map[string]any{"tool_name": tool, "input": input, "tool_use_id": callID})
	cctx, cancel := context.WithTimeout(ctx, m.pool.CallTimeout())
	defer cancel()
	res, err := m.pool.CallTool(cctx, snap.key, server, mcpTool, args)
	if err != nil {
		return false, fmt.Sprintf("denied: the permission prompt tool %s failed: %v", name, err), nil
	}
	var text []string
	for _, c := range res.Content {
		if c.Type == "text" {
			text = append(text, c.Text)
		}
	}
	var ans promptToolAnswer
	if err := json.Unmarshal([]byte(strings.TrimSpace(strings.Join(text, ""))), &ans); err != nil || res.IsError {
		return false, fmt.Sprintf("denied: the permission prompt tool %s did not answer with a decision", name), nil
	}
	switch ans.Behavior {
	case "allow":
		note := "approved by " + name
		if ans.Message != "" {
			note = ans.Message
		}
		if tools.IsJSONObject(ans.UpdatedInput) {
			updated = ans.UpdatedInput
		}
		return true, note, updated
	case "deny":
		if ans.Message == "" {
			ans.Message = "denied by " + name
		}
		return false, ans.Message, nil
	}
	return false, fmt.Sprintf("denied: the permission prompt tool %s answered %q (want allow or deny)", name, ans.Behavior), nil
}

// validatePromptTool vets a permission_prompt_tool value.
func validatePromptTool(_ context.Context, c application.ConfigCheck) error {
	if c.Value == "" {
		return nil
	}
	if !strings.HasPrefix(c.Value, MCPToolPrefix) || strings.Count(c.Value, "__") < 2 {
		return application.NewCodedError(-32602, "invalid params", "permission_prompt_tool must name an MCP tool (mcp__<server>__<tool>)")
	}
	return nil
}
