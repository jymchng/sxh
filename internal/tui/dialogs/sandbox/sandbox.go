// Package sandbox is /sandbox's dialog (Claude Code 2.1.337, the sandbox
// chunk `de`): "Sandbox" with the tabs Mode, Overrides and Config, plus
// Dependencies when the dependency check warns (only Dependencies when
// it fails). Mode and Overrides choose with Enter; the app writes the
// choice (sandbox.update) and records Claude Code's result line. Esc
// closes it without output.
package sandbox

import (
	"strings"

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
const ID = "sandbox"

// Dependency is one dependency of sandbox.status.
type Dependency struct {
	Name     string `json:"name"`
	Found    bool   `json:"found"`
	Required bool   `json:"required"`
	Install  string `json:"install"`
}

// Status is the part of sandbox.status the dialog shows.
type Status struct {
	Platform         string       `json:"platform"`
	Backend          string       `json:"backend"`
	Available        bool         `json:"available"`
	Dependencies     []Dependency `json:"dependencies"`
	Errors           []string     `json:"errors"`
	Warnings         []string     `json:"warnings"`
	Enabled          bool         `json:"enabled"`
	AutoAllow        bool         `json:"auto_allow"`
	AllowUnsandboxed bool         `json:"allow_unsandboxed_commands"`
	ExcludedCommands []string     `json:"excluded_commands"`
	Managed          bool         `json:"managed"`
	Network          struct {
		AllowedDomains []string `json:"allowed_domains"`
		DeniedDomains  []string `json:"denied_domains"`
	} `json:"network"`
	Filesystem struct {
		AllowWrite []string `json:"allow_write"`
		Protected  []string `json:"protected"`
		Hidden     []string `json:"hidden"`
	} `json:"filesystem"`
	WritableDirs []string `json:"writable_dirs"`
}

// Choice is a Mode or Overrides choice: the fields to write and the
// line Claude Code records on success.
type Choice struct {
	Enabled          *bool
	AutoAllow        *bool
	AllowUnsandboxed *bool
	Result           string
}

// Mode results (Claude Code's texts).
const (
	ResultAutoAllow = "✓ Sandbox enabled with auto-allow for bash commands"
	ResultRegular   = "✓ Sandbox enabled with regular bash permissions"
	ResultDisabled  = "○ Sandbox disabled"
	ResultOpen      = "✓ Unsandboxed fallback allowed - commands can run outside sandbox when necessary"
	ResultClosed    = "✓ Strict sandbox mode - all commands must run in sandbox or be excluded via the `excludedCommands` option"
)

// Dialog is the /sandbox dialog.
type Dialog struct {
	st    Status
	tabs  dialogs.Tabs
	mode  *dialogs.Select
	over  *dialogs.Select
	sent  bool
	tabOf []string
}

// New builds the dialog.
func New(st Status) *Dialog {
	d := &Dialog{st: st}
	switch {
	case len(st.Errors) > 0:
		d.tabOf = []string{"Dependencies"}
	case len(st.Warnings) > 0:
		d.tabOf = []string{"Mode", "Dependencies", "Overrides", "Config"}
	default:
		d.tabOf = []string{"Mode", "Overrides", "Config"}
	}
	d.tabs = dialogs.Tabs{Title: "Sandbox", Labels: d.tabOf}
	d.mode = dialogs.NewSelect([]dialogs.Option{
		{Label: "Sandbox commands, with auto-allow", Value: "auto-allow"},
		{Label: "Sandbox commands, with regular permissions", Value: "regular"},
		{Label: "No sandbox", Value: "disabled"},
	})
	d.mode.HideIndexes = true
	cur := "disabled"
	switch {
	case st.Enabled && st.AutoAllow:
		cur = "auto-allow"
	case st.Enabled:
		cur = "regular"
	}
	selectValue(d.mode, cur)
	d.over = dialogs.NewSelect([]dialogs.Option{
		{Label: "Allow unsandboxed fallback", Value: "open"},
		{Label: "Strict sandbox mode", Value: "closed"},
	})
	d.over.HideIndexes = true
	if st.AllowUnsandboxed {
		selectValue(d.over, "open")
	} else {
		selectValue(d.over, "closed")
	}
	return d
}

func selectValue(s *dialogs.Select, v string) {
	for i, o := range s.Options {
		if o.Value == v {
			s.Cursor = i
		}
	}
}

func (d *Dialog) tab() string { return d.tabOf[d.tabs.Index] }

func (d *Dialog) ID() string                   { return ID }
func (d *Dialog) Placement() dialogs.Placement { return dialogs.Pane }
func (d *Dialog) Modal() bool                  { return true }
func (d *Dialog) Contexts() []keymap.Context {
	return []keymap.Context{keymap.Tabs, keymap.Select}
}

func (d *Dialog) choose(c Choice) tea.Cmd {
	d.sent = true
	return tea.Batch(dialogs.Close(ID, ""), func() tea.Msg { return c })
}

func ptr(b bool) *bool { return &b }

// HandleAction implements dialogs.Dialog.
func (d *Dialog) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if d.sent {
		return true, nil
	}
	if d.tabs.Action(a) {
		return true, nil
	}
	if a == keymap.AppEscape {
		d.sent = true
		return true, dialogs.Close(ID, "")
	}
	var sel *dialogs.Select
	switch d.tab() {
	case "Mode":
		sel = d.mode
	case "Overrides":
		if d.st.Enabled {
			sel = d.over
		}
	}
	if sel == nil {
		if a == keymap.SelectCancel {
			d.sent = true
			return true, dialogs.Close(ID, "")
		}
		return true, nil
	}
	switch sel.Action(a, key) {
	case dialogs.SelectCancel:
		d.sent = true
		return true, dialogs.Close(ID, "")
	case dialogs.SelectChosen:
		o, _ := sel.Current()
		switch o.Value {
		case "auto-allow":
			return true, d.choose(Choice{Enabled: ptr(true), AutoAllow: ptr(true), Result: ResultAutoAllow})
		case "regular":
			return true, d.choose(Choice{Enabled: ptr(true), AutoAllow: ptr(false), Result: ResultRegular})
		case "disabled":
			return true, d.choose(Choice{Enabled: ptr(false), AutoAllow: ptr(false), Result: ResultDisabled})
		case "open":
			return true, d.choose(Choice{AllowUnsandboxed: ptr(true), Result: ResultOpen})
		case "closed":
			return true, d.choose(Choice{AllowUnsandboxed: ptr(false), Result: ResultClosed})
		}
	}
	return true, nil
}

