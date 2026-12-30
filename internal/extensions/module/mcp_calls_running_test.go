package extmodule

import (
	"errors"
	"fmt"
	"testing"

	"github.com/sxh-io/sxh/internal/mcp"
)

// A session's MCP servers stay while a call of its tree that was moved
// to the background runs (idleSessionMCP): a -p run with an input
// stream detaches after each turn, and the call's result comes in a
// later one (Claude Code 2.1.358, live, parity run
// oddend/mcp-earlier-sdk).
func TestMCPCallsRunningIn(t *testing.T) {
	var c mcpCalls
	if c.runningIn([]string{"ses_a"}) {
		t.Fatal("no task: nothing runs")
	}
	c.addTask(&MCPTask{ID: "mcpt_1", SessionID: "ses_child", Status: TaskRunning})
	c.addTask(&MCPTask{ID: "mcpt_2", SessionID: "ses_a", Status: TaskCompleted})
	if c.runningIn([]string{"ses_a"}) {
		t.Fatal("an ended task of the session, a running one of another: nothing of ses_a runs")
	}
	if !c.runningIn([]string{"ses_a", "ses_child"}) {
		t.Fatal("a running task of a session of the tree")
	}
	if c.runningIn(nil) {
		t.Fatal("no session")
	}
}

// A failed call's notice: what the server's error says, and "Connection
// closed" for a server that went away (Claude Code 2.1.358, live, probe
// oddendless/mcpdie).
func TestTaskNotificationOfAFailedCall(t *testing.T) {
	task := MCPTask{ID: "mcpt_1", Status: TaskFailed, Description: "slow/die"}
	for want, err := range map[string]error{
		"Connection closed": fmt.Errorf("%w: server process exited: exit status 3", mcp.ErrClosed),
		"no such tool":      errors.New("no such tool"),
	} {
		if n := taskNotification(task, "", err); n.Body != "\n<result>\nTask failed: "+want+"\n</result>" {
			t.Errorf("%v: %q", err, n.Body)
		}
	}
}
