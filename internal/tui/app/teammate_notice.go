package app

import (
	"strconv"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// Claude Code 2.1.339 notes a spawned teammate on the notifications row
// for five seconds, "1 teammate started", folding the ones that follow
// into "N teammates started" (XZt, key teammate-spawn).

const teammateNoticeFor = 5 * time.Second

type teammateNoticeState struct {
	n     int
	until time.Time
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
		if m.now.After(st.until) {
			st.n = 0
		}
		st.n++
		st.until = m.now.Add(teammateNoticeFor)
		m.toasts.Show(teammateStartedText(st.n), m.now, teammateNoticeFor)
		return nil
	})
}