// HandleKey implements dialogs.Dialog.
func (d *Dialog) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	return true, nil
}

func (d *Dialog) Sync(env dialogs.Env, ch state.Change) tea.Cmd { return nil }

// dim is a dim paragraph; lead is its bold dim head ("" = none).
func dim(env dialogs.Env, lead, text string, w int) []string {
	th := env.Theme
	sp := th.Spec(theme.Subtle)
	sp.Bold = true
	words := text
	if lead != "" {
		words = lead + " " + text
	}
	var out []string
	for i, l := range term.Wrap(words, max(w-ccdlg.Margin, 8)) {
		if i == 0 && lead != "" && strings.HasPrefix(l, lead) {
			out = append(out, kit.Margin(ccdlg.Margin)+sp.Render(lead)+th.Render(theme.Subtle, strings.TrimPrefix(l, lead)))
			continue
		}
		out = append(out, kit.Margin(ccdlg.Margin)+th.Render(theme.Subtle, l))
	}
	return out
}

func status(env dialogs.Env, kind, text, detail string) string {
	th := env.Theme
	var s string
	switch kind {
	case "success":
		s = th.Render(theme.Success, env.Glyphs.Check+" "+text)
	case "warning":
		s = th.Render(theme.Warning, env.Glyphs.Warning+" "+text)
	default:
		s = th.Render(theme.Error, env.Glyphs.Cross+" "+text)
	}
	if detail != "" {
		s += th.Render(theme.Subtle, " · "+detail)
	}
	return s
}

