// Package powerup is /powerup's dialog (Claude Code 2.1.337, m7n): the
// "Power-ups" list of ten short lessons with their done marks, and a
// lesson view with its animated demo; Enter in a lesson marks it done
// (global powerupsUnlocked). Esc on the list closes it with "Power-ups
// closed".
package powerup

import (
	"math/rand/v2"
	"regexp"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/ccdlg"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ID is the dialog id.
const ID = "powerup"

// FrameEvery is how long a demo frame shows (Claude Code's S).
const FrameEvery = 3 * time.Second

// Block is one block of a lesson body: a paragraph, a demo, fixed lines
// or the live permission-mode box.
type Block struct {
	Text   string
	Frames []string
	Lines  []string
	Modes  bool
}

// P is a paragraph.
func P(text string) Block { return Block{Text: text} }

// Demo is an animated demo.
func Demo(frames ...string) Block { return Block{Frames: frames} }

// Lesson is one power-up.
type Lesson struct {
	ID, Title, Tagline string
	Body               []Block
}

// Known reports whether id names a lesson.
func Known(id string) bool {
	for _, l := range Lessons {
		if l.ID == id {
			return true
		}
	}
	return false
}

// Unlock asks the app to store the unlocked lessons.
type Unlock struct{ IDs []string }

// Closed is sent when the list closes.
type Closed struct{}

// Tick redraws a demo.
type Tick struct{}

// Dialog is the /powerup dialog.
type Dialog struct {
	done    map[string]bool
	cursor  int
	open    int // the lesson shown (-1 = the list)
	since   time.Time
	mode    int
	burstAt time.Time
	sent    bool
	confet  []confetto
}

type confetto struct {
	x     int
	delay time.Duration
	speed float64
	char  string
	tok   theme.Token
}

// New builds the dialog with the lessons already done.
func New(done []string) *Dialog {
	d := &Dialog{done: map[string]bool{}, open: -1}
	for _, id := range done {
		if Known(id) {
			d.done[id] = true
		}
	}
	return d
}

func (d *Dialog) ID() string                   { return ID }
func (d *Dialog) Placement() dialogs.Placement { return dialogs.Pane }
func (d *Dialog) Modal() bool                  { return true }
func (d *Dialog) Contexts() []keymap.Context   { return []keymap.Context{keymap.Select} }

func (d *Dialog) count() int { return len(d.done) }

func (d *Dialog) unlocked() []string {
	var out []string
	for _, l := range Lessons {
		if d.done[l.ID] {
			out = append(out, l.ID)
		}
	}
	return out
}

// TickCmd schedules the next demo frame.
func TickCmd() tea.Cmd { return tea.Tick(FrameEvery/6, func(time.Time) tea.Msg { return Tick{} }) }

// Animating reports whether the dialog shows something that moves.
func (d *Dialog) Animating(now time.Time) bool {
	return d.open >= 0 || (!d.burstAt.IsZero() && now.Sub(d.burstAt) < 2*time.Second)
}

// HandleAction implements dialogs.Dialog.
func (d *Dialog) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if d.sent {
		return true, nil
	}
	if d.open >= 0 {
		if key == "shift+tab" {
			d.mode = (d.mode + 1) % len(modes)
			return true, nil
		}
		switch a {
		case keymap.SelectAccept:
			l := Lessons[d.open]
			d.open = -1
			if d.done[l.ID] {
				return true, nil
			}
			d.done[l.ID] = true
			if d.count() == len(Lessons) {
				d.burst(env.Now)
			}
			ids := d.unlocked()
			return true, tea.Batch(func() tea.Msg { return Unlock{IDs: ids} }, TickCmd())
		case keymap.SelectCancel, keymap.AppEscape:
			d.open = -1
		}
		return true, nil
	}
	switch a {
	case keymap.SelectPrev:
		d.cursor = (d.cursor - 1 + len(Lessons)) % len(Lessons)
	case keymap.SelectNext:
		d.cursor = (d.cursor + 1) % len(Lessons)
	case keymap.SelectAccept:
		d.open, d.since, d.mode = d.cursor, env.Now, 0
		return true, TickCmd()
	case keymap.SelectCancel, keymap.AppEscape:
		d.sent = true
		return true, tea.Batch(dialogs.Close(ID, ""), func() tea.Msg { return Closed{} })
	}
	return true, nil
}

// HandleKey implements dialogs.Dialog: shift+tab cycles the modes box.
func (d *Dialog) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if d.open >= 0 && msg.String() == "shift+tab" {
		d.mode = (d.mode + 1) % len(modes)
	}
	return true, nil
}

func (d *Dialog) Sync(env dialogs.Env, ch state.Change) tea.Cmd { return nil }

func (d *Dialog) burst(now time.Time) {
	d.burstAt = now
	chars := []string{"◆", "◇", "✦", "·"}
	toks := []theme.Token{theme.Accent, theme.Success, theme.Warning, theme.Suggestion, theme.ModeAcceptEdits}
	d.confet = nil
	for range 40 {
		d.confet = append(d.confet, confetto{
			x: rand.IntN(100), delay: time.Duration(rand.IntN(400)) * time.Millisecond, speed: 0.7 + rand.Float64()*0.6,
			char: chars[rand.IntN(len(chars))], tok: toks[rand.IntN(len(toks))],
		})
	}
}

