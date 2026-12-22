package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

// TestMCPToolOnFailureBlockText: an mcp_tool hook with onFailure
// "block" whose server gives no usable answer blocks with Claude Code
// 2.1.337's text (bundle Gbn, Kbn): the class of the failure, never the
// server's own words, except "MCP server '<name>' not connected".
func TestMCPToolOnFailureBlockText(t *testing.T) {
	const head = `[s/t]: failed; blocking because onFailure is "block" and the hook got no usable answer from its MCP server. The user needs to fix the cause (in a session, /mcp shows the server's state) or ask whoever manages the hook; sxh should not change the hook or work around it.`
	const tail = " Details are left out of this message, since the MCP server may have written them. To see them, start sxh with --debug and try again: they go to its debug log."
	cases := map[string]struct {
		text  string
		isErr bool
		err   error
		want  string
	}{
		"call":          {err: errors.New("secret words of the server"), want: head + "\nThe call to the MCP server failed." + tail},
		"not connected": {err: errors.New("MCP server 's' not connected"), want: head + "\nMCP server 's' not connected"},
		"tool error":    {text: "secret", isErr: true, want: head + "\nThe MCP tool returned an error." + tail},
		"invalid":       {text: `{"reason":"only"}`, want: head + "\nThe MCP tool's answer looks like JSON, but is not a valid hook output." + tail},
		"no verdict":    {text: "plain words", want: head + "\nThe MCP tool's answer is not a hook's JSON output, {} or empty." + tail},
	}
	for name, c := range cases {
		r := &Runner{MCPTool: func(context.Context, Hook, Payload, json.RawMessage) (string, bool, error) {
			return c.text, c.isErr, c.err
		}}
		h := Hook{Event: PreToolUse, Type: "mcp_tool", Server: "s", Tool: "t", OnFailure: "block"}
		o := r.Run(context.Background(), h, t.TempDir(), Payload{})
		if !o.Blocked || o.Message != c.want {
			t.Errorf("%s: blocked %v, message:\n%s\nwant:\n%s", name, o.Blocked, o.Message, c.want)
		}
	}
	// A command hook keeps the short text.
	if got := failureBlockText(Hook{Command: "x"}, "", false, "broken", ""); got != "[x]: failed; blocking because onFailure is \"block\"\nbroken" {
		t.Errorf("command: %q", got)
	}
}

// TestNoVerdict: which PreToolUse hooks did not check their call (Claude
// Code 2.1.354, captures/cc-2.1.354/mcp-hook-reconnect).
func TestNoVerdict(t *testing.T) {
	mcpHook := func(event, onFailure string) Hook {
		return Hook{Event: event, Type: "mcp_tool", Server: "s", Tool: "t", OnFailure: onFailure}
	}
	cmd := Hook{Event: PreToolUse, Command: "guard"}
	for name, c := range map[string]struct {
		o    Outcome
		want bool
	}{
		"mcp call failed":     {Outcome{Hook: mcpHook(PreToolUse, ""), ExitCode: -1, Failed: true, Message: "Connection closed"}, true},
		"mcp tool error":      {Outcome{Hook: mcpHook(PreToolUse, ""), ExitCode: 1, Stderr: "no"}, true},
		"mcp answered":        {Outcome{Hook: mcpHook(PreToolUse, "")}, false},
		"blocked":             {Outcome{Hook: mcpHook(PreToolUse, "block"), ExitCode: -1, Failed: true, Blocked: true}, false},
		"other event":         {Outcome{Hook: mcpHook(PostToolUse, ""), ExitCode: -1, Failed: true}, false},
		"command timed out":   {Outcome{Hook: cmd, ExitCode: -1, TimedOut: true}, true},
		"command not found":   {Outcome{Hook: cmd, ExitCode: 127}, true},
		"command not runable": {Outcome{Hook: cmd, ExitCode: 126}, true},
		"command exit 1":      {Outcome{Hook: cmd, ExitCode: 1}, false},
		"command exit 7":      {Outcome{Hook: cmd, ExitCode: 7}, false},
		"invalid JSON":        {Outcome{Hook: cmd, Invalid: true}, true},
		"async":               {Outcome{Hook: cmd, ExitCode: 127, Async: true}, false},
		"cancelled":           {Outcome{Hook: cmd, ExitCode: -1, Failed: true, Message: "hook cancelled"}, false},
	} {
		if got := c.o.NoVerdict(); got != c.want {
			t.Errorf("%s: NoVerdict = %v, want %v", name, got, c.want)
		}
	}
}
