package app

import (
	"encoding/json"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/dialogs/resume"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /resume and /rename (SESS-03, CMD-04, CMD-19): the session picker over
// session.list, attach on Enter, rename with session.update {name}.

func init() {
	commands.Register(&commands.Command{
		Name: "resume", Aliases: []string{"continue"}, ArgHint: "[session ID or search term]",
		Description: "Resume a previous session",
		Gate:        string(daemonlink.GateSessionList),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.resumeCommand(strings.TrimSpace(args))
		},
	})
	commands.Register(&commands.Command{
		Name: "rename", Aliases: []string{"name"}, ArgHint: "[name]", Description: "Rename the current conversation",
		Gate: string(daemonlink.GateRename),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			if name := strings.TrimSpace(args); name != "" {
				return m.renameSession(m.sid(), name)
			}
			return m.Push(&kit.Input{
				InputID: "rename", Heading: "Rename session", Label: "Name: ",
				Field:  m.s.Info().Name,
				Submit: func(v string) tea.Cmd { return m.renameSession(m.sid(), v) },
			})
		},
	})
	RegisterEventHook(refreshOnSessionUpdated)
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case resume.Open, resume.Rename, resume.PreviewReq:
			return handleResumeMsg
		}
		return nil
	})
}

// The /resume picker (Claude Code 2.1.336): Esc keeps "Resume cancelled"
// as a system record; resuming keeps nothing in the session left (the
// toast says where the user went).
func init() {
	recordOnClose(resume.ID, func(_ *Model, _ *dialogOpener, toast string) (string, recOpts, bool) {
		switch toast {
		case "Resume cancelled":
			return toast, recSystem, true
		case "":
			return "", 0, false
		}
		return toast, recUser, true
	})
}

func handleResumeMsg(m *Model, msg tea.Msg) tea.Cmd {
	switch r := msg.(type) {
	case resume.Open:
		return m.resumeSession(r.ID, "Resumed")
	case resume.Rename:
		return m.renameSession(r.ID, r.Name)
	case resume.PreviewReq:
		return m.loadPreview(r.ID)
	}
	return nil
}

// sessionList fetches every session with the optional picker facts.
func (m *Model) sessionList(then func(m *Model, list []resume.Session) tea.Cmd) tea.Cmd {
	return call(m, "session.list", map[string]any{"limit": 500}, func(m *Model, r struct {
		Sessions []resume.Session `json:"sessions"`
	}, err error) tea.Cmd {
		if err != nil {
			return m.failed("session.list", err)
		}
		return then(m, withoutHubHolders(r.Sessions))
	})
}

// withoutHubHolders drops the sessions that only hold an agent hub
// (HUB-27): there is nothing to resume in them.
func withoutHubHolders(list []resume.Session) []resume.Session {
	out := list[:0:0]
	for _, s := range list {
		if s.Metadata[MetaHubHolder] == "" {
			out = append(out, s)
		}
	}
	return out
}

func (m *Model) resumeOptions(query string) resume.Options {
	ws := m.s.Info().WorkspacePath
	if ws == "" {
		ws = m.o.Workspace
	}
	return resume.Options{
		Workspace: ws, Current: m.sid(), Home: m.o.Term.Home, Query: query,
		Branch: m.s.Info().Metadata["worktree_branch"],
	}
}

// resumeCommand opens the picker, or attaches to the session named by arg
// (an id, a unique id prefix or a unique name; several matches open the
// picker filtered by arg).
func (m *Model) resumeCommand(arg string) tea.Cmd {
	return m.sessionList(func(m *Model, list []resume.Session) tea.Cmd {
		if arg == "" {
			m.openedBy(resume.ID, "resume", "")
			return m.Push(resume.New(list, m.resumeOptions("")))
		}
		var hits []resume.Session
		for _, s := range list {
			if s.ID == arg {
				hits = []resume.Session{s}
				break
			}
			if strings.HasPrefix(s.ID, arg) || strings.EqualFold(s.Name, arg) {
				hits = append(hits, s)
			}
		}
		switch len(hits) {
		case 0:
			return m.record("resume", arg, "Session "+kit.Clean(arg)+" was not found.", recUser, toastFallback("No session matches "+arg, 5*time.Second))
		case 1:
			if hits[0].ID == m.sid() {
				return m.record("resume", arg, "Already in this session", recUser, toastFallback("Already in this session", 3*time.Second))
			}
			return m.resumeSession(hits[0].ID, "Resumed")
		}
		o := m.resumeOptions(arg)
		p := resume.New(list, o)
		m.openedBy(resume.ID, "resume", arg)
		return m.Push(p)
	})
}

// resumeSession opens another session through the hub's switchTo (the
// current one is parked and detached, and keeps running in sxh-daemon) and says
// so once it is shown.
func (m *Model) resumeSession(id, verb string) tea.Cmd {
	return m.switchTo(id, func(m *Model) tea.Cmd {
		m.toast(verb+" "+kit.Clean(sessionTitle(m.s))+" · the previous session stays in sxh-daemon", 5*time.Second)
		return nil
	})
}

// renameSession renames a session (session.update {name}). The mirror's
// name follows the daemon's session.updated event.
func (m *Model) renameSession(id, name string) tea.Cmd {
	return call(m, "session.update", map[string]any{"session_id": id, "name": name}, func(m *Model, s state.SessionInfo, err error) tea.Cmd {
		p, _ := m.dlg.Get(resume.ID).(*resume.Picker)
		if err == nil && id == m.sid() {
			// The mirror follows the rename at once (the daemon's answer is
			// the renamed session); session.updated confirms it later.
			if s.ID == "" {
				s = m.s.Info()
				s.Name = name
			}
			ch := m.s.RefreshInfo(s)
			m.tr.Sync(m.s, ch)
			m.syncDialogs(ch)
		}
		if err != nil {
			if p != nil {
				p.Notice("rename failed: " + err.Error())
				return nil
			}
			return m.failed("rename", err)
		}
		if p != nil {
			p.Renamed(id, name)
			return nil
		}
		return m.Push(kit.NewNotice("notice", theme.Text, "Session renamed to: "+name))
	})
}

// loadPreview fetches the recent messages of a session for the picker.
func (m *Model) loadPreview(id string) tea.Cmd {
	return call(m, "conversation.list", map[string]any{"session_id": id, "limit": 500}, func(m *Model, r struct {
		Items []state.Item `json:"items"`
	}, err error) tea.Cmd {
		if p, ok := m.dlg.Get(resume.ID).(*resume.Picker); ok {
			p.SetPreview(id, resume.PreviewText(r.Items, m.g, 6), err)
		}
		return nil
	})
}

// refreshOnSessionUpdated re-reads the session (session.get) when
// session.updated arrives without the name: daemons before BE-B send only
// the status, so a rename by another client would not show otherwise.
func refreshOnSessionUpdated(m *Model, ev state.Event) tea.Cmd {
	if ev.Type != "session.updated" {
		return nil
	}
	var p map[string]json.RawMessage
	if ev.Decode(&p) != nil {
		return nil
	}
	if _, ok := p["name"]; ok {
		return nil
	}
	link, ctx, id := m.o.Link, m.ctx, m.sid()
	return func() tea.Msg {
		info, err := link.Session(ctx, id)
		return later(func(m *Model) tea.Cmd {
			if err != nil {
				return nil // the mirror keeps what it had; nothing to report
			}
			ch := m.s.RefreshInfo(info)
			m.tr.Sync(m.s, ch)
			return m.syncDialogs(ch)
		})
	}
}
