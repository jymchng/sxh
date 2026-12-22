package app

import (
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// startupWarningRow is the second footer row for start-up and
// environment warnings (LAUNCH-18; Claude Code tui/53): the hints joined
// with " · ", right-aligned with a two-column margin, cut with "…" when
// the row is too narrow. "" when there is nothing to say. It stays for
// the life of the process; a daemon warning (connection, role) takes
// the row while it applies.
func (m *Model) startupWarningRow(w int) string {
	if len(m.o.Warnings) == 0 || w < 8 {
		return ""
	}
	text := term.Sanitize(strings.Join(m.o.Warnings, " · "), term.Inline)
	text = term.Truncate(text, w-4)
	pad := max(w-2-ansi.StringWidth(text), 2)
	return strings.Repeat(" ", pad) + m.th.Render(theme.Subtle, text)
}

// unsavedRow is the row above the mode line of a session that is not
// saved (Options.Unsaved; Claude Code 2.1.354 with
// CLAUDE_CODE_SKIP_PROMPT_HISTORY, live).
func (m *Model) unsavedRow(w int) []string {
	if m.o.Unsaved == "" {
		return m.transcriptHealthRows(w)
	}
	return []string{"  " + m.th.Render(theme.Warning, term.Truncate(m.g.Warning+" "+m.o.Unsaved, max(w-4, 1)))}
}
