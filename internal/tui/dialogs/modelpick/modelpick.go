// Package modelpick is the /model picker as Claude Code 2.1.337 draws it
// (docs/cc-parity/source-notes/configuration-2.1.337.md §8.4, requirements
// CMD-06, CMD-07, HEAD-14, CONF-130..134) and the /effort slider.
//
// The picker lists "Default (recommended)" first, then the models of
// sxh-daemon's model.list, numbered, with ✔ on the model in use and an
// effort row "● High effort ←/→ to adjust" for models that take an
// effort. Enter saves the pick as the default for new sessions, s uses
// it for this session only, Esc keeps the model.
//
// sxh extension: the models are grouped by provider under a header row
// when the daemon has more than one provider (the header tells the state
// of the provider's model discovery), and r fetches the providers'
// model lists again (feature model_refresh).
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
	// Provider and Model are the pick; both empty with Default.
	Provider, Model string
	// Default is the "Default (recommended)" row: the daemon's default
	// model, and no model setting.
	Default bool
	// Name is the pick as messages name it ("GPT-6 Luna", "Opus 5.5
	// (default)").
	Name string
	// ID is the canonical id of the picked model (the key of its
	// modelSettings entry); with Default, the default model's.
	ID     string
	Effort string
	// ModelChanged and EffortChanged compare with the model and effort
	// in use when the picker opened.
	ModelChanged  bool
	EffortChanged bool
	// SessionOnly is s: the pick is not saved.
	SessionOnly bool
}

// Refresh asks the app to fetch the model lists again and call Update.
type Refresh struct{}

// Provider is what a group header shows of a provider.
type Provider struct {
	Name string
	// Default marks the daemon's default provider.
	Default bool
	// Discovery is the state of the model discovery ("" when the
	// provider does not discover its models): ok, stale, failed,
	// pending; Error is the last fetch error.
	Discovery, Error string
}

// Options configure the picker.
type Options struct {
	Models    []state.ModelInfo
	Providers []Provider
	// DefaultProvider and DefaultModel are the daemon's default.
	DefaultProvider, DefaultModel string
	// Provider and Model are the model in use; Configured says it was
	// picked (session or model setting): otherwise Default has the ✔.
	Provider, Model string
	Configured      bool
	// Effort is the session's effort ("" = the model's default); Levels
	// the daemon's effort levels.
	Effort string
	Levels []string
	// FromConfig: opened from the /config Model row (Enter confirms,
	// Esc goes back, no session-only pick).
	FromConfig bool
	// CanRefresh offers r (feature model_refresh).
	CanRefresh bool
}

type rowKind uint8

const (
	rowHeader rowKind = iota
	rowDefault
	rowModel
	rowCustom
)

type row struct {
	kind  rowKind
	info  state.ModelInfo
	label string
	desc  string
	num   int
}

// Picker is the model picker pane.
type Picker struct {
	o          Options
	rows       []row
	cur        int // index into rows (never a header)
	level      int // index into levelsFor(focused) of the effort row
	refreshing bool
}

// New builds the picker.
func New(o Options) *Picker {
	p := &Picker{o: o}
	p.build()
	return p
}

// Update replaces the model list (after a refresh), keeping the
// highlight on the same model.
func (p *Picker) Update(models []state.ModelInfo, providers []Provider) {
	key := ""
	if r, ok := p.focused(); ok {
		key = r.info.Provider + "/" + r.info.Model
		if r.kind == rowDefault {
			key = "\x00default"
		}
	}
	p.o.Models, p.o.Providers, p.refreshing = models, providers, false
	p.build()
	for i, r := range p.rows {
		k := r.info.Provider + "/" + r.info.Model
		if r.kind == rowDefault {
			k = "\x00default"
		}
		if r.kind != rowHeader && k == key {
			p.cur = i
		}
	}
	p.syncLevel()
}

// Models are the listed models.
func (p *Picker) Models() []state.ModelInfo { return p.o.Models }

// Refreshing marks a refresh under way (shown in the hint).
func (p *Picker) Refreshing() bool { return p.refreshing }

func (p *Picker) defaultInfo() state.ModelInfo {
	for _, m := range p.o.Models {
		if m.Provider == p.o.DefaultProvider && m.Model == p.o.DefaultModel {
			return m
		}
	}
	return state.ModelInfo{Provider: p.o.DefaultProvider, Model: p.o.DefaultModel}
}

// nameOf is a model as messages name it.
func nameOf(m state.ModelInfo) string {
	if m.Display != "" {
		return kit.Clean(m.Display)
	}
	return kit.Clean(m.Model)
}

