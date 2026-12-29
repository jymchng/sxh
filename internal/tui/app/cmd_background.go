package app

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// /background [prompt] (alias /bg; Claude Code 2.1.337): the session goes
// on in the background and the terminal is freed. In Claude Code the
// conversation is forked into a background process; every sxh session
// already lives in sxh-daemon, so the session is marked as a background
// one (`sxh --bg`'s metadata and session config, listed by `sxh
// agents`), the prompt, when given, is submitted, and the agents view
// opens (Claude Code 2.1.341). With the agents view turned off sxh exits
// with Claude Code 2.1.337's block:
//
//	backgrounded · <short>
//	  sxh agents          list sessions
//	  sxh attach <short>  open in this terminal
//	  …
//
// Nothing is stopped (background shells, monitors and agents run in the
// daemon), so Claude Code's "Background this session?" confirmation has
// nothing to list and never shows.

func init() {
	commands.Register(&commands.Command{
		Name: "background", Aliases: []string{"bg"}, ArgHint: "[prompt]",
		Description: "Send this session to the background and free the terminal",
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.runBackground(strings.TrimSpace(args))
		},
	})
}

func (m *Model) backgroundOut(args, text string) tea.Cmd {
	return m.record("background", args, text, recUser, toastFallback(text, 6*time.Second))
}

// bgSeed reports whether the conversation has something to carry on
// (Claude Code's r$t: a user message, or the prompt).
func bgSeed(s *state.Session, prompt string) bool {
	if prompt != "" {
		return true
	}
	for _, it := range s.Items() {
		if it.Type == state.ItemUser {
			return true
		}
	}
	return false
}

func (m *Model) runBackground(prompt string) tea.Cmd {
	sid := m.sid()
	if sid == "" || !bgSeed(m.s, prompt) {
		return m.backgroundOut(prompt, "Nothing to background yet. Send a message first.")
	}
	if m.s.Info().Metadata["background"] == "1" && prompt == "" {
		// Already a background session: leave it running.
		return m.backgrounded(prompt)
	}
	m.toast("Moving to the background…", 30*time.Second)
	link, ctx := m.o.Link, m.ctx
	bgConfig := m.gate("session_background")
	return func() tea.Msg {
		fail := func(err error) tea.Msg {
			return callMsg{then: func(m *Model) tea.Cmd {
				m.toasts.Clear()
				return m.backgroundOut(prompt, "Couldn't start a background session: "+errText(err)+".")
			}}
		}
		// `sxh --bg`'s marks: the metadata `sxh agents` lists, and the
		// session config the worktree.bgIsolation guard reads.
		if bgConfig {
			if _, err := link.Configure(ctx, sid, map[string]any{"background": "true"}); err != nil {
				return fail(err)
			}
		}
		upd := map[string]any{"session_id": sid, "metadata": map[string]string{"background": "1"}}
		if err := link.Call(ctx, "session.update", upd, nil); err != nil {
			return fail(err)
		}
		if prompt != "" {
			if _, err := link.Submit(ctx, sid, prompt, daemonlink.SubmitOptions{IdempotencyKey: newIdemKey()}); err != nil {
				return fail(err)
			}
		}
		return callMsg{then: func(m *Model) tea.Cmd {
			m.toasts.Clear()
			return m.backgrounded(prompt)
		}}
	}
}

// backgrounded ends /background as Claude Code 2.1.358 does (live,
// captures/cc-2.1.358/slash-5). In a client where the agents view was
// opened before, the command is recorded without output and the view
// opens with "Your session moved to the background" (Enter opens the
// session again, Esc returns to it). In one that never opened it, and
// with the agents view turned off, the client leaves with the
// backgrounded block and the terminal is free.
func (m *Model) backgrounded(prompt string) tea.Cmd {
	if m.agentViewOff() != "" || !hubUI(m).held {
		m.exit.Backgrounded = true
		return quit
	}
	rec := m.record("background", prompt, "", recUser, nil)
	// /background marked the session itself (the worktree.bgIsolation
	// guard applies to it, as to `sxh --bg`).
	_ = m.openHub(false)
	return rec
}
