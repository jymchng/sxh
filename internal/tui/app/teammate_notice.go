package app

import (
	"strconv"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// Claude Code 2.1.339 notes a spawned teammate on the notifications row
// for five seconds, "1 teammate started", folding the ones that follow
// into "N teammates started" (XZt, key teammate-spawn, priority low).

const teammateNoticeFor = 5 * time.Second

type teammateNoticeState struct {
	n int // the starts the notice counts
}

func teammateStartedText(n int) string {
	if n == 1 {
		return "1 teammate started"
	}
	return strconv.Itoa(n) + " teammates started"
}

func init() {
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		if ev.Type != "subagent.started" {
			return nil
		}
		var p struct {
			Teammate bool `json:"teammate"`
			Run      int  `json:"run"`
		}
		if ev.Decode(&p) != nil || !p.Teammate || p.Run > 1 {
			return nil
		}
		// History replayed at attach is not news.
		if at := ev.At(); !at.IsZero() && m.serverNow().Sub(at) > teammateNoticeFor {
			return nil
		}
		st := feature[teammateNoticeState](m, "teammate_notice")
		// The notice is "low" priority in Claude Code (key
		// teammate-spawn): it waits for the notice on the row (the
		// start's "◐ medium · /effort", 2.1.351 harness teams.tui) and
		// folds the starts that follow while it is on the row or waiting.
		if st.n > 0 && m.toasts.ReplaceQueued(teammateStartedText(st.n), teammateStartedText(st.n+1), m.now) {
			st.n++
			return nil
		}
		st.n = 1
		m.toasts.ShowQueued(teammateStartedText(st.n), m.now, teammateNoticeFor)
		return nil
	})
}
