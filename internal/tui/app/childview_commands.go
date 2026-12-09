package app

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
)

// Slash commands typed in a subagent's view, as Claude Code 2.1.339
// (docs "Observe and steer running forks"; live capture 2026-12-09,
// docs/cc-parity/research/agents-panel-live.md §8): messages and skills
// go to the viewed agent and /btw answers from its transcript; every
// other built-in command goes to the main conversation, with two
// safeguards:
//
//   - /compact, /clear and /rewind ask first:
//     `/compact acts on the main conversation, not this agent`, options
//     `Run /compact on the main conversation` and `No, cancel` (focused);
//   - /model and /fast do not run: `/model changes the main
//     conversation's model, not this agent's` (`fast mode` for /fast).

const childCommandConfirmID = "child-command-confirm"

// childViewConfirms are the commands that ask before they act on the
// main conversation; childViewRefused maps the ones that do not run to
// what they would change.
var (
	childViewConfirms = map[string]bool{"compact": true, "clear": true, "rewind": true}
	childViewRefused  = map[string]string{"model": "model", "fast": "fast mode"}
	// childViewOwn run in the viewed agent's session: /btw (Claude Code),
	// and sxh's own way back.
	childViewOwn = map[string]bool{"btw": true, "back": true}
)

// childViewCommand applies the rules above to a command submitted while
// a subagent is viewed. handled is false when the command runs where it
// was typed.
func (m *Model) childViewCommand(c *commands.Command, sub composer.Submission) (tea.Cmd, bool) {
	if childView(m) == nil || childViewOwn[c.Name] || c.Prompt {
		return nil, false
	}
	if what, ok := childViewRefused[c.Name]; ok {
		// Claude Code leaves the typed command in the prompt.
		m.comp.SetValue(commandLine(sub.Command, sub.Args))
		m.toasts.Show("/"+c.Name+" changes the main conversation's "+what+", not this agent's", m.now, 5*time.Second)
		return nil, true
	}
	onMain := func() tea.Cmd {
		return m.leaveChildThen(func(m *Model) tea.Cmd { return m.submit(sub) })
	}
	if !childViewConfirms[c.Name] {
		return onMain(), true
	}
	sel := dialogs.NewSelect([]dialogs.Option{
		{Label: "Run /" + c.Name + " on the main conversation", Value: "yes"},
		{Label: "No, cancel", Value: "no"},
	})
	sel.HideIndexes, sel.Cursor = true, 1
	closeIt := func() tea.Cmd { return dialogs.Close(childCommandConfirmID, "") }
	return m.Push(&kit.Menu{
		PaneID: childCommandConfirmID, Heading: "/" + c.Name + " acts on the main conversation, not this agent",
		Sel: sel, Hint: "Enter to confirm · Esc to cancel",
		Choose: func(o dialogs.Option) tea.Cmd {
			if o.Value != "yes" {
				return closeIt()
			}
			return tea.Batch(closeIt(), onMain())
		},
		Cancel: closeIt,
	}), true
}

// leaveChildThen returns to the main conversation and runs after there.
func (m *Model) leaveChildThen(after func(m *Model) tea.Cmd) tea.Cmd {
	cv := childView(m)
	if cv == nil {
		return after(m)
	}
	return m.switchTo(cv.parentID, func(m *Model) tea.Cmd {
		setChildView(m, nil)
		return tea.Batch(refreshTree(m), after(m))
	})
}
