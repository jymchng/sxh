// Package autocompact is /autocompact's dialog (Claude Code 2.1.337,
// chunk ac_jsx `De`): "Auto-compact window", the current setting as the
// subtitle, the explanation, the warnings and the Window slider; Enter
// applies a changed value, Esc or Enter without a change keeps it.
package autocompact

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/ccdlg"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ID is the dialog id.
const ID = "autocompact"

// Step is the distance between two stops (and the smallest window).
const Step = 100000

// Options build the dialog; the app computes the texts from the
// session's compaction policy.
type Options struct {
	Model string // the model's display name
	State string // the current setting ("auto", "200k tokens (from settings)", …)
	// Stops is the number of 100k stops after "auto".
	Stops int
	// Initial is the stop selected at first (0 = auto).
	Initial int
	// AutoWindow is the window "auto" means (0 = none to show).
	AutoWindow int64
	// AutoOff: auto-compact is turned off in /config.
	AutoOff bool
	// EnvWarning is the warning about an unusable
	// CLAUDE_CODE_AUTO_COMPACT_WINDOW ("" = none); EnvSet: the variable
	// is in force (the slider is replaced by a warning).
	EnvWarning string
	EnvSet     bool
	// Overrides reports whether a window of n tokens overrides auto
	// upward (the high token usage warning).
	Overrides func(n int64) bool
	// Format is Claude Code's ir: 200000 -> "200k".
	Format func(n int64) string
	// Rows is the terminal height (the slider folds under 22 rows).
	Rows func() int
}

// Done is the dialog's outcome: Changed false keeps the setting (Esc,
// or Enter without moving the slider); Value is "auto" or the number of
// tokens.
type Done struct {
	Changed bool
	Value   string
}

// Dialog is the /autocompact dialog.
type Dialog struct {
	o      Options
	slider ccdlg.Slider
	// sliderTop is the pane row of the slider's first row in the last
	// View (-1: not drawn); sliderRows its height.
	sliderTop, sliderRows int
	changed               bool
	sent                  bool
}

// New builds the dialog.
func New(o Options) *Dialog {
	d := &Dialog{o: o}
	d.slider.Label = "Window"
	for i := 0; i <= o.Stops; i++ {
		label := "auto"
		if i > 0 {
			label = o.Format(int64(i) * Step)
		}
		d.slider.Stops = append(d.slider.Stops, ccdlg.Stop{Value: float64(int64(i) * Step), Label: label})
	}
	d.slider.Index = min(max(o.Initial, 0), o.Stops)
	return d
}

func (d *Dialog) ID() string                   { return ID }
func (d *Dialog) Placement() dialogs.Placement { return dialogs.Pane }
func (d *Dialog) Modal() bool                  { return true }
func (d *Dialog) Contexts() []keymap.Context {
	return []keymap.Context{keymap.Tabs, keymap.Select}
}

func (d *Dialog) value() int64 { return int64(d.slider.Value()) }

// Value is what Enter would apply ("auto" or the tokens).
func (d *Dialog) Value() string {
	if d.value() == 0 {
		return "auto"
	}
	return itoa(d.value())
}

func (d *Dialog) finish(changed bool) tea.Cmd {
	d.sent = true
	out := Done{Changed: changed, Value: d.Value()}
	return tea.Batch(dialogs.Close(ID, ""), func() tea.Msg { return out })
}

// HandleAction implements dialogs.Dialog.
func (d *Dialog) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if d.sent {
		return true, nil
	}
	switch a {
	case keymap.TabsPrev:
		if !d.o.EnvSet && d.slider.Move(-1) {
			d.changed = true
		}
	case keymap.TabsNext:
		if !d.o.EnvSet && d.slider.Move(1) {
			d.changed = true
		}
	case keymap.SelectAccept:
		return true, d.finish(d.changed)
	case keymap.SelectCancel, keymap.AppEscape:
		return true, d.finish(false)
	}
	return true, nil
}

