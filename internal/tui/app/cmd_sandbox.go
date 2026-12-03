package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /sandbox (CMD-40): sandbox.status in Claude Code's tabs (Mode,
// Dependencies, Overrides, Config; Dependencies alone when the sandbox
// cannot start). sxh-daemon reads its sandbox settings at start and has
// no method to change them, so every tab shows the current setting in
// CC's managed (read-only) form and names the configuration key. The
// command's description in the slash menu carries the live state, as in
// CC ("◯ sandbox disabled (⏎ to configure)").

const gateSandbox daemonlink.Gate = "sandbox_status"

func init() {
	daemonlink.RegisterGate(gateSandbox, []string{"sandbox.status"}, "sandbox")
	commands.Register(&commands.Command{
		Name: "sandbox", Description: "Show the sandbox for shell commands",
		Gate: string(gateSandbox),
		Run: func(h commands.Host, _ string) tea.Cmd {
			if m := modelOf(h); m != nil {
				return m.openSandbox()
			}
			return nil
		},
	})
	commandDescs["sandbox"] = func(m *Model) string {
		if st := feature[sandboxState](m, "partc.sandbox"); st.status != nil {
			return sandboxDescription(m.g, st.status)
		}
		return ""
	}
	RegisterAttachHook(func(m *Model) tea.Cmd {
		if !m.gate(string(gateSandbox)) {
			return nil
		}
		return call(m, "sandbox.status", map[string]any{"session_id": m.sid()}, func(m *Model, s sandboxStatus, err error) tea.Cmd {
			if err == nil {
				feature[sandboxState](m, "partc.sandbox").status = &s
			}
			return nil
		})
	})
}

type sandboxState struct{ status *sandboxStatus }

// sandboxStatus is the part of sandbox.status the view shows
// (docs/protocol/sandbox.md).
type sandboxStatus struct {
	Platform     string `json:"platform"`
	Backend      string `json:"backend"`
	Available    bool   `json:"available"`
	Tested       bool   `json:"tested"`
	Dependencies []struct {
		Name     string `json:"name"`
		Path     string `json:"path"`
		Found    bool   `json:"found"`
		Required bool   `json:"required"`
		Version  string `json:"version"`
		Purpose  string `json:"purpose"`
		Install  string `json:"install"`
	} `json:"dependencies"`
	Errors                   []string `json:"errors"`
	Warnings                 []string `json:"warnings"`
	Enabled                  bool     `json:"enabled"`
	Active                   bool     `json:"active"`
	AutoAllow                bool     `json:"auto_allow"`
	AllowUnsandboxedCommands bool     `json:"allow_unsandboxed_commands"`
	FailIfUnavailable        bool     `json:"fail_if_unavailable"`
	ExcludedCommands         []string `json:"excluded_commands"`
	Network                  struct {
		Mode           string   `json:"mode"`
		AllowedDomains []string `json:"allowed_domains"`
		DeniedDomains  []string `json:"denied_domains"`
		Blocked        []struct {
			Host   string `json:"host"`
			Port   int    `json:"port"`
			Reason string `json:"reason"`
			Count  int    `json:"count"`
		} `json:"blocked"`
	} `json:"network"`
	Filesystem struct {
		AllowWrite []string `json:"allow_write"`
		Protected  []string `json:"protected"`
		Hidden     []string `json:"hidden"`
	} `json:"filesystem"`
	WritableDirs []string `json:"writable_dirs"`
	Tmpdir       string   `json:"tmpdir"`
}

// sandboxDescription is CC's live description: a glyph (⚠ when the
// sandbox cannot start, ✔ enabled, ◯ disabled), the mode, and the
// fallback.
func sandboxDescription(g *term.GlyphSet, s *sandboxStatus) string {
	glyph := g.RadioOff
	switch {
	case len(s.Errors) > 0 || !s.Available:
		glyph = g.Warning
	case s.Enabled:
		glyph = g.Check
	}
	text := "sandbox disabled"
	if s.Enabled {
		text = "sandbox enabled"
		if s.AutoAllow {
			text = "sandbox enabled (auto-allow)"
		}
		if s.AllowUnsandboxedCommands {
			text += ", fallback allowed"
		}
	}
	return glyph + " " + text + " (⏎ to configure)"
}

func (m *Model) openSandbox() tea.Cmd {
	return call(m, "sandbox.status", map[string]any{"session_id": m.sid()}, func(m *Model, s sandboxStatus, err error) tea.Cmd {
		if err != nil {
			return m.failed("sandbox", err)
		}
		feature[sandboxState](m, "partc.sandbox").status = &s
		return m.Push(sandboxPane(&s))
	})
}

// sandboxPane builds the tabs: Dependencies alone when the sandbox has
// errors, else Mode, Dependencies (only with warnings), Overrides and
// Config, as CC orders them.
func sandboxPane(s *sandboxStatus) *kit.TextPane {
	type tab struct {
		label string
		build func(env dialogs.Env, w int) []string
	}
	var tabs []tab
	deps := tab{"Dependencies", func(env dialogs.Env, w int) []string { return sandboxDeps(env, s, w) }}
	if len(s.Errors) > 0 {
		tabs = []tab{deps}
	} else {
		tabs = append(tabs, tab{"Mode", func(env dialogs.Env, w int) []string { return sandboxMode(env, s, w) }})
		if len(s.Warnings) > 0 {
			tabs = append(tabs, deps)
		}
		tabs = append(tabs,
			tab{"Overrides", func(env dialogs.Env, w int) []string { return sandboxOverrides(env, s, w) }},
			tab{"Config", func(env dialogs.Env, w int) []string { return sandboxConfig(env, s, w) }})
	}
	p := &kit.TextPane{PaneID: "sandbox", Heading: "Sandbox"}
	labels := make([]string, len(tabs))
	for i, t := range tabs {
		labels[i] = t.label
	}
	p.Tabs = &dialogs.Tabs{Title: "Sandbox", Labels: labels}
	p.Build = func(env dialogs.Env, w, i int) []string {
		if i < 0 || i >= len(tabs) {
			i = 0
		}
		return tabs[i].build(env, w)
	}
	return p
}

