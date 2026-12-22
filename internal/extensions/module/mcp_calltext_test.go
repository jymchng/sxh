package extmodule

import (
	"errors"
	"fmt"
	"io"
	"syscall"
	"testing"

	"github.com/sxh-io/sxh/internal/mcp"
)

// OWN-105: the texts of a call that failed in its connection are Claude
// Code 2.1.354's (captures/cc-2.1.354/mcp-hook-reconnect).
func TestCallResultConnectionTexts(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("%w: exit", mcp.ErrClosed), "Connection closed"},
		{errors.Join(mcp.ErrNotConnected, mcp.ErrBackoff), `MCP server "hk" is not connected`},
		{errors.Join(mcp.ErrClosed, mcp.ErrSessionEnded, mcp.ErrNotRun), `MCP server "hk" session expired`},
		{errors.Join(mcp.ErrClosed, mcp.ErrSessionEnded), `MCP server "hk" connection closed before the tool call was answered. The tool may have run: check whether it did before running it again.`},
		{fmt.Errorf("mcp: send tools/call: %w", syscall.ECONNREFUSED), "ECONNREFUSED: Unable to connect. Is the computer able to access the url?"},
		{fmt.Errorf("mcp: send tools/call: %w", io.EOF), "ECONNRESET: The socket connection was closed unexpectedly. For more information, pass `verbose: true` in the second argument to fetch()"},
		{errors.New("other"), "MCP server hk: other"},
	} {
		if got := callResult("hk", "t", mcp.CallResult{}, c.err); got.Output != c.want || !got.IsError {
			t.Errorf("%v: %q, want %q", c.err, got.Output, c.want)
		}
	}
}
