// Package modelpick is the /model picker and the /effort slider (design
// §2.4.4, capture tui/24, requirements CMD-06, CMD-07, HEAD-14): numbered
// model rows with provider, context window and prices, ✔ on the current
// model, and the effort row `◉ High effort ←/→ to adjust` for models that
// support effort. Choosing returns a Chosen intent; the app sends
// session.configure. The change applies from the next turn.
package modelpick

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ID is the dialog id of the model picker.
const ID = "model"

// EffortID is the dialog id of the effort slider.
const EffortID = "effort"

// Chosen asks the app to switch the session's model and/or effort.
type Chosen struct {
	Provider, Model string
	Effort          string
	ModelChanged    bool
	EffortChanged   bool
	// Save also makes the choice the user's default for new sessions
	// (Enter); false is `s`, this session only (CMD-06).
	Save bool
}

// Picker is the model picker pane.
type Picker struct {
	models   []state.ModelInfo
	cur      int
	current  [2]string // provider, model in use
	effort   string    // effort in use ("" = default)
	levels   []string  // daemon-wide effort levels
	level    int       // index into levelsFor(focused) of the effort row
	defaultM state.ModelInfo
	// CanSave reports whether a model can be saved as the user default
	// (nil: never, Enter then uses it for this session only, as Claude
	// Code does when it cannot save).
	CanSave func(m state.ModelInfo) bool
}

// New builds the picker. models come from model.list; provider/model is
// the session's current selection, effort its configured effort; levels
// are the daemon's effort levels (model.list effort_levels).
func New(models []state.ModelInfo, provider, model, effort string, levels []string) *Picker {
	p := &Picker{models: models, current: [2]string{provider, model}, effort: effort, levels: levels}
	for i, m := range models {
		if m.Model == model && (provider == "" || m.Provider == provider) {
			p.cur = i
		}
		if m.Default {
			p.defaultM = m
		}
	}
	p.syncLevel()
	return p
}

func (p *Picker) focused() (state.ModelInfo, bool) {
	if p.cur < 0 || p.cur >= len(p.models) {
		return state.ModelInfo{}, false
	}
	return p.models[p.cur], true
}

// levelsFor lists the effort steps of m: "" (the provider default) first,
// then the model's levels (or the daemon's when the model lists none).
func (p *Picker) levelsFor(m state.ModelInfo) []string {
	if !m.SupportsEffort {
		return nil
	}
	ls := m.EffortLevels
	if len(ls) == 0 {
		ls = p.levels
	}
	return append([]string{""}, ls...)
}

func (p *Picker) syncLevel() {
	m, _ := p.focused()
	ls := p.levelsFor(m)
	p.level = 0
	for i, l := range ls {
		if l == p.effort {
			p.level = i
		}
	}
}

func (p *Picker) ID() string                   { return ID }
func (p *Picker) Placement() dialogs.Placement { return dialogs.Pane }
func (p *Picker) Modal() bool                  { return true }
func (p *Picker) Contexts() []keymap.Context {
	return []keymap.Context{keymap.ModelPicker, keymap.Tabs, keymap.Select}
}

func (p *Picker) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	switch a {
	case keymap.SelectPrev:
		if len(p.models) > 0 {
			p.cur = (p.cur - 1 + len(p.models)) % len(p.models)
			p.syncLevel()
		}
	case keymap.SelectNext:
		if len(p.models) > 0 {
			p.cur = (p.cur + 1) % len(p.models)
			p.syncLevel()
		}
	case keymap.TabsPrev, keymap.TabsNext:
		m, _ := p.focused()
		if ls := p.levelsFor(m); len(ls) > 0 {
			if a == keymap.TabsPrev {
				p.level = max(p.level-1, 0)
			} else {
				p.level = min(p.level+1, len(ls)-1)
			}
		}
	case keymap.SelectChoose:
		var n int
		if _, err := fmt.Sscanf(key, "%d", &n); err == nil && n >= 1 && n <= len(p.models) {
			p.cur = n - 1
			p.syncLevel()
			return true, p.choose()
		}
	case keymap.SelectAccept:
		return true, p.choose()
	case keymap.SelectCancel, keymap.AppEscape:
		return true, dialogs.Close(ID, "Kept model as "+p.currentName())
	}
	return true, nil
}

func (p *Picker) canSave() bool {
	m, ok := p.focused()
	return ok && p.CanSave != nil && p.CanSave(m)
}

func (p *Picker) currentName() string {
	if p.current[1] != "" {
		return kit.Clean(p.current[1])
	}
	if p.defaultM.Model != "" {
		return kit.Clean(p.defaultM.Model)
	}
	return "the daemon default"
}

func (p *Picker) choose() tea.Cmd { return p.chooseAs(p.canSave()) }

