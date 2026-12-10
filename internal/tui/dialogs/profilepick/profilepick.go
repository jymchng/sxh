// Package profilepick is the /profile picker (requirement CFG-15): the
// settings profiles sxh-daemon lists for the session's workspace, grouped
// by scope, with the active one marked and the default, shadowed, invalid
// and untrusted ones explained. Enter on a profile opens its detail with
// "Switch to" (or "Stop using") and "Show settings"; "No profile" clears
// the session's profile. The dialog never calls the daemon: it returns
// Chosen and Show intents. Data: profiles.list
// (docs/protocol/profiles.md).
package profilepick

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ID is the picker's dialog id; ShowID is the profile text pane's.
const (
	ID     = "profile"
	ShowID = "profile-show"
)

// Profile is one entry of profiles.list.
type Profile struct {
	Name        string `json:"name"`
	Scope       string `json:"scope"`
	Path        string `json:"path"`
	Description string `json:"description"`
	Valid       bool   `json:"valid"`
	Error       string `json:"error"`
	Shadowed    bool   `json:"shadowed"`
	Skipped     string `json:"skipped"`
}

// Usable reports whether a session can select the profile.
func (p Profile) Usable() bool { return p.Valid && !p.Shadowed && p.Skipped == "" }

// List is the profiles.list result.
type List struct {
	Trusted    bool      `json:"trusted"`
	Active     string    `json:"active"`
	Default    string    `json:"default"`
	UserDir    string    `json:"user_dir"`
	ProjectDir string    `json:"project_dir"`
	Profiles   []Profile `json:"profiles"`
}

// Find returns the profile a session would use for name: the usable one
// (a project profile shadows a user profile), else the first listed.
func (l List) Find(name string) (Profile, bool) {
	var first *Profile
	for i, p := range l.Profiles {
		if p.Name != name {
			continue
		}
		if p.Usable() {
			return p, true
		}
		if first == nil {
			first = &l.Profiles[i]
		}
	}
	if first != nil {
		return *first, true
	}
	return Profile{}, false
}

// Chosen asks the app to switch the session's profile ("" = none).
type Chosen struct{ Name string }

// Show asks the app to show a profile's settings.
type Show struct{ Name, Scope string }

const (
	noneKey    = "none"
	profileKey = "p:" // + scope + ":" + name
	actSwitch  = "switch"
	actShow    = "show"
)

func keyOf(p Profile) string { return profileKey + p.Scope + ":" + p.Name }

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
		Heading: func() string { return "Profile" },
		Summary: d.summary,
		Rows:    d.rows,
		Notes:   d.notes,
		Detail:  d.detail,
		Choose:  d.choose,
		Hint:    d.hint,
	}
	return d
}

// FocusCurrent moves the cursor to the session's active profile.
func (d *Dialog) FocusCurrent(env dialogs.Env) {
	if d.list.Active == "" {
		d.Focus(env, noneKey)
		return
	}
	if p, ok := d.list.Find(d.list.Active); ok {
		d.Focus(env, keyOf(p))
	}
}

func (d *Dialog) summary(env dialogs.Env, w int) []string {
	text := "A profile is a named settings file layered above your settings · applies from the next tool call"
	if w < 90 {
		text = "Named settings layered above your settings"
	}
	return []string{"  " + kit.Dim(env, term.Truncate(text, max(w-2, 4)))}
}

func scopeTitle(scope string) string {
	switch scope {
	case "project":
		return "Project profiles"
	case "user":
		return "User profiles"
	}
	return kit.Clean(scope) + " profiles"
}

// state is a profile's dim annotation.
func (d *Dialog) state(p Profile) string {
	var parts []string
	if p.Name == d.list.Active && p.Usable() {
		parts = append(parts, "active")
	}
	if p.Name == d.list.Default && p.Usable() {
		parts = append(parts, "default")
	}
	switch {
	case !p.Valid:
		parts = append(parts, "invalid")
	case p.Shadowed:
		parts = append(parts, "shadowed by the project profile")
	case p.Skipped != "":
		parts = append(parts, kit.Clean(p.Skipped))
	}
	return strings.Join(parts, " · ")
}

