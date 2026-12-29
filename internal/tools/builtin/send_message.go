package builtin

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/tools"
)

// SendMessageToolName is the name of the inter-session messaging tool.
const SendMessageToolName = "SendMessage"

// SendRequest is one validated `SendMessage` tool call. Wake is nil when
// the model did not pass it.
type SendRequest struct {
	To             string
	Text           string
	Wake           *bool
	Summary        string
	Kind           string
	InReplyTo      string
	NotifyWhenIdle bool
	// Structured is a `message` given as a JSON object (agent teams'
	// protocol messages: shutdown_request, shutdown_response,
	// plan_approval_response); Text then holds its JSON text.
	Structured json.RawMessage
}

// MessageSender sends a message for the calling session (ids in
// tools.CallFrom(ctx)). The messaging module of the application
// implements it; a refusal is an IsError result whose text starts with
// "message refused: <reason>".
type MessageSender func(ctx context.Context, req SendRequest) (tools.Result, error)

// NewSendMessageTool builds the `SendMessage` tool.
func NewSendMessageTool(send MessageSender) tools.Tool { return &sendMessageTool{send: send} }

type sendMessageTool struct{ send MessageSender }

// sendMessageEdits adapt Claude Code 2.1.337's SendMessage text to
// sxh's messaging: sessions of one daemon (no cloud, Remote Control or
// Claude Desktop sessions), the <agent_message> wrapper and its idle
// notices. The "Teammate by name" row and the "a teammate name" of `to`
// stay: Claude Code shows them with or without agent teams (bundle: the
// description's table and both texts of the `to` parameter name
// teammates whatever CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS says; only the
// inbox exception and "## Protocol responses (legacy)" need teams).
var sendMessageEdits = []string{
	"subagent, another local Claude session |", "subagent, another session on this daemon |",
	"(format `a...-...`)", "(format `ses_...`)",
	"(on this machine, on another machine, or in the cloud)", "(on this daemon)",
	"A successful send means the message reached that session, not that its Claude read it: a session running in a different permission mode than yours holds cross-session messages for its user's approval (and may let them expire), and a session can refuse them outright — for a session on this machine a `[Cross-session delivery notice]` tells you when that happens (the tool result says when this session has no inbox for one to reach); for a Remote Control, cloud or Claude Desktop session nothing reports back unless the tool result says that a notice follows, so never treat silence as agreement.",
	"A successful send means the message reached that session, not that its agent read it.",
	"Your message arrives wrapped as `<cross-session-message from=\"...\">`. **To reply to an incoming message, copy its `from` attribute as your `to`.** Only a message that has no `from` at all is answered the way its own reply instructions say; with none you can follow, answer your user, and do not send to its `from-session`.",
	"Your message arrives wrapped as `<agent_message from_session=\"...\">`. **To reply to an incoming message, copy its `from_session` attribute as your `to`.**",
	"(An id or claude.ai/code link already in their message is the one exception: use the id as `to`.) Cross-session messages travel between SESSIONS: if you are a subagent, your send goes out under your parent session's address, and any reply is delivered to the parent session's conversation, not to you.",
	"(An id already in their message is the one exception: use it as `to`.)",
	"(idle or busy, on this machine, over Remote Control or headless)", "(idle or busy)",
	"exactly one `[Cross-session idle notice]` arrives when it next goes idle (or exits) — shown to you, or only to your user when this session holds peer messages for approval (the tool result says which); if it never signals within the subscription's lifetime (it may still be busy, may refuse inbound requests, or may have ended abruptly) the notice says the subscription expired instead. Omit `message` for a pure subscription that costs that session nothing; include one to deliver it now AND subscribe.",
	"exactly one idle notice arrives when it next goes idle. Omit `message` for a pure subscription that costs that session nothing; include one to deliver it now AND subscribe.",
}

var sendMessageSchemaEdits = []string{}