func (p *Picker) build() {
	p.rows = nil
	def := p.defaultInfo()
	ddesc := "Use the default model (currently " + nameOf(def) + ")"
	if pr := priceText(def); pr != "" {
		ddesc += " · " + pr
	}
	p.rows = append(p.rows, row{kind: rowDefault, info: def, label: "Default (recommended)", desc: ddesc})
	providers := map[string]bool{}
	for _, m := range p.o.Models {
		providers[m.Provider] = true
	}
	grouped := len(providers) > 1
	last := "\x00"
	found := false
	for _, m := range p.o.Models {
		// modelPicker rows (Source "picker") follow the built-in list
		// as Claude Code shows them: their label and description, no
		// group header of their own.
		custom := m.Source == "picker"
		if grouped && m.Provider != last && !custom {
			p.rows = append(p.rows, row{kind: rowHeader, info: state.ModelInfo{Provider: m.Provider}})
			last = m.Provider
		}
		label, desc := kit.Clean(m.Model), describe(m)
		if custom {
			if m.Display != "" {
				label = kit.Clean(m.Display)
			}
			if m.Description != "" {
				desc = kit.Clean(m.Description)
			}
		}
		p.rows = append(p.rows, row{kind: rowModel, info: m, label: label, desc: desc})
		if p.isCurrent(m) {
			found = true
		}
	}
	if p.o.Configured && !found && p.o.Model != "" {
		// A model the lists do not name (a provider that takes any name):
		// Claude Code's "Custom model" row.
		p.rows = append(p.rows, row{kind: rowCustom, info: state.ModelInfo{Provider: p.o.Provider, Model: p.o.Model},
			label: kit.Clean(p.o.Model), desc: "Custom model"})
	}
	n := 0
	p.cur = 0
	for i := range p.rows {
		if p.rows[i].kind == rowHeader {
			continue
		}
		n++
		p.rows[i].num = n
		if p.checked(p.rows[i]) {
			p.cur = i
		}
	}
	p.syncLevel()
}

func (p *Picker) isCurrent(m state.ModelInfo) bool {
	if !p.o.Configured || p.o.Model == "" {
		return false
	}
	if m.Provider != p.o.Provider && p.o.Provider != "" {
		return false
	}
	if m.Model == p.o.Model {
		return true
	}
	for _, a := range m.Aliases {
		if strings.EqualFold(a, p.o.Model) {
			return true
		}
	}
	return false
}

// checked says whether r has the ✔.
func (p *Picker) checked(r row) bool {
	switch r.kind {
	case rowDefault:
		return !p.o.Configured || p.o.Model == ""
	case rowModel:
		return p.isCurrent(r.info)
	case rowCustom:
		return true
	}
	return false
}

func (p *Picker) focused() (row, bool) {
	if p.cur < 0 || p.cur >= len(p.rows) || p.rows[p.cur].kind == rowHeader {
		return row{}, false
	}
	return p.rows[p.cur], true
}

// levelsFor lists the effort steps of r: "" (the model's default)
// first, then the model's levels (or the daemon's when the model lists
// none). A model that takes no effort has none.
func (p *Picker) levelsFor(r row) []string {
	m := r.info
	if r.kind == rowDefault {
		m = p.defaultInfo()
	}
	if r.kind == rowCustom {
		m.SupportsEffort = true
	}
	if !m.SupportsEffort {
		return nil
	}
	ls := m.EffortLevels
	if len(ls) == 0 {
		ls = p.o.Levels
	}
	// With the model's own default known, the steps are its levels, the
	// default marked "(default)" (Claude Code); otherwise "" stands for
	// the default first.
	if d := p.defaultEffortOf(r); d != "" {
		return ls
	}
	return append([]string{""}, ls...)
}

// defaultEffortOf is the level r's model reasons at by default, when
// model.list says so and the level is one of its steps.
func (p *Picker) defaultEffortOf(r row) string {
	m := r.info
	if r.kind == rowDefault {
		m = p.defaultInfo()
	}
	ls := m.EffortLevels
	if len(ls) == 0 {
		ls = p.o.Levels
	}
	for _, l := range ls {
		if l == m.DefaultEffort && l != "" {
			return l
		}
	}
	return ""
}

func (p *Picker) syncLevel() {
	r, _ := p.focused()
	ls := p.levelsFor(r)
	p.level = 0
	want := p.o.Effort
	if want == "" {
		want = p.defaultEffortOf(r)
	}
	for i, l := range ls {
		if l == want {
			p.level = i
		}
	}
}

func (p *Picker) ID() string                   { return ID }
func (p *Picker) Placement() dialogs.Placement { return dialogs.Pane }
func (p *Picker) Modal() bool                  { return true }
func (p *Picker) Contexts() []keymap.Context {
	return []keymap.Context{keymap.Tabs, keymap.Select}
}

