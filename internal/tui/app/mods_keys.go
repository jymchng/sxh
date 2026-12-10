package app

// Mods (area 5): keys. `ctrl+x tab` moves the focus prompt → band →
// each pane → prompt, `ctrl+x x` closes the focused pane, `ctrl+x
// ctrl+a` folds the band (Claude Code's abovePrompt:focus, pane:close,
// abovePrompt:toggle). While the band or a pane has the focus, keys go
// to its controls: Tab and arrows move the ring, Enter presses or
// submits, Esc returns to the prompt. A key that a mod's ui.key hook can
// hear waits at most 50 ms for the hooks before it goes on.

import (
	"context"
	"encoding/json"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/mods"
)

// Mods actions (Claude Code's keybinding names).
const (
	actPanelFocus keymap.Action = "abovePrompt:focus"
	actPaneClose  keymap.Action = "pane:close"
	actBandToggle keymap.Action = "abovePrompt:toggle"
	actPaneNext   keymap.Action = "pane:next"
	actPanePrev   keymap.Action = "pane:previous"
)

// featureModsPanels gates the ? panel's panel hints: a band or a pane
// is on screen.
const featureModsPanels = "tui:mods_panels"

func init() {
	keymap.RegisterAction(keymap.ActionInfo{Name: actPanelFocus, Description: "Move the focus to the band above the prompt, then each open pane, then back to the prompt"})
	keymap.RegisterAction(keymap.ActionInfo{Name: actPaneClose, Description: "Close the focused pane"})
	keymap.RegisterAction(keymap.ActionInfo{Name: actBandToggle, Description: "Fold or unfold the band above the prompt"})
	keymap.RegisterAction(keymap.ActionInfo{Name: actPaneNext, Description: "Show the next open pane"})
	keymap.RegisterAction(keymap.ActionInfo{Name: actPanePrev, Description: "Show the previous open pane"})
	keymap.RegisterBinding(keymap.Binding{Context: keymap.Global, Keys: "ctrl+x tab", Action: actPanelFocus,
		Help: "to focus next panel", Feature: featureModsPanels, Order: 250})
	keymap.RegisterBinding(keymap.Binding{Context: keymap.Global, Keys: "ctrl+x x", Action: actPaneClose,
		Help: "to close focused panel", Feature: featureModsPanels, Order: 260})
	keymap.RegisterBinding(keymap.Binding{Context: keymap.Global, Keys: "ctrl+x ctrl+a", Action: actBandToggle})

	clientGates[featureModsPanels] = func(m *Model) bool {
		if !m.modsOn() {
			return false
		}
		st := modsOf(m).st
		return len(st.Seated()) > 0 || st.Hooked(siteBand)
	}
	RegisterActionHandler(actPanelFocus, func(m *Model, _ string) tea.Cmd { return m.modsFocusNext() })
	RegisterActionHandler(actPaneClose, func(m *Model, _ string) tea.Cmd { return m.modsCloseFocused() })
	RegisterActionHandler(actBandToggle, func(m *Model, _ string) tea.Cmd { return m.modsToggleBand() })
	RegisterActionHandler(actPaneNext, func(m *Model, _ string) tea.Cmd { return m.modsCyclePane(1) })
	RegisterActionHandler(actPanePrev, func(m *Model, _ string) tea.Cmd { return m.modsCyclePane(-1) })

	RegisterKeyHook(func(m *Model, msg tea.KeyPressMsg, a keymap.Action) (tea.Cmd, bool) {
		if !m.modsOn() {
			return nil, false
		}
		switch a {
		case actPanelFocus, actPaneClose, actBandToggle, actPaneNext, actPanePrev:
			// Run here: a later hook (Tab's thinking hint) would take
			// the chord's last key.
			return actionHandlers[a](m, msg.String()), true
		}
		return m.modsKey(msg, a)
	})
	// The band that went away gives the focus back to the prompt
	// (capture 20).
	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd {
		if !m.modsOn() {
			return nil
		}
		st := modsOf(m).st
		switch st.Focus.Area {
		case "band":
			p := m.modsPlan(m.w, m.h)
			if st.Collapsed || !st.Hooked(siteBand) || p.inline != nil {
				st.Focus = mods.Focus{}
			} else if s, ok := m.bandSite(p); ok {
				if a, fresh, _ := st.Answer(s.key); fresh && (a == nil || a.Engine) {
					st.Focus = mods.Focus{}
				}
			}
		case "pane":
			if p := st.Pane(st.Focus.Pane); p == nil || !p.Seated {
				st.Focus = mods.Focus{}
			}
		}
		return m.modsReportPanes()
	})
}

