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
	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/claudemodel"
	"regexp"
	"slices"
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
	// KeyHint is the reason line when the provider has no API key or
	// its key was refused (model.list key_hint): it replaces the
	// listing's own error.
	KeyHint string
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
	// SessionModel, when set, names the model picked for this session
	// only and BaseModel the model new sessions use: Claude Code's "Using
	// X for this session only (base model: Y). Picking a model here
	// replaces both."
	SessionModel, BaseModel string
	// Ultracode: the session's ultracode is on and dynamic workflows
	// are available; a model with xhigh shows " · Ultracode on
	// (/effort)" on its effort row.
	Ultracode bool
	// Setting is the model setting as chosen (model.list's
	// session.configured: an alias such as "opusplan", or an id); Model
	// is what it resolves to.
	Setting string
	// FastNote is the fast mode line under the effort row ("" = none).
	FastNote string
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
	// The default is a family row's model (Claude Code's "default" is
	// opus[1m]): the row's capabilities, named by the model.
	for _, m := range p.o.Models {
		if m.Provider == p.o.DefaultProvider && m.Source == state.SourceAlias && m.Default {
			m.Model, m.Source, m.Resolved, m.Display, m.Description, m.Aliases = p.o.DefaultModel, "", "", "", "", nil
			return m
		}
	}
	return state.ModelInfo{Provider: p.o.DefaultProvider, Model: p.o.DefaultModel}
}

// nameOf is a model as messages name it.
func nameOf(m state.ModelInfo) string { return ModelName(m) }

// ModelName names a model in messages as Claude Code does: an alias row
// by the model it stands for ("Sonnet 5.5"), else the catalog's display
// name, else Claude Code's name of a Claude model id, else the id.
func ModelName(m state.ModelInfo) string {
	if m.Source == state.SourceAlias && m.Resolved != "" {
		return kit.Clean(ccprompt.ModelName(m.Resolved))
	}
	if strings.EqualFold(m.Model, "opusplan") {
		return ccprompt.OpusPlanName
	}
	if m.Display != "" {
		return kit.Clean(m.Display)
	}
	return kit.Clean(ccprompt.ModelName(m.Model))
}

// displayName is a model's display name (ModelName).
func displayName(m state.ModelInfo) string { return ModelName(m) }

// modelID is the id a row's model is called with (an alias row's
// resolved id).
func modelID(m state.ModelInfo) string {
	if m.Source == state.SourceAlias && m.Resolved != "" {
		return m.Resolved
	}
	return m.Model
}

