package app

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/prefs"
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
	// Claude Code draws the way back as inline code: the command in the
	// suggestion colour, without the backticks (2.1.341, live).
	styleRecords["branch"] = inlineCode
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
	// Claude Code names the original only by a title of its own (a
	// /rename, a branch's name), not sxh's generated session name.
	title := ""
	if info := m.s.Info(); info.Metadata["name_source"] == "user" {
		title = info.Name
	}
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
		snap, aerr := daemonlink.AttachTail(ctx, link, id, role, 0)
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
	cwd := m.cwdPath()
	off := m.prefs.String(prefs.U("worktree", "bgIsolation")) == "none"
	return func() tea.Msg {
		// git runs off the update loop.
		edits := forkEditsIn(cwd, off)
		return later(func(m *Model) tea.Cmd { return m.forkCopy(prompt, p, cwd, edits) })
	}
}

// forkCopy is /fork's session.fork and what follows it.
func (m *Model) forkCopy(prompt string, p map[string]any, cwd string, edits int) tea.Cmd {
	if edits == forkOwnWorktree && m.gate("session_fork_briefing") {
		p["briefing"] = forkOwnWorktreeBriefing(cwd)
	}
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
			// The copy works in this session's checkout: Claude Code
			// says so only when that is where its edits land (a linked
			// worktree, or worktree.bgIsolation "none").
			parts = append(parts, forkShort(s.ID))
			if edits == forkThisTree {
				parts = append(parts, "edits this checkout")
			}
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
			aerr := daemonlink.AttachOnly(ctx, link, s.ID, daemonlink.RoleController)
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

// inlineCode draws each `code` span of line as Claude Code's markdown
// does: the text in the suggestion colour, the backticks dropped.
func inlineCode(th *theme.Theme, line string) string {
	parts := strings.Split(line, "`")
	if len(parts) < 3 {
		return line
	}
	var b strings.Builder
	for i, p := range parts {
		switch {
		case i%2 == 1 && i < len(parts)-1:
			b.WriteString(th.Render(theme.Suggestion, p))
		case i%2 == 1:
			b.WriteString("`" + p) // an unpaired backtick stays
		default:
			b.WriteString(p)
		}
	}
	return b.String()
}

// Where a /fork's edits land (Claude Code 2.1.337's editsIn): outside a
// git repository nothing is said; in a linked worktree, or with
// worktree.bgIsolation "none", the fork edits this checkout; in the main
// checkout it is told to make a worktree of its own.
const (
	forkNoRepo = iota
	forkThisTree
	forkOwnWorktree
)

// forkEditsIn is editsIn for the directory dir.
func forkEditsIn(dir string, isolationOff bool) int {
	if dir == "" {
		return forkNoRepo
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--path-format=absolute", "--git-dir", "--git-common-dir")
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	out, err := cmd.Output()
	dirs := strings.Split(strings.TrimSpace(string(out)), "\n")
	if err != nil || len(dirs) != 2 {
		return forkNoRepo
	}
	if isolationOff || filepath.Clean(dirs[0]) != filepath.Clean(dirs[1]) {
		return forkThisTree
	}
	return forkOwnWorktree
}

// forkOwnWorktreeBriefing is what a fork of a session in the main
// checkout is told (Claude Code 2.1.337, own-worktree).
func forkOwnWorktreeBriefing(cwd string) string {
	return "This conversation was forked from a session that is still working in this checkout (" + cwd +
		"). Before making code changes, create a new worktree of your own with EnterWorktree so your edits don't land where the original session is editing."
}