func (p *Picker) chooseAs(save bool) tea.Cmd {
	m, ok := p.focused()
	if !ok {
		return dialogs.Close(ID, "")
	}
	c := Chosen{Provider: m.Provider, Model: m.Model, Effort: p.effort, Save: save}
	c.ModelChanged = m.Model != p.current[1] || (p.current[0] != "" && m.Provider != p.current[0])
	if ls := p.levelsFor(m); len(ls) > 0 {
		c.Effort = ls[p.level]
		c.EffortChanged = c.Effort != p.effort
	}
	if !c.ModelChanged && !c.EffortChanged && !save {
		return dialogs.Close(ID, "Kept model as "+p.currentName())
	}
	return tea.Batch(dialogs.Close(ID, ""), func() tea.Msg { return c })
}

// HandleKey: `s` uses the focused model for this session only.
func (p *Picker) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if msg.String() == "s" && p.canSave() {
		return true, p.chooseAs(false)
	}
	return true, nil
}
func (p *Picker) Sync(env dialogs.Env, ch state.Change) tea.Cmd { return nil }

// EffortLabel names an effort level for display: "" is "Default".
func EffortLabel(l string) string {
	switch l {
	case "":
		return "Default"
	case "xhigh":
		return "xHigh"
	}
	return strings.ToUpper(l[:1]) + l[1:]
}

func describe(m state.ModelInfo, def bool) string {
	var parts []string
	if m.Display != "" && m.Display != m.Model {
		parts = append(parts, kit.Clean(m.Display))
	}
	parts = append(parts, kit.Clean(m.Provider))
	if m.ContextWindow > 0 {
		parts = append(parts, kit.Tokens(m.ContextWindow)+" context")
	}
	switch {
	case m.Pricing != nil:
		parts = append(parts, fmt.Sprintf("$%s/$%s per Mtok", price(m.Pricing.InputPerMTok), price(m.Pricing.OutputPerMTok)))
	case !m.Priced:
		parts = append(parts, "unpriced")
	}
	if def {
		parts = append(parts, "daemon default")
	}
	return strings.Join(parts, " · ")
}

func price(f float64) string {
	s := fmt.Sprintf("%.2f", f)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	return s
}

func (p *Picker) body(env dialogs.Env, w int, compact bool) []string {
	th, g := env.Theme, env.Glyphs
	out := []string{kit.Title(env, "Select model")}
	if !compact {
		sub := "Applies to this session from the next turn. New sessions use the daemon default."
		if p.CanSave != nil {
			sub = "Your pick is the default for new sessions. For other models, use --model."
		}
		out = append(out, kit.Para(env, sub, w, 2, theme.Subtle)...)
	}
	out = append(out, "")
	if len(p.models) == 0 {
		return append(out, "  "+kit.Dim(env, "sxh-daemon reports no models"))
	}
	nameW := 0
	for i, m := range p.models {
		nameW = max(nameW, term.Width(fmt.Sprintf("%d. %s ✔", i+1, kit.Clean(m.Model))))
	}
	nameW = min(nameW+2, max(w/2, 16))
	for i, m := range p.models {
		marker := "  "
		if i == p.cur {
			marker = th.Render(theme.Suggestion, g.Prompt) + " "
		}
		name := fmt.Sprintf("%d. %s", i+1, kit.Clean(m.Model))
		isCur := m.Model == p.current[1] && (p.current[0] == "" || m.Provider == p.current[0])
		if p.current[1] == "" && m.Default {
			isCur = true
		}
		if isCur {
			name += " " + g.Check
		}
		cell := term.PadRight(term.Truncate(name, nameW), nameW)
		if i == p.cur {
			cell = th.Render(theme.Suggestion, cell)
		}
		row := "  " + marker + cell
		desc := describe(m, m.Default)
		if avail := w - term.Width(row) - 1; avail > 8 {
			row += th.Render(theme.Subtle, term.Truncate(desc, avail))
		}
		out = append(out, row)
	}
	if m, ok := p.focused(); ok {
		if ls := p.levelsFor(m); len(ls) > 0 {
			glyph := g.RadioOn
			if ls[p.level] == "" {
				glyph = g.RadioOff
			}
			out = append(out, "", "  "+th.Render(theme.Accent, glyph+" "+EffortLabel(ls[p.level])+" effort")+" "+th.Render(theme.Subtle, "←/→ to adjust"))
		}
		// CMD-06: switching mid-conversation loses the prompt cache.
		if env.Session != nil && len(env.Session.Items()) > 0 && (m.Model != p.current[1] || (p.current[0] != "" && m.Provider != p.current[0])) {
			out = append(out, "")
			out = append(out, kit.Para(env, env.Glyphs.Warning+" Switching models mid-conversation re-sends the whole conversation to "+kit.Clean(m.Model)+" without the prompt cache: the next request costs more.", w, 2, theme.Warning)...)
		}
	}
	return out
}

// hint is Claude Code's: "s to use this session only · Enter to save"
// when the focused model can be saved, else Enter uses it for this
// session only.
func (p *Picker) hint() string {
	if p.CanSave == nil {
		return "Enter to switch · Esc to cancel"
	}
	if p.canSave() {
		return "s to use this session only · Enter to save · Esc to cancel"
	}
	return "Enter to use this session only · Esc to cancel"
}