// modsAreas lists the focus ring's stops after the prompt: the band (when
// drawn), then each seated pane.
func (m *Model) modsAreas() []mods.Focus {
	st := modsOf(m).st
	p := m.modsPlan(m.w, m.h)
	var out []mods.Focus
	if rows := m.modsBandRows(p); len(rows) > 0 && !st.Collapsed {
		out = append(out, mods.Focus{Area: "band"})
	}
	for _, pane := range []*mods.Pane{p.dock, p.inline} {
		if pane != nil {
			out = append(out, mods.Focus{Area: "pane", Pane: pane.ID})
		}
	}
	return out
}

// modsFocusNext is ctrl+x tab: prompt → band → panes → prompt.
func (m *Model) modsFocusNext() tea.Cmd {
	if !m.modsOn() {
		return nil
	}
	st := modsOf(m).st
	areas := m.modsAreas()
	next := 0
	if st.Focus.Area != "" {
		next = len(areas)
		for i, a := range areas {
			if a.Area == st.Focus.Area && a.Pane == st.Focus.Pane {
				next = i + 1
			}
		}
	}
	if next >= len(areas) {
		st.Focus = mods.Focus{}
		return nil
	}
	to := areas[next]
	if to.Area == "band" {
		st.Focus.EnterArea("band", "", m.modsBandDrawing(m.modsPlan(m.w, m.h)))
	} else {
		m.modsFocusPane(to.Pane)
	}
	return m.modsFocusEvent()
}

// modsFocusPane gives the focus to a seated pane.
func (m *Model) modsFocusPane(id string) {
	st := modsOf(m).st
	p := m.modsPlan(m.w, m.h)
	var d *mods.Drawing
	for _, pane := range []*mods.Pane{p.dock, p.inline} {
		if pane != nil && pane.ID == id {
			d, _, _ = m.modsPaneDrawing(p, pane)
		}
	}
	st.Focus.EnterArea("pane", id, d)
}

// modsCloseFocused is ctrl+x x: the focused pane closes.
func (m *Model) modsCloseFocused() tea.Cmd {
	if !m.modsOn() {
		return nil
	}
	st := modsOf(m).st
	if st.Focus.Area != "pane" {
		return nil
	}
	pane := st.Pane(st.Focus.Pane)
	if pane == nil {
		return nil
	}
	st.Focus = mods.Focus{}
	return m.modsPaneClosed(pane)
}

// modsPaneClosed: the person closed a pane. It goes to the daemon as
// mods.ui_event kind close (ui.close, origin person): the pane goes when
// mods.pane op close comes back, and stays if a hook keeps it. A daemon
// that cannot take it (an error) leaves the close to the TUI.
func (m *Model) modsPaneClosed(p *mods.Pane) tea.Cmd {
	ev := daemonlink.ModsUIEvent{SessionID: m.sid(), Kind: "close", Plugin: p.Plugin, Component: sitePane, RequestID: p.ID, Origin: "person"}
	link, ctx, id := m.o.Link, m.ctx, p.ID
	return func() tea.Msg {
		_, err := daemonlink.ModsSendUIEvent(ctx, link, ev)
		if err == nil {
			return nil
		}
		return later(func(m *Model) tea.Cmd {
			modsOf(m).st.Close(id)
			return nil
		})
	}
}

// paneSeen is what the TUI last reported of a pane (kind "pane").
type paneSeen struct{ placed, shown, focused bool }

