package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// Mid-turn delivery of queued prompts (COMP-31; composer-keys.md §9,
// docs/protocol/turns.md "Mid-turn delivery"). The daemon hands the
// session's queued prompts to the running turn after its next tool batch
// (turn.queued_delivered): the queued turn ends, so the "Queued" row goes
// away, and its text lands in the transcript as a user message of the
// running turn, where it was taken. Nothing here has to move the prompt.
//
// Like Claude Code, a prompt a slash command produced (/plan <task>,
// /init, custom commands and skills) waits for the end of the turn: it is
// submitted with delivery "turn_end". Typed prompts are delivered
// mid-turn; `!` input never enters the turn queue.

type midTurnState struct {
	fromCommand bool // the prompt being submitted comes from a slash command
}

func midTurnUI(m *Model) *midTurnState { return feature[midTurnState](m, "midturn") }

func init() {
	RegisterSubmitOptionsHook(func(m *Model, _ string, o *daemonlink.SubmitOptions) {
		if midTurnUI(m).fromCommand && m.gate(string(daemonlink.GateQueueMidTurn)) {
			o.Delivery = "turn_end"
		}
	})
}

// sendCommandPrompt submits a prompt a slash command produced: like
// sendPrompt, but a queued one waits for the end of the running turn.
func (m *Model) sendCommandPrompt(text string) tea.Cmd {
	st := midTurnUI(m)
	st.fromCommand = true
	defer func() { st.fromCommand = false }()
	return m.sendPrompt(text, false)
}
