package hub

import (
	"time"

	"github.com/rivo/uniseg"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// Row labels and the retype animation, as Claude Code's agents view
// (2.1.337, bundle `tn`, `Sa` and `Xp`; docs/cc-parity/agents-hub-parity.md
// §10.2).

// sessionLabel is a session row's label. On a daemon that reports the
// intent it is Claude Code's: the real name (the user's or a generated
// one), else the first three words of the prompt or of the command, else
// `current session` for the session this client is in and `new session`
// for another one. Without the intent it is the session's title.
func (h *Hub) sessionLabel(e *Entry) string {
	if !h.o.Intent {
		return e.Title()
	}
	if named(e) && !(e.ClearedFrom != "" && e.fresh) {
		// A /clear's new session keeps the title on the prompt rule, but
		// its row reads `current session` until it runs something
		// (Claude Code 2.1.341, live: cc-clear-hub).
		return e.Name
	}
	return h.intentLabelOf(e)
}

// intentLabelOf is the label of a session without a real name.
func (h *Hub) intentLabelOf(e *Entry) string {
	if !h.o.Intent {
		return e.Title()
	}
	if l := h.memo.intentLabel(intentOf(e)); l != "" {
		return l
	}
	switch {
	case e.ForkedFrom != "" || e.Kind == "fork", e.Kind == "subagent":
		return e.Title()
	case !e.fresh && e.Status != StatusStarting && e.Name != "":
		return e.Name // it ran without a prompt of the user (a schedule, a message)
	case h.mine(e.SessionID):
		return "current session"
	}
	return "new session"
}

// retyping is one row's retype animation: its first real name is typed
// over the label it had, one character per step.
type retyping struct {
	old  string
	at   time.Time
	done bool
}

// retypeTotal is the time the animation aims at (Claude Code: 360 ms).
const retypeTotal = 360 * time.Millisecond

func graphemes(s string) []string {
	var out []string
	g := uniseg.NewGraphemes(s)
	for g.Next() {
		out = append(out, g.Str())
	}
	return out
}

// retypeStep is the time per character: 360 ms over the longer of the
// two labels, at least 16 ms.
func retypeStep(old, label string) (steps int, step time.Duration) {
	steps = max(len(graphemes(old)), len(graphemes(label)))
	if steps == 0 {
		return 0, 0
	}
	return steps, max(16*time.Millisecond, (retypeTotal / time.Duration(steps)).Truncate(time.Millisecond))
}

// retypeFrame is the label at step n: the first n characters of the new
// label, then the old label from its n-th character on, as far as the
// wider of the two labels; typed is the length of the new part (bytes).
func retypeFrame(old, label string, n int) (text string, typed int) {
	o, l := graphemes(old), graphemes(label)
	head := ""
	for _, g := range l[:min(n, len(l))] {
		head += g
	}
	limit := max(term.Width(old), term.Width(label))
	w := term.Width(head)
	typed = len(head)
	tail := ""
	if n < len(o) {
		for _, g := range o[n:] {
			gw := term.Width(g)
			if w+gw > limit {
				break
			}
			tail += g
			w += gw
		}
	}
	return head + tail, typed
}

// retypeOf is the running animation of a row at now: the frame's text
// and the length of its typed part. ok is false when none runs.
func (h *Hub) retypeOf(e *Entry, label string, now time.Time) (text string, typed int, ok bool) {
	r := h.retype[e.SessionID]
	if r == nil || r.done || h.o.Motion != anim.MotionFull {
		return "", 0, false
	}
	steps, step := retypeStep(r.old, label)
	if steps == 0 {
		r.done = true
		return "", 0, false
	}
	n := 1 + int(now.Sub(r.at)/step)
	if n >= steps || now.Before(r.at) {
		r.done = true
		return "", 0, false
	}
	text, typed = retypeFrame(r.old, label, n)
	return text, typed, true
}

// retypeNext is the next frame of the running animations (zero: none).
func (h *Hub) retypeNext(now time.Time) time.Time {
	var next time.Time
	for id, r := range h.retype {
		e := h.entries[id]
		if e == nil || r.done {
			continue
		}
		steps, step := retypeStep(r.old, h.sessionLabel(e))
		if steps == 0 {
			continue
		}
		end := r.at.Add(time.Duration(steps-1) * step)
		if !now.Before(end) {
			continue
		}
		t := r.at.Add((now.Sub(r.at)/step + 1) * step)
		if next.IsZero() || t.Before(next) {
			next = t
		}
	}
	return next
}

// textMemo keeps the answers of three pure functions of a row's text,
// which the name column asks for every listed row on every frame: the
// label of an intent, a text with its control characters removed, and
// a text's width in columns (OWN-121, BenchmarkHubView300). It is
// emptied when it holds more texts than a long list has.
type textMemo struct {
	intents map[string]string
	clean   map[string]string
	widths  map[string]int
	// misses counts the answers that had to be computed.
	misses int
}

const textMemoMax = 8192

func (m *textMemo) intentLabel(intent string) string {
	if l, ok := m.intents[intent]; ok {
		return l
	}
	if m.intents == nil || len(m.intents) >= textMemoMax {
		m.intents = map[string]string{}
	}
	m.misses++
	l := intentLabel(intent)
	m.intents[intent] = l
	return l
}

func (m *textMemo) sanitize(s string) string {
	if c, ok := m.clean[s]; ok {
		return c
	}
	if m.clean == nil || len(m.clean) >= textMemoMax {
		m.clean = map[string]string{}
	}
	m.misses++
	c := term.Sanitize(s, term.Inline)
	m.clean[s] = c
	return c
}

func (m *textMemo) width(s string) int {
	if w, ok := m.widths[s]; ok {
		return w
	}
	if m.widths == nil || len(m.widths) >= textMemoMax {
		m.widths = map[string]int{}
	}
	m.misses++
	w := term.Width(s)
	m.widths[s] = w
	return w
}
