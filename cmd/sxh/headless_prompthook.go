package main

import (
	"encoding/json"
	"fmt"
	"unicode/utf16"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/pkg/client"
)

// A prompt a hook kept from the model ends a print run as Claude Code
// 2.1.354 ends it (probes captures/cc-2.1.354/print/prompt-hook.txt):
// success, exit 0, the hook's text as the result, no turn counted.

// kindPromptHook is the kind of the item with the hook's text
// (docs/protocol/turns.md).
const kindPromptHook = "prompt_hook"

// promptHook is the item's prompt_hook.
type promptHook struct {
	Kind      string `json:"kind"`
	Event     string `json:"event"`
	Reason    string `json:"reason"`
	ReasonAt  int    `json:"reason_at"`
	ReasonEnd int    `json:"reason_end"`
	PromptAt  int    `json:"prompt_at"`
	Kept      bool   `json:"kept"`
}

// promptHookOf is what a hook did with the turn's prompt and its text;
// nil when no hook ended the turn.
func promptHookOf(s *state.Session, turnID string) (*promptHook, string) {
	t := s.Turn(turnID)
	if t == nil || t.Metadata["prompt_hook"] == "" {
		return nil, ""
	}
	for _, it := range s.Items() {
		if it.TurnID != turnID || it.Type != state.ItemSystem {
			continue
		}
		var c struct {
			Text string      `json:"text"`
			Hook *promptHook `json:"prompt_hook"`
		}
		if json.Unmarshal(it.Content, &c) == nil && c.Hook != nil {
			return c.Hook, c.Text
		}
	}
	return &promptHook{Kind: t.Metadata["prompt_hook"]}, t.Error
}

// message is the system/informational line of the hook's text.
func (h promptHook) message(text string) map[string]any {
	outcome := map[string]any{"kind": h.Kind + "_by_hook", "prompt_kept": h.Kept}
	if h.Reason != "" {
		outcome["reason"] = h.Reason
	}
	notice := map[string]any{"kind": h.Kind, "reason_at": h.ReasonAt, "content_length": len(utf16.Encode([]rune(text)))}
	if h.Event != "" {
		notice["event"] = h.Event
	}
	if h.ReasonEnd > 0 {
		notice["reason_end"] = h.ReasonEnd
	}
	if h.PromptAt > 0 {
		notice["prompt_at"] = h.PromptAt
	}
	return map[string]any{"type": "system", "subtype": "informational", "content": text, "level": "warning",
		"prevent_continuation": true, "prompt_submit_outcome": outcome, "prompt_hook_notice": notice}
}

// result makes res the result of a prompt the hook ended.
func (h promptHook) result(res *ccResult, text string) {
	res.Subtype, res.IsError, res.Errors, res.Result = "success", false, nil, &text
	res.PromptEnding = map[string]any{"kind": h.Kind + "_by_hook"}
	res.NumTurns, res.StopReason, res.APIError, res.Terminal = 0, nil, nil, ""
	res.TTFTMS, res.TTFTStreamMS, res.TimeToRequestMS, res.FirstContentFrameMS = nil, nil, nil, nil
	res.Usage = usageOf(client.UsageTotals{})
}

// promptHooked ends the run of a prompt a hook kept from the model.
func (r headlessRun) promptHooked(text string, finish func(string, []headlessApproval, string)) {
	if !r.structured() {
		fmt.Fprintln(r.out, term.Sanitize(text, term.Prose))
	}
	finish("prompt_hook", nil, "")
}
