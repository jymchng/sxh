package app

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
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
		Description: "Create a branch of the current conversation at this point",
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

// hasConversation reports a conversation with something to copy (a
// prompt or a reply).
func (m *Model) hasConversation() bool {
	for _, it := range m.s.Items() {
		switch it.Type {
		case state.ItemUser, state.ItemAssistant, state.ItemUserShell:
			return true
		}
	}
	return false
}

// branchFailed is Claude Code's failure text of /branch.
func (m *Model) branchFailed(name, msg string) tea.Cmd {
	text := "Couldn't branch the session: " + msg
	return m.record("branch", name, text, recUser, toastFallback(text, 6*time.Second))
}

// branch forks and switches to the fork; the result line names the way
// back, in Claude Code 2.1.337's words.
func (m *Model) branch(name string) tea.Cmd {
	if !m.hasConversation() {
		return m.branchFailed(name, "No messages to branch")
	}
	old := m.sid()
	title := m.s.Info().Name
	return call(m, "session.fork", m.forkParams(name), func(m *Model, s forkResult, err error) tea.Cmd {
		if err != nil {
			return m.branchFailed(name, errText(err))
		}
		if s.ID == "" {
			return m.branchFailed(name, "sxh-daemon returned no session")
		}
		return m.enterFork(old, title, name, s.ID, "", func(m *Model, msg string) tea.Cmd { return m.branchFailed(name, msg) })
	})
}

// enterFork attaches the fork id and switches to it, with /branch's line
// in Claude Code 2.1.337's words (a plugin's $.session.load branch shows
// it as the plugin's notice).
func (m *Model) enterFork(old, title, name, id, plugin string, failed func(*Model, string) tea.Cmd) tea.Cmd {
	link, ctx, role := m.o.Link, m.ctx, m.o.Role
	if plugin != "" {
		ctx = daemonlink.LoadMods(ctx)
	}
	return func() tea.Msg {
		snap, aerr := link.Attach(ctx, id, role)
		return later(func(m *Model) tea.Cmd {
			if aerr != nil {
				return failed(m, errText(aerr))
			}
			cmd := m.swapSession(snap)
			detach := func() tea.Msg { _ = link.Detach(ctx, old); return nil }
			m.toasts.Clear()
			// Claude Code keeps this line in the new session as a
			// system record; the name is quoted only when given.
			named, orig := "", ""
			if name != "" {
				label := snap.Session.Name
				if label == "" {
					label = name
				}
				named = fmt.Sprintf(" %q", label)
			}
			if title != "" {
				orig = fmt.Sprintf(" (%q)", title)
			}
			text := fmt.Sprintf("Branched session%s. You're now in the new one (%s). Back to the original: /resume %s%s, or `sxh -r %s` in a new terminal.",
				named, snap.Session.ID, old, orig, old)
			if plugin != "" {
				m.modsNotice(plugin, text)
				return tea.Batch(cmd, detach)
			}
			return tea.Batch(cmd, detach, m.record("branch", name, text, recSystem, noticeFallback(text)))
		})
	}
}

// forkShort is the 8-character id /fork shows (Claude Code's short id).
func forkShort(id string) string {
	id = strings.TrimPrefix(id, "ses_")
	if len(id) > 8 {
		id = id[:8]
	}
	return id
}

// forkFailed is Claude Code's failure text of /fork.
func (m *Model) forkFailed(args, msg string) tea.Cmd {
	text := "Couldn't fork: " + msg + ". This session is unaffected; try again."
	return m.record("fork", args, text, recUser, toastFallback(text, 6*time.Second))
}

// forkPending is /fork's dim "Forking…" while it works.
const forkPending = "Forking…"

// forkBackground is /fork [prompt] (Claude Code 2.1.337's fleet /fork):
// the conversation is copied into a new session that keeps the session's
// name; a prompt starts the copy's first turn in the background (it runs
// in sxh-daemon, unattended). The outcome is one system line, `session
// running · <name> · <id> · edits this checkout` (or `session waiting
// for a prompt · …`).
func (m *Model) forkBackground(prompt string) tea.Cmd {
	if !m.hasConversation() {
		return m.record("fork", prompt, "Nothing to fork yet. Send a message first.", recUser,
			toastFallback("Nothing to fork yet. Send a message first.", 5*time.Second))
	}
	m.toast(forkPending, 30*time.Second)
	p := m.forkParams(m.s.Info().Name)
	return call(m, "session.fork", p, func(m *Model, s forkResult, err error) tea.Cmd {
		if m.toasts.Current(m.now) == forkPending {
			m.toasts.Clear()
		}
		if err != nil {
			return m.forkFailed(prompt, errText(err))
		}
		line := func(state string) string {
			parts := []string{state}
			if s.Name != "" {
				parts = append(parts, s.Name)
			}
			// The copy works in this session's workspace.
			parts = append(parts, forkShort(s.ID), "edits this checkout")
			return strings.Join(parts, " · ")
		}
		// With messaging, the model is told how to reach the copy (Claude
		// Code's metaMessages of /fork).
		var meta []string
		if m.gate(string(daemonlink.GateMessaging)) {
			who := s.Name
			if who == "" {
				who = s.ID
			}
			meta = []string{"The fork runs as its own separate session \u2014 nothing it does arrives in this conversation, and it does not see what happens here after the fork point. If you need to coordinate with it, it appears in the ListAgents listing as '" +
				who + "' (it may be renamed later) and SendMessage can message it there; it can message this session the same way."}
		}
		if prompt == "" {
			text := line("session waiting for a prompt")
			return m.recordMeta("fork", "", text, recSystem, noticeFallback(text), meta)
		}
		link, ctx := m.o.Link, m.ctx
		return func() tea.Msg {
			// Submitting needs an attachment; the fork keeps running in
			// sxh-daemon after the detach.
			_, aerr := link.Attach(ctx, s.ID, daemonlink.RoleController)
			serr := aerr
			if aerr == nil {
				_, serr = link.Submit(ctx, s.ID, prompt, daemonlink.SubmitOptions{IdempotencyKey: newIdemKey()})
				_ = link.Detach(ctx, s.ID)
			}
			return later(func(m *Model) tea.Cmd {
				if serr != nil {
					return m.forkFailed(prompt, errText(serr))
				}
				text := line("session running")
				return m.recordMeta("fork", prompt, text, recSystem, noticeFallback(text), meta)
			})
		}
	})
}