// modsReportPanes tells the daemon what it seated (mods.ui_event kind
// pane), for $.ui.panes() and the other clients, when it changed.
func (m *Model) modsReportPanes() tea.Cmd {
	u := modsOf(m)
	if u.paneSeen == nil {
		u.paneSeen = map[string]paneSeen{}
	}
	p := m.modsPlan(m.w, m.h)
	var cmds []tea.Cmd
	live := map[string]bool{}
	for _, pane := range u.st.Panes {
		live[pane.ID] = true
		shown := (p.dock != nil && p.dock.ID == pane.ID) || (p.inline != nil && p.inline.ID == pane.ID)
		now := paneSeen{placed: pane.Seated, shown: shown, focused: u.st.Focus.Area == "pane" && u.st.Focus.Pane == pane.ID}
		if was, ok := u.paneSeen[pane.ID]; ok && was == now {
			continue
		}
		u.paneSeen[pane.ID] = now
		cmds = append(cmds, m.modsUIEvent(daemonlink.ModsUIEvent{Kind: "pane", Plugin: pane.Plugin, Component: sitePane, RequestID: pane.ID,
			IsPlaced: daemonlink.BoolPtr(now.placed), IsShown: daemonlink.BoolPtr(now.shown), IsFocused: daemonlink.BoolPtr(now.focused)}))
	}
	for id := range u.paneSeen {
		if !live[id] {
			delete(u.paneSeen, id)
		}
	}
	return tea.Batch(cmds...)
}

// modsToggleBand is ctrl+x ctrl+a and the `[-]` mark: the band folds to
// one row, or opens again; the focus goes back to the prompt.
func (m *Model) modsToggleBand() tea.Cmd {
	if !m.modsOn() {
		return nil
	}
	st := modsOf(m).st
	if !st.Hooked(siteBand) {
		return nil
	}
	st.Collapsed = !st.Collapsed
	if st.Focus.Area == "band" {
		st.Focus = mods.Focus{}
	}
	st.Invalidate("", siteBand, "")
	return nil
}

// modsCyclePane brings another open pane to the front.
func (m *Model) modsCyclePane(step int) tea.Cmd {
	st := modsOf(m).st
	seated := st.Seated()
	if len(seated) < 2 {
		return nil
	}
	st.Rotate(step)
	return nil
}

// modsFocusEvent raises ui.focus for the element that took the ring.
func (m *Model) modsFocusEvent() tea.Cmd {
	st := modsOf(m).st
	if st.Focus.Key == "" || !st.EventHooked("ui.focus") {
		return nil
	}
	comp, rid, plugin := m.modsFocusSite()
	return m.modsUIEvent(daemonlink.ModsUIEvent{Kind: "focus", Plugin: plugin, Component: comp, RequestID: rid, Element: st.Focus.Key, Origin: "person"})
}

// modsFocusSite names the focused site.
func (m *Model) modsFocusSite() (component, requestID, plugin string) {
	st := modsOf(m).st
	switch st.Focus.Area {
	case "band":
		_, c := m.modsFocusedControl()
		if c != nil {
			plugin = c.Plugin
		}
		return siteBand, bandRequestID, plugin
	case "pane":
		if p := st.Pane(st.Focus.Pane); p != nil {
			plugin = p.Plugin
		}
		return sitePane, st.Focus.Pane, plugin
	}
	return "Prompt", "site:prompt", ""
}

// modsFocusedDrawing is the focused area's drawing.
func (m *Model) modsFocusedDrawing() *mods.Drawing {
	st := modsOf(m).st
	p := m.modsPlan(m.w, m.h)
	switch st.Focus.Area {
	case "band":
		return m.modsBandDrawing(p)
	case "pane":
		for _, pane := range []*mods.Pane{p.dock, p.inline} {
			if pane != nil && pane.ID == st.Focus.Pane {
				d, _, _ := m.modsPaneDrawing(p, pane)
				return d
			}
		}
	}
	return nil
}

func (m *Model) modsFocusedControl() (*mods.Drawing, *mods.Control) {
	d := m.modsFocusedDrawing()
	if d == nil {
		return nil, nil
	}
	key := modsOf(m).st.Focus.Key
	for i := range d.Controls {
		if d.Controls[i].Key == key {
			return d, &d.Controls[i]
		}
	}
	return d, nil
}

