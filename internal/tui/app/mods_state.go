package app

// Mods (area 5): the TUI side of Claude Code's mods. The daemon runs the
// hooks modules and sends what they draw and say; this file keeps the
// client's mirror (internal/tui/mods.Store) in step with the daemon's
// mods.* events and asks for the drawings of hooked render sites.
//
// Protocol (sxh-plan §3, docs/protocol/mods.md): mods.list at attach;
// events mods.changed, mods.invalidate, mods.toast, mods.status,
// mods.pane, mods.client_call, mods.client_module (live), and the
// durable mods.notice, mods.log, mods.placed and
// mods.hot_reload_question, which become rows of the conversation.

import (
	"encoding/json"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/mods"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// modsUI is the per-model mods state.
type modsUI struct {
	st *mods.Store
	// listed: mods.list answered for the session in sid.
	sid    string
	listed bool
	// keyQ holds the key presses waiting on ui.key hooks (in order).
	keyQ []tea.KeyPressMsg
	// keyWait: a ui.key round trip is in flight; bypass lets the key
	// it released go on past the hooks.
	keyWait bool
	bypass  bool
	// clients runs Client surface modules.
	clients *mods.ClientHost
	// frame counts animation frames (Progress spinners).
	frame int
	// lastW is the width panes were seated at.
	lastW int
	// bar are the `place: 'bar'` lines by key; barShown is the text
	// put on the notifications row.
	bar      []mods.ToastSpec
	barShown string
	// hotReload is the question on screen.
	hotReload string
	// deco are the plugins' runs over the prompt draft (mods_deco.go).
	deco *promptDeco
	// builtinSent are the built-in switches sent, until the settings
	// show them.
	builtinSent map[string]bool
	// pluginSwitched: a plugin or built-in was switched in the open
	// /plugin; closing it runs /reload-plugins (cmd_plugin.go).
	pluginSwitched bool
	// paneSeen is what was last reported of each pane (kind "pane").
	paneSeen map[string]paneSeen
	// live counts the live events that change what mods.list answers
	// (mods.changed, mods.status, mods.pane, a bar toast). A list
	// answer read before one of them (the read lane runs mods.list
	// beside the turn.submit that loads the mods) is older than the
	// screen: it is read again instead of applied.
	live int
	// streamSid is the session whose event stream is subscribed (its
	// last ConnMsg said connected); listWait: the attach's mods.list
	// waits for it. The mods' state reaches a client only as ephemeral
	// events, which a subscription does not replay: what changed
	// before the stream was live (the mods the attach loads and their
	// session.start, which may open a pane) is only in a mods.list
	// read after it, and every change after that read comes as an
	// event.
	streamSid string
	listWait  bool
}

func modsOf(m *Model) *modsUI {
	u := feature[modsUI](m, "mods")
	if u.st == nil {
		u.st = mods.NewStore()
		u.clients = mods.NewClientHost()
	}
	return u
}

// modsOn reports a daemon that runs mods.
func (m *Model) modsOn() bool { return m.gate(string(daemonlink.GateMods)) }

func init() {
	// Every mods.* event has a reducer (the event contract): the
	// durable ones become rows of the conversation, the others are
	// applied by the event hook below.
	for _, t := range []string{"mods.changed", "mods.invalidate", "mods.toast", "mods.status", "mods.pane",
		"mods.client_call", "mods.client_module", "mods.hot_reload_question", "mods.hot_reload_answered"} {
		state.Register(t, func(s *state.Session, e state.Event) state.Change { return state.Change{} })
	}
	state.Register("mods.notice", modNoticeReducer(modNoticeItem))
	state.Register("mods.log", modNoticeReducer(modNoticeItem))
	state.Register("mods.placed", modPlacedReducer)

	RegisterAttachHook(func(m *Model) tea.Cmd {
		u := modsOf(m)
		if !m.modsOn() || m.sid() == "" {
			return nil
		}
		if u.sid != m.sid() {
			u.st.Reset()
			u.sid, u.listed = m.sid(), false
		}
		if u.streamSid != m.sid() {
			u.listWait = true // read once the stream is live (below)
			return nil
		}
		u.listWait = false
		return m.modsList()
	})
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		if !strings.HasPrefix(ev.Type, "mods.") {
			return nil
		}
		return m.modsEvent(ev)
	})
	RegisterUpdateHook(func(m *Model, msg tea.Msg) tea.Cmd {
		var list tea.Cmd
		if c, ok := msg.(daemonlink.ConnMsg); ok {
			list = m.modsStream(c)
		}
		if !m.modsOn() {
			return nil
		}
		return tea.Batch(list, m.modsFetch())
	})
	RegisterDeadlineHook(func(m *Model) time.Time {
		if !m.modsOn() {
			return time.Time{}
		}
		return modsOf(m).st.NextToastChange()
	})
}

