package client

import "context"

// SendNowResult is the turn.send_now result.
type SendNowResult struct {
	SessionID string   `json:"session_id"`
	TurnID    string   `json:"turn_id,omitempty"`
	Outcome   string   `json:"outcome"` // delivering | interrupted | nothing_to_send
	Queued    []string `json:"queued_turn_ids,omitempty"`
}

// TurnSendNow sends the session's queued prompts to its running turn now
// (Ctrl+X Ctrl+S): running shells and foreground subagents move to the
// background so the tool round ends at once, or else the turn is
// interrupted and the queue runs next. interrupt=true interrupts at once
// (controller). See docs/protocol/turns.md "Send now".
func (c *Client) TurnSendNow(ctx context.Context, sessionID string, interrupt bool) (*SendNowResult, error) {
	var out SendNowResult
	p := map[string]any{"session_id": sessionID}
	if interrupt {
		p["interrupt"] = true
	}
	if err := c.Do(ctx, "turn.send_now", p, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SendNowOptions are the options of TurnSendNowWith.
type SendNowOptions struct {
	Interrupt bool
	// Held: the caller holds slash commands queued behind the turn
	// (feature send_now_held); the turn is pushed to its end so they run.
	Held bool
}

// TurnSendNowWith is TurnSendNow with every option.
func (c *Client) TurnSendNowWith(ctx context.Context, sessionID string, o SendNowOptions) (*SendNowResult, error) {
	var out SendNowResult
	p := map[string]any{"session_id": sessionID}
	if o.Interrupt {
		p["interrupt"] = true
	}
	if o.Held {
		p["held"] = true
	}
	if err := c.Do(ctx, "turn.send_now", p, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