// table renders label/value rows (Claude Code's fl).
func table(env dialogs.Env, rows [][2]string, w int) []string {
	lw := 0
	for _, r := range rows {
		lw = max(lw, term.Width(r[0]))
	}
	var out []string
	for _, r := range rows {
		head := kit.Margin(ccdlg.Margin) + ccdlg.Bold(env.Theme, theme.Text, term.PadRight(r[0], lw)) + "  "
		vals := term.Wrap(r[1], max(w-ccdlg.Margin-lw-2, 8))
		if strings.Contains(r[1], "\x1b") {
			vals = []string{r[1]}
		}
		for i, v := range vals {
			if i == 0 {
				out = append(out, head+v)
			} else {
				out = append(out, kit.Margin(ccdlg.Margin+lw+2)+v)
			}
		}
	}
	return out
}

func (d *Dialog) modeBody(env dialogs.Env, w int) []string {
	var out []string
	if len(d.st.Warnings) > 0 {
		out = append(out, kit.Margin(ccdlg.Margin)+status(env, "warning", "Cannot block unix domain sockets (see Dependencies tab)", ""), "")
	}
	for _, l := range d.mode.View(env.Theme, env.Glyphs, w-ccdlg.Margin) {
		out = append(out, kit.Margin(ccdlg.Margin-1)+l)
	}
	out = append(out, "")
	out = append(out, dim(env, "Auto-allow mode:", "Commands will try to run in the sandbox automatically, and attempts to run outside of the sandbox fallback to regular permissions. Explicit ask/deny rules are always respected.", w)...)
	out = append(out, "", kit.Margin(ccdlg.Margin)+env.Theme.Render(theme.Link, "https://code.claude.com/docs/en/sandboxing"))
	return out
}

func (d *Dialog) overridesBody(env dialogs.Env, w int) []string {
	if !d.st.Enabled {
		return []string{kit.Margin(ccdlg.Margin) + "Sandbox is not enabled", kit.Margin(ccdlg.Margin) + env.Theme.Render(theme.Subtle, "Turn the sandbox on in the Mode tab to set overrides")}
	}
	var out []string
	for _, l := range d.over.View(env.Theme, env.Glyphs, w-ccdlg.Margin) {
		out = append(out, kit.Margin(ccdlg.Margin-1)+l)
	}
	out = append(out, "")
	out = append(out, dim(env, "Allow unsandboxed fallback:", "When a command fails due to sandbox restrictions, the model can retry with dangerouslyDisableSandbox to run outside the sandbox (falling back to default permissions).", w)...)
	out = append(out, "")
	out = append(out, dim(env, "Strict sandbox mode:", "All commands invoked by the model must run in the sandbox unless they are explicitly listed in excludedCommands.", w)...)
	out = append(out, "", kit.Margin(ccdlg.Margin)+env.Theme.Render(theme.Link, "https://code.claude.com/docs/en/sandboxing#configure-sandboxing"))
	return out
}

func (d *Dialog) warnings(env dialogs.Env, w int) []string {
	var out []string
	for _, wn := range d.st.Warnings {
		out = append(out, ccdlg.Warning(env, wn, w)...)
	}
	return out
}

