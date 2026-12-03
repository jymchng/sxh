package app

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// host adapts the Model to commands.Host.
type host struct{ m *Model }

var _ commands.Host = host{}

func (h host) Session() *state.Session { return h.m.s }
func (h host) Gate(name string) bool   { return h.m.gate(name) }
func (h host) Toast(text string)       { h.m.toasts.Show(text, h.m.now, 4*time.Second) }
func (h host) Push(d dialogs.Dialog) tea.Cmd {
	return h.m.Push(d)
}
func (h host) Submit(text string) tea.Cmd { return h.m.sendPrompt(text, false) }
func (h host) Interrupt() tea.Cmd {
	if h.m.s.ActiveTurn() == nil {
		h.Toast("No turn is running")
		return nil
	}
	return h.m.interrupt()
}
func (h host) Exit() tea.Cmd              { return quit }
func (h host) Commands() []commands.Entry { return commands.Entries(h.m.gate) }
func (h host) NewSession() tea.Cmd        { return h.m.newSession() }
func (h host) StatusLines() [][2]string   { return h.m.statusLines() }

// statusLines is the /status report: only facts the TUI knows.
func (m *Model) statusLines() [][2]string {
	info := m.s.Info()
	name := info.Name
	if name == "" {
		name = "(unnamed)"
	}
	rows := [][2]string{
		{"Version", "sxh " + m.o.Version},
		{"sxh-daemon", nonEmpty(m.o.Caps.Version, "unknown")},
		{"Socket", m.o.Socket},
		{"Client ID", m.o.Link.ClientID()},
		{"Role", string(m.o.Role)},
		{"Connection", m.s.Conn().State.String()},
		{"", ""},
		{"Session", name},
		{"Session ID", info.ID},
		{"Status", info.Status},
		{"Workspace", info.WorkspacePath},
	}
	if v := m.s.Model(); v != "" {
		p := m.s.Provider()
		if p != "" {
			v += " · " + p
		}
		rows = append(rows, [2]string{"Model", v})
	}
	if mode := m.s.PermissionMode(); mode != "" {
		rows = append(rows, [2]string{"Permission mode", mode})
	}
	if u := m.s.Usage(); u.Known {
		rows = append(rows, [2]string{"Tokens", fmt.Sprintf("%d in · %d out · %d calls", u.Input, u.Output, u.Calls)})
	}
	turns := m.s.Turns()
	rows = append(rows, [2]string{"Turns", fmt.Sprint(len(turns))})
	if q := len(m.s.QueuedTurns()) + len(m.queue); q > 0 {
		rows = append(rows, [2]string{"Queued", fmt.Sprint(q)})
	}
	rows = append(rows, [2]string{"", ""}, [2]string{"Features", strings.Join(m.o.Caps.FeatureList(), ", ")})
	return rows
}

func nonEmpty(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

// newSessionMsg carries a freshly created and attached session.
type newSessionMsg struct {
	snap state.Snapshot
	err  error
}

// newSession creates a session in the same workspace, attaches with the
// same role and swaps the mirror (/clear). The old session keeps running
// in sxh-daemon and stays resumable.
func (m *Model) newSession() tea.Cmd {
	link, ctx, role := m.o.Link, m.ctx, m.o.Role
	ws := m.s.Info().WorkspacePath
	old := m.s.ID()
	return func() tea.Msg {
		info, err := link.CreateSession(ctx, "", ws, newIdemKey())
		if err != nil {
			return newSessionMsg{err: err}
		}
		snap, err := link.Attach(ctx, info.ID, role)
		if err != nil {
			return newSessionMsg{err: err}
		}
		_ = link.Detach(ctx, old)
		return newSessionMsg{snap: snap}
	}
}

func init() {
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(newSessionMsg); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd {
			r := msg.(newSessionMsg)
			if r.err != nil {
				m.toasts.Show("new session failed: "+r.err.Error(), m.now, 6*time.Second)
				return nil
			}
			return m.swapSession(r.snap)
		}
	})
}

// swapSession replaces the mirror with a new attached session and restarts
// the stream for it.
func (m *Model) swapSession(snap state.Snapshot) tea.Cmd {
	conn := m.s.Conn()
	m.s = state.New()
	ch := m.s.Load(snap)
	m.s.SetConn(conn)
	m.queue, m.pending = nil, nil
	for _, d := range m.dlg.All() {
		m.dlg.Remove(d.ID())
	}
	m.comp.SetSession(m.s.ID())
	m.tr = newTranscript()
	m.tr.Sync(m.s, ch)
	m.toasts.Show("New session · the previous one stays in sxh-daemon", m.now, 4*time.Second)
	if m.restream != nil {
		m.restream(m.s.ID(), m.s.Cursor())
	}
	return m.runAttachHooks()
}