// modsKey routes a key: to the focused band or pane, or through the
// ui.key hooks at the prompt.
func (m *Model) modsKey(msg tea.KeyPressMsg, a keymap.Action) (tea.Cmd, bool) {
	u := modsOf(m)
	st := u.st
	key := msg.String()
	if st.Focus.Area == "" {
		// Digit hotkeys of the band work from an empty prompt.
		if m.comp.Empty() && len(msg.Text) == 1 && msg.Text[0] >= '0' && msg.Text[0] <= '9' {
			if d := m.modsBandDrawing(m.modsPlan(m.w, m.h)); d != nil {
				for _, c := range d.Controls {
					if c.Kind == "Button" && c.Hotkey == msg.Text {
						return m.modsPress(siteBand, bandRequestID, c), true
					}
				}
			}
		}
		return m.modsKeyHook(msg, a)
	}
	if u.keyWait || len(u.keyQ) > 0 {
		u.keyQ = append(u.keyQ, msg)
		return nil, true
	}
	comp, rid, plugin := m.modsFocusSite()
	k, ctrl, shift, meta := mods.KeyName(key)
	ev := mods.KeyEvent{Key: k, Ctrl: ctrl, Shift: shift, Meta: meta, Component: comp, RequestID: rid, Plugin: plugin, Action: string(a)}
	if !u.bypass && st.KeyHooked(ev) {
		u.keyQ = append(u.keyQ, msg)
		return m.modsSendKey(ev), true
	}
	u.bypass = false
	return m.modsAreaKey(msg), true
}

// modsKeyHook sends a prompt key the ui.key hooks can hear.
func (m *Model) modsKeyHook(msg tea.KeyPressMsg, a keymap.Action) (tea.Cmd, bool) {
	u := modsOf(m)
	if u.bypass {
		u.bypass = false
		return nil, false
	}
	if u.keyWait || len(u.keyQ) > 0 {
		u.keyQ = append(u.keyQ, msg)
		return nil, true
	}
	if len(u.st.Keys) == 0 {
		return nil, false
	}
	k, ctrl, shift, meta := mods.KeyName(msg.String())
	ev := mods.KeyEvent{Key: k, Ctrl: ctrl, Shift: shift, Meta: meta, Component: "Prompt", RequestID: "site:prompt", Action: string(a)}
	if !u.st.KeyHooked(ev) {
		return nil, false
	}
	u.keyQ = append(u.keyQ, msg)
	return m.modsSendKey(ev), true
}

// modsSendKey raises ui.key, bounded by 50 ms; the answer releases the
// queued keys.
func (m *Model) modsSendKey(ev mods.KeyEvent) tea.Cmd {
	u := modsOf(m)
	u.keyWait = true
	link, ctx, sid := m.o.Link, m.ctx, m.sid()
	return func() tea.Msg {
		cctx, cancel := context.WithTimeout(ctx, mods.KeyBound)
		defer cancel()
		more, _ := json.Marshal(map[string]any{"ctrl": ev.Ctrl, "shift": ev.Shift, "meta": ev.Meta})
		res, err := daemonlink.ModsSendUIEvent(cctx, link, daemonlink.ModsUIEvent{SessionID: sid, Kind: "key",
			Plugin: ev.Plugin, Component: ev.Component, RequestID: ev.RequestID, Key: ev.Name(), Action: ev.Action, Event: more})
		return later(func(m *Model) tea.Cmd {
			u := modsOf(m)
			u.keyWait = false
			if len(u.keyQ) == 0 {
				return nil
			}
			first := u.keyQ[0]
			rest := u.keyQ[1:]
			u.keyQ = nil
			var cmds []tea.Cmd
			if err != nil || !res.Taken {
				u.bypass = true
				cmds = append(cmds, m.handleKey(first))
				u.bypass = false
			}
			for _, k := range rest {
				cmds = append(cmds, m.handleKey(k))
			}
			return tea.Batch(cmds...)
		})
	}
}