// managedNote stands for CC's "Override settings are managed by a
// higher-priority configuration…": sxh-daemon's configuration decides.
func managedNote(env dialogs.Env, w int, keys string) []string {
	return kit.Para(env, "Set in sxh-daemon's configuration ("+keys+"); the daemon reads it at start, so /sandbox shows it and cannot change it.", w, 2, theme.Subtle)
}

func sandboxMode(env dialogs.Env, s *sandboxStatus, w int) []string {
	mode := "No sandbox"
	switch {
	case s.Enabled && s.AutoAllow:
		mode = "Sandbox commands, with auto-allow"
	case s.Enabled:
		mode = "Sandbox commands, with regular permissions"
	}
	out := managedNote(env, w, "sandbox.enabled, sandbox.auto_allow")
	out = append(out, "")
	out = append(out, kit.Columns(env, [][2]string{{"Current setting", mode}}, w, 2)...)
	if s.Enabled && !s.Active {
		out = append(out, "")
		out = append(out, kit.Para(env, env.Glyphs.Warning+" The sandbox cannot start on this machine: commands run unsandboxed (see Dependencies).", w, 2, theme.Warning)...)
	}
	out = append(out, "")
	out = append(out, kit.Para(env, "Auto-allow mode: Commands will try to run in the sandbox automatically, and attempts to run outside of the sandbox fallback to regular permissions. Explicit ask/deny rules are always respected.", w, 2, theme.Subtle)...)
	return out
}

func sandboxDeps(env dialogs.Env, s *sandboxStatus, w int) []string {
	var rows [][2]string
	backend := s.Backend
	if backend == "" {
		backend = "none on " + s.Platform
	}
	if !s.Tested && s.Backend != "" {
		backend += " (untested)"
	}
	rows = append(rows, [2]string{"Backend", backend})
	for _, d := range s.Dependencies {
		val := env.Theme.Render(theme.Success, env.Glyphs.Check+" installed")
		if d.Version != "" {
			val += " " + kit.Dim(env, term.Sanitize(d.Version, term.Inline))
		}
		if !d.Found {
			tok := theme.Warning
			if d.Required {
				tok = theme.Error
			}
			val = env.Theme.Render(tok, env.Glyphs.Cross+" not installed")
			if d.Install != "" {
				val += " · " + term.Sanitize(d.Install, term.Inline)
			}
		}
		name := term.Sanitize(d.Name, term.Inline)
		if !d.Required {
			name += " (optional)"
		}
		rows = append(rows, [2]string{name, val})
	}
	out := kit.Columns(env, rows, w, 2)
	for _, e := range s.Errors {
		out = append(out, kit.Para(env, env.Glyphs.Cross+" "+e, w, 2, theme.Error)...)
	}
	for _, e := range s.Warnings {
		out = append(out, kit.Para(env, env.Glyphs.Warning+" "+e, w, 2, theme.Warning)...)
	}
	return out
}

func sandboxOverrides(env dialogs.Env, s *sandboxStatus, w int) []string {
	cur := "Strict sandbox mode"
	if s.AllowUnsandboxedCommands {
		cur = "Allow unsandboxed fallback"
	}
	out := managedNote(env, w, "sandbox.allow_unsandboxed_commands")
	out = append(out, "")
	out = append(out, kit.Columns(env, [][2]string{{"Current setting", cur}}, w, 2)...)
	out = append(out, "")
	out = append(out, kit.Para(env, "Allow unsandboxed fallback: When a command fails due to sandbox restrictions, the model can retry with dangerously_disable_sandbox to run outside the sandbox (falling back to default permissions).", w, 2, theme.Subtle)...)
	out = append(out, kit.Para(env, "Strict sandbox mode: All commands invoked by the model must run in the sandbox unless they are explicitly listed in excluded_commands.", w, 2, theme.Subtle)...)
	return out
}

// sandboxConfig is CC's Config tab: label/value rows, an empty list
// left out except excluded commands ("none").
func sandboxConfig(env dialogs.Env, s *sandboxStatus, w int) []string {
	if !s.Enabled {
		return []string{"  " + kit.Dim(env, "Sandbox is not enabled")}
	}
	join := func(v []string) string { return term.Sanitize(strings.Join(v, ", "), term.Inline) }
	rows := [][2]string{}
	add := func(label string, v []string) {
		if len(v) > 0 {
			rows = append(rows, [2]string{label, join(v)})
		}
	}
	ex := join(s.ExcludedCommands)
	if ex == "" {
		ex = "none"
	}
	rows = append(rows, [2]string{"Excluded commands", ex})
	add("Reads denied", s.Filesystem.Hidden)
	add("Writes allowed", append(append([]string(nil), s.WritableDirs...), s.Filesystem.AllowWrite...))
	add("Writes denied", s.Filesystem.Protected)
	if s.Network.Mode == "none" {
		rows = append(rows, [2]string{"Hosts allowed", "none (no network)"})
	} else {
		add("Hosts allowed", s.Network.AllowedDomains)
	}
	add("Hosts denied", s.Network.DeniedDomains)
	var blocked []string
	for _, b := range s.Network.Blocked {
		blocked = append(blocked, b.Host)
	}
	add("Recently blocked", blocked)
	return kit.Columns(env, rows, w, 2)
}
