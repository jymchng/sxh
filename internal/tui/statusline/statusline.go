// Package statusline renders the footer row, the persistent warning row
// and toasts (design §2.1 rows 9–10).
//
// The footer is a list of registered segments. Each segment renders from a
// Ctx (the session mirror plus local UI facts) and has a priority, which
// orders it. The row is laid out as Claude Code 2.1.337 lays out its
// footer (docs/cc-parity/footer-parity.md): the state segments (the
// permission mode, the background-tasks pill) never shrink, and the key
// hints after them are cut with "…" when the row is too narrow.
// Later features add segments (agents, background tasks, pending
// approvals …) with RegisterSegment and warnings with RegisterWarning,
// each in its own file.
package statusline

import (
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"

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
	// ToastLead is the leading part of the notice that carries a colour
	// of its own, ToastTone (Toasts.Lead); "" draws the whole notice dim.
	ToastLead string
	ToastTone theme.Token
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
// a lower Priority (the permission mode, a request waiting, the
// background-tasks pill) reports state: it is never cut for a hint or a
// toast. The others (key hints, todos) are hints, cut with "…" from the
// end of the row when it is too narrow.
const StatePriority = 15

// HintPriority is where the key hints start (`esc to interrupt`,
// `ctrl+t to hide tasks`, `? for shortcuts`, `← for agents`,
// `↓ to manage`). Claude Code shows none of them while the composer
// holds a draft (its showKeyHints / showHint are off then): a left
// segment with Priority >= HintPriority is hidden while the composer is
// not empty, unless the footer has the focus (ValFocus).
const HintPriority = 20

// Segment names Footer knows.
const (
	// InterruptSegment is `esc to interrupt`: the cycle hint after the
	// mode shows only when this hint fits beside it.
	InterruptSegment = "interrupt"
	// AgentsLeadSegment is the agents hint of a session that runs in the
	// background (registered by the hub package): it stands before the
	// key hints, and `? for shortcuts` is not shown beside it.
	AgentsLeadSegment = "agents.lead"
	// TasksSegment is the background-tasks pill (`1 shell`, registered by
	// the hub package): with it Claude Code shows neither the cycle hint
	// after a mode nor `? for shortcuts`.
	TasksSegment = "tasks"
)

// ValFocus names the focused footer pill ("" while the composer has the
// focus). It is hub.ValFocus; the app publishes it.
const ValFocus = "tui5.focus"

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
	// Priority orders left segments (lower = shown first). Below
	// StatePriority a segment is state and never cut; from HintPriority
	// on it is a key hint, hidden while the composer holds a draft. Right
	// segments are ordered the same way, joined with " · ".
	Priority int
	Right    bool
	// Exclusive makes the segment the whole left side while it shows
	// (`! for shell mode`).
	Exclusive bool
	// Fallback marks a hint shown only when no key hint precedes it and
	// there is no background-tasks pill (`? for shortcuts`).
	Fallback bool
	// Detail is an optional suffix shown only when the row has room for
	// it (e.g. "(shift+tab to cycle)" after the mode).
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

// part is one rendered left segment.
type part struct {
	name, text, detail string
	state              bool
}

// parts renders the segments that show: the left ones in order, and the
// right ones' texts. It applies the visibility rules that span segments:
// an Exclusive segment stands alone, key hints hide behind a draft, and a
// Fallback hint gives way to any other key hint and to the tasks pill.
func parts(c Ctx, segs []Segment) (left []part, right []string) {
	draft := !c.ComposerEmpty && c.Val(ValFocus) == ""
	hint, pill := false, false
	var fallbacks []int
	var alone *part
	for _, s := range segs {
		if !s.Right && s.Priority >= HintPriority && draft {
			continue
		}
		t, d := s.Render(c)
		if t == "" {
			continue
		}
		switch {
		case s.Right:
			right = append(right, t)
			continue
		case s.Exclusive:
			if alone == nil {
				alone = &part{s.Name, t, d, true}
			}
		case s.Fallback:
			if hint {
				continue
			}
			fallbacks = append(fallbacks, len(left))
		case s.Priority >= HintPriority:
			hint = true
		}
		if s.Name == TasksSegment {
			pill = true
		}
		left = append(left, part{s.Name, t, d, s.Priority < StatePriority})
	}
	if alone != nil {
		return []part{*alone}, right
	}
	// Claude Code 2.1.339: `/tasks to see subagents` is a key hint too
	// (`⏸ manual mode on · /tasks to see subagents · ← for agents`).
	sub := false
	for _, p := range left {
		sub = sub || p.name == "subagents.hint" || p.name == AgentsLeadSegment
	}
	if pill || sub {
		for i := len(fallbacks) - 1; i >= 0; i-- {
			left = append(left[:fallbacks[i]], left[fallbacks[i]+1:]...)
		}
	}
	if pill {
		// Claude Code: no cycle hint after the mode beside the pill
		// (`⏵⏵ accept edits on · 1 shell · ↓ to manage`).
		for i := range left {
			if left[i].name == "mode" {
				left[i].detail = ""
			}
		}
	}
	return left, right
}

// joinParts joins segments with the dim " · ".
func joinParts(c Ctx, ps []part, details bool) string {
	return strings.Join(tokens(c, ps, details), "")
}

// tokens are the styled pieces of a row: the segments (with their
// details when asked) and the dim " · " between them, at the odd indexes.
func tokens(c Ctx, ps []part, details bool) []string {
	dsep := c.Theme.Render(theme.Subtle, sep)
	out := make([]string, 0, 2*len(ps))
	for i, p := range ps {
		if i > 0 {
			out = append(out, dsep)
		}
		t := p.text
		if details && p.detail != "" {
			t += " " + p.detail
		}
		out = append(out, t)
	}
	return out
}

// cut lays tokens out in at most w cells. What does not fit is cut: with
// a tail the row ends in it (Claude Code's truncated hints: the first
// w-1 cells, then "…"); without one the row is clipped at the edge and
// never ends on a separator. Each token keeps its own styling whole.
// whole reports that nothing was cut.
// wordFit is the width of the longest run of whole words of s that fits
// in w cells (w itself when the first word does not fit).
func wordFit(s string, w int) int {
	best, cur := 0, 0
	for i, r := range s {
		if r == ' ' && cur <= w {
			best = term.Width(s[:i])
		}
		cur = term.Width(s[:i]) + term.Width(string(r))
		if cur > w {
			break
		}
	}
	if cur <= w {
		return w
	}
	if best == 0 {
		return w
	}
	return best
}

func cut(toks []string, w int, tail string) (line string, whole bool) {
	return cutAt(toks, w, tail, false)
}

// cutWords clips the state segments alone at a word.
func cutWords(toks []string, w int) (string, bool) { return cutAt(toks, w, "", true) }

func cutAt(toks []string, w int, tail string, words bool) (line string, whole bool) {
	total := 0
	for _, t := range toks {
		total += term.Width(t)
	}
	if total <= w {
		return strings.Join(toks, ""), true
	}
	budget := w - term.Width(tail)
	var b strings.Builder
	for i, t := range toks {
		n := term.Width(t)
		if tail == "" && i%2 == 1 && budget-n <= 0 {
			break // a clipped row never ends on a separator
		}
		if n <= budget {
			b.WriteString(t)
			budget -= n
			continue
		}
		if budget > 0 {
			if words && i == 0 {
				// Claude Code 2.1.341 (live, 12 columns: `⏵⏵ auto`): the
				// clipped state wraps at words, its first line shown.
				budget = wordFit(ansi.Strip(t), budget)
			}
			b.WriteString(ansi.Truncate(t, budget, ""))
		}
		break
	}
	if w >= term.Width(tail) {
		b.WriteString(tail)
	}
	return b.String(), false
}

// layoutLeft lays the left segments out in avail cells, as Claude Code
// 2.1.337 does (`XEe`):
//
//   - The state segments never shrink. Their details (the cycle hint)
//     show when the state segments with their details, plus
//     ` · esc to interrupt…` while that hint shows, fit in avail:
//     `⏵⏵ accept edits on (shift+tab to cycle)` from 43 columns,
//     `… (shift+tab to cycle) · esc to interrupt` from 63.
//   - The hints follow, joined with " · ", and are cut with "…" at the
//     end of the row: `⏵⏵ accept edits on · 1 shell · ↓ to mana…`.
//   - With no room for a hint the state segments are clipped at the edge.
//
// whole reports that nothing was cut.
func layoutLeft(c Ctx, left []part, avail int) (line string, whole bool) {
	var states, hints []part
	interrupt := ""
	for _, p := range left {
		if p.state {
			states = append(states, p)
			continue
		}
		if p.name == InterruptSegment {
			interrupt = p.text
		}
		hints = append(hints, p)
	}
	details := true
	need := term.Width(joinParts(c, states, true))
	if interrupt != "" {
		need += term.Width(sep) + term.Width(interrupt) + term.Width(c.Glyphs.Ellipsis)
	}
	if need > avail {
		details = false
	}
	lead := tokens(c, states, details)
	if len(hints) == 0 {
		return cutWords(lead, avail)
	}
	room := avail
	if len(lead) > 0 {
		room -= term.Width(strings.Join(lead, "")) + term.Width(sep)
	}
	if room < 1 {
		l, _ := cutWords(lead, avail)
		return l, false
	}
	h, whole := cut(tokens(c, hints, true), room, c.Theme.Render(theme.Subtle, c.Glyphs.Ellipsis))
	if len(lead) > 0 {
		return strings.Join(lead, "") + c.Theme.Render(theme.Subtle, sep) + h, whole
	}
	return h, whole
}

// Footer renders the footer row: two-column margin, left segments, and
// either the toast or the right status right-aligned with a 2-column
// right margin. Exactly one line of at most w cells.
func Footer(c Ctx, toast string, w int) string {
	segs, _ := snapshot()
	left, right := parts(c, segs)
	rightText := ""
	if toast != "" {
		rightText = c.Theme.Render(theme.Subtle, term.Sanitize(toast, term.Inline))
	} else if text, ok := rightOverride(c); ok {
		rightText = text // already styled (command.go)
	} else if len(right) > 0 {
		rightText = c.Theme.Render(theme.Subtle, strings.Join(right, sep))
	}
	const margin = 2
	if toast != "" {
		return toastFooter(c, left, toast, rightText, w)
	}
	if rightText != "" {
		// The right status keeps its place while the state segments fit
		// beside it; the hints are cut first.
		room := w - 2*margin - 2 - term.Width(rightText)
		var states []part
		for _, p := range left {
			if p.state {
				states = append(states, p)
			}
		}
		if l, whole := layoutLeft(c, left, room); whole || (len(states) > 0 && term.Width(joinParts(c, states, false)) <= room) {
			return compose(l, rightText, w)
		}
	}
	// Claude Code pads the row two columns on each side.
	l, _ := layoutLeft(c, left, w-2*margin)
	return term.Truncate("  "+l, w)
}

// toastFooter is the footer with a toast on its right (not used by the
// main screen, where a toast shows on the notifications row or replaces
// the footer).
func toastFooter(c Ctx, left []part, toast, rightText string, w int) string {
	join := func(ps []part, details bool) string { return joinParts(c, ps, details) }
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
	left, _ := parts(c, segs)
	var out []string
	for _, p := range left {
		if p.state {
			out = append(out, p.text)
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
	// lead is the prefix of text drawn in tone (ShowLead).
	lead string
	tone theme.Token
	// queued are low-priority notices waiting for the row (ShowQueued).
	queued []queuedToast
}

type queuedToast struct {
	text string
	d    time.Duration
}

// ShowLead is Show for a notice whose first words carry a colour of
// their own, as Claude Code's `bash blocked by auto mode` (error) before
// the dim ` · /permissions · Auto mode: …`.
func (t *Toasts) ShowLead(lead string, tone theme.Token, rest string, now time.Time, d time.Duration) {
	t.show(lead+rest, now, d, false)
	t.lead, t.tone = lead, tone
}

// Lead returns the coloured prefix of the current toast and its tone
// ("" when the toast has none).
func (t *Toasts) Lead() (string, theme.Token) { return t.lead, t.tone }

// Show replaces the current toast; d <= 0 means "until the next key".
func (t *Toasts) Show(text string, now time.Time, d time.Duration) {
	t.show(text, now, d, false)
}

// ShowQueued is Show for a low-priority notice (Claude Code's priority
// "low", such as "1 teammate started"): it waits until the notice on the
// row expires, then shows for d. A notice of the same text already
// waiting is replaced.
func (t *Toasts) ShowQueued(text string, now time.Time, d time.Duration) {
	if t.Current(now) == "" {
		t.show(text, now, d, false)
		return
	}
	for i, q := range t.queued {
		if q.text == text {
			t.queued[i].d = d
			return
		}
	}
	t.queued = append(t.queued, queuedToast{text, d})
}

// ReplaceQueued replaces the text of a notice on the row or waiting
// (old to new), keeping its time; false when there is none.
func (t *Toasts) ReplaceQueued(old, new string, now time.Time) bool {
	if t.Current(now) == old {
		t.text = new
		return true
	}
	for i, q := range t.queued {
		if q.text == old {
			t.queued[i].text = new
			return true
		}
	}
	return false
}

// ShowFooter is Show for a message that replaces the footer row, as
// Claude Code's `Press Ctrl-C again to exit` does.
func (t *Toasts) ShowFooter(text string, now time.Time, d time.Duration) {
	t.show(text, now, d, true)
}

// InFooter reports that the current toast replaces the footer.
func (t *Toasts) InFooter() bool { return t.footer }

func (t *Toasts) show(text string, now time.Time, d time.Duration, footer bool) {
	t.text, t.footer, t.lead = text, footer, ""
	if d > 0 {
		t.until = now.Add(d)
	} else {
		t.until = time.Time{}
	}
}

// Current returns the visible toast at now: a waiting notice takes the
// row when the one on it expires.
func (t *Toasts) Current(now time.Time) string {
	for {
		if t.text != "" && (t.until.IsZero() || now.Before(t.until)) {
			return t.text
		}
		if len(t.queued) == 0 {
			return ""
		}
		q := t.queued[0]
		t.queued = t.queued[1:]
		from := t.until
		if t.text == "" || from.IsZero() || from.After(now) {
			from = now
		}
		t.text, t.footer, t.lead = q.text, false, ""
		t.until = from.Add(q.d)
	}
}

// Deadline is when the toast expires (zero if none or keyed).
func (t *Toasts) Deadline() time.Time {
	if t.text == "" {
		return time.Time{}
	}
	return t.until
}

// DeadlineAt is Deadline after a waiting notice took the row at now.
func (t *Toasts) DeadlineAt(now time.Time) time.Time {
	t.Current(now)
	return t.Deadline()
}

// KeyPressed drops "until the next key" toasts.
func (t *Toasts) KeyPressed() {
	if t.until.IsZero() {
		t.text = ""
	}
}

// Clear drops the toast and the notices waiting.
func (t *Toasts) Clear() { t.text, t.queued = "", nil }
