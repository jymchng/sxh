// Package skills is the /skills dialog (requirements CMD-37, EXT-05) as
// Claude Code 2.1.337 draws it: "Skills", "N skills" (" · sorted by
// tokens"), a search box ("⌕ Search skills…") and one flat list, each
// skill with its state, source and listing cost ("~N tokens", "< 20
// tokens"). Space (or Enter) cycles on → name-only → user-only → off;
// t sorts by tokens. Esc returns the changes (Save) for the app to write
// to the local settings' skillOverrides. Data: skills.list
// (docs/protocol/extensions.md).
package skills

import (
	"sort"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ID is the dialog id.
const ID = "skills"

// Skill is the protocol's SkillInfo.
type Skill struct {
	Name            string `json:"name"`
	DisplayName     string `json:"display_name"`
	Description     string `json:"description"`
	WhenToUse       string `json:"when_to_use"`
	ArgumentHint    string `json:"argument_hint"`
	Scope           string `json:"scope"`
	Source          string `json:"source"`
	Plugin          string `json:"plugin"`
	Path            string `json:"path"`
	Dir             string `json:"dir"`
	ModelInvocable  bool   `json:"model_invocable"`
	UserInvocable   bool   `json:"user_invocable"`
	EstimatedTokens int64  `json:"estimated_tokens"`
	// UsageCount and LastUsedAt (unix ms) are the skill's usage on this
	// machine (Claude Code's skillUsage).
	UsageCount int   `json:"usage_count"`
	LastUsedAt int64 `json:"last_used_at"`
	// Override is the skillOverrides value that applies ("" = on).
	Override string `json:"override"`
}

// SkillList is the skills.list result.
type SkillList struct {
	kit.State
	Skills   []Skill       `json:"skills"`
	Problems []kit.Problem `json:"problems"`
	// Commands are the commands of the user's and the project's command
	// folders: Claude Code 2.1.358 lists them as skills (live: "5
	// skills" with the project command `pc` among them).
	Commands []Skill `json:"commands"`
	// NestedWithheld: the project's subfolder skills were not loaded
	// because the Bash sandbox has been on (skills.list).
	NestedWithheld bool `json:"nested_withheld"`
}

// Arg is one argument of an MCP prompt.
type Arg struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Required    bool   `json:"required"`
}

// Command is the protocol's CommandInfo.
type Command struct {
	Name         string   `json:"name"`
	Kind         string   `json:"kind"`
	Description  string   `json:"description"`
	ArgumentHint string   `json:"argument_hint"`
	Scope        string   `json:"scope"`
	Source       string   `json:"source"`
	Plugin       string   `json:"plugin"`
	Server       string   `json:"server"`
	Path         string   `json:"path"`
	AllowedTools []string `json:"allowed_tools"`
	Model        string   `json:"model"`
	Arguments    []Arg    `json:"arguments"`
}

// CommandList is the commands.list result.
type CommandList struct {
	kit.State
	Commands []Command     `json:"commands"`
	Problems []kit.Problem `json:"problems"`
}

// Data is what the dialog shows. Commands (commands.list) serves
// /reload-skills; the dialog lists the skills.
type Data struct {
	Skills       SkillList
	Commands     *CommandList
	CommandsNote string
}

// Refresh asks the app to read the lists again.
type Refresh struct{}

// Save is the dialog's close: the skillOverrides values changed (skill
// name → "on", "name-only", "user-invocable-only" or "off"), and the
// value each had before.
type Save struct {
	Changes map[string]string
	Before  map[string]string
}

// States is Claude Code's cycle.
var States = []string{"on", "name-only", "user-invocable-only", "off"}

// Dialog is the /skills pane.
type Dialog struct {
	*kit.Browser
	data     Data
	values   map[string]string
	byTokens bool
	saving   bool
	env      dialogs.Env
}

const searchHint = "Search skills…"

// New builds the dialog.
func New(data Data) *Dialog {
	d := &Dialog{data: listed(data), values: map[string]string{}}
	d.Browser = &kit.Browser{
		PaneID:   ID,
		Heading:  func() string { return "Skills" },
		Subtitle: d.subtitle,
		Rows:     d.rows,
		Notes:    d.notes,
		Hint:     d.hint,
		// Claude Code 2.1.358 (live): the details three cells after the
		// longest name ("✔ alpha:sk1   locked by plugin · …").
		DetailGap: 3,
		Watch:     kit.ExtRevKey,
		Changed:   func() tea.Cmd { return func() tea.Msg { return Refresh{} } },
	}
	d.sync()
	return d
}

// Set replaces the data (changes made in the dialog are kept).
func (d *Dialog) Set(data Data) { d.data = listed(data); d.sync() }

// listed drops the bundled skills: Claude Code 2.1.341 (live) lists only
// the skills of the user and project folders, plugins and MCP servers
// ("No skills yet" in a session that has only its bundled skills).
func listed(data Data) Data {
	var keep []Skill
	for _, s := range data.Skills.Skills {
		if Source(s) != "built-in" {
			keep = append(keep, s)
		}
	}
	data.Skills.Skills = append(keep, data.Skills.Commands...)
	data.Skills.Commands = nil
	return data
}