// modsAreaKey hands a key to the focused band or pane.
func (m *Model) modsAreaKey(msg tea.KeyPressMsg) tea.Cmd {
	u := modsOf(m)
	st := u.st
	d, c := m.modsFocusedControl()
	comp, rid, _ := m.modsFocusSite()
	// A Client that listens for keys takes them (Esc returns the focus).
	if c != nil && c.Kind == "Client" && msg.String() != "esc" {
		k, ctrl, shift, meta := mods.KeyName(msg.String())
		if msg.Text != "" {
			k = msg.Text
		}
		if u.clients.Key(mods.Site{Plugin: c.Plugin, Component: comp, RequestID: rid}, c.Key, mods.KeyEvent{Key: k, Ctrl: ctrl, Shift: shift, Meta: meta}) {
			st.Gen++
			return nil
		}
	}
	pane := st.Focus.Area == "pane"
	in := st.Focus.HandleKey(d, msg.String(), msg.Text, pane)
	_, c = m.modsFocusedControl()
	switch in.Kind {
	case "leave":
		p := st.Pane(st.Focus.Pane)
		st.Focus = mods.Focus{}
		if pane && p != nil && p.CloseOnEscape {
			return m.modsPaneClosed(p)
		}
		return nil
	case "moved":
		return m.modsFocusEvent()
	case "scroll":
		if p := st.Pane(st.Focus.Pane); p != nil {
			was := p.Scroll
			switch in.Scroll {
			case mods.ScrollTop:
				p.Scroll = 0
			case mods.ScrollBottom:
				p.Scroll = 1 << 20
			default:
				p.Scroll = max(p.Scroll+in.Scroll, 0)
			}
			st.Gen++
			by := p.Scroll - was
			if st.EventHooked("ui.scroll") {
				return m.modsUIEvent(daemonlink.ModsUIEvent{Kind: "scroll", Plugin: p.Plugin, Component: sitePane, RequestID: p.ID,
					Offset: daemonlink.IntPtr(p.Scroll), By: daemonlink.IntPtr(by), Origin: "person"})
			}
		}
		return nil
	case "press":
		if c != nil {
			return m.modsPress(comp, rid, *c)
		}
	case "input", "submit", "select":
		if c != nil {
			return m.modsField(comp, rid, *c, in)
		}
	}
	return nil
}

// modsPress raises ui.press for a Button (or runs a Client module's own
// handler).
func (m *Model) modsPress(comp, rid string, c mods.Control) tea.Cmd {
	u := modsOf(m)
	if c.Client != "" {
		u.clients.Press(mods.Site{Plugin: c.Plugin, Component: comp, RequestID: rid}, c.Client, c.Key, "press", "")
		u.st.Gen++
		return nil
	}
	return m.modsUIEvent(daemonlink.ModsUIEvent{Kind: "press", Plugin: c.Plugin, Component: comp, RequestID: rid, Element: c.Key})
}

// modsField raises ui.input (change or submit) or ui.select.
func (m *Model) modsField(comp, rid string, c mods.Control, in mods.Intent) tea.Cmd {
	u := modsOf(m)
	if c.Client != "" {
		u.clients.Press(mods.Site{Plugin: c.Plugin, Component: comp, RequestID: rid}, c.Client, c.Key, in.Kind, in.Value)
		u.st.Gen++
		return nil
	}
	ev := daemonlink.ModsUIEvent{Kind: "input", Plugin: c.Plugin, Component: comp, RequestID: rid, Element: c.Key, Value: daemonlink.StrPtr(in.Value)}
	switch in.Kind {
	case "input":
		if !c.Node.Has("onInput") {
			return nil
		}
		ev.InputKind = "change"
	case "submit":
		ev.InputKind = "submit"
	case "select":
		ev.Kind = "select"
	}
	return m.modsUIEvent(ev)
}

// modsUIEvent sends a ui.* event; its answer needs nothing more (the
// daemon invalidates what the handler changed).
func (m *Model) modsUIEvent(ev daemonlink.ModsUIEvent) tea.Cmd {
	ev.SessionID = m.sid()
	link, ctx := m.o.Link, m.ctx
	return func() tea.Msg {
		_, _ = daemonlink.ModsSendUIEvent(ctx, link, ev)
		return nil
	}
}

// modsClientEvents sends what Client instances posted (ui.message) and
// how they failed (ui.fault).
func (m *Model) modsClientEvents() tea.Cmd {
	evs := modsOf(m).clients.Events()
	if len(evs) == 0 {
		return nil
	}
	var cmds []tea.Cmd
	for _, e := range evs {
		ev := daemonlink.ModsUIEvent{Plugin: e.Plugin, Component: e.Component, RequestID: e.RequestID, Element: e.Element, Surface: "terminal"}
		if e.Kind == "fault" {
			ev.Kind = "fault"
			ev.Event, _ = json.Marshal(map[string]any{"module": e.Module, "phase": e.Phase, "reason": e.Err})
		} else {
			ev.Kind = "message"
			ev.Event, _ = json.Marshal(map[string]any{"module": e.Module, "data": json.RawMessage(e.Data)})
		}
		cmds = append(cmds, m.modsUIEvent(ev))
	}
	return tea.Batch(cmds...)
}
