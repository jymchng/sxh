// Package statusline renders the footer row, the persistent warning row
// and toasts (design §2.1 rows 9–10).
//
// The footer is a list of registered segments. Each segment renders from a
// Ctx (the session mirror plus local UI facts) and has a priority; at
// narrow widths the lowest-priority left segments are dropped first.
// Later features add segments (agents, background tasks, pending
// approvals …) with RegisterSegment and warnings with RegisterWarning,
// each in its own file.
package statusline

import (
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Ctx is what segments render from. Views are pure: time is Now.
type Ctx struct {
	S      *state.Session // nil before attach
	Theme  *theme.Theme
	Glyphs *term.GlyphSet
	Now    time.Time
	// Keys returns the display keys bound to an action ("" if unbound), so
	// hints follow rebinding.
	Keys func(action string) string
	// Gate reports daemon feature gates.
	Gate func(name string) bool
	// Local UI facts.
	ComposerEmpty bool
	Busy          bool   // a turn is active (running or waiting)
	Chord         string // pending chord prefix, e.g. "ctrl+x"
	Role          string // attachment role
	Narrow        bool   // set by Footer when segments had to be dropped
	// Input is the composer's input mode: "shell", "search", "vim-insert",
	// "vim-normal", "vim-visual" or "" (plain).
	Input string
	// Value returns a named local value published by an app feature
	// ("" when unknown).
	Value func(name string) string
}

func (c Ctx) key(action, fallback string) string {
	if c.Keys != nil {
		if k := c.Keys(action); k != "" {
			return k
		}
		return ""
	}
	return fallback
}

func (c Ctx) gate(name string) bool { return c.Gate != nil && c.Gate(name) }

// Val is a nil-safe Value call.
func (c Ctx) Val(name string) string {
	if c.Value == nil {
		return ""
	}
	return c.Value(name)
}

// StatePriority separates state segments from hints: a left segment with
// a lower Priority (the permission mode, a request waiting) reports state
// and is never dropped for a toast; the others (key hints, todos) are
// hints, which a toast outranks.
const StatePriority = 15

// ValInterruptVerb names the verb of the interrupt hint (`esc to <verb>`);
// empty means "interrupt".
const ValInterruptVerb = "interrupt.verb"

// minToast is the fewest cells a toast is cut to beside a state segment;
// narrower, the toast takes the row alone.
const minToast = 12

// maxToastRows is the most footer rows FooterRows gives a toast.
const maxToastRows = 2

// Segment is one footer segment.
type Segment struct {
	Name string
	// Priority orders left segments (lower = more important, shown first
	// and dropped last). Right segments are ordered the same way, joined
	// with " · ".
	Priority int
	Right    bool
	// Detail is an optional suffix dropped first at narrow widths (e.g.
	// "(shift+tab to cycle)" after the mode).
	Render func(c Ctx) (text, detail string)
}

// Warning renders a persistent warning ("" = none). Lower Priority wins;
// only one warning row is shown.
type Warning struct {
	Name     string
	Priority int
	Render   func(c Ctx) string
}

var (
	mu       sync.RWMutex
	segments []Segment
	warnings []Warning
)

// RegisterSegment adds a footer segment (call from init()).
func RegisterSegment(s Segment) {
	mu.Lock()
	defer mu.Unlock()
	segments = append(segments, s)
	sort.SliceStable(segments, func(i, j int) bool { return segments[i].Priority < segments[j].Priority })
}

// RegisterWarning adds a warning source (call from init()).
func RegisterWarning(w Warning) {
	mu.Lock()
	defer mu.Unlock()
	warnings = append(warnings, w)
	sort.SliceStable(warnings, func(i, j int) bool { return warnings[i].Priority < warnings[j].Priority })
}

func snapshot() ([]Segment, []Warning) {
	mu.RLock()
	defer mu.RUnlock()
	return append([]Segment(nil), segments...), append([]Warning(nil), warnings...)
}

const sep = " · "

// Footer renders the footer row: two-column margin, left segments, and
// either the toast or the right status right-aligned with a 2-column
// right margin. Exactly one line of at most w cells.
func Footer(c Ctx, toast string, w int) string {
	segs, _ := snapshot()
	type part struct {
		text, detail string
		state        bool
	}
	var left []part
	var right []string
	for _, s := range segs {
		t, d := s.Render(c)
		if t == "" {
			continue
		}
		if s.Right {
			right = append(right, t)
		} else {
			left = append(left, part{t, d, s.Priority < StatePriority})
		}
	}
	join := func(ps []part, details bool) string {
		var out []string
		for _, p := range ps {
			t := p.text
			if details && p.detail != "" {
				t += " " + p.detail
			}
			out = append(out, t)
		}
		return strings.Join(out, c.Theme.Render(theme.Subtle, sep))
	}
	rightText := ""
	if toast != "" {
		rightText = c.Theme.Render(theme.Subtle, term.Sanitize(toast, term.Inline))
	} else if text, ok := rightOverride(c); ok {
		rightText = text // already styled (command.go)
	} else if len(right) > 0 {
		rightText = c.Theme.Render(theme.Subtle, strings.Join(right, sep))
	}
	const margin = 2
	avail := w - margin
	// Try with details, then without, then drop low-priority segments.
	for details := true; ; details = false {
		l := join(left, details)
		if fits(l, rightText, avail) {
			return compose(l, rightText, w)
		}
		if !details {
			break
		}
	}
	for n := len(left) - 1; n >= 1; n-- {
		l := join(left[:n], false)
		if fits(l, rightText, avail) {
			return compose(l, rightText, w)
		}
	}
	if toast != "" {
		// A toast outranks every hint ("Press Ctrl-C again to exit" must
		// show at 40 columns) but not a state segment (the permission
		// mode): keep the most important state segment, drop the hints,
		// and cut the toast to the room left.
		// Every state segment that fits stays (the mode, `◎ /goal
		// active`, a request waiting), the least important dropped first.
		var states []part
		for _, p := range left {
			if p.state {
				states = append(states, p)
			}
		}
		room := w - 2*margin - 2
		l := "" // too narrow for any: the toast alone
		for n := len(states); n >= 1; n-- {
			if s := join(states[:n], false); room-term.Width(s)-2 >= minToast {
				l = s
				room -= term.Width(s) + 2
				break
			}
		}
		t := term.TruncateWith(term.Sanitize(toast, term.Inline), max(room, 1), "…")
		return compose(l, c.Theme.Render(theme.Subtle, t), w)
	}
	// Drop the right status before the most important left segment.
	l := join(left[:min(1, len(left))], false)
	return term.Truncate("  "+l, w)
}

// FooterRows is Footer for the main screen: one row, except that a toast
// the row would cut (`permission modes needs daemon support (…)` at 40
// columns) wraps onto a second row instead, beside the most important
// state segment when there is room, so narrow terminals show it whole.
// Never more than maxToastRows rows; a toast longer than that ends in
// "…". Each row is at most w cells.
func FooterRows(c Ctx, toast string, w int) []string {
	one := Footer(c, toast, w)
	t := term.Sanitize(toast, term.Inline)
	if t == "" || strings.Contains(term.StripANSI(one), t) {
		return []string{one}
	}
	const margin = 2
	states := stateSegments(c)
	for len(states) > 0 && w-margin-term.Width("  "+strings.Join(states, c.Theme.Render(theme.Subtle, sep))+"  ") < minToast {
		states = states[:len(states)-1] // drop the least important first
	}
	if len(states) > 0 {
		lead := "  " + strings.Join(states, c.Theme.Render(theme.Subtle, sep)) + "  "
		if rows := wrapRows(t, w-margin-term.Width(lead)); len(rows) <= maxToastRows {
			pad := strings.Repeat(" ", term.Width(lead))
			out := make([]string, len(rows))
			for i, r := range rows {
				p := pad
				if i == 0 {
					p = lead
				}
				out[i] = p + c.Theme.Render(theme.Subtle, r)
			}
			return out
		}
	}
	avail := max(w-2*margin, 1)
	rows := wrapRows(t, avail)
	if len(rows) > maxToastRows {
		last := strings.Join(rows[maxToastRows-1:], " ")
		rows = append(rows[:maxToastRows-1], term.TruncateWith(last, avail, "…"))
	}
	for i, r := range rows {
		rows[i] = "  " + c.Theme.Render(theme.Subtle, r)
	}
	return rows
}

// wrapRows word-wraps s to rows of at most w cells (at least one cell).
func wrapRows(s string, w int) []string { return term.Wrap(s, max(w, 1)) }

// stateSegments are the state segments' texts, most important first:
// the ones a toast hides only when there is no room for them.
func stateSegments(c Ctx) []string {
	segs, _ := snapshot()
	var out []string
	for _, s := range segs {
		if s.Right || s.Priority >= StatePriority {
			continue
		}
		if t, _ := s.Render(c); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func fits(left, right string, avail int) bool {
	lw, rw := term.Width(left), term.Width(right)
	if rw == 0 {
		return lw <= avail
	}
	return lw+2+rw+2 <= avail
}

func compose(left, right string, w int) string {
	line := "  " + left
	if right == "" {
		return term.Truncate(line, w)
	}
	gap := w - 2 - term.Width(line) - term.Width(right)
	if gap < 2 {
		return term.Truncate(line, w)
	}
	return line + strings.Repeat(" ", gap) + right
}

// WarningRow renders the highest-priority warning as `  ⚠ <text>` ("" when
// none).
func WarningRow(c Ctx, w int) string {
	_, ws := snapshot()
	for _, wr := range ws {
		if t := wr.Render(c); t != "" {
			return term.Truncate("  "+c.Theme.Render(theme.Warning, c.Glyphs.Warning+" "+term.Sanitize(t, term.Inline)), w)
		}
	}
	return ""
}

// Toasts holds at most one transient message (design §2.1 toasts). A
// toast shows on the notifications row above the composer (NoticeRows),
// except a footer toast (ShowFooter), which replaces the footer.
type Toasts struct {
	text   string
	until  time.Time // zero = until the next key
	footer bool
}

// Show replaces the current toast; d <= 0 means "until the next key".
func (t *Toasts) Show(text string, now time.Time, d time.Duration) {
	t.show(text, now, d, false)
}

// ShowFooter is Show for a message that replaces the footer row, as
// Claude Code's `Press Ctrl-C again to exit` does.
func (t *Toasts) ShowFooter(text string, now time.Time, d time.Duration) {
	t.show(text, now, d, true)
}

// InFooter reports that the current toast replaces the footer.
func (t *Toasts) InFooter() bool { return t.footer }

func (t *Toasts) show(text string, now time.Time, d time.Duration, footer bool) {
	t.text, t.footer = text, footer
	if d > 0 {
		t.until = now.Add(d)
	} else {
		t.until = time.Time{}
	}
}

// Current returns the visible toast at now.
func (t *Toasts) Current(now time.Time) string {
	if t.text == "" {
		return ""
	}
	if !t.until.IsZero() && !now.Before(t.until) {
		return ""
	}
	return t.text
}

// Deadline is when the toast expires (zero if none or keyed).
func (t *Toasts) Deadline() time.Time {
	if t.text == "" {
		return time.Time{}
	}
	return t.until
}

// KeyPressed drops "until the next key" toasts.
func (t *Toasts) KeyPressed() {
	if t.until.IsZero() {
		t.text = ""
	}
}

// Clear drops the toast.
func (t *Toasts) Clear() { t.text = "" }
