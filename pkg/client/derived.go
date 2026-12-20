package client

// Pushed derived state (PERF-WIRE-15, docs/protocol/derived-state.md).

// FeatureContextChangedEvent is the runtime.capabilities feature of the
// context.changed event (Options.ContextEvents).
const FeatureContextChangedEvent = "context_changed_event"

// EventContextChanged is the type of the pushed context level, and the
// accept name that asks for it.
const EventContextChanged = "context.changed"

// ContextLevel is the payload of context.changed: the level fields of
// session.context, with the values session.context answers when the
// event is sent.
type ContextLevel struct {
	SessionID       string `json:"session_id"`
	Provider        string `json:"provider"`
	Model           string `json:"model"`
	ContextWindow   int64  `json:"context_window"`
	EffectiveWindow int64  `json:"effective_window"`
	Threshold       int64  `json:"threshold"`
	AutoCompact     bool   `json:"auto_compact"`
	Enforced        bool   `json:"enforced"`
	CompactDisabled bool   `json:"compact_disabled,omitempty"`
	Level           string `json:"level"`
	PercentLeft     int    `json:"percent_left"`
	WarnAt          int64  `json:"warn_at"`
	BlockingLimit   int64  `json:"blocking_limit"`
	ContextTokens   int64  `json:"context_tokens"`
	LastInputTokens *int64 `json:"last_input_tokens,omitempty"`
}

// subscribeAccept is the events.subscribe accept list of the client's
// options (nil: none).
func (c *Client) subscribeAccept() []string {
	var out []string
	if c.opts.CompactDeltas {
		out = append(out, AcceptCompactDelta...)
	}
	if c.opts.ContextEvents {
		out = append(out, EventContextChanged)
	}
	if c.opts.ModelRequestingEvents {
		out = append(out, "model.requesting")
	}
	return out
}
