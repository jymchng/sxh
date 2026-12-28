package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/dialogs/resume"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/transcript"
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
			return m.renameCommand(args)
		},
	})
	RegisterEventHook(refreshOnSessionUpdated)
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case resume.Open, resume.Rename, resume.PreviewReq, resume.Archive:
			return handleResumeMsg
		}
		return nil
	})
}

// The /resume picker (Claude Code 2.1.337): Esc keeps "Resume cancelled"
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
		return m.resumeFromPicker(r.ID)
	case resume.Archive:
		return call(m, "session.archive", map[string]any{"session_id": r.ID}, func(m *Model, _ json.RawMessage, err error) tea.Cmd {
			if p, ok := m.dlg.Get(resume.ID).(*resume.Picker); ok {
				if err != nil {
					p.Notice("Couldn't archive the session. Try again.")
				} else {
					p.Archived(r.ID)
				}
			}
			return nil
		})
	case resume.Rename:
		return m.renameSession(r.ID, r.Name)
	case resume.PreviewReq:
		return m.loadPreview(r.ID)
	}
	return nil
}

// sessionList fetches every session with the picker facts (session.list
// {facts}, feature session_list_facts; a daemon without it ignores the
// parameter and the picker goes without).
func (m *Model) sessionList(then func(m *Model, list []resume.Session) tea.Cmd) tea.Cmd {
	return call(m, "session.list", map[string]any{"limit": 500, "facts": true}, func(m *Model, r struct {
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
		Workspace: ws, Current: m.sid(), Home: m.o.Term.Home, Query: query, CanArchive: true,
		Branch: m.s.Info().Metadata["worktree_branch"],
	}
}

// resumeCommand is Claude Code 2.1.337's /resume [arg]: without an
// argument the picker ("Loading sessions…" until the list arrives); with
// one, the session whose id or title is exactly arg. Several titles:
// "Found N sessions matching <arg>. Run /resume to pick one."; none:
// "Session <arg> was not found.".
func (m *Model) resumeCommand(arg string) tea.Cmd {
	if arg == "" {
		o := m.resumeOptions("")
		o.Loading = true
		m.openedBy(resume.ID, "resume", "")
		push := m.Push(resume.New(nil, o))
		return tea.Batch(push, call(m, "session.list", map[string]any{"limit": 500, "facts": true}, func(m *Model, r struct {
			Sessions []resume.Session `json:"sessions"`
		}, err error) tea.Cmd {
			p, ok := m.dlg.Get(resume.ID).(*resume.Picker)
			if !ok {
				return nil // closed meanwhile
			}
			if err != nil {
				const text = "Couldn't load sessions. Run /resume to try again"
				return tea.Batch(dialogs.Close(resume.ID, ""), m.record("resume", "", text, recUser, noticeFallback(text)))
			}
			p.SetSessions(withoutHubHolders(r.Sessions))
			return nil
		}))
	}
	return m.sessionList(func(m *Model, list []resume.Session) tea.Cmd {
		var byID *resume.Session
		var titled []resume.Session
		for i, s := range list {
			if s.ID == arg {
				byID = &list[i]
				break
			}
			if s.Name == arg {
				titled = append(titled, s)
			}
		}
		if byID == nil && len(titled) == 1 {
			byID = &titled[0]
		}
		switch {
		case byID != nil:
			if byID.ID == m.sid() {
				return nil
			}
			return m.resumeAttach(byID.ID, func(m *Model, err error) tea.Cmd {
				text := "Failed to resume: " + rpcErrText(err)
				return m.record("resume", arg, text, recUser, noticeFallback(text))
			})
		case len(titled) > 1:
			text := fmt.Sprintf("Found %d sessions matching %s. Run /resume to pick one.", len(titled), kit.Clean(arg))
			return m.record("resume", arg, text, recUser, noticeFallback(text))
		}
		text := "Session " + kit.Clean(arg) + " was not found."
		return m.record("resume", arg, text, recUser, noticeFallback(text))
	})
}

// resumeFromPicker opens the session chosen in the picker, which shows
// "Resuming session…" meanwhile; a failure closes it with Claude Code's
// "Couldn't resume the session. Run /resume to try again".
func (m *Model) resumeFromPicker(id string) tea.Cmd {
	return m.resumeAttach(id, func(m *Model, err error) tea.Cmd {
		const text = "Couldn't resume the session. Run /resume to try again"
		return tea.Batch(dialogs.Close(resume.ID, ""), m.record("resume", "", text, recUser, noticeFallback(text)))
	})
}

// resumeAttach opens another session as the hub's switchTo does (the
// current one is parked and detached, and keeps running in sxh-daemon),
// closing the picker; failed reports an error.
func (m *Model) resumeAttach(id string, failed func(m *Model, err error) tea.Cmd) tea.Cmd {
	link, ctx, role, old := m.o.Link, m.ctx, m.o.Role, m.s.ID()
	caps, environ := m.o.Caps, m.launchEnviron()
	return async(func() func(*Model) tea.Cmd {
		snap, err := daemonlink.AttachTail(daemonlink.LoadMods(ctx), link, id, role, 0)
		if err == nil && old != id {
			_ = link.Detach(ctx, old)
		}
		if err == nil && environ != nil && old != id {
			// The resumed session uses this terminal's keys (OWN-100),
			// as Claude Code's /resume uses its process's; a refusal
			// leaves the daemon's.
			_ = daemonlink.ApplySessionKeys(ctx, link, caps, id, environ)
		}
		return func(m *Model) tea.Cmd {
			if err != nil {
				return failed(m, err)
			}
			m.dlg.Remove(resume.ID)
			// SESS-17: the size notice once the context report arrives
			// (showSession's attach hooks read it).
			feature[resumeSizeState](m, "resume_size").pending = snap.Session.ID
			cmd := m.showSession(snap)
			m.toast("Resumed "+kit.Clean(sessionTitle(m.s))+" · the previous session stays in sxh-daemon", 5*time.Second)
			return cmd
		}
	})
}

// renameSession renames a session from the /resume picker
// (session.update {name}). The mirror's name follows the daemon's
// session.updated event.
func (m *Model) renameSession(id, name string) tea.Cmd {
	return call(m, "session.update", map[string]any{"session_id": id, "name": name}, func(m *Model, s state.SessionInfo, err error) tea.Cmd {
		p, _ := m.dlg.Get(resume.ID).(*resume.Picker)
		if err == nil && id == m.sid() {
			m.renamedMirror(s, name)
		}
		if p != nil {
			if err != nil {
				p.Notice("Couldn't rename the session. Try again.")
				return nil
			}
			p.Renamed(id, name)
			return nil
		}
		if err != nil {
			return m.failed("rename", err)
		}
		return nil
	})
}

// renamedMirror updates the mirror at once (the daemon's answer is the
// renamed session); session.updated confirms it later.
func (m *Model) renamedMirror(s state.SessionInfo, name string) {
	if s.ID == "" {
		s = m.s.Info()
		s.Name = name
	}
	ch := m.s.RefreshInfo(s)
	m.tr.Sync(m.s, ch)
	m.syncDialogs(ch)
}

// Claude Code 2.1.337's /rename texts (u4s).
const (
	renameNoConversation = "Couldn't generate a name: no conversation yet. Usage: /rename <name>"
	renameEmpty          = "That name is empty once invisible characters are removed. Usage: /rename <name>"
)

// gateSessionGenerateName: session.generate_name; gateSessionNameUnique:
// session.update {unique}.
const (
	gateSessionGenerateName = "session_generate_name"
	gateSessionNameUnique   = "session_name_unique"
)

// renameCommand is Claude Code 2.1.337's /rename [name] (u4s, jxc): every
// outcome is a system record. Without a name it generates one from the
// conversation; a name only of invisible characters is refused; a name
// another live session holds gets a suffix; the model reads a meta
// message naming the session (not for a generated name).
func (m *Model) renameCommand(args string) tea.Cmd {
	if strings.TrimSpace(args) == "" {
		if !m.gate(gateSessionGenerateName) {
			// An older daemon cannot generate a name: ask for one.
			return m.Push(&kit.Input{
				InputID: "rename", Heading: "Rename session", Label: "New session name: ",
				Submit: func(v string) tea.Cmd { return m.renameCommand(v) },
			})
		}
		return call(m, "session.generate_name", map[string]any{"session_id": m.sid()}, func(m *Model, r struct {
			Name string `json:"name"`
		}, err error) tea.Cmd {
			name := cleanSessionName(r.Name)
			if err != nil || name == "" {
				return m.record("rename", args, renameNoConversation, recSystem, noticeFallback(renameNoConversation))
			}
			return m.renameTo(args, name, true)
		})
	}
	name := cleanSessionName(args)
	if name == "" {
		return m.record("rename", args, renameEmpty, recSystem, noticeFallback(renameEmpty))
	}
	return m.renameTo(args, name, false)
}

// renameTo renames this session to name (asked: the user's words, or a
// generated name).
func (m *Model) renameTo(args, name string, generated bool) tea.Cmd {
	params := map[string]any{"session_id": m.sid(), "name": name}
	unique := m.gate(gateSessionNameUnique)
	if unique {
		params["unique"] = true
	}
	return call(m, "session.update", params, func(m *Model, s state.SessionInfo, err error) tea.Cmd {
		if err != nil {
			return m.failed("rename", err)
		}
		m.renamedMirror(s, name)
		got := name
		if unique && s.Name != "" {
			got = s.Name // another live session held name
		}
		text := "Session renamed to: " + got
		if got != name {
			text += " (\"" + name + "\" is held by another live session on this machine)"
		}
		var meta []string
		if !generated {
			meta = []string{renameMeta(got, name)}
		}
		return m.recordMeta("rename", args, text, recSystem, noticeFallback(text), meta)
	})
}

// renameMeta is Claude Code's meta message of a rename (Qhc).
func renameMeta(name, requested string) string {
	n, r := escapeMetaName(name), escapeMetaName(requested)
	if name == requested {
		return "The user named this session \"" + n + "\". This may indicate the session's focus or intent."
	}
	return "The user asked to name this session \"" + r + "\"; another live session on this machine already holds that name, so this session is \"" + n + "\". The requested name may indicate the session's focus or intent."
}

// escapeMetaName is Claude Code's N5: &, < and > as entities, control
// characters and line separators as numeric references.
func escapeMetaName(s string) string {
	s = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
	var b strings.Builder
	for _, r := range s {
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) || r == 0x2028 || r == 0x2029 {
			fmt.Fprintf(&b, "&#%d;", r)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// cleanSessionName is Claude Code's Fl: trimmed, at most 200 characters,
// runs of control and format characters as one space (a lone zero-width
// joiner between non-ASCII letters is kept), trimmed again.
func cleanSessionName(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > 200 {
		r = r[:200]
	}
	invisible := func(c rune) bool {
		return unicode.IsControl(c) || unicode.Is(unicode.Cf, c) || c == 0x2028 || c == 0x2029
	}
	var b strings.Builder
	for i := 0; i < len(r); {
		if !invisible(r[i]) {
			b.WriteRune(r[i])
			i++
			continue
		}
		j := i
		joiner := rune(0)
		for j < len(r) && invisible(r[j]) {
			if r[j] == 0x200C || r[j] == 0x200D {
				if joiner == 0 {
					joiner = r[j]
				} else {
					joiner = -1
				}
			}
			j++
		}
		keep := joiner > 0 && i > 0 && j < len(r) && (nonASCIILetter(r[i-1]) || nonASCIILetter(r[j]))
		if keep {
			b.WriteRune(joiner)
		} else {
			b.WriteRune(' ')
		}
		i = j
	}
	return strings.TrimSpace(b.String())
}

func nonASCIILetter(c rune) bool { return c > 0x7f && !unicode.IsSpace(c) }

// loadPreview fetches a session's conversation for the picker's preview
// pane.
func (m *Model) loadPreview(id string) tea.Cmd {
	link, ctx := m.o.Link, m.ctx
	o := m.trOptions()
	return async(func() func(*Model) tea.Cmd {
		pane, err := previewPane(ctx, link, id, o)
		return func(m *Model) tea.Cmd {
			if p, ok := m.dlg.Get(resume.ID).(*resume.Picker); ok {
				p.SetPane(id, pane, err)
			}
			return nil
		}
	})
}

// previewPane loads session id without attaching to it and returns its
// conversation as Claude Code 2.1.358's preview draws it: the detailed
// view (a time and model row over each answer), header first (live,
// captures/cc-2.1.358/sessions/resume-preview.txt).
func previewPane(ctx context.Context, link daemonlink.Link, id string, o transcript.Options) (*resume.Pane, error) {
	var out struct {
		Session   state.SessionInfo `json:"session"`
		Items     []state.Item      `json:"items"`
		Turns     []state.Turn      `json:"turns"`
		Approvals []state.Approval  `json:"approvals"`
	}
	if err := link.Call(ctx, "session.snapshot", map[string]any{"session_id": id, "tail_items": -1}, &out); err != nil || out.Session.ID == "" {
		// A daemon without session.snapshot: the messages alone.
		out.Session.ID = id
		if err := link.Call(ctx, "conversation.list", map[string]any{"session_id": id, "limit": 500}, &out); err != nil {
			return nil, err
		}
	}
	st := state.New()
	st.Load(state.Snapshot{Session: out.Session, Items: out.Items, Turns: out.Turns})
	pane := &resume.Pane{}
	for _, it := range out.Items {
		switch it.Type {
		case state.ItemUser, state.ItemAssistant:
			pane.Messages++
		case ItemLocalCommand:
			// A command kept as user messages is two: the command and
			// its output (Claude Code counts `/effort medium` so).
			if lc := localCommandOf(&it); lc.Display == "" && !lc.clearRecord() {
				pane.Messages += 2
			}
		default:
			continue
		}
		if it.CreatedAt.After(pane.Updated) {
			pane.Updated = it.CreatedAt
		}
	}
	o.Detailed, o.Focus, o.Chat, o.Motion, o.Hyperlinks = true, false, false, 0, false
	o.FromLabel, o.Auto, o.Thumbs = "", nil, nil
	if out.Session.WorkspacePath != "" {
		o.Workspace = out.Session.WorkspacePath
	}
	tr := transcript.New()
	pane.Rows = func(w int) []string { return tr.Rows(st, w, o) }
	return pane, nil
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
