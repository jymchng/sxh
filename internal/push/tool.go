package push

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/ccdefs"
)

// ToolName is Claude Code's name of the tool.
const ToolName = "PushNotification"

// The tool's model-facing results: Claude Code 2.1.337's texts
// (mapToolResultToToolResultBlockParam), with "Remote Control" (Claude
// Code's only transport) replaced by sxh's channels.
const (
	ResultConfigOff   = "Push not sent — mobile push is disabled in /config."
	ResultUserPresent = "Not sent — this terminal is active, so your output here already reaches the user; a separate notification would be redundant."
	ResultNoTransport = "Mobile push not sent (no ntfy or webhook channel in the pushNotifications setting)."
	ResultRequested   = "Mobile push requested."
	// LocalPrefix leads a result when the attached terminal showed the
	// notification; the TUI raises its desktop notification on it.
	LocalPrefix = "Terminal notification sent. "
)

// Disabled reasons (Claude Code's disabledReason).
const (
	ReasonConfigOff   = "config_off"
	ReasonUserPresent = "user_present"
	ReasonNoTransport = "no_transport"
)

// PresenceWindow is how recent a keypress keeps the user "present" when
// the terminal does not report focus (Claude Code's 60 s).
const PresenceWindow = 60 * time.Second

// Presence is what the attached terminal reports about the user.
type Presence struct {
	// Interactive: a terminal client is attached to the session (Claude
	// Code's interactive session: the notification shows there).
	Interactive bool
	// FocusKnown and Focused: the terminal reports focus.
	FocusKnown, Focused bool
	// LastInteraction is the last keypress the terminal reported.
	LastInteraction time.Time
}

// Present is Claude Code's presence check: the terminal's focus when it
// is known, else a keypress within PresenceWindow.
func (p Presence) Present(now time.Time) bool {
	if p.FocusKnown {
		return p.Focused
	}
	return !p.LastInteraction.IsZero() && now.Sub(p.LastInteraction) < PresenceWindow
}

// Tool is Claude Code's PushNotification. The daemon offers it when the
// pushNotifications setting is present (Claude Code's
// tengu_kairos_push_notifications gate).
type Tool struct {
	// Settings returns the session's channels and its
	// agentPushNotifEnabled ("Push when Claude decides").
	Settings func(ctx context.Context) (cfg *Config, agentPush bool)
	// Presence returns what the attached terminal reports.
	Presence func() Presence
	// Send delivers a message to the channels.
	Send func(ctx context.Context, cfg *Config, msg Message) error
	// SessionID, SessionName and Workspace label the message.
	SessionID, SessionName, Workspace string
	// Scheduled: the turn is a scheduled task's run (the description's
	// routine_summary paragraph).
	Scheduled bool
	// Getenv reads CLAUDE_CODE_DISABLE_NOTIFICATION_PRESENCE_CHECK.
	Getenv func(string) string
	// Now is the clock (tests).
	Now func() time.Time
}

// Description is the tool's model-facing description.
func Description(scheduled bool) string {
	d := ccdefs.Description(ToolName,
		"If Remote Control is connected, it also pushes to their phone.",
		"If an ntfy or webhook channel is configured, it also pushes to their phone.")
	if scheduled {
		d += "\n\nThis is a scheduled task run — the notification is how the run reaches its owner. Wrap the message in <routine_summary> tags: the first sentence becomes the phone banner, the full text becomes the email body."
	}
	return d
}

// Definition implements tools.Tool.
func (t *Tool) Definition() tools.Definition {
	return tools.Definition{
		Name:        ToolName,
		Description: Description(t.Scheduled),
		InputSchema: ccdefs.Schema(ToolName),
		Effects:     []tools.Effect{tools.EffectRead},
		ResourceKey: "message",
	}
}

// Outcome is the structured result (Claude Code's output schema).
type Outcome struct {
	Message        string `json:"message"`
	PushSent       bool   `json:"pushSent"`
	LocalSent      bool   `json:"localSent"`
	DisabledReason string `json:"disabledReason,omitempty"`
	SentAt         string `json:"sentAt"`
	// PushError is sxh's: why a channel refused the message.
	PushError string `json:"pushError,omitempty"`
}

// Text is the model-facing text of an outcome.
func (o Outcome) Text() string {
	local := ""
	if o.LocalSent {
		local = LocalPrefix
	}
	switch o.DisabledReason {
	case ReasonConfigOff:
		return ResultConfigOff
	case ReasonUserPresent:
		return ResultUserPresent
	case ReasonNoTransport:
		return local + ResultNoTransport
	}
	if o.PushError != "" {
		return local + "Mobile push not sent (" + o.PushError + ")."
	}
	return local + ResultRequested
}

// Execute implements tools.Tool, as Claude Code's call().
func (t *Tool) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var in struct {
		Message string `json:"message"`
		Status  string `json:"status"`
	}
	if err := json.Unmarshal(input, &in); err != nil || strings.TrimSpace(in.Message) == "" {
		return tools.Result{Output: "message is required", IsError: true}, nil
	}
	now := time.Now
	if t.Now != nil {
		now = t.Now
	}
	o := Outcome{Message: in.Message, SentAt: now().UTC().Format(time.RFC3339Nano)}
	var cfg *Config
	agentPush := false
	if t.Settings != nil {
		cfg, agentPush = t.Settings(ctx)
	}
	transport := cfg.HasTransport()
	var p Presence
	if t.Presence != nil {
		p = t.Presence()
	}
	switch {
	case transport && !agentPush:
		o.DisabledReason = ReasonConfigOff
	case p.Interactive && t.getenv("CLAUDE_CODE_DISABLE_NOTIFICATION_PRESENCE_CHECK") == "" && p.Present(now()):
		o.DisabledReason = ReasonUserPresent
	default:
		o.LocalSent = p.Interactive
		if !transport {
			o.DisabledReason = ReasonNoTransport
			break
		}
		o.PushSent = true
		if t.Send != nil {
			err := t.Send(ctx, cfg, Message{
				Title: "sxh", Message: in.Message, Kind: KindPush,
				SessionID: t.SessionID, SessionName: t.SessionName, Workspace: t.Workspace,
			})
			if err != nil {
				o.PushSent, o.PushError = false, err.Error()
			}
		}
	}
	data := map[string]any{}
	raw, _ := json.Marshal(o)
	_ = json.Unmarshal(raw, &data)
	return tools.Result{Output: o.Text(), Data: data}, nil
}

func (t *Tool) getenv(k string) string {
	if t.Getenv == nil {
		return ""
	}
	return t.Getenv(k)
}
