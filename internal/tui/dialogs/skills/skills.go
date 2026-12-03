// Package skills is the /skills dialog (requirements CMD-37, EXT-05, and
// the listing half of EXT-07): the session's skills with their source and
// estimated context cost, and a second tab with every custom command,
// user-invocable skill and MCP prompt under its one name. Usage is shown
// only from what sxh-daemon reported (skill.loaded events seen by this client);
// nothing is invented. Data: skills.list and commands.list
// (docs/protocol/extensions.md).
package skills

import (
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ID is the dialog id.
const ID = "skills"

// UsesKey is the session Ext key holding map[string]int: how often each
// skill was loaded, counted from the skill.loaded events this client saw.
const UsesKey = "tui4x.skill_uses"

// Skill is the protocol's SkillInfo.
type Skill struct {
	Name            string `json:"name"`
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
}

// SkillList is the skills.list result.
type SkillList struct {
	kit.State
	Skills   []Skill       `json:"skills"`
	Problems []kit.Problem `json:"problems"`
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

// Data is what the dialog shows. Commands is nil when the list could not
// be read; CommandsNote then says why.
type Data struct {
	Skills       SkillList
	Commands     *CommandList
	CommandsNote string
}

// Refresh asks the app to read the lists again.
type Refresh struct{}

// Dialog is the /skills pane.
type Dialog struct {
	*kit.Browser
	data Data
}

// New builds the dialog.
func New(data Data) *Dialog {
	d := &Dialog{data: data}
	d.Browser = &kit.Browser{
		PaneID:  ID,
		Tabs:    &dialogs.Tabs{Labels: []string{"Skills", "Commands"}},
		Summary: d.summary,
		Rows:    d.rows,
		Notes:   d.notes,
		Detail:  d.detail,
		Watch:   kit.ExtRevKey,
		Changed: func() tea.Cmd { return func() tea.Msg { return Refresh{} } },
	}
	return d
}

// Set replaces the data.
func (d *Dialog) Set(data Data) { d.data = data }

func (d *Dialog) commandsTab() bool { return d.Tabs.Index == 1 }

func (d *Dialog) summary(env dialogs.Env, w int) []string {
	text := ""
	if d.commandsTab() {
		if d.data.Commands == nil {
			return nil
		}
		text = kit.Plural(len(d.data.Commands.Commands), "command")
	} else {
		var total int64
		for _, s := range d.data.Skills.Skills {
			total += s.EstimatedTokens
		}
		text = kit.Plural(len(d.data.Skills.Skills), "skill")
		if total > 0 {
			text += " · ~" + kit.Tokens(total) + " tokens if all were loaded (estimate)"
		}
	}
	return []string{"  " + kit.Dim(env, term.Truncate(text, max(w-2, 4)))}
}

func origin(scope, source, plugin, server string) string {
	switch {
	case plugin != "":
		return "plugin " + kit.Clean(plugin)
	case server != "":
		return "MCP " + kit.Clean(server)
	case scope == "":
		return kit.Clean(source)
	}
	return kit.Clean(scope)
}

func capital(s string) string {
	if s == "" {
		return "Other"
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// sourceOf joins the origin and the daemon's source string when they
// differ.
func sourceOf(scope, source, plugin, server string) string {
	o := origin(scope, source, plugin, server)
	if s := kit.Clean(source); s != o {
		return kit.Join(o, s)
	}
	return o
}

func uses(env dialogs.Env, name string) int {
	if env.Session == nil {
		return 0
	}
	m, _ := env.Session.Ext(UsesKey).(map[string]int)
	return m[name]
}

// usage words a real count; no count means sxh-daemon reported nothing, which
// is not the same as "never used", so nothing is said.
func usage(n int) string {
	if n <= 0 {
		return ""
	}
	return fmt.Sprintf("loaded %d× since attach", n)
}

func invocation(s Skill) string {
	switch {
	case s.ModelInvocable && s.UserInvocable:
		return ""
	case s.ModelInvocable:
		return "model only"
	case s.UserInvocable:
		return "user only"
	}
	return "not invocable"
}

func (d *Dialog) rows(env dialogs.Env) []kit.Row {
	if d.commandsTab() {
		return d.commandRows(env)
	}
	var out []kit.Row
	seen := map[string]bool{}
	for _, g := range d.data.Skills.Skills {
		k := g.Scope + "\x00" + g.Source
		if seen[k] {
			continue
		}
		seen[k] = true
		head := kit.Row{Text: capital(origin(g.Scope, g.Source, g.Plugin, "")) + " skills"}
		if g.Plugin == "" && g.Source != "" && g.Source != g.Scope {
			head.Detail = "(" + kit.Clean(g.Source) + ")"
		}
		out = append(out, head)
		for i, s := range d.data.Skills.Skills {
			if s.Scope != g.Scope || s.Source != g.Source {
				continue
			}
			out = append(out, kit.Row{Key: "s" + strconv.Itoa(i), Text: kit.Clean(s.Name),
				Detail: kit.Join("~"+kit.Tokens(s.EstimatedTokens)+" tok", usage(uses(env, s.Name)), invocation(s), kit.FirstLine(s.Description))})
		}
	}
	return append(out, kit.ProblemsRow(env, d.data.Skills.Problems)...)
}

var kinds = []struct{ kind, title string }{
	{"command", "Custom commands"}, {"skill", "Skills"}, {"mcp_prompt", "MCP prompts"},
}

func kindTitle(kind string) string {
	for _, k := range kinds {
		if k.kind == kind {
			return k.title
		}
	}
	return kit.Clean(kind)
}

func (c Command) label() string {
	l := "/" + kit.Clean(c.Name)
	if c.ArgumentHint != "" {
		return l + " " + kit.Clean(c.ArgumentHint)
	}
	for _, a := range c.Arguments {
		if a.Required {
			l += " <" + kit.Clean(a.Name) + ">"
		} else {
			l += " [" + kit.Clean(a.Name) + "]"
		}
	}
	return l
}

func (d *Dialog) commandRows(env dialogs.Env) []kit.Row {
	if d.data.Commands == nil {
		return nil
	}
	var out []kit.Row
	order := []string{}
	seen := map[string]bool{}
	for _, k := range kinds {
		order = append(order, k.kind)
		seen[k.kind] = true
	}
	for _, c := range d.data.Commands.Commands {
		if !seen[c.Kind] {
			seen[c.Kind] = true
			order = append(order, c.Kind)
		}
	}
	for _, kind := range order {
		first := true
		for i, c := range d.data.Commands.Commands {
			if c.Kind != kind {
				continue
			}
			if first {
				out = append(out, kit.Row{Text: kindTitle(kind)})
				first = false
			}
			out = append(out, kit.Row{Key: "c" + strconv.Itoa(i), Text: c.label(),
				Detail: strings.TrimSpace(kit.FirstLine(c.Description) + " (" + origin(c.Scope, c.Source, c.Plugin, c.Server) + ")")})
		}
	}
	return append(out, kit.ProblemsRow(env, d.data.Commands.Problems)...)
}

func (d *Dialog) notes(env dialogs.Env, w int) []string {
	if d.commandsTab() {
		if d.data.Commands == nil {
			return kit.Para(env, d.data.CommandsNote, w, 2, theme.Warning)
		}
		empty := ""
		if len(d.data.Commands.Commands) == 0 {
			empty = "No custom commands. Add .sxh/commands/<name>.md in the workspace or commands/<name>.md in the user extension directory."
		}
		return kit.StateNotes(env, w, d.data.Commands.State, "project commands (.sxh/commands, .claude/commands)", empty)
	}
	empty := ""
	if len(d.data.Skills.Skills) == 0 {
		empty = "No skills. Add .sxh/skills/<name>/SKILL.md in the workspace or skills/<name>/SKILL.md in the user extension directory."
	}
	return kit.StateNotes(env, w, d.data.Skills.State, "project skills (.sxh/skills, .claude/skills)", empty)
}

func (d *Dialog) detail(env dialogs.Env, w int, key string) (kit.Doc, bool) {
	back := []dialogs.Option{kit.Back("Back to the list")}
	if key == kit.ProblemsKey {
		p := d.data.Skills.Problems
		if d.commandsTab() && d.data.Commands != nil {
			p = d.data.Commands.Problems
		}
		return kit.ProblemsDoc(env, w, p), len(p) > 0
	}
	if len(key) < 2 {
		return kit.Doc{}, false
	}
	i, err := strconv.Atoi(key[1:])
	if err != nil || i < 0 {
		return kit.Doc{}, false
	}
	path := func(p string) string { return term.ElidePath(kit.Clean(p), max(w-16, 10)) }
	switch key[0] {
	case 's':
		if i >= len(d.data.Skills.Skills) {
			return kit.Doc{}, false
		}
		s := d.data.Skills.Skills[i]
		rows := [][2]string{
			{"Source", sourceOf(s.Scope, s.Source, s.Plugin, "")},
			{"Context cost", "~" + kit.Tokens(s.EstimatedTokens) + " tokens when loaded (estimate)"},
		}
		if u := usage(uses(env, s.Name)); u != "" {
			rows = append(rows, [2]string{"Usage", u})
		}
		inv := invocation(s)
		if inv == "" {
			inv = "model and user"
		}
		rows = append(rows, [2]string{"Invocable by", inv})
		if s.ArgumentHint != "" {
			rows = append(rows, [2]string{"Arguments", kit.Clean(s.ArgumentHint)})
		}
		if s.Path != "" {
			rows = append(rows, [2]string{"File", path(s.Path)})
		}
		head := kit.Columns(env, rows, w, 2)
		for _, t := range []string{s.Description, s.WhenToUse} {
			if strings.TrimSpace(t) != "" {
				head = append(head, "")
				head = append(head, kit.Para(env, t, w, 2, theme.Text)...)
			}
		}
		return kit.Doc{Title: s.Name, Head: head, Actions: back, Top: true}, true
	case 'c':
		if d.data.Commands == nil || i >= len(d.data.Commands.Commands) {
			return kit.Doc{}, false
		}
		c := d.data.Commands.Commands[i]
		rows := [][2]string{
			{"Kind", strings.TrimSuffix(strings.ToLower(kindTitle(c.Kind)), "s")},
			{"Source", sourceOf(c.Scope, c.Source, c.Plugin, c.Server)},
		}
		if c.Path != "" {
			rows = append(rows, [2]string{"File", path(c.Path)})
		}
		if c.Model != "" {
			rows = append(rows, [2]string{"Model", kit.Clean(c.Model)})
		}
		if len(c.AllowedTools) > 0 {
			rows = append(rows, [2]string{"Allowed tools", kit.Clean(strings.Join(c.AllowedTools, ", "))})
		}
		head := kit.Columns(env, rows, w, 2)
		if strings.TrimSpace(c.Description) != "" {
			head = append(head, "")
			head = append(head, kit.Para(env, c.Description, w, 2, theme.Text)...)
		}
		return kit.Doc{Title: c.label(), Head: head, Actions: back, Top: true}, true
	}
	return kit.Doc{}, false
}
