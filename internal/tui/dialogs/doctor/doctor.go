// Package doctor is the local /doctor report (requirements CMD-43,
// CONF-135, CONF-136): the daemon connection, the versions, what the
// terminal supports and whether the settings files are valid (in Claude
// Code's "Invalid settings" lines: "<file> › <key>: <message>"), each
// problem with a proposed fix. /doctor hands the report to the model's
// checkup turn (Text) and shows it as a pane when no turn can run.
//
// It is pure data: the app gathers the Facts (one runtime.health call and
// the config files), Build turns them into a Report, and New shows it.
package doctor

import (
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ID is the dialog id.
const ID = "doctor"

// Status grades one check.
type Status uint8

const (
	OK   Status = iota
	Info        // a fact worth knowing, not a problem
	Warn        // works, but degraded
	Fail        // broken
)

// Check is one line of the report.
type Check struct {
	Name   string
	Status Status
	// Detail is the finding; several findings are separated by "\n".
	Detail string
	// Fix proposes what to do about a Warn or Fail ("" = nothing to do).
	Fix string
}

// Section groups checks.
type Section struct {
	Title  string
	Checks []Check
}

// Report is the whole diagnosis.
type Report struct {
	Sections []Section
}

// Count returns the number of checks with the given status.
func (r Report) Count(s Status) int {
	n := 0
	for _, sec := range r.Sections {
		for _, c := range sec.Checks {
			if c.Status == s {
				n++
			}
		}
	}
	return n
}

// Summary is the closing line.
func (r Report) Summary() string {
	fail, warn := r.Count(Fail), r.Count(Warn)
	plural := func(n int, word string) string {
		if n == 1 {
			return fmt.Sprintf("1 %s", word)
		}
		return fmt.Sprintf("%d %ss", n, word)
	}
	switch {
	case fail > 0 && warn > 0:
		return plural(fail, "problem") + " · " + plural(warn, "warning")
	case fail > 0:
		return plural(fail, "problem")
	case warn > 0:
		return plural(warn, "warning")
	}
	return "No problems found"
}

// Facts is what the app gathered.
type Facts struct {
	TUIVersion string
	Socket     string
	// Connection is the event stream state ("connected", "reconnecting"…).
	Connection string
	Connected  bool

	// HealthErr is the error of runtime.health ("" = it answered).
	HealthErr     string
	HealthStatus  string
	DaemonVersion string // from runtime.health
	UptimeMs      int64
	Protocol      string // runtime.capabilities protocol version
	Features      int    // number of advertised features
	// RuntimeDir is the directory of the daemon's socket and RuntimeSource
	// where it comes from ("" from daemons that do not report it);
	// RuntimeRefused are the directories the daemon would not use, each
	// with the reason.
	RuntimeDir     string
	RuntimeSource  string
	RuntimeRefused []string

	Term TermFacts

	// ConfigDir is the sxh config directory ("" = unknown).
	ConfigDir string
	// SettingsRead says the settings files were read (settings.get);
	// SettingsFiles counts them.
	SettingsRead  bool
	SettingsFiles int
	// Former are notes about files of older sxh versions still in place
	// (tui.json, config.json), which are not read.
	Former []string
	Keys   FileFacts
	// ThemeName is the configured theme; ThemeErr why it did not resolve.
	ThemeName string
	ThemeErr  string
	ThemesDir string
	// StatusLine is the configured command ("" = none); StatusLineErr the
	// config or last run error.
	StatusLine    string
	StatusLineErr string
	// InvalidSettings are the lines of Claude Code's "Invalid settings"
	// section: "- <file> › <key>: <message>" with "  Suggested fix: …"
	// lines (settings.get validation_errors); FatalSettings marks a file
	// skipped because of them.
	InvalidSettings []string
	FatalSettings   bool
}

// TermFacts describes the terminal.
type TermFacts struct {
	Colors    string // "truecolor", "256 colours", "16 colours", "none"
	NoColor   bool
	ASCII     bool // ASCII glyphs instead of Unicode
	Mouse     bool
	InTmux    bool
	KittyKeys bool
}

// FileFacts describes one config file.
type FileFacts struct {
	Path   string // as shown to the user
	Exists bool
	// Err is why the file could not be read or parsed.
	Err string
	// Problems are invalid entries, each with its location.
	Problems []string
}

// Build turns the facts into the report.
func Build(f Facts) Report {
	var r Report

	// Daemon.
	d := Section{Title: "Daemon"}
	switch {
	case f.Connected:
		d.Checks = append(d.Checks, Check{Name: "Connection", Detail: "connected · " + f.Socket})
	default:
		d.Checks = append(d.Checks, Check{Name: "Connection", Status: Fail,
			Detail: nonEmpty(f.Connection, "not connected") + " · " + f.Socket,
			Fix:    "sxh reconnects by itself. If it does not, check that sxh-daemon is running: sxh-daemon -socket " + f.Socket})
	}
	switch {
	case f.HealthErr != "":
		d.Checks = append(d.Checks, Check{Name: "Health", Status: Fail, Detail: "runtime.health failed: " + f.HealthErr,
			Fix: "Start sxh-daemon (sxh starts it unless sxhTui.autostart is false in ~/.sxh/settings.json) and check the socket path."})
	case f.HealthStatus != "" && f.HealthStatus != "ok":
		d.Checks = append(d.Checks, Check{Name: "Health", Status: Warn, Detail: "sxh-daemon reports " + f.HealthStatus,
			Fix: "Look at the sxh-daemon log for the cause."})
	default:
		detail := nonEmpty(f.HealthStatus, "ok")
		if f.UptimeMs > 0 {
			detail += " · up " + kit.Duration(f.UptimeMs)
		}
		d.Checks = append(d.Checks, Check{Name: "Health", Detail: detail})
	}
	ver := Check{Name: "Versions", Detail: "sxh " + nonEmpty(f.TUIVersion, "unknown") + " · sxh-daemon " + nonEmpty(f.DaemonVersion, "unknown")}
	if f.DaemonVersion != "" && f.TUIVersion != "" && f.DaemonVersion != f.TUIVersion {
		ver.Status = Warn
		ver.Fix = "Build both from the same source and restart sxh-daemon, so every feature of this client is available."
	}
	d.Checks = append(d.Checks, ver)
	if f.Protocol != "" || f.Features > 0 {
		d.Checks = append(d.Checks, Check{Name: "Capabilities", Status: Info,
			Detail: fmt.Sprintf("protocol %s · %d features (see /status)", nonEmpty(f.Protocol, "unknown"), f.Features)})
	}
	if f.RuntimeDir != "" || len(f.RuntimeRefused) > 0 {
		// Where the socket lives, and the directories the daemon would not
		// use: each refusal names the path, its owner and mode (ARCH-13).
		rt := Check{Name: "Runtime directory", Detail: nonEmpty(f.RuntimeDir, "none") + " (" + nonEmpty(f.RuntimeSource, "unknown") + ")"}
		if len(f.RuntimeRefused) > 0 {
			rt.Status = Warn
			rt.Detail += " · refused: " + strings.Join(f.RuntimeRefused, "; ")
			rt.Fix = "Point SXH_RUNTIME_DIR or XDG_RUNTIME_DIR at a private (0700) directory you own, then restart sxh-daemon."
		}
		d.Checks = append(d.Checks, rt)
	}
	r.Sections = append(r.Sections, d)

	// Terminal.
	t := Section{Title: "Terminal"}
	col := Check{Name: "Colours", Detail: nonEmpty(f.Term.Colors, "unknown")}
	switch {
	case col.Detail == "unknown":
		col.Status = Info
	case f.Term.NoColor:
		col.Status, col.Detail = Info, "off (NO_COLOR is set)"
	case f.Term.Colors == "16 colours":
		col.Status = Info
		col.Fix = "If the terminal supports more, set COLORTERM=truecolor."
	}
	t.Checks = append(t.Checks, col)
	if f.Term.ASCII {
		t.Checks = append(t.Checks, Check{Name: "Unicode", Status: Info, Detail: "ASCII glyphs (SXH_TUI_ASCII)"})
	} else {
		t.Checks = append(t.Checks, Check{Name: "Unicode", Detail: "Unicode glyphs"})
	}
	if f.Term.KittyKeys {
		t.Checks = append(t.Checks, Check{Name: "Keyboard", Detail: "kitty keyboard protocol"})
	} else {
		t.Checks = append(t.Checks, Check{Name: "Keyboard", Status: Info,
			Detail: "kitty keyboard protocol not reported",
			Fix:    `Shift+Enter may arrive as Enter: type \ then Enter for a newline.`})
	}
	clip := Check{Name: "Clipboard", Status: Info, Detail: "OSC 52 cannot be probed; a native tool is tried first"}
	if f.Term.InTmux {
		clip.Detail = "inside tmux: the tmux buffer is used; OSC 52 needs tmux's set-clipboard"
		clip.Fix = "For the system clipboard: tmux set -g set-clipboard on"
	}
	t.Checks = append(t.Checks, clip)
	mouse := Check{Name: "Mouse", Detail: "on"}
	if !f.Term.Mouse {
		mouse.Status, mouse.Detail = Info, "off (sxhTui.mouse or SXH_TUI_DISABLE_MOUSE)"
	}
	t.Checks = append(t.Checks, mouse)
	r.Sections = append(r.Sections, t)

	// Configuration.
	c := Section{Title: "Configuration"}
	if f.ConfigDir == "" {
		c.Checks = append(c.Checks, Check{Name: "Config directory", Status: Warn, Detail: "unknown",
			Fix: "Set HOME or SXH_CONFIG_DIR so settings can be saved."})
	}
	set := Check{Name: "Settings"}
	switch {
	case len(f.InvalidSettings) > 0:
		// The problems are listed under "Invalid settings" below.
		set.Detail = fmt.Sprintf("%d settings files · problems below", f.SettingsFiles)
	case !f.SettingsRead:
		set.Status, set.Detail = Info, "not read (sxh-daemon has no settings files support, or is not connected)"
	default:
		set.Detail = fmt.Sprintf("valid · %d settings files", f.SettingsFiles)
	}
	c.Checks = append(c.Checks, set)
	for _, n := range f.Former {
		c.Checks = append(c.Checks, Check{Name: "Old files", Status: Warn, Detail: n,
			Fix: "Set the values again where they live now (/config), then delete the old file."})
	}
	c.Checks = append(c.Checks, fileCheck("keybindings.json", f.Keys,
		"Fix the JSON in "+f.Keys.Path+", or delete the file to use the default keys.",
		"Correct the entry in "+f.Keys.Path+"; it is skipped until then."))
	th := Check{Name: "Theme", Detail: nonEmpty(f.ThemeName, "dark")}
	if f.ThemeErr != "" {
		th.Status, th.Detail = Warn, nonEmpty(f.ThemeName, "dark")+": "+f.ThemeErr
		th.Fix = "Run /theme to pick a theme, or fix the file in " + nonEmpty(f.ThemesDir, "the themes directory") + "."
	}
	c.Checks = append(c.Checks, th)
	if f.StatusLine != "" || f.StatusLineErr != "" {
		sl := Check{Name: "Status line", Detail: f.StatusLine}
		if f.StatusLineErr != "" {
			sl.Status = Warn
			sl.Detail = strings.TrimPrefix(f.StatusLine+": ", ": ") + f.StatusLineErr
			sl.Fix = "Run /statusline to see the setup; /statusline off removes the command."
		}
		c.Checks = append(c.Checks, sl)
	}
	if len(f.InvalidSettings) > 0 {
		st, fix := Warn, "The values listed were skipped; the rest of each file is in effect."
		if f.FatalSettings {
			st, fix = Fail, "Files with errors are skipped entirely, not just the invalid settings."
		}
		c.Checks = append(c.Checks, Check{Name: "Invalid settings", Status: st, Detail: strings.Join(f.InvalidSettings, "\n"), Fix: fix})
	}
	r.Sections = append(r.Sections, c)
	return r
}

func fileCheck(name string, f FileFacts, fixParse, fixEntry string) Check {
	c := Check{Name: name}
	switch {
	case f.Err != "":
		c.Status, c.Detail, c.Fix = Fail, f.Err, fixParse
	case len(f.Problems) > 0:
		c.Status, c.Detail, c.Fix = Warn, strings.Join(f.Problems, "\n"), fixEntry
	case !f.Exists:
		c.Detail = "not present (defaults) · " + f.Path
	default:
		c.Detail = "valid · " + f.Path
	}
	return c
}

func nonEmpty(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

// Text is the report as plain text (the local findings the /doctor
// checkup turn starts from).
func Text(r Report) string {
	var b strings.Builder
	for i, s := range r.Sections {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(s.Title + "\n")
		for _, c := range s.Checks {
			mark := "ok"
			switch c.Status {
			case Info:
				mark = "info"
			case Warn:
				mark = "warning"
			case Fail:
				mark = "failed"
			}
			lines := strings.Split(c.Detail, "\n")
			b.WriteString("- " + c.Name + " (" + mark + "): " + lines[0] + "\n")
			for _, l := range lines[1:] {
				b.WriteString("  " + l + "\n")
			}
			if c.Fix != "" {
				b.WriteString("  Suggested fix: " + c.Fix + "\n")
			}
		}
	}
	b.WriteString("\n" + r.Summary() + "\n")
	return b.String()
}

// Lines renders the report at width w.
func Lines(env dialogs.Env, r Report, w int) []string {
	th, g := env.Theme, env.Glyphs
	nameW := 0
	for _, s := range r.Sections {
		for _, c := range s.Checks {
			nameW = max(nameW, term.Width(c.Name))
		}
	}
	nameW = min(nameW+2, max(w/3, 10))
	narrow := w < 60
	var out []string
	for i, s := range r.Sections {
		if i > 0 {
			out = append(out, "")
		}
		out = append(out, "  "+th.Render(theme.TextStrong, term.Truncate(s.Title, max(w-2, 1))))
		for _, c := range s.Checks {
			glyph, tok := g.Check, theme.Success
			switch c.Status {
			case Info:
				glyph, tok = g.Sep, theme.Subtle
			case Warn:
				glyph, tok = g.Warning, theme.Warning
			case Fail:
				glyph, tok = g.Cross, theme.Error
			}
			head := "  " + th.Render(tok, glyph) + " " + term.PadRight(term.Truncate(c.Name, nameW), nameW)
			indent := strings.Repeat(" ", term.Width(head))
			first := true
			if narrow {
				// The name gets its own row; findings go under it.
				out = append(out, term.Truncate("  "+th.Render(tok, glyph)+" "+c.Name, w))
				head, indent, first = "", "    ", false
			}
			avail := max(w-term.Width(indent)-1, 8)
			for _, d := range strings.Split(c.Detail, "\n") {
				for _, l := range term.Wrap(kit.Clean(d), avail) {
					if first {
						out, first = append(out, head+l), false
					} else {
						out = append(out, indent+l)
					}
				}
			}
			if first && !narrow {
				out = append(out, strings.TrimRight(head, " "))
			}
			if c.Fix != "" {
				for j, l := range term.Wrap(kit.Clean(c.Fix), max(avail-5, 8)) {
					prefix := "     "
					if j == 0 {
						prefix = "Fix: "
					}
					out = append(out, indent+th.Render(theme.Subtle, prefix+l))
				}
			}
		}
	}
	sumTok := theme.Success
	switch {
	case r.Count(Fail) > 0:
		sumTok = theme.Error
	case r.Count(Warn) > 0:
		sumTok = theme.Warning
	}
	return append(out, "", "  "+th.Render(sumTok, term.Truncate(r.Summary(), max(w-2, 1))))
}

// New shows the report in a scrollable pane.
func New(r Report) dialogs.Dialog {
	return &kit.TextPane{
		PaneID: ID, Heading: "Doctor",
		Render: func(env dialogs.Env, w int) []string { return Lines(env, r, w) },
	}
}