// modes is Claude Code's oe: the permission modes shift+tab cycles.
var modes = []struct {
	label, symbol string
	tok           theme.Token
}{
	{"default", "", theme.Text},
	{"accept edits on", "⏵⏵", theme.ModeAcceptEdits},
	{"plan mode on", "⏸", theme.ModePlan},
	{"auto mode on", "⏵⏵", theme.Warning},
}

var colours = map[string]theme.Token{
	"suggestion": theme.Suggestion, "success": theme.Success, "warning": theme.Warning, "error": theme.Error,
	"claude": theme.Accent, "autoAccept": theme.ModeAcceptEdits, "planMode": theme.ModePlan,
}

var spanRE = regexp.MustCompile(`\[(\w+):([^\]]*)\]|\{([bs]):([^}]*)\}`)

// line renders one marked-up line (Claude Code's Ve), base the token of
// plain text.
func line(th *theme.Theme, s string, base theme.Token) string {
	var b strings.Builder
	last := 0
	for _, m := range spanRE.FindAllStringSubmatchIndex(s, -1) {
		b.WriteString(th.Render(base, s[last:m[0]]))
		switch {
		case m[2] >= 0:
			tok, ok := colours[s[m[2]:m[3]]]
			if !ok {
				tok = base
			}
			b.WriteString(th.Render(tok, s[m[4]:m[5]]))
		case s[m[6]:m[7]] == "b":
			b.WriteString(ccdlg.Bold(th, theme.Accent, s[m[8]:m[9]]))
		default:
			b.WriteString(th.Render(theme.Suggestion, s[m[8]:m[9]]))
		}
		last = m[1]
	}
	b.WriteString(th.Render(base, s[last:]))
	return b.String()
}

// plain is s without its markup (for wrapping).
func plain(s string) string {
	return spanRE.ReplaceAllStringFunc(s, func(m string) string {
		sm := spanRE.FindStringSubmatch(m)
		if sm[1] != "" {
			return sm[2]
		}
		return sm[4]
	})
}

