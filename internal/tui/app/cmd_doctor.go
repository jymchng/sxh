package app

import "github.com/charmbracelet/colorprofile"

// /doctor is the daemon's bundled skill (internal/bundledskills, as
// Claude Code 2.1.337's: aliases /checkup, "[prompt-audit [<path>]]"),
// listed by commands.list and rendered by commands.render with its
// notice "/status checks your setup if the model can't be reached". The
// local report the TUI gathered before (daemon connection and health,
// versions, terminal, settings, keybindings, theme, status line) is
// `sxh doctor`, which the model can run.

// colourName names a colour profile.
func colourName(p colorprofile.Profile) string {
	switch p {
	case colorprofile.TrueColor:
		return "truecolor"
	case colorprofile.ANSI256:
		return "256 colours"
	case colorprofile.ANSI:
		return "16 colours"
	case colorprofile.ASCII, colorprofile.NoTTY:
		return "none"
	}
	return "unknown"
}
