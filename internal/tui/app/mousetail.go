package app

import (
	"regexp"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

// A mouse report split across two reads on a slow link (D348-23,
// Claude Code 2.1.348): the input reader gives up on the sequence after
// its escape timeout, so the first part arrives as an unknown sequence
// ("\x1b[<35;61;") or as Alt+[ then "<35;61;" as keys, and the rest as
// keys ("29M"). Claude Code 2.1.351 (live, probe-tui) neither types
// the rest into the prompt nor takes the escape as Esc, whatever the
// gap: the pieces are dropped. sxh drops them the same way: after such
// a start, the digits and semicolons that follow and the final M or m
// are swallowed; any other key ends the report and is handled as usual.

// mouseTailWindow bounds how long after the start the rest of a report
// is waited for: a slow link delivers it within this time, while typed
// digits much later are text again.
const mouseTailWindow = 3 * time.Second

// sgrStart is a mouse report cut before its final byte.
var sgrStart = regexp.MustCompile(`^\x1b\[<[0-9;]*$`)

type mouseTail struct {
	// on: a report's start was seen and its rest is being dropped.
	on bool
	// altBracket: an Alt+[ arrived that may start a report; held until
	// the next key says ("<": a report; anything else: replayed).
	altBracket *tea.KeyPressMsg
	// lt: "<" was seen after the start.
	lt    bool
	since time.Time
	// escAt is when a plain Esc arrived: a report cut right after its
	// escape arrives as Esc, then "[<35;61;29M" as keys, whose "[" is
	// held as altBracket is.
	escAt time.Time
}

// filterMouseTail returns the messages to handle in place of msg (nil
// when msg is swallowed).
func (m *Model) filterMouseTail(msg tea.Msg) []tea.Msg {
	t := &m.ti.tail
	now := m.clock.Now()
	if (t.on || t.altBracket != nil) && now.Sub(t.since) > mouseTailWindow {
		held := t.altBracket
		*t = mouseTail{}
		if held != nil {
			return append([]tea.Msg{*held}, m.filterMouseTail(msg)...)
		}
	}
	switch msg := msg.(type) {
	case uv.UnknownEvent:
		if sgrStart.MatchString(string(msg)) {
			*t = mouseTail{on: true, lt: true, since: now}
			return nil
		}
	case tea.KeyPressMsg:
		k := msg.Key()
		if t.altBracket != nil {
			held := *t.altBracket
			if k.Text == "<" && k.Mod == 0 {
				*t = mouseTail{on: true, lt: true, since: now}
				return nil
			}
			*t = mouseTail{}
			return append([]tea.Msg{held}, m.filterMouseTail(msg)...)
		}
		if t.on {
			switch {
			case k.Mod&^tea.ModShift == 0 && len(k.Text) == 1 && (k.Text[0] >= '0' && k.Text[0] <= '9' || k.Text[0] == ';'):
				return nil
			case k.Text == "M" || k.Text == "m":
				*t = mouseTail{}
				return nil
			}
			*t = mouseTail{}
			return []tea.Msg{msg}
		}
		escAt := t.escAt
		t.escAt = time.Time{}
		if k.Code == '[' && (k.Mod == tea.ModAlt || k.Mod == 0 && !escAt.IsZero() && now.Sub(escAt) <= mouseTailWindow) {
			held := msg
			*t = mouseTail{altBracket: &held, since: now}
			return nil
		}
		if k.Code == tea.KeyEscape && k.Mod == 0 {
			t.escAt = now
		}
	}
	return []tea.Msg{msg}
}
