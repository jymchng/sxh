package app

import (
	"maps"
	"math/rand/v2"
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

func init() {
	commands.Register(&commands.Command{
		Name:        "color",
		ArgHint:     "[" + strings.Join(ccColorOrder, "|") + "|default]",
		Description: "Set the prompt bar color for this session",
		Complete: commands.First(func(commands.Host) []commands.Completion {
			return commands.Values(append(append([]string(nil), ccColorOrder...), "default")...)
		}),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := h.(host).m
			return m.setSessionColor(args)
		},
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(colorSetMsg); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd {
			r := msg.(colorSetMsg)
			if r.err != nil {
				return m.recordFailed("color", r.args, "/color", r.err)
			}
			cs := feature[colorState](m, "color")
			cs.local, cs.set, cs.seen = r.color, true, maps.Clone(m.s.Info().Metadata)
			txt := "Session color set to: " + r.color
			if r.color == "" {
				txt = "Session color reset to default"
			}
			return m.recordColor(r.args, txt)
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
	args  string
	color string
	info  state.SessionInfo
	err   error
}

// colorResets are the /color words that reset the colour (Claude Code's).
var colorResets = []string{"default", "reset", "none", "gray", "grey"}

// recordColor keeps a /color outcome as Claude Code does: every result is
// a system record.
func (m *Model) recordColor(args, text string) tea.Cmd {
	return m.record("color", args, text, recSystem, toastFallback(text, 4*time.Second))
}

// setSessionColor is /color [args]: no argument picks a random colour,
// as Claude Code does.
func (m *Model) setSessionColor(args string) tea.Cmd {
	name := strings.ToLower(strings.TrimSpace(args))
	if name == "" {
		name = ccColorOrder[rand.IntN(len(ccColorOrder))]
	}
	if slices.Contains(colorResets, name) {
		name = ""
	} else if _, ok := sessionColors[name]; !ok {
		return m.recordColor(args, `"`+name+`" isn't an available color. Options: `+strings.Join(ccColorOrder, ", ")+", default")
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
		return colorSetMsg{args: args, color: name, info: info, err: err}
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
