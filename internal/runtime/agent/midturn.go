package agent

import (
	"github.com/sxh-io/sxh/internal/providers"
)

// Mid-turn delivery of queued prompts (COMP-38; Claude Code 2.1.335,
// docs/cc-parity/research/composer-keys.md §9). A prompt the user queued
// while a turn runs is taken at the next tool-round boundary and stored as
// a user_message item of the running turn with "delivered": "mid_turn".
// The model sees it wrapped the way Claude Code wraps a queued_command
// attachment: a system reminder that says the user sent it while the
// model was working. Transcripts show the bare text.

// DeliveredMidTurn is the user_message "delivered" value of a queued
// prompt taken by a running turn.
const DeliveredMidTurn = "mid_turn"

// The wrapper of a prompt delivered mid-turn. Claude Code's text, with
// the product name changed: `Vxt` ("The user sent a new message while you
// were working:\n") + text + `Ynt`, inside `<system-reminder>` (`Hf`/`Ei`).
const (
	midTurnPrefix = "<system-reminder>\nThe user sent a new message while you were working:\n"
	midTurnSuffix = "\nThis is how sxh surfaces messages the user sends mid-turn — within the running turn, " +
		"often alongside the next tool result, rather than as a separate conversation turn. " +
		"Address the message above as you continue this turn.\n</system-reminder>"
)

// MidTurnText is the model-visible text of a prompt delivered mid-turn.
func MidTurnText(text string) string { return midTurnPrefix + text + midTurnSuffix }

// MidTurnMessage is the provider message of a prompt delivered mid-turn
// (a user message; it follows the tool results of the round).
func MidTurnMessage(text string) providers.Message {
	return providers.Message{Role: providers.RoleUser,
		Blocks: []providers.ContentBlock{providers.TextBlock{Text: MidTurnText(text)}}}
}
