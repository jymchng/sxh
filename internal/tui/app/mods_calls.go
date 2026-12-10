package app

// Mods (area 5): what the daemon asks this client to do for a mod
// (mods.client_call): the prompt box (prompt.read, fill, paint,
// suggest), the clipboard (ui.copy), the selection (ui.selection), the
// view (ui.view), a terminal notification (ui.notify), a site's scroll
// and focus (ui.scroll, ui.focus). Every call is answered with
// mods.reply.

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/term"
)

func (m *Model) modsReply(callID string, value any, errText string) tea.Cmd {
	link, ctx, sid := m.o.Link, m.ctx, m.sid()
	return func() tea.Msg {
		_ = daemonlink.ModsReply(ctx, link, sid, callID, value, errText)
		return nil
	}
}

// modsClientCall does one call and answers it.
func (m *Model) modsClientCall(c daemonlink.ModsClientCall) tea.Cmd {
	var args map[string]any
	if len(c.Args) > 0 {
		_ = json.Unmarshal(c.Args, &args)
	}
	str := func(k string) string { s, _ := args[k].(string); return s }
	reply := func(v any) tea.Cmd { return m.modsReply(c.CallID, v, "") }
	dialogUp := m.dlg.Top() != nil && m.dlg.Top().Modal()
	switch c.Kind {
	case "prompt.read":
		if dialogUp {
			return reply(map[string]any{"text": "", "cursor": 0})
		}
		return reply(m.promptBox(nil))
	case "prompt.fill":
		if dialogUp {
			return reply(map[string]any{"isFilled": false})
		}
		text := str("text")
		old := m.comp.Value()
		base := 0
		switch str("mode") {
		case "append":
			base = utf8.RuneCountInString(old)
			m.comp.SetValue(old + text)
		case "insert":
			base = m.comp.Cursor()
			m.comp.InsertText(text)
		default:
			m.comp.SetValue(text)
		}
		// cursor: a UTF-16 offset into the whole draft, clamped and
		// moved to its character's start; left out, by mode.
		if f, ok := args["cursor"].(float64); ok {
			v := m.comp.Value()
			m.comp.SetCursor(graphemeStart(v, runeAt(v, int(f))))
		}
		u := modsOf(m)
		u.deco = nil
		if decs := parseDecos(args["decorations"], text, base); len(decs) > 0 {
			u.setDecos(m.comp.Value(), c.Plugin, decs)
		}
		return reply(m.promptBox(map[string]any{"isFilled": true}))
	case "prompt.paint":
		// Nothing paints unless the box reads exactly the text the runs
		// were made for (text may be left out only to clear).
		_, hasText := args["text"]
		if dialogUp || (hasText && str("text") != m.comp.Value()) {
			return reply(m.promptBox(map[string]any{"isPainted": false}))
		}
		v := m.comp.Value()
		modsOf(m).setDecos(v, c.Plugin, parseDecos(args["decorations"], v, 0))
		return reply(m.promptBox(map[string]any{"isPainted": true}))
	case "prompt.suggest":
		if !m.comp.Empty() || m.busy() || dialogUp {
			return reply(map[string]any{"isShown": false})
		}
		st := suggestUI(m)
		st.text = str("text")
		m.comp.SetPlaceholder(st.text)
		return reply(map[string]any{"isShown": true})
	case "ui.copy":
		text := str("text")
		return m.clipboard(text, nil, func(m *Model, how term.CopyMethod, _ any) tea.Cmd {
			if how == copyNone {
				return m.modsReply(c.CallID, map[string]any{"isCopied": false, "reason": "no-channel"}, "")
			}
			return m.modsReply(c.CallID, map[string]any{"isCopied": true}, "")
		})
	case "ui.selection":
		text := m.tr.SelectedText()
		if text == "" {
			return reply(nil)
		}
		return reply(map[string]any{"text": text})
	case "ui.view":
		if id := str("agentId"); id != "" {
			return reply(map[string]any{"deny": "no agent view in this client"})
		}
		return reply(map[string]any{})
	case "ui.notify":
		ch := m.o.TurnNotify
		if ch == "" || ch == term.NotifyNone {
			return reply(map[string]any{"isSent": false, "reason": "disabled"})
		}
		title := str("title")
		if title == "" {
			title = c.Plugin
		}
		seq := term.NotifySeq(term.ResolveNotify(ch, m.getenv), title, str("text"), m.o.Term.InTmux)
		if seq == "" {
			return reply(map[string]any{"isSent": false, "reason": "no-channel"})
		}
		return tea.Batch(tea.Raw(seq), reply(map[string]any{"isSent": true, "channel": "terminal"}))
	case "ui.scroll":
		return reply(m.modsScrollCall(c.Plugin, args))
	case "ui.focus":
		return reply(m.modsFocusCall(c.Plugin, args))
	case "ui.blit":
		modsOf(m).st.Gen++
		return reply(map[string]any{})
	case "session.load":
		// $.session.load: /clear for { messages: [] }, /resume for
		// { id }; the daemon answers the bound id once the switch is
		// made. Never under a turn or a dialog. A branch or rewind from
		// rows waits for the turn to end (mods_load.go).
		if cmd, ok := m.modsLoadRows(c.Plugin, args); ok {
			return tea.Batch(cmd, reply(map[string]any{"started": true}))
		}
		if dialogUp || m.busy() {
			return reply(map[string]any{"skip": "a turn or a dialog is running"})
		}
		id := str("id")
		msgs, hasMsgs := args["messages"].([]any)
		name := ""
		switch {
		case id == "" && hasMsgs && len(msgs) == 0:
			name = "clear"
		case id != "" && !hasMsgs:
			name = "resume"
		default:
			return reply(map[string]any{"skip": "this client binds no conversation from rows"})
		}
		cmd, ok := commands.Lookup(name)
		if !ok {
			return reply(map[string]any{"skip": "no /" + name + " here"})
		}
		return tea.Batch(cmd.Run(host{m}, id), reply(map[string]any{"started": true}))
	}
	return m.modsReply(c.CallID, nil, "no-surface: "+c.Kind)
}

