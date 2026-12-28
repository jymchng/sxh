package transcript

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// ScrollPos is a saved viewport position: following, or the block key
// and line of the first row. It is what the app keeps per session (tui/94:
// a reattach comes back where the user was) and around transcript mode.
type ScrollPos struct {
	Follow bool
	Key    string
	Off    int
}

// Scroll returns the current position.
func (m *Model) Scroll() ScrollPos {
	if m.follow {
		return ScrollPos{Follow: true}
	}
	p := m.top()
	if p.i >= len(m.blocks) || len(m.blocks) == 0 {
		return ScrollPos{Follow: true}
	}
	return ScrollPos{Key: m.blocks[p.i].key, Off: p.off}
}

// HasKey reports whether a block of that key is loaded.
func (m *Model) HasKey(key string) bool {
	if !m.built && m.s != nil {
		m.rebuild()
	}
	_, ok := m.index[key]
	return ok
}

// SetScroll restores a saved position; an unknown key (the item is gone)
// or a following position goes to the bottom. Unread counts restart.
func (m *Model) SetScroll(p ScrollPos) {
	m.newMsgs = 0
	if p.Follow || p.Key == "" {
		m.follow = true
		return
	}
	if !m.built && m.s != nil {
		m.rebuild()
	}
	i, ok := m.index[p.Key]
	if !ok {
		m.follow = true
		return
	}
	m.follow = false
	m.anchorIdx, m.anchorKey, m.anchorOff = i, p.Key, max(p.Off, 0)
}

// PageFullUp scrolls up one viewport (space/b in transcript mode, minus
// one line of overlap).
func (m *Model) PageFullUp() { m.ScrollBy(-max(m.h-1, 1)) }

// PageFullDown scrolls down one viewport.
func (m *Model) PageFullDown() { m.ScrollBy(max(m.h-1, 1)) }

// PlainText renders the whole transcript of s at width w with options o
// as plain text (no styles, no links), the form written to the terminal
// scrollback by `[` and opened in $EDITOR by `v`. It does not touch the
// viewport, the render cache or the search of m (whose observed reasoning
// it includes).
func (m *Model) PlainText(s *state.Session, w int, o Options) string {
	o.Hyperlinks = false
	var b strings.Builder
	for _, l := range m.Rows(s, w, o) {
		b.WriteString(strings.TrimRight(ansi.Strip(l), " "))
		b.WriteByte('\n')
	}
	return strings.TrimRight(b.String(), "\n") + "\n"
}

// Rows renders the whole transcript of s at width w with options o:
// every row, styled, with the blank rows between the blocks (the
// /resume picker's preview pane scrolls over them). Like PlainText it
// leaves m's viewport, cache and search alone.
func (m *Model) Rows(s *state.Session, w int, o Options) []string {
	tmp := New()
	if s == m.s {
		tmp.thoughts = m.thoughts
	}
	tmp.s = s
	tmp.Sync(s, state.Change{Reset: true})
	o = o.withDefaults()
	tmp.s, tmp.w, tmp.o, tmp.header, tmp.detailed = s, max(w, 1), o, o.Header, o.Detailed
	tmp.rebuild()
	var out []string
	for i := range tmp.blocks {
		ls := tmp.lines(i) // once per block: the cache key is not free
		if len(ls) == 0 {
			continue
		}
		for range tmp.gapBefore(i) {
			out = append(out, "")
		}
		out = append(out, ls...)
	}
	return out
}

// NearTop reports whether the view is within one screen of the first
// row (PERF-HIST-05: the app then loads the previous page of older
// items). Following, the view's top is the bottom-aligned top.
func (m *Model) NearTop() bool {
	if m.s == nil || m.h <= 0 || !m.built {
		return false
	}
	p := m.bottomTop()
	if !m.follow {
		p = m.top()
	}
	return m.move(p, -m.h) == (pos{})
}
