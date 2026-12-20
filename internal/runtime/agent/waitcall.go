package agent

import (
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/providers"
)

// waitCall reports a call that only waits: a Bash call whose whole
// command is one `sleep`, or an MCP tool whose own name is
// `browser_wait_for` (Playwright's). Claude Code 2.1.353 (D353-30) runs
// such a call beside the concurrency-safe calls before it, as before,
// but the calls placed after it start only when it has ended: the model
// put them after the wait on purpose. 2.1.352 ran them at once.
//
// Live 2.1.353 (docs/cc-parity/captures/cc-2.1.353/wait-calls): after
// `sleep 1` the next read-only call waits, and the sleep itself answers
// before a slower call placed before it; `sleep 1 && date`, `date; sleep
// 1` and `date | cat; sleep 2` hold nothing back; an MCP server's
// `browser_wait_for` (readOnlyHint) starts in the same millisecond as
// the read-only call before it and holds the one after it, where a tool
// named `wait` on the same server does not.
func waitCall(use providers.ToolUseBlock) bool {
	if strings.HasPrefix(use.Name, "mcp__") {
		return strings.HasSuffix(use.Name, "__"+mcpWaitTool)
	}
	if use.Name != "Bash" {
		return false
	}
	var a struct {
		Command string `json:"command"`
	}
	if json.Unmarshal(use.Input, &a) != nil {
		return false
	}
	cmd := strings.TrimSpace(a.Command)
	if strings.ContainsAny(cmd, ";|&\n`$()<>") {
		return false // more than the one command
	}
	f := strings.Fields(cmd)
	return len(f) > 0 && f[0] == "sleep"
}

// mcpWaitTool is the MCP tool name that waits.
const mcpWaitTool = "browser_wait_for"