func (p *Picker) build() {
	p.rows = nil
	def := p.defaultInfo()
	// Claude Code 2.1.341 (live): "(currently Opus 5.5)", the model's
	// display name.
	ddesc := "Use the default model (currently " + displayName(def) + ")"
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
		if custom || m.Source == state.SourceAlias {
			// Claude Code's family rows: "Opus", "Opus 5.5 · For
			// complex work and everyday tasks".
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
		p.rows = append(p.rows, p.customRow())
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

// customRow is the row of a model in use that no row names, as Claude
// Code 2.1.351 draws it: "Opus Plan Mode" for opusplan, an older Claude
// model by its name with "Newer version available · select Sonnet for
// Sonnet 5.5", any other model by its id with "Custom model".
func (p *Picker) customRow() row {
	info := state.ModelInfo{Provider: p.o.Provider, Model: p.o.Model}
	for _, m := range p.o.Models {
		// opusplan reasons as its model now (a family row's).
		if m.Source == state.SourceAlias && m.Resolved == p.o.Model && (p.o.Provider == "" || m.Provider == p.o.Provider) {
			info = m
			info.Model, info.Source, info.Resolved, info.Display, info.Description, info.Aliases = p.o.Model, "", "", "", "", nil
			break
		}
	}
	if claudemodel.IsOpusPlan(p.o.Setting) {
		info.Model = strings.ToLower(strings.TrimSpace(p.o.Setting))
		return row{kind: rowCustom, info: info, label: "Opus Plan Mode", desc: "Use Opus in plan mode, Sonnet otherwise"}
	}
	r := row{kind: rowCustom, info: info, label: kit.Clean(p.o.Model), desc: "Custom model"}
	if cm, ok := ccprompt.LookupClaudeModel(p.o.Model); ok {
		r.label = kit.Clean(ccprompt.ModelName(p.o.Model))
		canon := claudemodel.Canonical(cm.ID)
		for _, m := range p.o.Models {
			if m.Source != state.SourceAlias || (p.o.Provider != "" && m.Provider != p.o.Provider) {
				continue
			}
			if strings.HasPrefix(canon, "claude-"+m.Model+"-") && claudemodel.Canonical(m.Resolved) != canon {
				r.desc = "Newer version available · select " + kit.Clean(m.Display) + " for " + ModelName(m)
				break
			}
		}
	}
	return r
}

func (p *Picker) isCurrent(m state.ModelInfo) bool {
	if !p.o.Configured || p.o.Model == "" {
		return false
	}
	if m.Provider != p.o.Provider && p.o.Provider != "" {
		return false
	}
	if m.Source == state.SourceAlias {
		// A family row is the model in use when its model is, unless
		// opusplan is (its own row).
		return m.Resolved == p.o.Model && !claudemodel.IsOpusPlan(p.o.Setting)
	}
	if m.Model == p.o.Model || (p.o.Setting != "" && strings.EqualFold(m.Model, p.o.Setting)) {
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
// customDefaultEffort is the level Claude Code 2.1.341 gives a model it
// does not know ("● High effort (default)" on a Custom model row).
const customDefaultEffort = "high"

func (p *Picker) levelsFor(r row) []string {
	m := r.info
	if r.kind == rowDefault {
		m = p.defaultInfo()
	}
	if r.kind == rowCustom {
		m.SupportsEffort = true
	}
	if r.kind == rowCustom && m.DefaultEffort == "" {
		m.DefaultEffort = customDefaultEffort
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
	if r.kind == rowCustom && m.DefaultEffort == "" {
		m.DefaultEffort = customDefaultEffort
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

func (p *Picker) ID() string { return ID }

// AgainWord: Claude Code 2.1.358's picker reads "esc to cancel" and
// "ctrl+c again to close" (live).
func (p *Picker) AgainWord() (string, bool)    { return "close", false }
func (p *Picker) Placement() dialogs.Placement { return dialogs.Pane }
func (p *Picker) Modal() bool                  { return true }
func (p *Picker) Contexts() []keymap.Context {
	return []keymap.Context{keymap.ModelPicker, keymap.Select}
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
	case keymap.ModelPickerSessionOnly:
		if !p.o.FromConfig {
			return true, p.choose(true)
		}
	case keymap.TabsPrev, keymap.TabsNext, keymap.ModelPickerDecreaseEffort, keymap.ModelPickerIncreaseEffort:
		r, _ := p.focused()
		if ls := p.levelsFor(r); len(ls) > 0 {
			if a == keymap.TabsPrev || a == keymap.ModelPickerDecreaseEffort {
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

// settingAlias is the alias the model setting names r's model by, without
// its provider ("" when it names the id): Enter on the row in use keeps a
// saved alias, which goes on following its model, instead of writing the
// id it stands for now (Claude Code 2.1.354 on third-party providers,
// D354-55). A family row of an anthropic provider saves its own name, as
// Claude Code's does on the Anthropic API ("opus[1m]" becomes "opus").
func (p *Picker) settingAlias(r row) string {
	if r.kind != rowModel || r.info.Source == state.SourceAlias {
		return ""
	}
	a := strings.TrimPrefix(strings.TrimSpace(p.o.Setting), r.info.Provider+"/")
	if strings.EqualFold(a, r.info.Model) {
		return ""
	}
	return a
}

func (p *Picker) choose(sessionOnly bool) tea.Cmd {
	r, ok := p.focused()
	if !ok {
		return dialogs.Close(ID, "")
	}
	c := Chosen{Provider: r.info.Provider, Model: r.info.Model, Name: nameOf(r.info), ID: modelID(r.info),
		Effort: p.o.Effort, SessionOnly: sessionOnly}
	if r.kind == rowCustom && claudemodel.IsOpusPlan(r.info.Model) {
		c.Name = ccprompt.OpusPlanName
	}
	if r.kind == rowDefault {
		c.Provider, c.Model, c.Default = "", "", true
		c.Name = nameOf(p.defaultInfo()) + " (default)"
		c.ID = p.defaultInfo().Model
	}
	c.ModelChanged = !p.checked(r)
	if a := p.settingAlias(r); a != "" && !c.ModelChanged {
		c.Model = a
	}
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
// Describe is a model's description in the picker (display name,
// context window, prices, aliases).
func Describe(m state.ModelInfo) string { return describe(m) }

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
		if pr.KeyHint != "" {
			notes = append(notes, kit.Clean(pr.KeyHint))
			continue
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
		if p.o.SessionModel != "" {
			out = append(out, kit.Para(env, "Using "+kit.Clean(p.o.SessionModel)+" for this session only (base model: "+kit.Clean(p.o.BaseModel)+"). Picking a model here replaces both.", w, 2, theme.Subtle)...)
		}
	}
	out = append(out, "")
	// The column fits the widest label, with its ✔ only on the row of
	// the model in use (Claude Code 2.1.351: "1. Default (recommended)
	// Use…" two spaces after the label when Sonnet has the ✔).
	nameW := 0
	for _, r := range p.rows {
		if r.kind != rowHeader {
			cell := fmt.Sprintf("%d. %s", r.num, r.label)
			if p.checked(r) {
				cell += " " + g.Check
			}
			nameW = max(nameW, term.Width(cell))
		}
	}
	nameW = min(nameW+2, max((w+2)/2, 16))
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
		// Claude Code 2.1.341 (live): the number dim, the label in the
		// suggestion colour when selected, the current model's label
		// and ✔ in the success colour.
		num := fmt.Sprintf("%d. ", r.num)
		// Claude Code 2.1.351 (live, 40 and 50 columns, D347-42): a
		// label too long for its column wraps at words within it, and
		// a current model's ✔ goes to the column's end
		// ("1. Default        ✔  Use the" / "   (recommended)     default
		// model"); 2.1.341 cut the label ("Default (reco… ✔").
		room := max(nameW-2-term.Width(num), 1)
		checked := p.checked(r)
		var labels []string
		if checked && term.Width(r.label)+2 > room {
			labels = term.WrapWords(r.label, max(room-2, 1))
		} else if !checked && term.Width(r.label) > room {
			labels = term.WrapWords(r.label, room)
		} else {
			labels = []string{r.label}
		}
		for k, l := range labels {
			labels[k] = term.Truncate(l, room) // a word longer than the column
		}
		style := func(l string) string {
			switch {
			case checked:
				return th.Render(theme.Success, l)
			case i == p.cur:
				return th.Render(theme.Suggestion, l)
			}
			return l
		}
		first := labels[0]
		if checked {
			if len(labels) > 1 {
				first += strings.Repeat(" ", max(room-2-term.Width(first), 0))
			}
			first += " " + g.Check
		}
		padN := max(nameW-term.Width(num)-term.Width(first), 0)
		label := style(first)
		if checked {
			l, _ := strings.CutSuffix(first, " "+g.Check)
			label = style(l) + " " + th.Render(theme.Success, g.Check)
		}
		cell := th.Render(theme.Subtle, num) + label + strings.Repeat(" ", padN)
		line := "  " + marker + cell
		lead := term.Width(line)
		var desc []string
		if avail := w - lead - 1; avail > 8 && r.desc != "" {
			desc = term.Wrap(r.desc, avail)
		}
		indent := strings.Repeat(" ", 4+term.Width(num))
		for j := 0; j < max(len(labels), len(desc), 1); j++ {
			row := line
			if j > 0 {
				row = strings.Repeat(" ", lead)
				if j < len(labels) {
					row = indent + style(labels[j]) + strings.Repeat(" ", max(lead-len(indent)-term.Width(labels[j]), 0))
				}
			}
			if j < len(desc) {
				row += th.Render(theme.Subtle, desc[j])
			}
			out = append(out, row)
		}
	}
	// Providers whose models cannot be listed for lack of a key (or a
	// refused one) and that have no group header to carry the reason.
	if notes := p.keyNotes(); len(notes) > 0 {
		out = append(out, "")
		for _, n := range notes {
			out = append(out, term.Truncate("  "+th.Render(theme.Warning, n), w))
		}
	}
	if r, ok := p.focused(); ok {
		if ls := p.levelsFor(r); len(ls) > 0 {
			l := ls[p.level]
			label := EffortGlyph(l, g.ASCII) + " " + EffortLabel(l) + " effort"
			if l != "" && l == p.defaultEffortOf(r) {
				label += " (default)"
			}
			if p.o.Ultracode && slices.Contains(ls, "xhigh") {
				label += " · Ultracode on (/effort)"
			}
			// The glyph in the accent colour, the words dim (Claude Code
			// 2.1.341, live).
			glyph, words, _ := strings.Cut(label, " ")
			// Claude Code 2.1.341 wraps the row within the margins
			// ("◐ Medium effort (default) ←/→ to" / "adjust" at 40).
			out = append(out, "")
			for k, l := range term.WrapWords(glyph+" "+words+" ←/→ to adjust", max(w-4, 1)) {
				if k == 0 {
					l = th.Render(theme.Accent, glyph) + th.Render(theme.Subtle, strings.TrimPrefix(l, glyph))
				} else {
					l = th.Render(theme.Subtle, l)
				}
				out = append(out, "  "+l)
			}
		} else if r.kind != rowHeader {
			// Claude Code: "Effort not supported for <model>" (dim).
			name := nameOf(r.info)
			if r.kind == rowDefault {
				name = nameOf(p.defaultInfo())
			}
			out = append(out, "", "  "+th.Render(theme.Subtle, EffortGlyph("", g.ASCII)+" Effort not supported for "+name))
		}
	}
	if p.o.FastNote != "" {
		out = append(out, "")
		for _, l := range term.WrapWords(p.o.FastNote, max(w-4, 1)) {
			out = append(out, "  "+th.Render(theme.Subtle, l))
		}
	}
	return out
}

// keyNotes are the reason lines of the providers with a key problem
// whose group header is not shown (one provider, or no model listed).
func (p *Picker) keyNotes() []string {
	headers := map[string]bool{}
	for _, r := range p.rows {
		if r.kind == rowHeader {
			headers[r.info.Provider] = true
		}
	}
	var out []string
	for _, pr := range p.o.Providers {
		if pr.KeyHint != "" && !headers[pr.Name] {
			out = append(out, kit.Clean(pr.Name)+": "+kit.Clean(pr.KeyHint))
		}
	}
	return out
}

func (p *Picker) hint() string {
	if p.o.FromConfig {
		h := "enter to confirm · esc to go back"
		if p.o.CanRefresh {
			h = "enter to confirm · " + p.refreshHint() + " · esc to go back"
		}
		return h
	}
	parts := []string{"↑/↓ to navigate", "s to use this session only", "enter to save"}
	if p.o.CanRefresh {
		parts = append(parts, p.refreshHint())
	}
	return strings.Join(append(parts, "esc to cancel"), " · ")
}

func (p *Picker) refreshHint() string {
	if p.refreshing {
		return "refreshing model lists…"
	}
	return "r to refresh"
}

// optionRow matches a numbered option's first row ("  ❯ 2. Opus").
var optionRow = regexp.MustCompile(`^\s*(\S+\s+)?\d+\. `)

func (p *Picker) Height(env dialogs.Env, w int) int {
	return dialogs.Frame{Hint: p.hint()}.Height(len(p.body(env, w, false)))
}

func (p *Picker) View(env dialogs.Env, w, h int) []string {
	body := p.body(env, w, false)
	f := dialogs.Frame{RuleTok: theme.Rule, Margin: 2, Hint: p.hint()}
	// Claude Code 2.1.341 (live, captures cc-2.1.341/small) keeps the
	// description on a short screen: the list shrinks to one row, and
	// what still does not fit is cut at the bottom.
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
		if _, ok := p.focused(); ok {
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
		// Claude Code 2.1.341 (live, /model at 12 rows; captures
		// cc-2.1.341/small): the list keeps two rows at least, the
		// options cut off counted on a "↓ N more" (or "↑ N more") row.
		room = max(room, min(2, len(list)))
		start := kit.Window(len(list), curLine, 0, room)
		shown := list[start:min(start+room, len(list))]
		options := func(ls []string) int {
			n := 0
			for _, l := range ls {
				if optionRow.MatchString(term.StripANSI(l)) {
					n++
				}
			}
			return n
		}
		if below := options(list[start+len(shown):]); below > 0 && len(shown) > 1 && !strings.Contains(shown[len(shown)-1], env.Glyphs.Prompt) {
			below += options(shown[len(shown)-1:])
			shown = append(shown[:len(shown)-1:len(shown)-1], "    "+env.Theme.Render(theme.Subtle, fmt.Sprintf("%s %d more", env.Glyphs.Down, below)))
		}
		if above := options(list[:start]); above > 0 && len(shown) > 1 && !strings.Contains(shown[0], env.Glyphs.Prompt) {
			above += options(shown[:1])
			shown = append([]string{"    " + env.Theme.Render(theme.Subtle, fmt.Sprintf("%s %d more", env.Glyphs.Up, above))}, shown[1:]...)
		}
		var cut []string
		cut = append(cut, body[:head]...)
		cut = append(cut, shown...)
		cut = append(cut, body[len(body)-tail:]...)
		body = cut
	}
	return f.Render(env, body, w, h)
}

// Effort is the /effort slider as Claude Code 2.1.337 draws it (vo): a
// "Faster … Smarter" header over a 42-column ─ track with a bold ▲ under
// the chosen level, the level names below (the chosen one bold in its
// colour, the others dim) and, with max chosen, the max warning. Enter
// saves (or uses this session only when the level cannot be saved), s
// uses the level for this session only, Esc cancels.
type Effort struct {
	levels  []string
	cur     int
	start   int
	current string
	o       EffortOpts
	ultra   bool
}

// EffortOpts are the slider's optional parts (Claude Code's Ct and xo).
type EffortOpts struct {
	// CapNote is shown under the slider when maxEffortLevel cut the
	// levels: "Higher effort levels are capped by your settings or
	// organization."
	CapNote string
	// LevelLine is the line under the slider for a level (Claude Code's
	// mo: "The default effort for this model", "~2x the estimated cost
	// of high (the default)"); nil or "" draws none.
	LevelLine func(level string) string
	// UltracodeAvailable shows the Ultracode row (Tab toggles it);
	// Ultracode is its state when the slider opens.
	UltracodeAvailable bool
	Ultracode          bool
}

// EffortChosen asks the app to set the session's effort to Level.
type EffortChosen struct {
	Level string
	// SessionOnly: s, or a level Claude Code never saves (max).
	SessionOnly bool
	// LevelChanged: the ▲ moved from where it opened.
	LevelChanged bool
	// UltracodeChanged: Tab changed the Ultracode row; Ultracode is
	// its new state.
	UltracodeChanged bool
	Ultracode        bool
}

// UltracodeDescription is Claude Code's fto.
const UltracodeDescription = "dynamic workflows on every task"

// MaxWarning is Claude Code's warning under the max level (wle).
const MaxWarning = "May use excessive tokens resulting in long response times or overthinking. Use sparingly for the hardest tasks."

// Slider geometry (Claude Code's Jn, qn, Xn): the full five-level track
// is 42 columns wide; label gaps are 5, 5, 5 and 6 columns; a shorter
// track is at least 14 columns wide.
const (
	sliderWidth    = 42
	sliderMinWidth = 14
)

var sliderGaps = []int{5, 5, 5, 6}

// NewEffort builds the slider over levels; it opens on current, else on
// def (the model's default level), else on high.
func NewEffort(levels []string, current, def string) *Effort {
	return NewEffortWith(levels, current, def, EffortOpts{})
}

// NewEffortWith is NewEffort with the optional parts.
func NewEffortWith(levels []string, current, def string, o EffortOpts) *Effort {
	e := &Effort{levels: levels, current: current, cur: min(3, max(len(levels)-1, 0)), o: o, ultra: o.Ultracode}
	for _, want := range []string{"high", def, current} {
		for i, l := range levels {
			if l == want && want != "" {
				e.cur = i
			}
		}
	}
	e.start = e.cur
	return e
}

func (e *Effort) ID() string                   { return EffortID }
func (e *Effort) Placement() dialogs.Placement { return dialogs.Pane }
func (e *Effort) Modal() bool                  { return true }
func (e *Effort) Contexts() []keymap.Context {
	return []keymap.Context{keymap.EffortSlider, keymap.Select}
}

// Level is the level under the ▲.
func (e *Effort) Level() string { return e.levels[e.cur] }

// sessionOnlyLevel: Claude Code saves low, medium, high and xhigh only.
func sessionOnlyLevel(l string) bool { return l == "max" }

// sessionOnlyChoice: Enter cannot save (max, or only Ultracode changed).
func (e *Effort) sessionOnlyChoice() bool {
	return sessionOnlyLevel(e.Level()) || (e.cur == e.start && e.ultra != e.o.Ultracode)
}

func (e *Effort) choose(sessionOnly bool) tea.Cmd {
	c := EffortChosen{Level: e.Level(), SessionOnly: sessionOnly || e.sessionOnlyChoice(),
		LevelChanged: e.cur != e.start, UltracodeChanged: e.ultra != e.o.Ultracode, Ultracode: e.ultra}
	return tea.Batch(dialogs.Close(EffortID, ""), func() tea.Msg { return c })
}

func (e *Effort) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	switch a {
	case keymap.TabsPrev, keymap.SelectPrev, keymap.EffortSliderDecrease:
		e.cur = max(e.cur-1, 0)
	case keymap.TabsNext, keymap.SelectNext, keymap.EffortSliderIncrease:
		e.cur = min(e.cur+1, len(e.levels)-1)
	case keymap.EffortSliderSessionOnly:
		return true, e.choose(true)
	case keymap.EffortSliderToggleUltra:
		if e.o.UltracodeAvailable {
			e.ultra = !e.ultra
		}
	case keymap.SelectAccept:
		return true, e.choose(false)
	case keymap.SelectCancel, keymap.AppEscape:
		return true, dialogs.Close(EffortID, "Cancelled")
	}
	return true, nil
}

func (e *Effort) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	return true, nil
}

func (e *Effort) Sync(env dialogs.Env, ch state.Change) tea.Cmd { return nil }

// levelToken is the colour of a chosen level (Claude Code's Kt: low
// warning, medium success, high permission, xhigh shimmer, max rainbow).
func levelToken(l string) theme.Token {
	switch l {
	case "low":
		return theme.Warning
	case "medium":
		return theme.Success
	case "high":
		return theme.Suggestion // Claude Code "permission"
	case "xhigh":
		return theme.ModeAcceptEdits
	}
	return theme.Accent
}

// rainbowTokens colour max letter by letter.
var rainbowTokens = []theme.Token{theme.Error, theme.Accent, theme.Warning, theme.Success, theme.ModePlan, theme.ModeAcceptEdits}

// geometry is the slider's layout: the label starts, the ▲ columns and
// the width.
func (e *Effort) geometry() (starts, tri []int, width int) {
	x := 0
	for i, l := range e.levels {
		starts = append(starts, x)
		tri = append(tri, x+(len(l)-1)/2)
		gap := 5
		if i < len(sliderGaps) {
			gap = sliderGaps[i]
		}
		x += len(l) + gap
	}
	last := len(e.levels) - 1
	width = max(starts[last]+len(e.levels[last]), sliderMinWidth)
	if len(e.levels) == 5 {
		width = max(width, sliderWidth)
	}
	return starts, tri, width
}

func (e *Effort) body(env dialogs.Env, w int) []string {
	th := env.Theme
	out := []string{kit.Title(env, "Effort"), ""}
	if len(e.levels) == 0 {
		return out
	}
	starts, tri, width := e.geometry()
	// Centred with the Ultracode column right of the track ("      Ultracode
	// off": 20 columns), as Claude Code 2.1.339 lays it out.
	block := width
	if e.o.UltracodeAvailable {
		block += 20
	}
	pad := strings.Repeat(" ", max((w-block+1)/2, 2))
	out = append(out, pad+"Faster"+strings.Repeat(" ", max(width-13, 1))+"Smarter")
	var track strings.Builder
	for x := 0; x < width; x++ {
		chosen := tri[e.cur] == x
		switch {
		case chosen:
			// Claude Code 2.1.341: bold in the terminal's own colour.
			track.WriteString(dialogs.TitleSpec.Render("▲"))
		default:
			track.WriteString(th.Render(theme.Subtle, "─"))
		}
	}
	// Claude Code 2.1.339: the Ultracode switch sits right of the track,
	// "tab to toggle" under it, the description of an active Ultracode
	// under the levels; one row (blank without it) before the level's
	// line.
	trackRow := pad + track.String()
	if e.o.UltracodeAvailable {
		if e.ultra {
			trackRow += "      " + th.Render(theme.Accent, "Ultracode  on")
		} else {
			trackRow += "      " + dialogs.TitleSpec.Render("Ultracode") + "  " + th.Render(theme.Subtle, "off")
		}
	}
	out = append(out, trackRow)
	var labels strings.Builder
	col := 0
	for i, l := range e.levels {
		labels.WriteString(strings.Repeat(" ", starts[i]-col))
		col = starts[i] + len(l)
		switch {
		case i != e.cur:
			labels.WriteString(th.Render(theme.Subtle, l))
		case l == "max":
			for j, r := range l {
				labels.WriteString(th.Render(rainbowTokens[j%len(rainbowTokens)], string(r)))
			}
		default:
			sp := th.Spec(levelToken(l))
			sp.Bold = true
			labels.WriteString(sp.Render(l))
		}
	}
	if e.o.UltracodeAvailable {
		labels.WriteString(strings.Repeat(" ", max(width-col, 0)) + "      " + th.Render(theme.Subtle, "tab to toggle"))
	}
	out = append(out, pad+labels.String())
	if e.o.UltracodeAvailable && e.ultra {
		out = append(out, pad+th.Render(theme.Subtle, term.Truncate("Ultracode: "+UltracodeDescription, max(w-len(pad)-2, 8))))
	} else {
		out = append(out, "")
	}
	line := ""
	if e.o.LevelLine != nil {
		line = e.o.LevelLine(e.Level())
	}
	if line == "" && e.Level() == "max" {
		line = MaxWarning
	}
	if line != "" {
		tok := theme.Subtle
		if e.Level() == "max" && e.o.LevelLine != nil && e.o.LevelLine(e.Level()) != "" {
			tok = theme.Warning
		}
		for _, l := range term.Wrap(line, max(w-7, 8)) {
			out = append(out, "     "+th.Render(tok, l))
		}
	}
	if e.o.CapNote != "" {
		out = append(out, "")
		for _, l := range term.Wrap(e.o.CapNote, max(w-4, 8)) {
			out = append(out, "  "+th.Render(theme.Subtle, l))
		}
	}
	return out
}

// hint is Claude Code 2.1.339's binding list: "←/→ to adjust · s to use
// this session only · enter to save · esc to cancel", or with a level
// that is not saved "←/→ to adjust · enter to use this session only · Esc
// to cancel".
func (e *Effort) hint() string {
	if len(e.levels) > 0 && e.sessionOnlyChoice() {
		return "←/→ to adjust · enter to use this session only · esc to cancel"
	}
	return "←/→ to adjust · s to use this session only · enter to save · esc to cancel"
}

func (e *Effort) Height(env dialogs.Env, w int) int {
	return dialogs.Frame{Hint: e.hint()}.Height(len(e.body(env, w)))
}

func (e *Effort) View(env dialogs.Env, w, h int) []string {
	return dialogs.Frame{RuleTok: theme.Rule, Margin: 2, Hint: e.hint()}.Render(env, e.body(env, w), w, h)
}

// PriceText is priceText for other views (the agents view's /model).
func PriceText(m state.ModelInfo) string { return priceText(m) }
