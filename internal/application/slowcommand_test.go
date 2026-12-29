package application

import (
	"context"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
)

// The slow-command reminder follows a command that itself ran for 15
// seconds; the wait for the answer to its permission prompt does not
// count (Claude Code 2.1.358, live: parity run bash/prompt.tui, approved
// after 30 seconds, has none).
func TestSlowCommandCountsTheCommandsOwnTime(t *testing.T) {
	call := &agent.ToolCallInfo{TurnInfo: agent.TurnInfo{SessionID: "ses_1", Model: "claude-opus-5-6"}, Name: "Bash"}
	var c slowCommands
	c.afterCall(context.Background(), call, &tools.Result{Duration: 30 * time.Second, Ran: 20 * time.Millisecond})
	if c.take("ses_1") {
		t.Error("a quick command approved after 30 seconds was taken for a slow one")
	}
	c.afterCall(context.Background(), call, &tools.Result{Duration: 16 * time.Second, Ran: 15 * time.Second})
	if !c.take("ses_1") || c.take("ses_1") {
		t.Error("a command that ran for 15 seconds is slow, once")
	}
}
