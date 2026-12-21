package application

import (
	"context"
	"strings"
)

// MCPCallMover is implemented by the extensions module: it moves a
// session's running MCP tool call to the background as an MCP task, so
// that a message sent now reaches the model (Claude Code 2.1.351 to
// 2.1.353, live: docs/cc-parity/captures/cc-2.1.353/mcp-send-now). It
// reports false when the call is not running or cannot move (background
// tasks off, a subagent's call, an elicitation waiting for a person).
type MCPCallMover interface {
	MoveMCPCall(ctx context.Context, sessionID, callID string) bool
}

// mcpToolPrefix starts the name of every MCP server tool.
const mcpToolPrefix = "mcp__"

// moveMCPHolder moves the running MCP call callID to the background.
func (s *Services) moveMCPHolder(ctx context.Context, sessionID, callID, tool string) bool {
	if !strings.HasPrefix(tool, mcpToolPrefix) {
		return false
	}
	mover, ok := s.Module(ExtensionsModuleName).(MCPCallMover)
	return ok && mover.MoveMCPCall(ctx, sessionID, callID)
}
