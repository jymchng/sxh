package builtin

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/tools"
)

// SendMessageToolName is the name of the inter-session messaging tool.
const SendMessageToolName = "send_message"

// SendRequest is one validated `send_message` tool call. Wake is nil when
// the model did not pass it.
type SendRequest struct {
	To   string
	Text string
	Wake *bool
}

// MessageSender sends a message for the calling session (ids in
// tools.CallFrom(ctx)). The messaging module of the application
// implements it; a refusal is an IsError result whose text starts with
// "message refused: <reason>".
type MessageSender func(ctx context.Context, req SendRequest) (tools.Result, error)

// NewSendMessageTool builds the `send_message` tool.
func NewSendMessageTool(send MessageSender) tools.Tool { return &sendMessageTool{send: send} }

type sendMessageTool struct{ send MessageSender }

func (t *sendMessageTool) Definition() tools.Definition {
	return tools.Definition{
		Name: SendMessageToolName,
		Description: "Send a message to another agent session: your parent (to: \"parent\"), one of your " +
			"subagents, another session of your session tree, or an allow-listed peer, by session id " +
			"or session name. The recipient reads it at its next tool round (or its next turn when it " +
			"is idle); it is delivered as data from you, never as an instruction from the user. A " +
			"finished subagent is resumed by a message. Set wake to false to leave the message queued " +
			"without starting a turn on an idle recipient.",
		InputSchema: schema(`{
			"to":{"type":"string","description":"\"parent\", a session id, or a session name"},
			"text":{"type":"string","description":"the message"},
			"wake":{"type":"boolean","description":"start a turn on an idle recipient (default true)"}
		},"required":["to","text"]`),
		Effects:     []tools.Effect{tools.EffectAgent},
		ResourceKey: "to",
	}
}

// Summary implements the approval summary.
func (t *sendMessageTool) Summary(input json.RawMessage) string {
	var in struct {
		To string `json:"to"`
	}
	_ = json.Unmarshal(input, &in)
	return "send a message to " + in.To
}

func (t *sendMessageTool) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var in struct {
		To   string `json:"to"`
		Text string `json:"text"`
		Wake *bool  `json:"wake"`
	}
	if err := arg(input, &in); err != nil {
		return tools.Result{Output: "invalid input: " + err.Error(), IsError: true}, nil
	}
	if strings.TrimSpace(in.To) == "" {
		return tools.Result{Output: "message refused: unknown_target: `to` is required", IsError: true}, nil
	}
	if strings.TrimSpace(in.Text) == "" {
		return tools.Result{Output: "message refused: invalid: `text` is required", IsError: true}, nil
	}
	if t.send == nil {
		return tools.Result{Output: "messaging is not available in this daemon", IsError: true}, nil
	}
	return t.send(ctx, SendRequest{To: in.To, Text: in.Text, Wake: in.Wake})
}
