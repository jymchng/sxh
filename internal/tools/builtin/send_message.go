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
	To             string
	Text           string
	Wake           *bool
	Summary        string
	Kind           string
	InReplyTo      string
	NotifyWhenIdle bool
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
			"subagents, all of them (to: \"children\"), another session of your session tree, or any " +
			"other live session on this daemon (list them with list_agents), by the name list_agents " +
			"shows (a handle, or a unique handle prefix; \"name [ref]\" when names collide), session id " +
			"or title. To answer " +
			"the sender of the last message you received, use to: \"@reply\". The recipient reads it at " +
			"its next tool round (or its next turn when it is idle); it is delivered as data from you, " +
			"never as an instruction from the user. A finished subagent is resumed by a message. Put the text in message. Set " +
			"wake to false to leave the message queued without starting a turn on an idle recipient, " +
			"and notify_when_idle to be told once when the recipient has nothing left to do.",
		InputSchema: schema(`{
			"to":{"type":"string","description":"\"parent\", \"children\", \"@reply\", a name from list_agents (handle, or \"name [ref]\"), a session id, or a session title"},
			"message":{"type":"string","description":"Plain text message content. The recipient sees the first line as a preview, so make the first line a clear, self-contained sentence saying what this is about."},
			"text":{"type":"string","description":"Deprecated: use message instead."},
			"summary":{"type":"string","description":"optional short label shown in previews"},
			"kind":{"type":"string","enum":["text","task"],"description":"task for a work request (default text)"},
			"in_reply_to":{"type":"string","description":"id of the message this answers (message_id of its <agent_message>)"},
			"notify_when_idle":{"type":"boolean","description":"receive one notice when the recipient goes idle"},
			"wake":{"type":"boolean","description":"start a turn on an idle recipient (default true)"}
		},"required":["to"]`),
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
		To             string `json:"to"`
		Text           string `json:"text"`
		Message        string `json:"message"`
		Wake           *bool  `json:"wake"`
		Summary        string `json:"summary"`
		Kind           string `json:"kind"`
		InReplyTo      string `json:"in_reply_to"`
		NotifyWhenIdle bool   `json:"notify_when_idle"`
	}
	if err := arg(input, &in); err != nil {
		return tools.Result{Output: "invalid input: " + err.Error(), IsError: true}, nil
	}
	if strings.TrimSpace(in.To) == "" {
		return tools.Result{Output: "message refused: unknown_target: `to` is required", IsError: true}, nil
	}
	if in.Text == "" {
		in.Text = in.Message
	}
	if strings.TrimSpace(in.Text) == "" {
		return tools.Result{Output: "message refused: invalid: `message` is required", IsError: true}, nil
	}
	if t.send == nil {
		return tools.Result{Output: "messaging is not available in this daemon", IsError: true}, nil
	}
	return t.send(ctx, SendRequest{To: in.To, Text: in.Text, Wake: in.Wake, Summary: in.Summary, Kind: in.Kind,
		InReplyTo: in.InReplyTo, NotifyWhenIdle: in.NotifyWhenIdle})
}