// WithCommands is the skills and the folder commands of a skills.list
// result, as the lists show them.
func (l SkillList) WithCommands() []Skill {
	all := append(append([]Skill(nil), l.Skills...), l.Commands...)
	if len(l.Commands) > 0 {
		sort.SliceStable(all, func(i, j int) bool { return all[i].Name < all[j].Name })
	}
	return all
}

// Saving shows "Saving…" while the app writes the settings.
func (d *Dialog) Saving() { d.saving = true; d.Flash("Saving…", theme.Subtle) }

func (d *Dialog) sync() {
	if len(d.data.Skills.Skills) == 0 {
		d.Search = ""
	} else {
		d.Search = searchHint
	}
}

func current(s Skill) string {
	if s.Override == "" {
		return "on"
	}
	return s.Override
}

// value is the skill's state in the dialog.
func (d *Dialog) value(s Skill) string {
	if v, ok := d.values[s.Name]; ok {
		return v
	}
	return current(s)
}

// Changes returns the skills whose state changed, and their old values.
func (d *Dialog) Changes() (changes, before map[string]string) {
	changes, before = map[string]string{}, map[string]string{}
	for _, s := range d.data.Skills.Skills {
		if v, ok := d.values[s.Name]; ok && v != current(s) {
			changes[s.Name], before[s.Name] = v, current(s)
		}
	}
	return changes, before
}

// Source is the skill's source as Claude Code words it: "plugin",
// "mcp", "built-in", "user", "project".
func Source(s Skill) string {
	switch {
	case s.Plugin != "" || strings.HasPrefix(s.Source, "plugin"):
		return "plugin"
	case s.Source == "mcp" || s.Scope == "mcp":
		return "mcp"
	case s.Scope == "builtin" || s.Scope == "bundled" || s.Source == "builtin" || s.Source == "bundled":
		return "built-in"
	case s.Scope != "":
		return kit.Clean(s.Scope)
	}
	return kit.Clean(s.Source)
}

// locked: sxh-daemon applies skillOverrides to the skills of the user and
// project directories; a plugin's skills follow the plugin (/plugin).
func locked(s Skill) bool { return Source(s) == "plugin" }

// ListingTokens is Claude Code's estimate of a skill's cost in the
// listing the model sees: its name, description and when-to-use text,
// four characters a token.
func ListingTokens(s Skill) int {
	text := strings.Join(nonEmpty(s.Name, s.Description, s.WhenToUse), " ")
	return (len(text) + 3) / 4
}

func nonEmpty(xs ...string) []string {
	var out []string
	for _, x := range xs {
		if x != "" {
			out = append(out, x)
		}
	}
	return out
}

// TokenText is Claude Code's "< 20" / "~N" (rounded to tens).
func TokenText(n int) string {
	if n < 20 {
		return "< 20"
	}
	return "~" + kit.Tokens(int64((n+5)/10*10))
}

// list is the skills in display order, filtered by the search.
func (d *Dialog) list() []Skill {
	all := append([]Skill(nil), d.data.Skills.Skills...)
	if d.byTokens {
		sort.SliceStable(all, func(i, j int) bool {
			ti, tj := ListingTokens(all[i]), ListingTokens(all[j])
			if ti != tj {
				return ti > tj
			}
			return all[i].Name < all[j].Name
		})
	} else {
		sort.SliceStable(all, func(i, j int) bool {
			si, sj := Source(all[i]), Source(all[j])
			if si != sj {
				return si < sj
			}
			return all[i].Name < all[j].Name
		})
	}
	q := strings.ToLower(d.Query())
	if q == "" {
		return all
	}
	var out []Skill
	for _, s := range all {
		if strings.Contains(strings.ToLower(s.Name), q) || strings.Contains(strings.ToLower(s.Description), q) ||
			strings.Contains(strings.ToLower(Source(s)), q) {
			out = append(out, s)
		}
	}
	return out
}

func (d *Dialog) subtitle() string {
	n := len(d.data.Skills.Skills)
	if n == 0 {
		return ""
	}
	text := kit.Plural(n, "skill")
	if d.Query() != "" {
		text = strconv.Itoa(len(d.list())) + " of " + text
	}
	if d.byTokens {
		text += " · sorted by tokens"
	}
	return text
}

func word(v string) string {
	switch v {
	case "name-only":
		return "name-only"
	case "user-invocable-only":
		return "user-only"
	}
	return ""
}

func (d *Dialog) rows(env dialogs.Env) []kit.Row {
	d.env = env
	var out []kit.Row
	for _, s := range d.list() {
		v := d.value(s)
		g, tok := env.Glyphs.Check, theme.Success
		if v == "off" {
			g, tok = env.Glyphs.RadioOff, theme.Subtle
		}
		// Claude Code 2.1.358 (live, captures cc-2.1.358/extensions-tui):
		// "locked by plugin · < 20 tokens" for a plugin's skill, and no
		// usage here (never used, or used once): /plugin shows it.
		src := Source(s)
		if locked(s) {
			src = "locked by " + src
		}
		meta := nonEmpty(word(v), src, TokenText(ListingTokens(s))+" tokens")
		out = append(out, kit.Row{Key: "s:" + s.Name, Glyph: g, Tok: tok, Text: kit.Clean(s.Name), Detail: strings.Join(meta, " · ")})
	}
	return out
}