// HandleKey implements dialogs.Dialog: Home and End jump to the ends.
func (d *Dialog) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if d.o.EnvSet {
		return true, nil
	}
	switch msg.String() {
	case "left":
		if d.slider.Move(-1) {
			d.changed = true
		}
	case "right":
		if d.slider.Move(1) {
			d.changed = true
		}
	case "home":
		if d.slider.Home() {
			d.changed = true
		}
	case "end":
		if d.slider.End() {
			d.changed = true
		}
	}
	return true, nil
}

func (d *Dialog) Sync(env dialogs.Env, ch state.Change) tea.Cmd { return nil }

func (d *Dialog) reading() string {
	if v := d.value(); v != 0 {
		return d.o.Format(v) + " tokens"
	}
	if d.o.AutoWindow == 0 {
		return "auto"
	}
	return "auto (" + d.o.Format(d.o.AutoWindow) + " tokens)"
}

func (d *Dialog) subtitle() string {
	return "Current setting for " + kit.Clean(d.o.Model) + ": " + d.o.State
}

func (d *Dialog) hint() string {
	if d.o.EnvSet {
		return "enter to apply · esc to cancel"
	}
	return "←/→ to adjust · enter to apply · esc to cancel"
}

func (d *Dialog) body(env dialogs.Env, w, rows int) []string {
	th := env.Theme
	out := ccdlg.Para(env, "Auto-compact runs as the context nears this size, or your model's maximum context window if that is smaller.", w)
	out = append(out, "")
	rec := "The auto setting picks a window tuned for your model and is " + ccdlg.Bold(th, theme.Text, "strongly recommended") + " for the best cost and performance. You can override it below."
	out = append(out, ccdlg.Para(env, rec, w)...)
	if d.o.AutoOff {
		out = append(out, "")
		out = append(out, ccdlg.Warning(env, "Auto-compact is off (see /config)", w)...)
	}
	cur := d.value()
	if !d.changed && d.o.Initial > 0 {
		cur = int64(d.o.Initial) * Step
	}
	if d.value() != 0 && d.o.Overrides != nil && d.o.Overrides(cur) {
		out = append(out, "")
		out = append(out, ccdlg.Warning(env, "Overriding auto may result in high token usage, especially when resuming long sessions.", w)...)
	}
	if d.o.EnvWarning != "" {
		out = append(out, "")
		out = append(out, ccdlg.Warning(env, d.o.EnvWarning, w)...)
	}
	out = append(out, "")
	if d.o.EnvSet {
		return append(out, ccdlg.Warning(env, "CLAUDE_CODE_AUTO_COMPACT_WINDOW is set and takes precedence. Unset it to change this setting here.", w)...)
	}
	d.slider.Reading = d.reading()
	sl := d.slider.View(env, w, rows)
	d.sliderRows = len(sl)
	return append(out, sl...)
}

func (d *Dialog) Height(env dialogs.Env, w int) int {
	return ccdlg.Height(env, d.subtitle(), d.body(env, w, d.rows(1<<10)), d.hint(), w)
}

func (d *Dialog) rows(h int) int {
	if d.o.Rows != nil {
		return d.o.Rows()
	}
	return h
}

func (d *Dialog) View(env dialogs.Env, w, h int) []string {
	body := d.body(env, w, d.rows(h))
	out := ccdlg.Frame(env, "Auto-compact window", d.subtitle(), body, d.hint(), w, h)
	d.sliderTop = -1
	if !d.o.EnvSet && d.sliderRows > 0 {
		d.sliderTop = ccdlg.RowOf(out, body[len(body)-d.sliderRows])
	}
	return out
}

// Click is a click at (x, y) of the pane (D347-53): on the slider, as
// Claude Code 2.1.351's (scrollspeed.Dialog.Click).
func (d *Dialog) Click(x, y int) tea.Cmd {
	if d.sent || d.o.EnvSet || d.sliderTop < 0 {
		return nil
	}
	if d.slider.Click(x, y-d.sliderTop) {
		d.changed = true
	}
	return nil
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