func (d *Dialog) configBody(env dialogs.Env, w int) []string {
	if !d.st.Enabled {
		out := []string{kit.Margin(ccdlg.Margin) + env.Theme.Render(theme.Subtle, "Sandbox is not enabled")}
		if ws := d.warnings(env, w); len(ws) > 0 {
			out = append(append(out, ""), ws...)
		}
		return out
	}
	writes := d.st.WritableDirs
	if len(writes) == 0 {
		writes = d.st.Filesystem.AllowWrite
	}
	excluded := strings.Join(d.st.ExcludedCommands, ", ")
	if excluded == "" {
		excluded = "none"
	}
	rows := [][2]string{{"Excluded commands", excluded}}
	add := func(label string, v []string) {
		if len(v) > 0 {
			rows = append(rows, [2]string{label, strings.Join(v, ", ")})
		}
	}
	add("Reads denied", d.st.Filesystem.Hidden)
	add("Writes allowed", writes)
	add("Writes denied", d.st.Filesystem.Protected)
	add("Hosts allowed", d.st.Network.AllowedDomains)
	add("Hosts denied", d.st.Network.DeniedDomains)
	out := table(env, rows, w)
	if ws := d.warnings(env, w); len(ws) > 0 {
		out = append(append(out, ""), ws...)
	}
	return out
}

func (d *Dialog) depsBody(env dialogs.Env, w int) []string {
	var rows [][2]string
	if d.st.Platform == "darwin" {
		rows = append(rows, [2]string{"seatbelt", status(env, "success", "built into macOS", "")})
	}
	seccompMissing := false
	for _, wn := range d.st.Warnings {
		if strings.Contains(wn, "seccomp") {
			seccompMissing = true
		}
	}
	for _, dep := range d.st.Dependencies {
		label := dep.Name
		switch dep.Name {
		case "bwrap":
			label = "bubblewrap (bwrap)"
		case "sandbox-exec":
			continue
		}
		v := status(env, "success", "installed", "")
		if !dep.Found {
			detail := ""
			if dep.Required {
				detail = "apt install " + map[string]string{"bwrap": "bubblewrap"}[dep.Name]
				if detail == "apt install " {
					detail = dep.Install
				}
			}
			v = status(env, "error", "not installed", detail)
		}
		rows = append(rows, [2]string{label, v})
	}
	if d.st.Platform == "linux" {
		v := status(env, "success", "installed", "")
		if seccompMissing {
			v = status(env, "warning", "not installed", "")
		}
		rows = append(rows, [2]string{"seccomp filter", v})
	}
	out := table(env, rows, w)
	for _, e := range d.st.Errors {
		if strings.HasSuffix(e, " not installed") {
			continue
		}
		out = append(out, kit.Margin(ccdlg.Margin)+status(env, "error", kit.Clean(e), ""))
	}
	if len(d.st.Warnings) > 0 {
		out = append(out, "")
		out = append(out, d.warnings(env, w)...)
	}
	return out
}

func (d *Dialog) body(env dialogs.Env, w int) []string {
	out := []string{d.tabs.View(env.Theme, w), ""}
	switch d.tab() {
	case "Mode":
		out = append(out, d.modeBody(env, w)...)
	case "Overrides":
		out = append(out, d.overridesBody(env, w)...)
	case "Config":
		out = append(out, d.configBody(env, w)...)
	case "Dependencies":
		out = append(out, d.depsBody(env, w)...)
	}
	return out
}

func (d *Dialog) hint() string {
	switch d.tab() {
	case "Mode":
		return "←/→ tab · ↑/↓ select · Enter to confirm · Esc to cancel"
	case "Overrides":
		if d.st.Enabled {
			return "←/→ tab · ↑/↓ select · Enter to confirm · Esc to cancel"
		}
	}
	if len(d.tabOf) < 2 {
		return "Esc to close"
	}
	return "←/→ tab · Esc to close"
}

func (d *Dialog) Height(env dialogs.Env, w int) int {
	return dialogs.Frame{Hint: d.hint()}.Height(len(d.body(env, w)))
}

func (d *Dialog) View(env dialogs.Env, w, h int) []string {
	return dialogs.Frame{RuleTok: theme.Rule, Margin: ccdlg.Margin, Hint: d.hint()}.Render(env, d.body(env, w), w, h)
}
