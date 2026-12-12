package app

import (
	"strconv"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The hook wake limit (docs/protocol/extensions.md, "asyncRewake
// wake-ups"; OWN-014 P9). When a background hook has woken the model
// more times in a row than the limit, the daemon holds its output for
// the next turn and records the durable hook.rewake_held {hook_event,
// command, limit, message}. Claude Code 2.1.341 then shows the
// notification `stop-hook-block-cap` in the warning colour (2.1.337
// code; the text is in the 2.1.341 string table, knowledge/05-hooks.md):
//
//	A background hook woke Claude N consecutive times—holding its output
//	for the next turn. For Stop/SubagentStop hooks, check stop_hook_active
//	in the input and return success while it's true. Set
//	CLAUDE_CODE_STOP_HOOK_BLOCK_CAP to raise this limit.
//
// Here "Claude" reads "sxh". Like every notification it has one row:
// Claude Code cuts a longer one with "…" (statusline.NoticeRows).
const (
	eventHookRewakeHeld = "hook.rewake_held"
	// rewakeHeldFor is how long the notification stays (Claude Code's
	// default notification time).
	rewakeHeldFor = 8 * time.Second
)

// rewakeHeldText is the notification for a wake limit of n.
func rewakeHeldText(n int) string {
	return "A background hook woke sxh " + strconv.Itoa(n) + " consecutive times—holding its output for the next turn. " +
		"For Stop/SubagentStop hooks, check stop_hook_active in the input and return success while it's true. " +
		"Set CLAUDE_CODE_STOP_HOOK_BLOCK_CAP to raise this limit."
}

func init() {
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		if ev.Type != eventHookRewakeHeld {
			return nil
		}
		var p struct {
			Limit int `json:"limit"`
		}
		if ev.Decode(&p) != nil {
			return nil
		}
		m.toasts.ShowLead(rewakeHeldText(p.Limit), theme.Warning, "", m.now, rewakeHeldFor)
		return nil
	})
}
