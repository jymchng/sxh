package application

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// A prompt a hook kept from the model, as Claude Code 2.1.354 ends it
// (probes captures/cc-2.1.354/print/prompt-hook.txt): it is no error and
// no interruption. The user reads the hook's text; a prompt a hook
// "stopped" (continue: false, a prompt hook's ok: false) stays in the
// conversation with that text after it, a "blocked" one does not.

// MetaPromptHook is the metadata key of a turn a hook ended before the
// model saw it: "stopped" or "blocked" (feature turn_prompt_hook).
const MetaPromptHook = "prompt_hook"

// The kinds of a PromptHook.
const (
	PromptHookStopped = "stopped"
	PromptHookBlocked = "blocked"
)

// SystemKindPromptHook is the kind of the system item with the hook's
// text; its prompt_hook is a PromptHook.
const SystemKindPromptHook = "prompt_hook"

// PromptHook is what a hook did with a prompt. The offsets are those of
// Claude Code's prompt_hook_notice: UTF-16 positions in the text where
// the hook's reason starts and ends and where the original prompt
// starts (0: not there).
type PromptHook struct {
	Kind      string `json:"kind"`
	Event     string `json:"event,omitempty"`
	Reason    string `json:"reason,omitempty"`
	ReasonAt  int    `json:"reason_at"`
	ReasonEnd int    `json:"reason_end,omitempty"`
	PromptAt  int    `json:"prompt_at,omitempty"`
	// Kept: the prompt stays in the conversation.
	Kept bool `json:"kept"`
}

// leavePromptHook writes what a hook that ended tr before the model saw
// it leaves in the conversation: the prompt itself with the hook's text
// for the model when it was stopped (user is its item, nil for a
// command's or a queued prompt), and the notice the user reads.
func (a *sessionActor) leavePromptHook(ctx context.Context, tr *turn.Turn, dec TurnStartDecision, user *conversation.Item) error {
	if dec.Hook == nil {
		return nil
	}
	h := *dec.Hook
	h.Kept = h.Kind == PromptHookStopped && user != nil
	var items []*conversation.Item
	if h.Kept {
		note, err := conversation.NewContext(tr.SessionID, tr.ID,
			"<system-reminder>\nThe text below is the output of a hook, not a message from the user.\n"+dec.Reason+"\n</system-reminder>\n", agent.ContextSourcePromptHook)
		if err != nil {
			return err
		}
		items = append(items, user, note)
	}
	raw, err := json.Marshal(map[string]any{"text": dec.Reason, "level": "glyph_notice", "kind": SystemKindPromptHook, "prompt_hook": h})
	if err != nil {
		return err
	}
	notice, err := conversation.New(tr.SessionID, tr.ID, conversation.System, raw)
	if err != nil {
		return err
	}
	items = append(items, notice)
	_, err = a.svc.events.Commit(ctx, tr.SessionID, func(tx *sqlTx) error {
		for _, it := range items {
			if err := a.svc.repos.Items.AppendTx(ctx, tx, it); err != nil {
				return err
			}
		}
		return nil
	}, func() (evs []Event) {
		for _, it := range items {
			evs = append(evs, evm(event.MessageCreated, map[string]any{"item_id": it.ID, "turn_id": tr.ID, "type": string(it.Type)}))
		}
		return evs
	}()...)
	return err
}

// hookKind is the kind of the hook that blocked the turn ("" for none).
func (d TurnStartDecision) hookKind() string {
	if d.Hook == nil {
		return ""
	}
	return d.Hook.Kind
}