// para wraps a paragraph keeping its markup: words are wrapped on the
// plain text, then each wrapped line is rendered from the marked words.
func para(env dialogs.Env, text string, w int) []string {
	base := theme.Text
	if strings.HasPrefix(text, "#") {
		base, text = theme.Subtle, text[1:]
	}
	// Split into marked tokens at spaces outside spans.
	var toks []string
	var cur strings.Builder
	depth := 0
	for _, r := range text {
		switch r {
		case '[', '{':
			depth++
		case ']', '}':
			depth--
		}
		if r == ' ' && depth == 0 {
			toks = append(toks, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteRune(r)
	}
	toks = append(toks, cur.String())
	width := max(w-ccdlg.Margin, 10)
	var out []string
	var row []string
	n := 0
	flush := func() {
		if len(row) > 0 {
			out = append(out, kit.Margin(ccdlg.Margin)+line(env.Theme, strings.Join(row, " "), base))
		}
		row, n = nil, 0
	}
	for _, t := range toks {
		tw := term.Width(plain(t))
		if n > 0 && n+1+tw > width {
			flush()
		}
		if n > 0 {
			n++
		}
		row = append(row, t)
		n += tw
	}
	flush()
	return out
}

const (
	boxW = 48 // Claude Code's N
	boxH = 3  // ee
)

// box is the demo box (Claude Code's F): rounded, inactive border, the
// "◐ demo" (or "◆ try it") label at the top right.
func box(env dialogs.Env, rows []string, live bool) []string {
	g, th := env.Glyphs, env.Theme
	label := "  ◐ demo"
	lt := theme.Subtle
	if live {
		label, lt = "◆ try it", theme.Accent
	}
	inner := boxW - 2
	top := g.RoundTL + strings.Repeat(g.BoxH, inner) + g.RoundTR
	out := []string{th.Render(theme.Rule, top)}
	for i := 0; i < boxH; i++ {
		r := ""
		if i < len(rows) {
			r = rows[i]
		}
		body := " " + term.Truncate(r, inner-2)
		pad := inner - term.Width(body)
		if i == 0 {
			lw := term.Width(label)
			start := boxW - 12 - 1
			if term.Width(body) <= start {
				body += strings.Repeat(" ", start-term.Width(body)) + th.Render(lt, label)
				pad = inner - start - lw
			}
		}
		out = append(out, th.Render(theme.Rule, g.BoxV)+body+strings.Repeat(" ", max(pad, 0))+th.Render(theme.Rule, g.BoxV))
	}
	out = append(out, th.Render(theme.Rule, g.RoundBL+strings.Repeat(g.BoxH, inner)+g.RoundBR))
	for i := range out {
		out[i] = kit.Margin(ccdlg.Margin) + out[i]
	}
	return out
}

func (d *Dialog) demo(env dialogs.Env, frames []string) []string {
	i := 0
	if !d.since.IsZero() && env.Now.After(d.since) {
		i = int(env.Now.Sub(d.since)/FrameEvery) % len(frames)
	}
	var rows []string
	for _, l := range strings.Split(frames[i], "\n") {
		base := theme.Text
		if strings.HasPrefix(l, "#") {
			base, l = theme.Subtle, l[1:]
		}
		rows = append(rows, line(env.Theme, l, base))
	}
	return box(env, rows, false)
}

func (d *Dialog) modesBox(env dialogs.Env) []string {
	m := modes[d.mode]
	sym := "  "
	if m.symbol != "" {
		sym = m.symbol + " "
	}
	rows := []string{env.Theme.Render(theme.Subtle, "Press shift+tab now"), "", env.Theme.Render(m.tok, sym+m.label)}
	return box(env, rows, true)
}

func (d *Dialog) lessonBody(env dialogs.Env, w int) []string {
	var out []string
	for i, b := range Lessons[d.open].Body {
		if i > 0 {
			out = append(out, "")
		}
		switch {
		case b.Modes:
			out = append(out, d.modesBox(env)...)
		case b.Frames != nil:
			out = append(out, d.demo(env, b.Frames)...)
		case b.Lines != nil:
			for _, l := range b.Lines {
				out = append(out, kit.Margin(ccdlg.Margin)+line(env.Theme, l, theme.Text))
			}
		default:
			out = append(out, para(env, b.Text, w)...)
		}
	}
	return out
}

func (d *Dialog) listBody(env dialogs.Env, w int) []string {
	th := env.Theme
	var out []string
	if d.count() == len(Lessons) {
		out = append(out, kit.Margin(ccdlg.Margin)+ccdlg.Bold(th, theme.Accent, "All powered up. Now go build something."))
	} else {
		out = append(out, kit.Para(env, "Each power-up teaches one thing sxh can do that most people miss. Open one, read it, try it, mark it done.", w, ccdlg.Margin, theme.Subtle)...)
	}
	out = append(out, "")
	// Claude Code 2.1.341 (live): "❯ ◯ Title" with the taglines in a dim
	// column three cells after the longest title.
	col := 0
	for _, l := range Lessons {
		col = max(col, term.Width(l.Title))
	}
	col += 3
	for i, l := range Lessons {
		icon := th.Render(theme.Subtle, "◯")
		if d.done[l.ID] {
			icon = th.Render(theme.Success, env.Glyphs.Check)
		}
		marker := "  "
		title := term.PadRight(l.Title, col)
		if i == d.cursor {
			marker = th.Render(theme.Suggestion, env.Glyphs.Prompt) + " "
			title = th.Render(theme.Suggestion, l.Title) + strings.Repeat(" ", col-term.Width(l.Title))
		}
		out = append(out, term.Truncate(kit.Margin(ccdlg.Margin)+marker+icon+" "+title+th.Render(theme.Subtle, l.Tagline), w))
	}
	if !d.burstAt.IsZero() {
		out = append(out, d.confetti(env)...)
	}
	return out
}

// confetti is Claude Code's de: 40 pieces falling through 16 rows over
// 1.4 s, gone after 2 s.
func (d *Dialog) confetti(env dialogs.Env) []string {
	el := env.Now.Sub(d.burstAt)
	if el >= 2*time.Second || el < 0 {
		return nil
	}
	const rows, fall = 16, 1400 * time.Millisecond
	grid := make([][]confetto, rows)
	for _, c := range d.confet {
		t := el - c.delay
		if t < 0 {
			t = 0
		}
		r := int(float64(t) / float64(fall) * rows * c.speed)
		if r >= 0 && r < rows {
			grid[r] = append(grid[r], c)
		}
	}
	var out []string
	for _, row := range grid {
		var b strings.Builder
		col := 0
		for x := 0; x < 100; x++ {
			for _, c := range row {
				if c.x == x && col <= x {
					b.WriteString(strings.Repeat(" ", x-col) + env.Theme.Render(c.tok, c.char))
					col = x + 1
				}
			}
		}
		out = append(out, kit.Margin(ccdlg.Margin)+b.String())
	}
	return out
}

func (d *Dialog) title() (string, string) {
	if d.open >= 0 {
		l := Lessons[d.open]
		if d.done[l.ID] {
			return l.Title, "done"
		}
		return l.Title, ""
	}
	return "Power-ups", strconv.Itoa(d.count()) + "/" + strconv.Itoa(len(Lessons)) + " done"
}

func (d *Dialog) hint() string {
	if d.open >= 0 {
		return "enter to mark done · esc to go back"
	}
	return "↑/↓ to navigate · enter to view · esc to close"
}

func (d *Dialog) body(env dialogs.Env, w int) []string {
	if d.open >= 0 {
		return d.lessonBody(env, w)
	}
	return d.listBody(env, w)
}

func (d *Dialog) Height(env dialogs.Env, w int) int {
	_, sub := d.title()
	return ccdlg.Height(env, sub, d.body(env, w), d.hint(), w)
}

func (d *Dialog) View(env dialogs.Env, w, h int) []string {
	t, sub := d.title()
	return ccdlg.Frame(env, t, sub, d.body(env, w), d.hint(), w, h)
}