func (p *Picker) move(d int) {
	n := len(p.rows)
	for i := 0; i < n; i++ {
		p.cur = (p.cur + d + n) % n
		if p.rows[p.cur].kind != rowHeader {
			break
		}
	}
	p.syncLevel()
}

func (p *Picker) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	switch a {
	case keymap.SelectPrev:
		p.move(-1)
	case keymap.SelectNext:
		p.move(1)
	case keymap.TabsPrev, keymap.TabsNext:
		r, _ := p.focused()
		if ls := p.levelsFor(r); len(ls) > 0 {
			if a == keymap.TabsPrev {
				p.level = max(p.level-1, 0)
			} else {
				p.level = min(p.level+1, len(ls)-1)
			}
		}
	case keymap.SelectChoose:
		var n int
		if _, err := fmt.Sscanf(key, "%d", &n); err == nil {
			for i, r := range p.rows {
				if r.kind != rowHeader && r.num == n {
					p.cur = i
					p.syncLevel()
					return true, p.choose(false)
				}
			}
		}
	case keymap.SelectAccept:
		return true, p.choose(false)
	case keymap.SelectCancel, keymap.AppEscape:
		return true, dialogs.Close(ID, "Kept model as "+p.currentName())
	}
	return true, nil
}

// currentName names the model in use for "Kept model as X".
func (p *Picker) currentName() string {
	for _, r := range p.rows {
		if r.kind != rowHeader && p.checked(r) {
			if r.kind == rowDefault {
				return nameOf(p.defaultInfo()) + " (default)"
			}
			return nameOf(r.info)
		}
	}
	return kit.Clean(p.o.Model)
}

func (p *Picker) choose(sessionOnly bool) tea.Cmd {
	r, ok := p.focused()
	if !ok {
		return dialogs.Close(ID, "")
	}
	c := Chosen{Provider: r.info.Provider, Model: r.info.Model, Name: nameOf(r.info), ID: r.info.Model,
		Effort: p.o.Effort, SessionOnly: sessionOnly}
	if r.kind == rowDefault {
		c.Provider, c.Model, c.Default = "", "", true
		c.Name = nameOf(p.defaultInfo()) + " (default)"
		c.ID = p.defaultInfo().Model
	}
	c.ModelChanged = !p.checked(r)
	if ls := p.levelsFor(r); len(ls) > 0 {
		c.Effort = ls[p.level]
		if c.Effort == p.defaultEffortOf(r) && p.o.Effort == "" {
			// The default level picked while none is set: still none.
			c.Effort = ""
		}
		c.EffortChanged = c.Effort != p.o.Effort
	}
	return tea.Batch(dialogs.Close(ID, ""), func() tea.Msg { return c })
}