func (p *Picker) Height(env dialogs.Env, w int) int {
	return dialogs.Frame{Hint: p.hint()}.Height(len(p.body(env, w, false)))
}

func (p *Picker) View(env dialogs.Env, w, h int) []string {
	body := p.body(env, w, false)
	f := dialogs.Frame{RuleTok: theme.Rule, Margin: 2, Hint: p.hint()}
	if f.Height(len(body)) > h {
		body = p.body(env, w, true)
	}
	if over := f.Height(len(body)) - h; over > 0 && len(p.models) > 0 {
		// Scroll the model rows so the cursor stays visible.
		head := 2
		for i, l := range body {
			if i > 0 && l == "" {
				head = i + 1
				break
			}
		}
		rows := len(p.models)
		room := max(rows-over-2, 1)
		if rows-over <= 2 {
			room = max(rows-over, 1) // too short for "more" rows
		}
		start := kit.Window(rows, p.cur, 0, room)
		var cut []string
		cut = append(cut, body[:head]...)
		more := rows-over > 2
		if start > 0 && more {
			cut = append(cut, kit.More(env, true, start, 4))
		}
		cut = append(cut, body[head+start:head+min(start+room, rows)]...)
		if rest := rows - start - room; rest > 0 && more {
			cut = append(cut, kit.More(env, false, rest, 4))
		}
		cut = append(cut, body[head+rows:]...)
		body = cut
	}
	return f.Render(env, body, w, h)
}

// Effort is the /effort slider: the levels side by side, ←/→ to move,
// Enter to apply to this session.
type Effort struct {
	levels  []string // "" first (default)
	cur     int
	current string
	model   string
}

// NewEffort builds the slider over levels (without the default step).
func NewEffort(levels []string, current, model string) *Effort {
	e := &Effort{levels: append([]string{""}, levels...), current: current, model: model}
	for i, l := range e.levels {
		if l == current {
			e.cur = i
		}
	}
	return e
}

func (e *Effort) ID() string                   { return EffortID }
func (e *Effort) Placement() dialogs.Placement { return dialogs.Pane }
func (e *Effort) Modal() bool                  { return true }
func (e *Effort) Contexts() []keymap.Context {
	return []keymap.Context{keymap.EffortSlider, keymap.Tabs, keymap.Select}
}

func (e *Effort) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	switch a {
	case keymap.TabsPrev, keymap.SelectPrev:
		e.cur = max(e.cur-1, 0)
	case keymap.TabsNext, keymap.SelectNext:
		e.cur = min(e.cur+1, len(e.levels)-1)
	case keymap.SelectAccept:
		l := e.levels[e.cur]
		if l == e.current {
			return true, dialogs.Close(EffortID, "Kept effort as "+strings.ToLower(EffortLabel(l)))
		}
		c := Chosen{Effort: l, EffortChanged: true}
		return true, tea.Batch(dialogs.Close(EffortID, ""), func() tea.Msg { return c })
	case keymap.SelectCancel, keymap.AppEscape:
		return true, dialogs.Close(EffortID, "Kept effort as "+strings.ToLower(EffortLabel(e.current)))
	}
	return true, nil
}

func (e *Effort) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) { return true, nil }
func (e *Effort) Sync(env dialogs.Env, ch state.Change) tea.Cmd                  { return nil }

func (e *Effort) body(env dialogs.Env, w int) []string {
	th, g := env.Theme, env.Glyphs
	out := []string{kit.Title(env, "Effort")}
	sub := "How hard the model thinks. Applies to this session from the next turn."
	if e.model != "" {
		sub = "How hard " + kit.Clean(e.model) + " thinks. Applies to this session from the next turn."
	}
	out = append(out, kit.Para(env, sub, w, 2, theme.Subtle)...)
	out = append(out, "")
	var cells []string
	for i, l := range e.levels {
		label := EffortLabel(l)
		if l == e.current {
			label += " " + g.Check
		}
		if i == e.cur {
			cells = append(cells, th.RenderMerged(" "+label+" ", theme.SelectionBg, theme.TextStrong))
		} else {
			cells = append(cells, " "+label+" ")
		}
	}
	for _, l := range term.Wrap(strings.Join(cells, " "), max(w-4, 8)) {
		out = append(out, "  "+l)
	}
	glyph := g.RadioOn
	if e.levels[e.cur] == "" {
		glyph = g.RadioOff
	}
	out = append(out, "", "  "+th.Render(theme.Accent, glyph+" "+EffortLabel(e.levels[e.cur])+" effort")+" "+th.Render(theme.Subtle, "←/→ to adjust"))
	return out
}

func (e *Effort) hint() string { return "Enter to apply · Esc to cancel" }

func (e *Effort) Height(env dialogs.Env, w int) int {
	return dialogs.Frame{Hint: e.hint()}.Height(len(e.body(env, w)))
}

func (e *Effort) View(env dialogs.Env, w, h int) []string {
	return dialogs.Frame{RuleTok: theme.Rule, Margin: 2, Hint: e.hint()}.Render(env, e.body(env, w), w, h)
}
