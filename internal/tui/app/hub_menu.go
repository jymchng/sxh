package app

import (
	"context"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/hub"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// The agents view's "/" menu (HUB-10), as Claude Code 2.1.341 lists it
// (live, captures cc-2.1.341/slash-a-l/hub-slash-*.txt): the session's
// skills, custom commands and workflows, which a new session runs, and
// these built-in commands, which the view runs itself (/model, /effort,
// /fast, /resume, /exit) or refuses. Claude Code lists the built-ins
// below as skills (its bundled prompt skills): sxh's commands of the same
// names start a new session that runs them too.
var (
	hubListedCommands = setOf("add-dir", "auto-mode-setup", "autocompact", "background", "branch", "btw", "bug", "cd", "changelog",
		"clear", "color", "compact", "config", "context", "copy", "diff", "effort", "exit", "export", "fast", "feedback",
		"focus", "fork", "goal", "help", "hooks", "ide", "keybindings", "list-agents", "login", "logout", "mcp",
		"memory", "mobile", "model", "output-style", "permissions", "plan", "plugin", "powerup", "radio", "recap",
		"release-notes", "reload-plugins", "reload-skills", "rename", "resume", "rewind", "sandbox", "scroll-speed",
		"skills", "status", "stickers", "subtask", "tasks", "terminal-setup", "theme", "tui", "usage", "workflows")
	hubListedSkills = setOf("batch", "claude-api", "code-review", "dataviz", "debug", "deep-research", "doctor",
		"fewer-permission-prompts", "init", "insights", "loop", "plugin-authoring", "run", "run-skill-generator",
		"security-review", "simplify", "statusline", "team-onboarding", "update-config", "verify", "workflow-authoring")
	// hubDispatched are the built-in commands that Enter starts in a new
	// session (Claude Code 2.1.341, live: /diff and /output-style).
	hubDispatched = setOf("diff", "output-style")
)

func setOf(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// hubMenuCommands lists the session's commands for the agents view's "/"
// menu, in the session menu's order.
func (m *Model) hubMenuCommands() []hub.MenuCommand {
	st := feature[customCmds](m, "custom")
	var out []hub.MenuCommand
	for _, it := range m.comp.MenuItems() {
		if it.Unavailable != "" {
			continue
		}
		key := strings.ToLower(it.Name)
		c := hub.MenuCommand{Name: it.Name, Aliases: it.Aliases, Scope: it.Scope, Description: it.Description, Kind: "command"}
		if kind, ok := st.hubKinds[key]; ok && it.Prompt {
			// The session's own: a skill, custom command, workflow or
			// MCP prompt (commands.list).
			c.Kind, c.Description, c.Dispatch = kind, st.hubDescs[key], true
			out = append(out, c)
			continue
		}
		switch {
		case hubListedSkills[key]:
			c.Kind, c.Dispatch = "skill", true
		case hubListedCommands[key]:
			c.Dispatch = hubDispatched[key]
		default:
			continue // not in Claude Code's list
		}
		out = append(out, c)
	}
	return out
}

// runInSession runs "/name args" in session sid as its first input, as
// the conversation would (a skill's or command's prompt becomes the
// session's turn; a local command records its output there).
func runInSession(ctx context.Context, link daemonlink.Link, caps daemonlink.Capabilities, sid, ws, name, args string) error {
	snap, err := daemonlink.AttachTail(ctx, link, sid, daemonlink.RoleController, 0)
	if err != nil {
		return err
	}
	o := Options{Link: link, Caps: caps, Role: daemonlink.RoleController, Snapshot: snap,
		Term: term.Caps{Glyphs: term.Unicode}, Workspace: ws}
	RunPrintCommand(ctx, o, name, args)
	return nil
}

// removeOwnSession is the second Ctrl+X on the session the agents view
// was opened from (Claude Code 2.1.341, live): the session leaves every
// agents view and this client lets it go, but it is kept, so that `sxh
// --resume <id>` opens it again; Esc then leaves sxh with
// `Your session moved to the background. Resume it with: sxh --resume
// <id>`. A daemon without overview_removed keeps it attached.
func (m *Model) removeOwnSession(id string) tea.Cmd {
	h := m.hub()
	if !m.gate(string(daemonlink.GateOverviewRemoved)) {
		if h != nil {
			h.Toast("cannot remove the session you are attached to", m.now)
		}
		return nil
	}
	link, ctx := m.o.Link, m.ctx
	return async(func() func(*Model) tea.Cmd {
		err := link.Call(ctx, "session.update", map[string]any{"session_id": id,
			"merge_metadata": map[string]string{hub.MetaHubRemovedAt: "1"}}, nil)
		if err == nil {
			_ = link.Detach(ctx, id)
		}
		return func(m *Model) tea.Cmd {
			h := m.hub()
			if err != nil {
				if h != nil {
					h.Toast("Couldn't remove: "+rpcErrText(err), m.now)
				}
				return nil
			}
			if h != nil {
				h.RemovedOwn(id)
			}
			hubUI(m).pollAt = m.now
			return nil
		}
	})
}