func (p *Picker) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	switch msg.Text {
	case "s":
		if !p.o.FromConfig {
			return true, p.choose(true)
		}
	case "r":
		if p.o.CanRefresh && !p.refreshing {
			p.refreshing = true
			return true, func() tea.Msg { return Refresh{} }
		}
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

// EffortGlyph is the mark of an effort level, as Claude Code's: ○ low,
// ◐ medium, ● high, ◉ xhigh, ◈ max; ◌ for the model's default.
func EffortGlyph(l string, ascii bool) string {
	if ascii {
		return "*"
	}
	switch l {
	case "low":
		return "○"
	case "medium":
		return "◐"
	case "high":
		return "●"
	case "xhigh":
		return "◉"
	case "max":
		return "◈"
	}
	return "◌"
}

// describe is a model row's description: its name, context window and
// prices.
func describe(m state.ModelInfo) string {
	var parts []string
	if m.Display != "" && m.Display != m.Model {
		parts = append(parts, kit.Clean(m.Display))
	}
	if m.ContextWindow > 0 {
		parts = append(parts, kit.Tokens(m.ContextWindow)+" context")
	}
	if pr := priceText(m); pr != "" {
		parts = append(parts, pr)
	}
	if len(m.Aliases) > 0 {
		parts = append(parts, "alias "+kit.Clean(strings.Join(m.Aliases, ", ")))
	}
	return strings.Join(parts, " · ")
}

// priceText is "$4/$20 per Mtok" ("" without a price list).
func priceText(m state.ModelInfo) string {
	if m.Pricing == nil {
		return ""
	}
	return fmt.Sprintf("$%s/$%s per Mtok", price(m.Pricing.InputPerMTok), price(m.Pricing.OutputPerMTok))
}

func price(f float64) string {
	s := fmt.Sprintf("%.2f", f)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	return s
}

// header is a provider group's row.
func (p *Picker) header(env dialogs.Env, name string, w int) string {
	th := env.Theme
	var notes []string
	if name == p.o.DefaultProvider {
		notes = append(notes, "default provider")
	}
	for _, pr := range p.o.Providers {
		if pr.Name != name {
			continue
		}
		if pr.Default && name != p.o.DefaultProvider {
			notes = append(notes, "default provider")
		}
		switch pr.Discovery {
		case "pending":
			notes = append(notes, "listing models…")
		case "stale":
			notes = append(notes, "refreshing the list…")
		case "failed":
			n := "model list failed"
			if pr.Error != "" {
				n += ": " + kit.Clean(pr.Error)
			}
			notes = append(notes, n)
		}
	}
	line := "  " + th.Render(theme.TextStrong, kit.Clean(name))
	if len(notes) > 0 {
		line += th.Render(theme.Subtle, " · "+strings.Join(notes, " · "))
	}
	return term.Truncate(line, w)
}

func (p *Picker) body(env dialogs.Env, w int, compact bool) []string {
	th, g := env.Theme, env.Glyphs
	out := []string{kit.Title(env, "Select model")}
	if !compact {
		out = append(out, kit.Para(env, "Your pick is the default for new sessions. For other models, use --model.", w, 2, theme.Subtle)...)
	}
	out = append(out, "")
	nameW := 0
	for _, r := range p.rows {
		if r.kind != rowHeader {
			nameW = max(nameW, term.Width(fmt.Sprintf("%d. %s %s", r.num, r.label, g.Check)))
		}
	}
	nameW = min(nameW+2, max(w/2, 16))
	for i, r := range p.rows {
		if r.kind == rowHeader {
			if i > 0 {
				out = append(out, "")
			}
			out = append(out, p.header(env, r.info.Provider, w))
			continue
		}
		marker := "  "
		if i == p.cur {
			marker = th.Render(theme.Suggestion, g.Prompt) + " "
		}
		name := fmt.Sprintf("%d. %s", r.num, r.label)
		cell := name
		if p.checked(r) {
			cell += " " + g.Check
		}
		cell = term.PadRight(term.Truncate(cell, nameW), nameW)
		if i == p.cur {
			cell = th.Render(theme.Suggestion, cell)
		}
		line := "  " + marker + cell
		lead := term.Width(line)
		if avail := w - lead - 1; avail > 8 && r.desc != "" {
			for j, part := range term.Wrap(r.desc, avail) {
				if j == 0 {
					line += th.Render(theme.Subtle, part)
					out = append(out, line)
					continue
				}
				out = append(out, strings.Repeat(" ", lead)+th.Render(theme.Subtle, part))
			}
			continue
		}
		out = append(out, line)
	}
	if r, ok := p.focused(); ok {
		if ls := p.levelsFor(r); len(ls) > 0 {
			l := ls[p.level]
			label := EffortGlyph(l, g.ASCII) + " " + EffortLabel(l) + " effort"
			if l != "" && l == p.defaultEffortOf(r) {
				label += " (default)"
			}
			out = append(out, "", "  "+th.Render(theme.Accent, label)+" "+th.Render(theme.Subtle, "←/→ to adjust"))
		}
	}
	return out
}

func (p *Picker) hint() string {
	if p.o.FromConfig {
		h := "Enter to confirm · Esc to go back"
		if p.o.CanRefresh {
			h = "Enter to confirm · " + p.refreshHint() + " · Esc to go back"
		}
		return h
	}
	parts := []string{"↑/↓ to navigate", "s to use this session only", "Enter to save"}
	if p.o.CanRefresh {
		parts = append(parts, p.refreshHint())
	}
	return strings.Join(append(parts, "Esc to cancel"), " · ")
}

func (p *Picker) refreshHint() string {
	if p.refreshing {
		return "refreshing model lists…"
	}
	return "r to refresh"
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
	if over := f.Height(len(body)) - h; over > 0 {
		// Scroll the list so the highlighted row stays visible: keep
		// the title and the effort row, cut list rows around the cursor.
		head := 2
		for i, l := range body {
			if i > 0 && l == "" {
				head = i + 1
				break
			}
		}
		tail := 0
		if r, ok := p.focused(); ok && len(p.levelsFor(r)) > 0 {
			tail = 2
		}
		list := body[head : len(body)-tail]
		room := max(len(list)-over, 1)
		// The cursor's line in list: count lines up to it.
		curLine := 0
		for i, l := range list {
			if strings.Contains(l, env.Glyphs.Prompt) {
				curLine = i
				break
			}
		}
		start := kit.Window(len(list), curLine, 0, room)
		var cut []string
		cut = append(cut, body[:head]...)
		cut = append(cut, list[start:min(start+room, len(list))]...)
		cut = append(cut, body[len(body)-tail:]...)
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
	return []keymap.Context{keymap.Tabs, keymap.Select}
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