// modsStream follows the session's event stream: once it is subscribed
// (a ConnMsg connected for the session, which the stream sends after
// events.subscribe answered), the mods.list an attach left waiting is
// read; a lost stream waits again (a reconnect runs the attach hooks).
func (m *Model) modsStream(c daemonlink.ConnMsg) tea.Cmd {
	u := modsOf(m)
	if c.State != state.ConnConnected {
		u.streamSid = ""
		return nil
	}
	if c.SessionID != "" && c.SessionID != m.sid() {
		return nil
	}
	u.streamSid = m.sid()
	if !u.listWait || !m.modsOn() || m.sid() == "" {
		return nil
	}
	u.listWait = false
	return m.modsList()
}

// modsList reads the session's mods.
//
// The answer replaces the statuses, panes and bar lines the mirror
// holds, so it is applied only when no live mods event came while it
// was on its way: the daemon may have read it before the state that
// event carries (a session's mods load and run session.start inside
// turn.submit, and mods.list runs on the read lane beside it). Such an
// answer is dropped and the list read again; the new read starts after
// the event, so it holds the event's state.
func (m *Model) modsList() tea.Cmd {
	sid := m.sid()
	link, ctx := m.o.Link, m.ctx
	seen := modsOf(m).live
	return func() tea.Msg {
		c, err := daemonlink.ModsList(ctx, link, sid)
		return later(func(m *Model) tea.Cmd {
			if err != nil || m.sid() != sid {
				return nil
			}
			u := modsOf(m)
			if u.live != seen {
				return m.modsList()
			}
			u.listed = true
			u.st.Apply(c)
			m.modsReseat()
			m.modsSyncPluginDialog()
			u.bar = nil
			for _, t := range c.Bar {
				m.modsBar(t)
			}
			return nil
		})
	}
}

// modsReseat seats waiting panes the terminal now has room for.
func (m *Model) modsReseat() {
	u := modsOf(m)
	u.st.Reseat(m.w)
	u.lastW = m.w
}

// modsEvent applies one live mods.* event.
func (m *Model) modsEvent(ev state.Event) tea.Cmd {
	u := modsOf(m)
	switch ev.Type {
	case "mods.changed", "mods.status", "mods.pane", "mods.toast":
		// What a list read before this event would undo (a toast only
		// with place 'bar'; a needless read again is harmless).
		u.live++
	}
	switch ev.Type {
	case "mods.changed":
		// The host's bare notice ({session_id}) comes besides the
		// render layer's full list: a bare one is answered by
		// mods.list, never applied as an empty set.
		var probe map[string]json.RawMessage
		if ev.Decode(&probe) == nil && probe["mods"] == nil {
			return m.modsList()
		}
		var c mods.Changed
		if ev.Decode(&c) == nil {
			u.listed = true
			u.st.Apply(c)
			u.clients.Retain(u.st.Active())
			m.modsReseat()
			m.modsSyncPluginDialog()
		}
	case "mods.invalidate":
		var p daemonlink.ModsInvalidate
		if ev.Decode(&p) == nil {
			u.st.Invalidate(p.Plugin, p.Component, p.RequestID)
		}
	case "mods.status":
		var p mods.StatusEntry
		if ev.Decode(&p) == nil {
			if p.Remove {
				p.Text = ""
			}
			u.st.SetStatus(p.Plugin, p.Text)
		}
	case "mods.toast":
		var p mods.ToastSpec
		if ev.Decode(&p) == nil {
			return m.modsToast(p)
		}
	case "mods.pane":
		var p mods.PaneEvent
		if ev.Decode(&p) == nil {
			return m.modsPane(p.Op, p.Pane)
		}
	case "mods.client_call":
		var p daemonlink.ModsClientCall
		if ev.Decode(&p) == nil {
			return m.modsClientCall(p)
		}
	case "mods.client_module":
		var p daemonlink.ModsClientModule
		if ev.Decode(&p) == nil {
			u.clients.Load(p.Plugin, p.Module, p.Code)
			u.st.Invalidate(p.Plugin, "", "")
		}
	case "mods.hot_reload_question":
		var p daemonlink.ModsHotReloadQuestion
		if ev.Decode(&p) == nil {
			m.modsAskHotReload(p)
		}
	case "mods.hot_reload_answered":
		var p daemonlink.ModsHotReloadAnswered
		if ev.Decode(&p) == nil {
			m.modsHotReloadClosed(p.QuestionID)
		}
	}
	return nil
}

