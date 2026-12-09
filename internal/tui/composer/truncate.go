package composer

import (
	"fmt"
	"strings"
)

// An over-long draft (Claude Code's g1o): past TruncateAt characters,
// the draft shows its first and last TruncateKeep/2 characters and a
// `[...Truncated text #N +L lines...]` token for the middle. The token
// is a unit like a collapsed paste and stands for its text when the
// prompt is sent.
const (
	TruncateAt   = 10000
	TruncateKeep = 1000
)

// truncateLong replaces the middle of an over-long draft with a token.
func (m *Model) truncateLong() {
	if len(m.buf) <= TruncateAt {
		return
	}
	from, to := TruncateKeep/2, len(m.buf)-TruncateKeep/2
	// A token is never cut: one that straddles an edge stays outside.
	for _, sp := range m.chipSpans() {
		if sp.start < from && sp.end > from {
			from = sp.end
		}
		if sp.start < to && sp.end > to {
			to = sp.start
		}
	}
	if to <= from {
		return
	}
	// Images inside the middle would be lost with it: leave the draft.
	if len(m.imageSpans(m.buf[from:to])) > 0 {
		return
	}
	middle := m.expand(m.buf[from:to]) // collapsed pastes inside it, in full
	m.pasteN++
	n := m.pasteN
	m.pastes[n] = middle
	token := []rune(fmt.Sprintf("[...Truncated text #%d +%d lines...]", n, strings.Count(middle, "\n")))
	cur := m.cur
	switch {
	case cur >= to:
		cur += from + len(token) - to
	case cur > from:
		cur = from + len(token)
	}
	nb := make([]rune, 0, from+len(token)+len(m.buf)-to)
	nb = append(append(append(nb, m.buf[:from]...), token...), m.buf[to:]...)
	m.buf, m.cur = nb, cur
}
