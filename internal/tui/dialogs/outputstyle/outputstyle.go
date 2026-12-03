// Package outputstyle is the /output-style picker (requirement CMD-34):
// the styles sxh-daemon lists for the session, grouped by source, with the
// current one marked, the style files sxh-daemon skipped, and a warning when
// the configured style's file is gone. Choosing returns a Chosen intent;
// the app sends session.configure {output_style}. The change applies from
// the next turn. Data: output_style.list (docs/protocol/workspace.md).
package outputstyle

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ID is the dialog id.
const ID = "output-style"

// Default is the name that clears the session's style.
const Default = "default"

// Style is one entry of output_style.list.
type Style struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source"`
	Path        string `json:"path"`
}

// List is the output_style.list result.
type List struct {
	Styles         []Style       `json:"styles"`
	Current        string        `json:"current"`
	CurrentMissing bool          `json:"current_missing"`
	Problems       []kit.Problem `json:"problems"`
}

// Chosen asks the app to set the session's output style.
type Chosen struct{ Name string }

// Normalize is how sxh-daemon compares style names: case-insensitively, with
// spaces as dashes. An empty name is the default style.
func Normalize(name string) string {
	name = strings.ToLower(strings.Join(strings.Fields(name), "-"))
	if name == "" {
		return Default
	}
	return name
}

// Find returns the listed style called name.
func (l List) Find(name string) (Style, bool) {
	for _, s := range l.Styles {
		if Normalize(s.Name) == Normalize(name) {
			return s, true
		}
	}
	return Style{}, false
}

const styleKey = "s:"

// Dialog is the picker pane.
type Dialog struct {
	*kit.Browser
	list List
}

// New builds the picker.
func New(list List) *Dialog {
	d := &Dialog{list: list}
	d.Browser = &kit.Browser{
		PaneID:  ID,
		Heading: func() string { return "Output style" },
		Summary: d.summary,
		Rows:    d.rows,
		Notes:   d.notes,
		Detail:  d.detail,
		Hint:    d.hint,
	}
	return d
}

// FocusCurrent moves the cursor to the session's current style.
func (d *Dialog) FocusCurrent(env dialogs.Env) {
	if s, ok := d.list.Find(d.list.Current); ok {
		d.Focus(env, styleKey+s.Name)
	}
}

func (d *Dialog) summary(env dialogs.Env, w int) []string {
	text := "Changes how the assistant communicates · applies from the next turn"
	if w < 72 {
		text = "Applies from the next turn"
	}
	return []string{"  " + kit.Dim(env, term.Truncate(text, max(w-2, 4)))}
}

func sourceTitle(source string) string {
	switch source {
	case "builtin":
		return "Built-in styles"
	case "user":
		return "User styles"
	case "project":
		return "Project styles"
	case "plugin":
		return "Plugin styles"
	case "":
		return "Other styles"
	}
	return kit.Clean(source) + " styles"
}

func (d *Dialog) rows(env dialogs.Env) []kit.Row {
	var out []kit.Row
	seen := map[string]bool{}
	current := Normalize(d.list.Current)
	for _, g := range d.list.Styles {
		if seen[g.Source] {
			continue
		}
		seen[g.Source] = true
		out = append(out, kit.Row{Text: sourceTitle(g.Source)})
		for _, s := range d.list.Styles {
			if s.Source != g.Source {
				continue
			}
			r := kit.Row{Key: styleKey + s.Name, Text: kit.Clean(s.Name), Detail: kit.FirstLine(s.Description)}
			if !d.list.CurrentMissing && Normalize(s.Name) == current {
				r.Glyph, r.Tok = env.Glyphs.Check, theme.Success
				r.Detail = kit.Join("current", r.Detail)
			}
			out = append(out, r)
		}
	}
	return append(out, kit.ProblemsRow(env, d.list.Problems)...)
}

func (d *Dialog) notes(env dialogs.Env, w int) []string {
	var out []string
	add := func(tok theme.Token, text string) {
		for _, l := range term.Wrap(text, max(w-4, 10)) {
			out = append(out, "  "+env.Theme.Render(tok, l))
		}
	}
	if d.list.CurrentMissing {
		add(theme.Warning, "The configured style \""+kit.Clean(d.list.Current)+"\" is missing (its file was removed), so no style is applied. Choose another one, or default to clear it.")
	}
	if len(d.list.Styles) == 0 {
		add(theme.Subtle, "sxh-daemon lists no output styles.")
	}
	return out
}

func (d *Dialog) detail(env dialogs.Env, w int, key string) (kit.Doc, bool) {
	if key != kit.ProblemsKey || len(d.list.Problems) == 0 {
		return kit.Doc{}, false
	}
	return kit.ProblemsDoc(env, w, d.list.Problems), true
}

func (d *Dialog) hint(w int, detail bool) string {
	switch {
	case detail:
		return ""
	case w < 50:
		return "Enter select · Esc cancel"
	}
	return "Enter to select · Esc to cancel"
}

// HandleAction: Enter on a style chooses it; the problems row opens its
// detail view like any Browser row.
func (d *Dialog) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if a == keymap.SelectAccept && d.Opened() == "" {
		if k := d.Current(env); strings.HasPrefix(k, styleKey) {
			name := strings.TrimPrefix(k, styleKey)
			return true, tea.Batch(dialogs.Close(ID, ""), func() tea.Msg { return Chosen{Name: name} })
		}
	}
	return d.Browser.HandleAction(env, a, key)
}
