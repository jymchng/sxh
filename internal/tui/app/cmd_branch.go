package app

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /branch [name] and /fork [prompt] (SESS-05, CMD-16, CMD-17; captures
// claude-code/19, tui/86, tui/87): session.fork copies the conversation
// into a new session. /branch switches into it; /fork keeps the user here
// and can start the copy in the background with a prompt.

// forkResult is the session.fork result (the new Session).
type forkResult = state.SessionInfo

func init() {
	commands.Register(&commands.Command{
		Name: "branch", ArgHint: "[name]",
		Description: "Copy this conversation into a new session and switch to it",
		Gate:        string(daemonlink.GateFork),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.branch(strings.TrimSpace(args))
		},
	})
	commands.Register(&commands.Command{
		Name: "fork", ArgHint: "[prompt]",
		Description: "Copy this conversation into a new background session and keep working here",
		Gate:        string(daemonlink.GateFork),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.forkBackground(strings.TrimSpace(args))
		},
	})
}

func (m *Model) forkParams(name string) map[string]any {
	p := map[string]any{"session_id": m.sid()}
	if name != "" {
		p["name"] = name
	}
	return p
}

// branch forks and switches to the fork; the result line names the way
// back.
func (m *Model) branch(name string) tea.Cmd {
	old := m.sid()
	return call(m, "session.fork", m.forkParams(name), func(m *Model, s forkResult, err error) tea.Cmd {
		if err != nil {
			return m.recordFailed("branch", name, "branch", err)
		}
		if s.ID == "" {
			return m.recordFailed("branch", name, "branch", fmt.Errorf("sxh-daemon returned no session"))
		}
		link, ctx, role := m.o.Link, m.ctx, m.o.Role
		return func() tea.Msg {
			snap, aerr := link.Attach(ctx, s.ID, role)
			return later(func(m *Model) tea.Cmd {
				if aerr != nil {
					return m.failed("attach to the branch", aerr)
				}
				cmd := m.swapSession(snap)
				detach := func() tea.Msg { _ = link.Detach(ctx, old); return nil }
				label := snap.Session.Name
				if label == "" {
					label = s.Name
				}
				if label == "" {
					label = snap.Session.ID
				}
				m.toasts.Clear()
				// Claude Code keeps this line in the new session as a
				// system record.
				text := fmt.Sprintf("Branched session %q. You're now in the new one (%s). Back to the original: /resume %s, or sxh -r %s in a new terminal.",
					label, snap.Session.ID, old, old)
				return tea.Batch(cmd, detach, m.record("branch", name, text, recSystem, noticeFallback(text)))
			})
		}
	})
}

// forkBackground forks without switching; a prompt starts the fork's
// first turn in the background (the fork runs in sxh-daemon, unattended).
// onForked runs when session.fork answers, before the result is shown
// (the /btw panel closes there).
func (m *Model) forkBackground(prompt string, onForked ...func(*Model)) tea.Cmd {
	return call(m, "session.fork", m.forkParams(""), func(m *Model, s forkResult, err error) tea.Cmd {
		for _, f := range onForked {
			f(m)
		}
		if err != nil {
			return m.failed("fork", err)
		}
		short := s.ID
		if len(short) > 12 {
			short = short[:12]
		}
		label := s.Name
		if label == "" {
			label = "fork"
		}
		if prompt == "" {
			m.Push(kit.NewNotice("notice", theme.Text,
				fmt.Sprintf("session idle · %s · %s", label, short),
				"Forked this conversation. Continue it with /resume "+s.ID+"."))
			return nil
		}
		link, ctx := m.o.Link, m.ctx
		return func() tea.Msg {
			// Submitting needs an attachment; the fork keeps running in
			// sxh-daemon after the detach.
			_, aerr := link.Attach(ctx, s.ID, daemonlink.RoleController)
			var t state.Turn
			serr := aerr
			if aerr == nil {
				t, serr = link.Submit(ctx, s.ID, prompt, daemonlink.SubmitOptions{IdempotencyKey: newIdemKey()})
				_ = link.Detach(ctx, s.ID)
			}
			return later(func(m *Model) tea.Cmd {
				if serr != nil {
					m.Push(kit.NewNotice("notice", theme.Error,
						fmt.Sprintf("Forked to %s (%s), but its first turn did not start: %v", label, s.ID, serr)))
					return nil
				}
				st := strings.ToLower(t.Status)
				if st == "" || st == "pending" {
					st = "running"
				}
				m.Push(kit.NewNotice("notice", theme.Text,
					fmt.Sprintf("session %s · %s · %s", st, label, short),
					"The fork works in the background. Follow it with /resume "+s.ID+"."))
				return nil
			})
		}
	})
}
