package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Unknown slash commands (CMD-49). Claude Code 2.1.335 answers locally
// with a `●` notice line and never contacts the model (capture tui/35;
// binary: `Unknown command: /${name}. Did you mean /${suggestion}?` or
// `Unknown command: /${name}`).

// unknownCommandText is Claude Code's wording.
func unknownCommandText(name, suggestion string) string {
	if suggestion != "" {
		return "Unknown command: /" + name + ". Did you mean /" + suggestion + "?"
	}
	return "Unknown command: /" + name
}

// bulletNotice is a local `● <text>` notice above the composer (a
// kit.Notice with the bullet in place of the result gutter). It goes
// away at the next transcript item, like every local notice.
type bulletNotice struct{ *kit.Notice }

func (n bulletNotice) Height(env dialogs.Env, w int) int { return len(n.View(env, w, 1<<20)) }

func (n bulletNotice) View(env dialogs.Env, w, h int) []string {
	var out []string
	for _, t := range n.Text {
		out = append(out, term.WrapIndent(term.Sanitize(t, term.Prose), w, env.Theme.Render(theme.Subtle, env.Glyphs.Bullet)+" ", "  ")...)
	}
	if len(out) > h {
		out = out[len(out)-h:]
	}
	return out
}

// unknownCommand reports a submitted /name that no command, custom
// command or skill answers to. Nothing is sent to the daemon; the
// composer is left empty (Up recalls the text from history).
func (m *Model) unknownCommand(sub composer.Submission) tea.Cmd {
	text := unknownCommandText(sub.Command, composer.Suggest(sub.Command, m.comp.MenuItems()))
	m.comp.CloseMenu()
	return m.Push(bulletNotice{kit.NewNotice("notice", theme.Text, text)})
}
