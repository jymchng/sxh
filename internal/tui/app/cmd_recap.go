package app

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// /recap (Claude Code 2.1.337, a `local` command, chunk-6dwcezr3): the
// one-line recap of the away summary, made now and given as the
// command's output (a plain ⎿ line, not the "※ recap:" item). It skips
// the away summary's idle, focus and prompt-count rules. Outcomes:
//
//   - the recap text;
//   - no turn yet: "Nothing to recap yet — send a message first."
//   - Esc while it runs: "Recap cancelled."
//   - an empty answer: "Couldn't generate a recap. Run with --debug for details."
//   - an API error: the error text.
//
// sxh runs it as the away summary does: session.side_query {purpose:
// "away_summary"} (feature side_query_purpose). The relay refusal of
// Claude Code (a message from Slack, a scheduled task …) has no sxh
// source: /recap typed in the terminal always runs.

type recapCmdState struct {
	queryID string // the call in flight ("" = none)
	args    string
}

func recapCmd(m *Model) *recapCmdState { return feature[recapCmdState](m, "recap.cmd") }

func init() {
	commands.Register(&commands.Command{
		Name: "recap", Description: "Generate a one-line session recap now",
		Gate: gateSidePurpose,
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.runRecap(args)
		},
	})
	// Esc while the recap is being made cancels it.
	RegisterKeyHook(func(m *Model, msg tea.KeyPressMsg, _ keymap.Action) (tea.Cmd, bool) {
		st := recapCmd(m)
		if st.queryID == "" || msg.String() != "esc" || m.dlg.Len() > 0 {
			return nil, false
		}
		id, args := st.queryID, st.args
		st.queryID = ""
		link, ctx, sid := m.o.Link, m.ctx, m.sid()
		go func() {
			_ = link.Call(ctx, "session.side_query.cancel", map[string]any{"session_id": sid, "query_id": id}, nil)
		}()
		return m.recapOut(args, "Recap cancelled."), true
	})
}

// recapHasTurn reports whether the conversation has a prompt to recap.
func recapHasTurn(s *state.Session) bool {
	for _, it := range s.Items() {
		if it.Type == state.ItemUser {
			return true
		}
	}
	return false
}

func (m *Model) recapOut(args, text string) tea.Cmd {
	return m.record("recap", args, text, recUser, toastFallback(text, 6*time.Second))
}

func (m *Model) runRecap(args string) tea.Cmd {
	if !recapHasTurn(m.s) {
		return m.recapOut(args, "Nothing to recap yet — send a message first.")
	}
	st := recapCmd(m)
	id := newQueryID()
	st.queryID, st.args = id, args
	params := map[string]any{"session_id": m.sid(), "query_id": id, "purpose": "away_summary"}
	return call(m, "session.side_query", params, func(m *Model, r sideAnswer, err error) tea.Cmd {
		st := recapCmd(m)
		if st.queryID != id {
			return nil // cancelled
		}
		st.queryID = ""
		text := strings.TrimSpace(r.Answer)
		switch {
		case err != nil:
			return m.recapOut(args, errText(err))
		case text == "":
			return m.recapOut(args, "Couldn't generate a recap. Run with --debug for details.")
		}
		return m.recapOut(args, text)
	})
}