func (t *sendMessageTool) Definition() tools.Definition {
	return tools.Definition{
		Name:        SendMessageToolName,
		Description: ClaudeCodeDescription(SendMessageToolName, sendMessageEdits...),
		InputSchema: ClaudeCodeSchema(SendMessageToolName, sendMessageSchemaEdits...),
		Effects:     []tools.Effect{tools.EffectAgent},
		ResourceKey: "to",
	}
}

// WaitsForUser opts out of the executor timeout (tools.UserWaiter): in a
// session without background tasks a call waits for the agent it resumed.
func (t *sendMessageTool) WaitsForUser() bool { return true }

// Summary implements the approval summary.
func (t *sendMessageTool) Summary(input json.RawMessage) string {
	var in struct {
		To string `json:"to"`
	}
	_ = json.Unmarshal(input, &in)
	return "send a message to " + in.To
}

// OwnInputCheck: the schema check skips an object `message` (agent
// teams' protocol messages; the sender checks them).
func (t *sendMessageTool) OwnInputCheck() {}

func (t *sendMessageTool) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	checked := input
	var fields map[string]json.RawMessage
	if json.Unmarshal(input, &fields) == nil && strings.HasPrefix(strings.TrimSpace(string(fields["message"])), "{") {
		fields["message"] = json.RawMessage(`""`)
		checked, _ = json.Marshal(fields)
	}
	if _, has := fields["message"]; fields != nil && !has && string(fields["notify_when_idle"]) == "true" {
		// A pure subscription has no message (Claude Code 2.1.358, live:
		// the call is accepted though the schema requires one).
		fields["message"] = json.RawMessage(`""`)
		checked, _ = json.Marshal(fields)
	}
	if refusal := tools.CheckInput(SendMessageToolName, t.Definition().InputSchema, checked); refusal != "" {
		return tools.Result{Output: refusal, IsError: true, NotRun: true}, nil
	}
	var in struct {
		To             string          `json:"to"`
		Text           string          `json:"text"`
		Message        json.RawMessage `json:"message"`
		Wake           *bool           `json:"wake"`
		Summary        string          `json:"summary"`
		Kind           string          `json:"kind"`
		InReplyTo      string          `json:"in_reply_to"`
		NotifyWhenIdle bool            `json:"notify_when_idle"`
	}
	if err := arg(input, &in); err != nil {
		return tools.Result{Output: "invalid input: " + err.Error(), IsError: true}, nil
	}
	if strings.TrimSpace(in.To) == "" {
		return tools.Result{Output: tools.ToolUseError("to must not be empty"), IsError: true}, nil
	}
	if strings.TrimSpace(in.To) == "*" {
		// Claude Code 2.1.358 (live, probe sm of round 7).
		return tools.Result{Output: tools.ToolUseError(`broadcast (to: "*") is no longer supported — send a message per recipient`), IsError: true}, nil
	}
	var structured json.RawMessage
	if m := strings.TrimSpace(string(in.Message)); strings.HasPrefix(m, "{") {
		structured = json.RawMessage(m)
		if in.Text == "" {
			in.Text = m
		}
	} else if in.Text == "" && len(in.Message) > 0 {
		var s string
		if err := json.Unmarshal(in.Message, &s); err != nil {
			return tools.Result{Output: "invalid input: message must be a string or an object", IsError: true}, nil
		}
		in.Text = s
	}
	if strings.TrimSpace(in.Text) == "" && !(in.NotifyWhenIdle && len(in.Message) == 0) {
		return tools.Result{Output: tools.ToolUseError("message must not be empty"), IsError: true}, nil
	}
	if t.send == nil {
		return tools.Result{Output: "messaging is not available in this daemon", IsError: true}, nil
	}
	return t.send(ctx, SendRequest{To: in.To, Text: in.Text, Wake: in.Wake, Summary: in.Summary, Kind: in.Kind,
		InReplyTo: in.InReplyTo, NotifyWhenIdle: in.NotifyWhenIdle, Structured: structured})
}