// modsScrollCall moves one of the plugin's panes.
func (m *Model) modsScrollCall(plugin string, args map[string]any) map[string]any {
	in, _ := args["in"].(string)
	st := modsOf(m).st
	p := st.Pane(in)
	if p == nil || p.Plugin != plugin || !p.Seated {
		return map[string]any{"deny": "no open pane " + in + " of this plugin"}
	}
	switch to, _ := args["to"].(string); to {
	case "start":
		p.Scroll = 0
	case "end":
		p.Scroll = 1 << 20
	default:
		if n, ok := args["to"].(float64); ok {
			p.Scroll = max(int(n), 0)
		}
	}
	st.Gen++
	return map[string]any{}
}

// modsFocusCall moves a site's focus ring onto an element.
func (m *Model) modsFocusCall(plugin string, args map[string]any) map[string]any {
	rid, _ := args["requestId"].(string)
	key, _ := args["key"].(string)
	st := modsOf(m).st
	area := "pane"
	if rid == bandRequestID || strings.EqualFold(rid, "band") {
		area = "band"
	}
	if st.Focus.Area != area || (area == "pane" && st.Focus.Pane != rid) {
		return map[string]any{"deny": "the site does not hold the keys"}
	}
	d := m.modsFocusedDrawing()
	if d == nil {
		return map[string]any{"deny": "nothing drawn"}
	}
	for _, c := range d.Controls {
		if c.Key == key && c.Plugin == plugin {
			st.Focus.Key = key
			st.Gen++
			return map[string]any{}
		}
	}
	return map[string]any{"deny": "no element " + key}
}

// promptBox is the box as PromptBox reads it (text, and the caret in
// UTF-16 code units) over the fields in v.
func (m *Model) promptBox(v map[string]any) map[string]any {
	if v == nil {
		v = map[string]any{}
	}
	t := m.comp.Value()
	v["text"], v["cursor"] = t, utf16At(t, m.comp.Cursor())
	return v
}
