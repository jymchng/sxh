package app

import (
	"maps"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /color <name|default> tints the composer rules of this session
// (COMP-34). The colour is session metadata ("color"), so every client
// attached to the session shows it; session.update replaces the whole
// metadata map, so the command merges it first.

// metaColor is the session metadata key /color writes.
const metaColor = "color"

// sessionColors are the /color names (Claude Code's prompt colours).
var sessionColors = map[string]ansi.Color{
	"red":    ansi.Red,
	"green":  ansi.Green,
	"yellow": ansi.Yellow,
	"blue":   ansi.Blue,
	"purple": ansi.Magenta,
	"cyan":   ansi.Cyan,
	"orange": ansi.IndexedColor(208),
	"pink":   ansi.IndexedColor(205),
}

// ccColorOrder is Claude Code's order of the colours in /color's hint.
var ccColorOrder = []string{"red", "blue", "green", "yellow", "purple", "orange", "pink", "cyan"}

func colorNames() []string { return slices.Sorted(maps.Keys(sessionColors)) }

func init() {
	commands.Register(&commands.Command{
		Name:        "color",
		ArgHint:     "[" + strings.Join(ccColorOrder, "|") + "|default]",
		Description: "Set the prompt bar color for this session",
		Run: func(h commands.Host, args string) tea.Cmd {
			m := h.(host).m
			return m.setSessionColor(strings.ToLower(strings.TrimSpace(args)))
		},
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(colorSetMsg); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd {
			r := msg.(colorSetMsg)
			if r.err != nil {
				m.toasts.Show("/color failed: "+r.err.Error(), m.now, 6*time.Second)
				return nil
			}
			cs := feature[colorState](m, "color")
			cs.local, cs.set, cs.seen = r.color, true, maps.Clone(m.s.Info().Metadata)
			if r.color == "" {
				m.toasts.Show("Session color reset to default", m.now, 4*time.Second)
			} else {
				m.toasts.Show("Session color set to: "+r.color, m.now, 4*time.Second)
			}
			return nil
		}
	})
}

// colorState remembers the colour this client set: session.updated
// events do not carry metadata yet, so the mirror's metadata stays stale
// until the next attach. The local colour wins while the mirror's
// metadata is unchanged since it was set.
type colorState struct {
	local string
	set   bool
	seen  map[string]string
}

type colorSetMsg struct {
	color string
	info  state.SessionInfo
	err   error
}

func (m *Model) setSessionColor(name string) tea.Cmd {
	if name == "" {
		m.toasts.Show("usage: /color <"+strings.Join(colorNames(), "|")+"|default>", m.now, 5*time.Second)
		return nil
	}
	if name == "default" || name == "reset" || name == "none" {
		name = ""
	} else if _, ok := sessionColors[name]; !ok {
		m.toasts.Show("unknown color "+name+" · one of "+strings.Join(colorNames(), ", ")+", default", m.now, 5*time.Second)
		return nil
	}
	meta := maps.Clone(m.s.Info().Metadata)
	if meta == nil {
		meta = map[string]string{}
	}
	if name == "" {
		delete(meta, metaColor)
	} else {
		meta[metaColor] = name
	}
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return func() tea.Msg {
		var info state.SessionInfo
		err := link.Call(ctx, "session.update", map[string]any{"session_id": sid, "metadata": meta}, &info)
		return colorSetMsg{color: name, info: info, err: err}
	}
}

// sessionColor is the rule style for the session colour, if one is set
// (metadata first, then what this client set).
func (m *Model) sessionColor() (theme.Spec, bool) {
	if m.th.NoColor {
		return theme.Spec{}, false
	}
	meta := m.s.Info().Metadata
	name := meta[metaColor]
	if cs := feature[colorState](m, "color"); cs.set && maps.Equal(cs.seen, meta) {
		name = cs.local
	}
	c, ok := sessionColors[name]
	if !ok {
		return theme.Spec{}, false
	}
	return theme.Spec{FG: c}, true
}
