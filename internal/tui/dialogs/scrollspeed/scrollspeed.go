// Package scrollspeed is /scroll-speed's dialog (Claude Code 2.1.337,
// the scroll speed chunk `L`): the Speed slider (lines per wheel notch),
// the Terminal (and Editor) rows and "Scroll to feel it". The speed
// applies while the dialog is open; Enter saves it, r resets it to auto,
// Esc restores what was in force.
package scrollspeed

import (
	"strconv"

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
const ID = "scroll-speed"

// Stops are Claude Code's speeds (oe).
var Stops = []float64{0.25, 0.5, 0.75, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10}

// Options build the dialog.
type Options struct {
	Auto     float64 // the auto speed
	Current  float64 // the speed in force
	Set      bool    // a speed is set (not auto)
	MinSpeed float64 // the lowest stop offered (1 with the decay curve)
	Terminal string  // "Ghostty · Linux"
	Editor   string  // the editor row ("" = none)
	Rows     func() int
}

// Live tells the app the speed to apply while the dialog is open (Auto:
// back to auto).
type Live struct {
	Speed float64
	Auto  bool
}

// Done is the outcome: Cancel (Esc) or Save, with Auto when the speed
// was reset.
type Done struct {
	Cancel bool
	Auto   bool
	Speed  float64
}

// Dialog is the /scroll-speed dialog.
type Dialog struct {
	o      Options
	slider ccdlg.Slider
	// sliderTop is the pane row of the slider's first row in the last
	// View (-1: not drawn).
	sliderTop int
	set       bool
	sent      bool
}

// Snap is Claude Code's T: below 1 to a quarter, else to a whole line,
// within [lo, 10].
func Snap(v, lo float64) float64 {
	if v < 1 {
		v = float64(int(v/0.25+0.5)) * 0.25
	} else {
		v = float64(int(v + 0.5))
	}
	return min(max(v, lo), 10)
}

// New builds the dialog.
func New(o Options) *Dialog {
	d := &Dialog{o: o, set: o.Set}
	d.slider.Label = "Speed"
	for _, v := range Stops {
		if v >= o.MinSpeed {
			d.slider.Stops = append(d.slider.Stops, ccdlg.Stop{Value: v, Label: Format(v)})
		}
	}
	d.selectSpeed(Snap(o.Current, o.MinSpeed))
	return d
}

func (d *Dialog) selectSpeed(v float64) {
	for i, st := range d.slider.Stops {
		if st.Value == v {
			d.slider.Index = i
			return
		}
	}
	d.slider.Index = -1
}

// Format writes a speed as Claude Code prints the number (0.25, 1, 2).
func Format(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func (d *Dialog) speed() float64 {
	if d.slider.Index < 0 {
		return Snap(d.o.Auto, d.o.MinSpeed)
	}
	return d.slider.Value()
}

func (d *Dialog) ID() string                   { return ID }
func (d *Dialog) Placement() dialogs.Placement { return dialogs.Pane }
func (d *Dialog) Modal() bool                  { return true }
func (d *Dialog) Contexts() []keymap.Context {
	return []keymap.Context{keymap.Tabs, keymap.Select}
}

func (d *Dialog) moved() tea.Cmd {
	d.set = true
	l := Live{Speed: d.speed()}
	return func() tea.Msg { return l }
}

func (d *Dialog) move(n int) tea.Cmd {
	if d.slider.Index < 0 {
		d.selectSpeed(d.speed())
	}
	if d.slider.Move(n) {
		return d.moved()
	}
	return nil
}

func (d *Dialog) finish(out Done) tea.Cmd {
	d.sent = true
	return tea.Batch(dialogs.Close(ID, ""), func() tea.Msg { return out })
}

// HandleAction implements dialogs.Dialog.
func (d *Dialog) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if d.sent {
		return true, nil
	}
	switch a {
	case keymap.TabsPrev:
		return true, d.move(-1)
	case keymap.TabsNext:
		return true, d.move(1)
	case keymap.SelectAccept:
		return true, d.finish(Done{Auto: !d.set, Speed: d.speed()})
	case keymap.SelectCancel, keymap.AppEscape:
		return true, d.finish(Done{Cancel: true})
	}
	if key == "r" {
		return true, d.reset()
	}
	return true, nil
}

func (d *Dialog) reset() tea.Cmd {
	d.set = false
	d.selectSpeed(Snap(d.o.Auto, d.o.MinSpeed))
	return func() tea.Msg { return Live{Auto: true} }
}

// HandleKey implements dialogs.Dialog.
func (d *Dialog) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if d.sent {
		return true, nil
	}
	switch msg.String() {
	case "left":
		return true, d.move(-1)
	case "right":
		return true, d.move(1)
	case "home":
		return true, d.move(-len(Stops))
	case "end":
		return true, d.move(len(Stops))
	case "r":
		return true, d.reset()
	}
	return true, nil
}

func (d *Dialog) Sync(env dialogs.Env, ch state.Change) tea.Cmd { return nil }

// lines is Claude Code's O(n, "line").
func lines(v float64) string {
	if v == 1 {
		return "line"
	}
	return "lines"
}

func (d *Dialog) hint() string {
	return "←/→ to adjust · r to reset to auto · enter to save · esc to cancel"
}

func (d *Dialog) body(env dialogs.Env, w, rows int) []string {
	th := env.Theme
	v := d.speed()
	d.slider.Reading = Format(v) + " " + lines(v) + " per notch"
	d.slider.Note = "auto"
	if d.set {
		d.slider.Note = "auto is " + Format(d.o.Auto)
	}
	out := d.slider.View(env, w, rows)
	out = append(out, "")
	labels := [][2]string{{"Terminal:", d.o.Terminal}}
	if d.o.Editor != "" {
		labels = append(labels, [2]string{"Editor:", d.o.Editor})
	}
	lw := 0
	for _, l := range labels {
		lw = max(lw, term.Width(l[0]))
	}
	for _, l := range labels {
		out = append(out, kit.Margin(ccdlg.Margin)+th.Render(theme.Subtle, term.PadRight(l[0], lw))+"  "+kit.Clean(l[1]))
	}
	out = append(out, "", kit.Margin(ccdlg.Margin)+th.Render(theme.Subtle, "Scroll to feel it"))
	return out
}

func (d *Dialog) rows(h int) int {
	if d.o.Rows != nil {
		return d.o.Rows()
	}
	return h
}

func (d *Dialog) Height(env dialogs.Env, w int) int {
	return ccdlg.Height(env, "", d.body(env, w, d.rows(1<<10)), d.hint(), w)
}

func (d *Dialog) View(env dialogs.Env, w, h int) []string {
	body := d.body(env, w, d.rows(h))
	out := ccdlg.Frame(env, "Scroll speed", "", body, d.hint(), w, h)
	d.sliderTop = ccdlg.RowOf(out, body[0])
	return out
}

// Click is a click at (x, y) of the pane (D347-53): on the slider, as
// Claude Code 2.1.351's (live): the arrows of the folded form, the track
// and the labels of the full one.
func (d *Dialog) Click(x, y int) tea.Cmd {
	if d.sent || d.sliderTop < 0 {
		return nil
	}
	if d.slider.Index < 0 {
		d.selectSpeed(d.speed())
	}
	if d.slider.Click(x, y-d.sliderTop) {
		return d.moved()
	}
	return nil
}