// modsToast shows a toast: a box at the top right of the transcript, or
// with place 'bar' a grey line on the notifications row.
func (m *Model) modsToast(p mods.ToastSpec) tea.Cmd {
	if p.Place == "bar" {
		m.modsBar(p)
		return nil
	}
	modsOf(m).st.Toast(p, m.now)
	return nil
}

// modsBar keeps the bar lines: a key replaces its line, remove takes it
// down; the newest medium line shows, else the newest low one.
func (m *Model) modsBar(p mods.ToastSpec) {
	u := modsOf(m)
	keep := u.bar[:0]
	for _, t := range u.bar {
		if t.Plugin == p.Plugin && t.Key == p.Key {
			continue
		}
		keep = append(keep, t)
	}
	u.bar = keep
	if !p.Remove && p.Text != "" {
		u.bar = append(u.bar, p)
	}
	var show *mods.ToastSpec
	for i := range u.bar {
		t := &u.bar[i]
		if show == nil || t.Priority != "low" || show.Priority == "low" {
			show = t
		}
	}
	switch {
	case show != nil:
		d := mods.DefaultToast
		if show.TimeoutMs > 0 {
			d = time.Duration(show.TimeoutMs) * time.Millisecond
		}
		m.toasts.Show(show.Text, m.now, d)
		u.barShown = show.Text
	case u.barShown != "" && m.toasts.Current(m.now) == u.barShown:
		m.toasts.Show("", m.now, 0)
		u.barShown = ""
	}
}

// modsPane opens or closes a pane ($.ui.open, $.ui.close).
func (m *Model) modsPane(op string, p mods.PaneSpec) tea.Cmd {
	u := modsOf(m)
	switch op {
	case "close":
		u.st.Close(p.ID)
		return nil
	case "state":
		// What a client seated (mods.ui_event kind pane) never opens a
		// pane: a report that crossed the person's close must not bring
		// the closed pane back.
		if u.st.Pane(p.ID) == nil {
			return nil
		}
	case "open":
	default:
		return nil
	}
	// The daemon keeps pluginPanes.asked and says where it seated the
	// pane (is_placed, asked).
	pane := u.st.Open(p, m.w, m.now)
	if pane.Seated && p.Focus && m.comp.Empty() && u.st.Focus.Area == "" {
		m.modsFocusPane(pane.ID)
	}
	return nil
}

// modsNoticeItem builds the conversation row of a notice event.
func modNoticeItem(id, sid string, seq int64, at time.Time, n daemonlink.ModsNotice) state.Item {
	content, _ := json.Marshal(n)
	return state.Item{ID: id, SessionID: sid, Type: itemModNotice, Content: content, Seq: seq, CreatedAt: at}
}

func modNoticeReducer(build func(id, sid string, seq int64, at time.Time, n daemonlink.ModsNotice) state.Item) state.Reducer {
	return func(s *state.Session, e state.Event) state.Change {
		var n daemonlink.ModsNotice
		if e.Decode(&n) != nil || strings.TrimSpace(n.Text) == "" {
			return state.Change{}
		}
		it := build("mod-notice-"+e.ID, s.Info().ID, e.Sequence, e.OccurredAt, n)
		return s.PutLocalItem(&it)
	}
}

func modPlacedReducer(s *state.Session, e state.Event) state.Change {
	var p daemonlink.ModsPlaced
	if e.Decode(&p) != nil || p.RequestID == "" {
		return state.Change{}
	}
	content, _ := json.Marshal(p)
	it := state.Item{ID: "mod-placed-" + p.RequestID, SessionID: s.Info().ID, Type: itemModPlaced, Content: content,
		Seq: e.Sequence, CreatedAt: e.OccurredAt}
	return s.PutLocalItem(&it)
}

// Item types of mods rows: a daemon that stores them as history items
// uses the same names.
const (
	itemModNotice = "mod_notice"
	itemModPlaced = "mod_placed"
)