func (d *Dialog) notes(env dialogs.Env, w int) []string {
	skills := d.data.Skills.Skills
	state := kit.StateNotes(env, w, d.data.Skills.State, "project skills", "")
	if len(skills) == 0 {
		out := append([]string{"  No skills yet", "  " + kit.Dim(env, "Create skills in .sxh/skills/ or ~/.sxh/skills/")}, state...)
		if d.data.Skills.NestedWithheld {
			out = append(append(out, ""), kit.Para(env, nestedWithheldNote, w, 2, theme.Subtle)...)
		}
		return out
	}
	out := state
	if q := d.Query(); q != "" && len(d.list()) == 0 {
		out = append(out, "  No skills match \""+kit.Clean(q)+"\"")
	}
	mcp, plugin := false, false
	for _, s := range skills {
		mcp = mcp || Source(s) == "mcp"
		plugin = plugin || Source(s) == "plugin"
	}
	note := func(t string) {
		if len(out) > 0 {
			out = append(out, "")
		}
		out = append(out, kit.Para(env, t, w, 2, theme.Subtle)...)
	}
	if mcp {
		note("Skills from MCP servers are in beta")
	}
	if plugin {
		note("Plugin skills are managed via /plugin")
	}
	if d.data.Skills.NestedWithheld {
		note(nestedWithheldNote)
	}
	return out
}

// nestedWithheldNote is Claude Code 2.1.337/2.1.346's /skills line when
// the Bash sandbox kept the skills of the project's subfolders out.
const nestedWithheldNote = "Skills in this project's subfolders aren't loaded mid-session because the Bash sandbox has been on."

func (d *Dialog) hint(w int, detail bool) string {
	if len(d.data.Skills.Skills) == 0 {
		return "esc to close"
	}
	if len(d.list()) == 0 {
		return "/ to search · esc to close"
	}
	return "↑/↓ to navigate · space to change · / to search · t to sort · esc to close"
}

func (d *Dialog) focused(env dialogs.Env) (Skill, bool) {
	k := strings.TrimPrefix(d.Current(env), "s:")
	for _, s := range d.data.Skills.Skills {
		if s.Name == k {
			return s, true
		}
	}
	return Skill{}, false
}

// cycle moves the focused skill to its next state.
func (d *Dialog) cycle(env dialogs.Env) {
	s, ok := d.focused(env)
	if !ok || locked(s) {
		return
	}
	v := d.value(s)
	for i, x := range States {
		if x == v {
			d.values[s.Name] = States[(i+1)%len(States)]
			return
		}
	}
	d.values[s.Name] = "on"
}

func (d *Dialog) save() tea.Cmd {
	if len(d.data.Skills.Skills) == 0 {
		return dialogs.Close(ID, "")
	}
	if d.saving {
		return nil
	}
	changes, before := d.Changes()
	return func() tea.Msg { return Save{Changes: changes, Before: before} }
}

// HandleAction: Enter cycles like Space; Esc clears the search, then
// saves and closes.
func (d *Dialog) HandleAction(env dialogs.Env, a keymap.Action, k string) (bool, tea.Cmd) {
	d.env = env
	switch a {
	case keymap.SelectAccept:
		d.cycle(env)
		return true, nil
	case keymap.SelectCancel, keymap.AppEscape:
		if d.Query() != "" {
			d.SetQuery("")
			return true, nil
		}
		return true, d.save()
	}
	return d.Browser.HandleAction(env, a, k)
}

// HandleKey: Space cycles, t sorts by tokens, other keys search.
func (d *Dialog) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	d.env = env
	switch msg.String() {
	case "space":
		d.cycle(env)
		return true, nil
	case "t":
		if d.Query() == "" && len(d.data.Skills.Skills) > 0 {
			d.byTokens = !d.byTokens
			return true, nil
		}
	}
	return d.Browser.HandleKey(env, msg)
}

// UsageText is Claude Code's usage of a skill in /skills and /plugin:
// "never used", or "<n>× today" ("yesterday", "<d>d ago").
func UsageText(count int, lastUsedAt int64, now time.Time) string {
	if count <= 0 || lastUsedAt <= 0 {
		return "never used"
	}
	when := "today"
	last := time.UnixMilli(lastUsedAt).In(now.Location())
	y, m, d := now.Date()
	midnight := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	if !now.IsZero() && last.Before(midnight) {
		days := int(midnight.Sub(last)/(24*time.Hour)) + 1
		when = strconv.Itoa(days) + "d ago"
		if days == 1 {
			when = "yesterday"
		}
	}
	return strconv.Itoa(count) + "× " + when
}