func (d *Dialog) rows(env dialogs.Env) []kit.Row {
	none := kit.Row{Key: noneKey, Text: "No profile", Detail: "your settings files only"}
	if d.list.Active == "" {
		none.Glyph, none.Tok = env.Glyphs.Check, theme.Success
		none.Detail = kit.Join("active", none.Detail)
	}
	out := []kit.Row{none}
	for _, scope := range []string{"project", "user"} {
		head := false
		for _, p := range d.list.Profiles {
			if p.Scope != scope {
				continue
			}
			if !head {
				out = append(out, kit.Row{Text: scopeTitle(scope)})
				head = true
			}
			r := kit.Row{Key: keyOf(p), Text: kit.Clean(p.Name), Detail: kit.Join(d.state(p), kit.FirstLine(p.Description))}
			switch {
			case p.Name == d.list.Active && p.Usable():
				r.Glyph, r.Tok = env.Glyphs.Check, theme.Success
			case !p.Valid:
				r.Glyph, r.Tok = env.Glyphs.Cross, theme.Error
			}
			out = append(out, r)
		}
	}
	return out
}

func (d *Dialog) notes(env dialogs.Env, w int) []string {
	var out []string
	add := func(tok theme.Token, text string) {
		for _, l := range term.Wrap(text, max(w-4, 10)) {
			out = append(out, "  "+env.Theme.Render(tok, l))
		}
	}
	if d.list.Active != "" {
		if _, ok := d.list.Find(d.list.Active); !ok {
			add(theme.Warning, "The active profile \""+kit.Clean(d.list.Active)+"\" no longer exists, so it applies nothing. Choose another one, or No profile.")
		}
	}
	if len(d.list.Profiles) == 0 {
		add(theme.Subtle, "No profiles yet. Create one with `sxh profile create <name>` (in "+kit.Clean(d.list.UserDir)+").")
	}
	return out
}

func (d *Dialog) find(key string) (Profile, bool) {
	for _, p := range d.list.Profiles {
		if keyOf(p) == key {
			return p, true
		}
	}
	return Profile{}, false
}

func (d *Dialog) detail(env dialogs.Env, w int, key string) (kit.Doc, bool) {
	p, ok := d.find(key)
	if !ok {
		return kit.Doc{}, false
	}
	rows := [][2]string{
		{"Scope", p.Scope},
		{"File", term.ElidePath(kit.Clean(p.Path), max(w-12, 10))},
	}
	if s := d.state(p); s != "" {
		rows = append(rows, [2]string{"State", s})
	}
	head := kit.Columns(env, rows, w, 2)
	if strings.TrimSpace(p.Description) != "" {
		head = append(head, "")
		head = append(head, kit.Para(env, p.Description, w, 2, theme.Subtle)...)
	}
	if p.Error != "" {
		head = append(head, "")
		head = append(head, kit.Para(env, p.Error, w, 2, theme.Error)...)
	}
	var acts []dialogs.Option
	switch {
	case p.Name == d.list.Active && p.Usable():
		acts = append(acts, dialogs.Option{Label: "Stop using " + kit.Clean(p.Name), Value: actSwitch})
	case p.Usable():
		acts = append(acts, dialogs.Option{Label: "Switch to " + kit.Clean(p.Name), Value: actSwitch})
	}
	acts = append(acts, dialogs.Option{Label: "Show settings", Value: actShow}, kit.Back("Back"))
	return kit.Doc{Title: kit.Clean(p.Name), Head: head, Actions: acts}, true
}

func (d *Dialog) choose(key string, o dialogs.Option) tea.Cmd {
	p, ok := d.find(key)
	if !ok {
		return nil
	}
	switch o.Value {
	case actSwitch:
		name := p.Name
		if name == d.list.Active {
			name = ""
		}
		return tea.Batch(dialogs.Close(ID, ""), func() tea.Msg { return Chosen{Name: name} })
	case actShow:
		return func() tea.Msg { return Show{Name: p.Name, Scope: p.Scope} }
	}
	return nil
}

func (d *Dialog) hint(w int, detail bool) string {
	switch {
	case detail:
		return ""
	case w < 50:
		return "Enter details · Esc close"
	}
	return "Enter for details · esc to close"
}

// HandleAction: Enter on "No profile" clears the profile at once; other
// rows open their detail view.
func (d *Dialog) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if a == keymap.SelectAccept && d.Opened() == "" && d.Current(env) == noneKey {
		if d.list.Active == "" {
			return true, dialogs.Close(ID, "")
		}
		return true, tea.Batch(dialogs.Close(ID, ""), func() tea.Msg { return Chosen{Name: ""} })
	}
	return d.Browser.HandleAction(env, a, key)
}
