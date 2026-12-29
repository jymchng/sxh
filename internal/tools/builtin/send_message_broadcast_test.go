package builtin

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// HEAD-45: SendMessage refuses a broadcast with Claude Code 2.1.358's
// text, before anything is sent (live, probe sm of round 7).
func TestSendMessageBroadcastRefused(t *testing.T) {
	sent := false
	tool := NewSendMessageTool(func(context.Context, SendRequest) (tools.Result, error) {
		sent = true
		return tools.Result{}, nil
	})
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"to":"*","message":"all"}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := "<tool_use_error>broadcast (to: \"*\") is no longer supported \u2014 send a message per recipient</tool_use_error>"; res.Output != want || !res.IsError || sent {
		t.Errorf("got %q (error %v, sent %v), want %q", res.Output, res.IsError, sent, want)
	}
}
