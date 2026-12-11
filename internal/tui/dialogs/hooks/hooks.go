// Package hooks is the read-only /hooks dialog (requirements CMD-36,
// EXT-03; journal T-HOOK-02) as Claude Code 2.1.337 draws it: "Hooks",
// "N hooks on M events", the read-only line, rows grouped by event
// ("PreToolUse  before tool execution") labelled [User], [Project],
// [Local] or [Plugin] with the matcher and type, then "All events"
// (every event, its matchers and its hooks), and a hook's view ("Command
// hook": Source, the command, where to change it). Hooks are edited in
// their file, never here. Data: hooks.list (docs/protocol/extensions.md).
package hooks

import (
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ID is the dialog id.
const ID = "hooks"

// Docs is where "Learn more" points.
const Docs = "https://github.com/jymchng/sxh/blob/main/docs/extensions.md#hooks"

// Hook is the protocol's HookInfo.
type Hook struct {
	Event         string `json:"event"`
	Matcher       string `json:"matcher"`
	Command       string `json:"command"`
	Type          string `json:"type"`
	TimeoutMS     int64  `json:"timeout_ms"`
	Scope         string `json:"scope"`
	Source        string `json:"source"`
	StatusMessage string `json:"status_message"`
}

// List is the hooks.list result.
type List struct {
	kit.State
	Hooks    []Hook        `json:"hooks"`
	Events   []string      `json:"events"`
	Problems []kit.Problem `json:"problems"`
	// Disabled: "settings" or "managed" when disableAllHooks is set;
	// ManagedOnly: allowManagedHooksOnly; Configured: the hooks before
	// those filters (feature hooks_state).
	Disabled    string `json:"disabled"`
	ManagedOnly bool   `json:"managed_only"`
	Configured  int    `json:"configured"`
}

// Refresh asks the app to read hooks.list again.
type Refresh struct{}

func (h Hook) kind() string {
	if h.Type != "" {
		return kit.Clean(h.Type)
	}
	return "command"
}

// title is Claude Code's view title of a hook type.
func (h Hook) title() string {
	switch h.kind() {
	case "prompt":
		return "Prompt hook"
	case "agent":
		return "Agent hook"
	case "http":
		return "HTTP hook"
	case "mcp_tool":
		return "MCP tool hook"
	}
	return "Command hook"
}

// contentLabel names what the hook runs.
func (h Hook) contentLabel() string {
	switch h.kind() {
	case "prompt", "agent":
		return "Prompt"
	case "http":
		return "URL"
	case "mcp_tool":
		return "MCP tool"
	}
	return "Command"
}

// source is Claude Code's source table (dh), "~/.claude" read "~/.sxh".
type source struct{ description, header, inline string }

func (h Hook) source() source {
	switch h.Scope {
	case "user":
		d := "User settings (~/.sxh/settings.json)"
		if h.Source != "" && !strings.HasSuffix(h.Source, "settings.json") {
			d = "User settings (" + kit.Clean(h.Source) + ")"
		}
		return source{d, "User settings", "User"}
	case "project":
		return source{"Project settings (.sxh/settings.json)", "Project settings", "Project"}
	case "local":
		return source{"Local settings (.sxh/settings.local.json)", "Local settings", "Local"}
	case "flag", "profile":
		return source{"Startup settings (--settings option)", "Startup settings", "Startup"}
	case "managed":
		return source{"policySettings", "policySettings", "policySettings"}
	case "plugin":
		return source{"Plugin hooks (~/.sxh/plugins/*/hooks/hooks.json)", "Plugin hooks", "Plugin"}
	case "session":
		return source{"Session hooks (this session only)", "Session hooks", "Session"}
	case "builtin":
		return source{"Built-in hooks (part of sxh)", "Built-in hooks", "Built-in"}
	}
	s := kit.Clean(h.Scope)
	if s == "" {
		s = "?"
	}
	return source{s, s, s}
}

func (h Hook) plugin() string {
	if h.Scope != "plugin" {
		return ""
	}
	return kit.Clean(strings.TrimPrefix(h.Source, "plugin:"))
}

// footer says where to change the hook (Claude Code's Tt).
func (h Hook) footer() string {
	switch h.Scope {
	case "user":
		if strings.HasPrefix(h.Source, "config:") {
			return "To change or remove this hook, edit the sxh-daemon configuration (hooks." + kit.Clean(h.Event) + ") or ask the model."
		}
		file := "~/.sxh/settings.json"
		if h.Source != "" && strings.HasSuffix(h.Source, ".json") {
			file = kit.Clean(h.Source)
		}
		return "To change or remove this hook, edit " + file + " or ask the model."
	case "project":
		return "To change or remove this hook, edit .sxh/settings.json or ask the model."
	case "local":
		return "To change or remove this hook, edit .sxh/settings.local.json or ask the model."
	case "flag", "profile":
		return "This hook comes from --settings. To change or remove it, change those settings and restart sxh."
	case "plugin":
		if p := h.plugin(); p != "" {
			return "This hook comes from the " + p + " plugin and stops running when that plugin is off (/plugin)."
		}
		return "This hook comes from a plugin and stops running when that plugin is off (/plugin)."
	case "builtin":
		return "This hook is built in to sxh and can't be changed or removed."
	case "session":
		return "This hook comes from /goal, an agent, or a skill, not a settings file, and can't be changed here."
	case "managed":
		return "This hook is set by your organization's managed settings and can't be changed here."
	}
	return "To change or remove this hook, edit settings.json or ask the model."
}

// Detail keys of the nested views.
const (
	eventsKey     = "events"
	eventPrefix   = "event\x00"   // event\x00<event>
	matcherPrefix = "matcher\x00" // matcher\x00<event>\x00<matcher>
	hookPrefix    = "hook\x00"    // hook\x00<index>: opened from an event's view
)

// Dialog is the /hooks pane.
type Dialog struct {
	*kit.Browser
	list List
}

// New builds the dialog over a hooks.list result.
func New(l List) *Dialog {
	d := &Dialog{list: l}
	d.Browser = &kit.Browser{
		PaneID:   ID,
		Heading:  func() string { return "Hooks" },
		Subtitle: d.subtitle,
		Summary:  d.summary,
		Rows:     d.rows,
		Notes:    d.notes,
		Detail:   d.detail,
		Choose:   d.choose,
		Parent:   d.parent,
		Hint:     d.hint,
		// Claude Code 2.1.339: `    PreToolUse  before tool execution`,
		// then `  ❯ [Project] <command>   Bash · command`.
		GroupIndent: 2, GroupGap: 2, DetailGap: 3,
		Watch:   kit.ExtRevKey,
		Changed: func() tea.Cmd { return func() tea.Msg { return Refresh{} } },
	}
	return d
}

// Set replaces the list.
func (d *Dialog) Set(l List) { d.list = l }

func (d *Dialog) off() bool { return d.list.Disabled != "" }

func (d *Dialog) subtitle() string {
	if d.off() {
		s := "off"
		if d.list.Disabled == "managed" {
			s = "turned off by your organization"
		}
		if d.list.Configured > 0 {
			s += " · " + kit.Plural(d.list.Configured, "hook") + " not running"
		}
		return s
	}
	if len(d.list.Hooks) == 0 {
		if d.list.ManagedOnly {
			return "managed hooks only"
		}
		return "no hooks yet"
	}
	return kit.Plural(len(d.list.Hooks), "hook") + " on " + kit.Plural(len(d.events()), "event")
}

func (d *Dialog) summary(env dialogs.Env, w int) []string {
	var out []string
	para := func(text string, tok theme.Token) {
		for _, l := range term.Wrap(text, max(w-4, 10)) {
			if tok == theme.Text {
				out = append(out, "  "+l)
			} else {
				out = append(out, "  "+env.Theme.Render(tok, l))
			}
		}
	}
	if d.off() {
		out = append(out, "")
		text := "While hooks are off, no hook command runs, the status line isn't shown, and tools run without hook checks."
		if d.list.Disabled != "managed" && d.hasManaged() {
			text += " Hooks set by your organization still run."
		}
		para(text, theme.Text)
		if d.list.Disabled != "managed" {
			para(`To turn hooks back on, remove "disableAllHooks" from settings.json or ask the model.`, theme.Subtle)
		}
		return out
	}
	if d.list.ManagedOnly {
		out = append(out, "")
		para("Only hooks from managed settings run here.", theme.Text)
		para("Hooks in your own settings files (user, project and local) are blocked and aren't listed. Managed hooks aren't shown here either.", theme.Subtle)
	}
	out = append(out, "")
	// "Learn more" is a link on the same line (Claude Code 2.1.341); the
	// address shows only where the terminal draws no links.
	text := "This menu is read-only. To add or change a hook, edit settings.json or ask the model. Learn more"
	if !env.Hyperlinks {
		text += ": " + Docs
	}
	ls := term.Wrap(text, max(w-4, 10))
	for i, l := range ls {
		if i == len(ls)-1 && env.Hyperlinks {
			if pre, ok := strings.CutSuffix(l, "Learn more"); ok {
				out = append(out, "  "+env.Theme.Render(theme.Subtle, pre)+dialogs.Link(env, theme.Subtle, "Learn more", Docs))
				continue
			}
		}
		out = append(out, "  "+env.Theme.Render(theme.Subtle, l))
	}
	return out
}

func (d *Dialog) hasManaged() bool {
	for _, h := range d.list.Hooks {
		if h.Scope == "managed" {
			return true
		}
	}
	return false
}

func (d *Dialog) hint(w int, detail bool) string {
	key := d.Opened()
	nav := func(n int, enter, esc string) string {
		h := esc
		if n > 0 && enter != "" {
			h = enter + " · " + esc
		}
		if n > 1 {
			h = "↑/↓ to navigate · " + h
		}
		return h
	}
	switch {
	case !detail && d.off():
		return "esc to close"
	case !detail:
		// The hooks and "All events" (Claude Code: "enter to view · esc
		// to close" with no hooks).
		return nav(len(d.list.Hooks)+1, "enter to view", "esc to close")
	case key == eventsKey:
		return nav(len(d.eventTable()), "enter to view", "esc to go back")
	case strings.HasPrefix(key, eventPrefix):
		ev := strings.TrimPrefix(key, eventPrefix)
		if hasMatcher(ev) {
			return nav(len(d.matchers(ev)), "enter to view", "esc to go back")
		}
		return nav(len(d.hooksOf(ev, "", false)), "enter to view", "esc to go back")
	case strings.HasPrefix(key, matcherPrefix):
		ev, m, _ := strings.Cut(strings.TrimPrefix(key, matcherPrefix), "\x00")
		return nav(len(d.hooksOf(ev, m, true)), "enter to view", "esc to go back")
	}
	return "esc to go back"
}

// parent is the view Esc returns to.
func (d *Dialog) parent(key string) string {
	switch {
	case strings.HasPrefix(key, eventPrefix):
		return eventsKey
	case strings.HasPrefix(key, matcherPrefix):
		ev, _, _ := strings.Cut(strings.TrimPrefix(key, matcherPrefix), "\x00")
		return eventPrefix + ev
	case strings.HasPrefix(key, hookPrefix):
		i, err := strconv.Atoi(strings.TrimPrefix(key, hookPrefix))
		if err != nil || i < 0 || i >= len(d.list.Hooks) {
			return ""
		}
		h := d.list.Hooks[i]
		if hasMatcher(h.Event) {
			return matcherPrefix + h.Event + "\x00" + h.Matcher
		}
		return eventPrefix + h.Event
	}
	return ""
}

func (d *Dialog) choose(key string, o dialogs.Option) tea.Cmd {
	if o.Value != "" {
		d.Open(o.Value)
	}
	return nil
}

// info returns Claude Code's metadata of an event.
func info(event string) (EventInfo, bool) {
	for _, e := range Events {
		if e.Name == event {
			return e, true
		}
	}
	return EventInfo{}, false
}

// hasMatcher says whether an event's hooks take a matcher.
func hasMatcher(event string) bool { return matcherEvents[event] }

// eventTable lists the events sxh-daemon runs, in Claude Code's order,
// then any other the daemon names.
func (d *Dialog) eventTable() []EventInfo {
	supported := map[string]bool{}
	for _, e := range d.list.Events {
		supported[e] = true
	}
	for _, h := range d.list.Hooks {
		supported[h.Event] = true
	}
	var out []EventInfo
	for _, e := range Events {
		if supported[e.Name] {
			out = append(out, e)
			delete(supported, e.Name)
		}
	}
	for _, e := range d.list.Events {
		if supported[e] {
			out = append(out, EventInfo{Name: e})
			delete(supported, e)
		}
	}
	for _, h := range d.list.Hooks {
		if supported[h.Event] {
			out = append(out, EventInfo{Name: h.Event})
			delete(supported, h.Event)
		}
	}
	return out
}

// events lists the events that have hooks, in the table's order.
func (d *Dialog) events() []string {
	has := map[string]bool{}
	for _, h := range d.list.Hooks {
		has[h.Event] = true
	}
	var out []string
	for _, e := range d.eventTable() {
		if has[e.Name] {
			out = append(out, e.Name)
		}
	}
	return out
}

// matchers lists an event's matchers in first-seen order.
func (d *Dialog) matchers(event string) []string {
	seen := map[string]bool{}
	var out []string
	for _, h := range d.list.Hooks {
		if h.Event == event && !seen[h.Matcher] {
			seen[h.Matcher] = true
			out = append(out, h.Matcher)
		}
	}
	return out
}

// hooksOf returns the indexes of an event's hooks (of one matcher when
// byMatcher).
func (d *Dialog) hooksOf(event, matcher string, byMatcher bool) []int {
	var out []int
	for i, h := range d.list.Hooks {
		if h.Event == event && (!byMatcher || h.Matcher == matcher) {
			out = append(out, i)
		}
	}
	return out
}

func (d *Dialog) rows(env dialogs.Env) []kit.Row {
	if d.off() {
		return nil
	}
	var out []kit.Row
	// The source labels share a column (`[User]    `, `[Project] `).
	labelW := 0
	for _, h := range d.list.Hooks {
		labelW = max(labelW, term.Width(h.source().inline)+2)
	}
	for _, e := range d.events() {
		head := kit.Row{Text: kit.Clean(e)}
		if in, ok := info(e); ok {
			head.Detail = strings.ToLower(in.Summary)
		}
		out = append(out, head)
		for i, h := range d.list.Hooks {
			if h.Event != e {
				continue
			}
			meta := h.kind()
			if h.Matcher != "" {
				meta = kit.Clean(h.Matcher) + " · " + meta
			}
			out = append(out, kit.Row{Key: strconv.Itoa(i), Text: term.PadRight("["+h.source().inline+"]", labelW) + " " + kit.FirstLine(h.Command), Detail: meta})
		}
	}
	out = append(out, kit.Row{Text: ""}, kit.Row{Key: eventsKey, Text: "All events"})
	if len(d.events()) == 0 {
		out = out[1:]
	}
	return append(out, kit.ProblemsRow(env, d.list.Problems)...)
}

func (d *Dialog) notes(env dialogs.Env, w int) []string {
	return kit.StateNotes(env, w, d.list.State, "project hooks (.sxh/settings.json)", "")
}

func (d *Dialog) detail(env dialogs.Env, w int, key string) (kit.Doc, bool) {
	switch {
	case key == kit.ProblemsKey:
		return kit.ProblemsDoc(env, w, d.list.Problems), len(d.list.Problems) > 0
	case key == eventsKey:
		return d.eventsDoc(), true
	case strings.HasPrefix(key, eventPrefix):
		return d.eventDoc(env, w, strings.TrimPrefix(key, eventPrefix))
	case strings.HasPrefix(key, matcherPrefix):
		ev, m, _ := strings.Cut(strings.TrimPrefix(key, matcherPrefix), "\x00")
		title := kit.Clean(ev) + " - Matcher: (all)"
		if m != "" {
			title = kit.Clean(ev) + " - Matcher: " + kit.Clean(m)
		}
		return d.hooksDoc(env, w, title, ev, d.hooksOf(ev, m, true)), true
	}
	i, err := strconv.Atoi(strings.TrimPrefix(key, hookPrefix))
	if err != nil || i < 0 || i >= len(d.list.Hooks) {
		return kit.Doc{}, false
	}
	return d.hookDoc(env, w, d.list.Hooks[i]), true
}

// eventsDoc is "Hook events": every event, its hook count and summary.
func (d *Dialog) eventsDoc() kit.Doc {
	table := d.eventTable()
	with := 0
	doc := kit.Doc{Title: "Hook events", HideIndexes: true, DetailColumn: true}
	for _, e := range table {
		n := len(d.hooksOf(e.Name, "", false))
		o := dialogs.Option{Label: e.Name, Value: eventPrefix + e.Name, Description: e.Summary}
		if n > 0 {
			with++
			o.Detail = kit.Plural(n, "hook")
		}
		doc.Actions = append(doc.Actions, o)
	}
	doc.Subtitle = kit.Plural(len(table), "event") + " · " + strconv.Itoa(with) + " with hooks"
	return doc
}

func (d *Dialog) description(env dialogs.Env, w int, event string) []string {
	in, ok := info(event)
	if !ok {
		return nil
	}
	var out []string
	for _, l := range strings.Split(in.Description, "\n") {
		out = append(out, kit.Para(env, l, w, 2, theme.Subtle)...)
	}
	return out
}

// emptyEvent is Claude Code's text for an event with no hooks.
func emptyEvent(env dialogs.Env, w int) []string {
	out := []string{"", "  No hooks for this event yet"}
	return append(out, kit.Para(env, "To add hooks, edit settings.json directly or ask the model", w, 2, theme.Subtle)...)
}

// eventDoc is an event's view: its matchers, or its hooks when the
// event takes no matcher.
func (d *Dialog) eventDoc(env dialogs.Env, w int, event string) (kit.Doc, bool) {
	if !hasMatcher(event) {
		return d.hooksDoc(env, w, kit.Clean(event), event, d.hooksOf(event, "", false)), true
	}
	doc := kit.Doc{Title: kit.Clean(event), Head: d.description(env, w, event), HideIndexes: true, DetailColumn: true}
	for _, m := range d.matchers(event) {
		idx := d.hooksOf(event, m, true)
		var srcs []string
		seen := map[string]bool{}
		for _, i := range idx {
			s := d.list.Hooks[i].source().inline
			if !seen[s] {
				seen[s] = true
				srcs = append(srcs, s)
			}
		}
		label := "(all)"
		if m != "" {
			label = kit.Clean(m)
		}
		doc.Actions = append(doc.Actions, dialogs.Option{Label: "[" + strings.Join(srcs, ", ") + "] " + label,
			Detail: kit.Plural(len(idx), "hook"), Value: matcherPrefix + event + "\x00" + m})
	}
	if len(doc.Actions) == 0 {
		doc.Head = append(doc.Head, emptyEvent(env, w)...)
	}
	return doc, true
}

// hooksDoc lists hooks: the command, its type and its source.
func (d *Dialog) hooksDoc(env dialogs.Env, w int, title, event string, idx []int) kit.Doc {
	doc := kit.Doc{Title: title, Head: d.description(env, w, event), HideIndexes: true, DetailColumn: true}
	for _, i := range idx {
		h := d.list.Hooks[i]
		desc := h.source().header
		if p := h.plugin(); p != "" {
			desc += " (" + p + ")"
		}
		doc.Actions = append(doc.Actions, dialogs.Option{Label: kit.FirstLine(h.Command), Detail: h.kind(),
			Description: desc, Value: hookPrefix + strconv.Itoa(i)})
	}
	if len(idx) == 0 {
		doc.Head = append(doc.Head, emptyEvent(env, w)...)
	}
	return doc
}

// hookDoc is a hook's view (Claude Code's xe).
func (d *Dialog) hookDoc(env dialogs.Env, w int, h Hook) kit.Doc {
	sub := kit.Clean(h.Event)
	if hasMatcher(h.Event) {
		m := "matches everything"
		if h.Matcher != "" {
			m = kit.Clean(h.Matcher)
		}
		sub += " · " + m
	}
	rows := [][2]string{{"Source", h.source().description}}
	if p := h.plugin(); p != "" {
		rows = append(rows, [2]string{"Plugin", p})
	}
	if s := strings.TrimSpace(h.StatusMessage); s != "" {
		rows = append(rows, [2]string{"Status message", kit.Clean(s)})
	}
	head := fields(env, rows, w)
	rule := "  " + env.Theme.Render(theme.Subtle, strings.Repeat(env.Glyphs.Dashed, max(w-4, 4)))
	head = append(head, "", "  "+kit.Dim(env, h.contentLabel()), rule)
	head = append(head, kit.Para(env, h.Command, w, 3, theme.Text)...)
	head = append(head, rule, "")
	head = append(head, kit.Para(env, h.footer(), w, 2, theme.Subtle)...)
	return kit.Doc{Title: h.title(), Subtitle: sub, Head: head, Top: true}
}

// fields lays "Label:  value" rows out as Claude Code's hook view: bold
// labels, the values in a column two cells after the longest label
// (`Source:          Project settings (.claude/settings.json)` over
// `Status message:  Guarding`).
func fields(env dialogs.Env, rows [][2]string, w int) []string {
	labelW := 0
	for _, r := range rows {
		labelW = max(labelW, term.Width(r[0])+1)
	}
	var out []string
	for _, r := range rows {
		label := env.Theme.Render(theme.TextStrong, r[0]+":") + strings.Repeat(" ", labelW-term.Width(r[0])-1+2)
		pad := strings.Repeat(" ", 2+labelW+2)
		for i, l := range term.Wrap(r[1], max(w-len(pad), 10)) {
			if i == 0 {
				out = append(out, "  "+label+l)
			} else {
				out = append(out, pad+l)
			}
		}
	}
	return out
}
