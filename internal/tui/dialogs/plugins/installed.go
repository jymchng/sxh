package plugins

// The Installed tab's MCP servers and skills, as Claude Code 2.1.339 lists
// them next to the plugins (captured live:
// docs/cc-parity/captures/plugin-installed/README.md):
//
//	  Needs attention
//	  ✘ echoer             MCP     failed · from hello
//
//	  User
//	❯ ✔ hello              Plugin  localmkt
//	  ✔ srvone             MCP
//
//	  Skills
//	  ● greet              Skill   name-only · user · ~14 tok · 1× today
//	  ✔ unused             Skill   user · ~29 tok · never used
//
//	❯ Show disabled (1)
//
// Enter on a server opens Claude Code's MCP server view (Status, Issue,
// Command or URL, Config location or Plugin, Capabilities; View tools,
// Reconnect, Disable in this project or Enable, Back); Space turns it
// off or on. Enter on a skill opens its view (description, Source,
// Usage, Path, and the State choice on, name-only, user-invocable-only,
// off, the current one first); Space cycles the state, written at once
// to the local settings' skillOverrides. Disabled servers move under
// "Show disabled (N)". Searching lists every kind flat, a plugin's
// servers under it ("└ name").

import (
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	mcpdlg "github.com/sxh-io/sxh/internal/tui/dialogs/mcp"
	skillsdlg "github.com/sxh-io/sxh/internal/tui/dialogs/skills"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Intents of the Installed tab's servers and skills.
type (
	// LoadInstalled asks the app to read the session's MCP servers
	// (mcp.list) and skills (skills.list) into the tab.
	LoadInstalled struct{}
	// MCPAction is an action chosen on a server: one of the /mcp
	// dialog's intents (mcpdlg.Restart, SetEnabled, Approve,
	// Authenticate, ClearAuth).
	MCPAction struct {
		Name string
		Msg  tea.Msg
	}
	// SkillState asks to write skillOverrides.<Name> = Value ("on",
	// "name-only", "user-invocable-only" or "off") to the local settings.
	SkillState struct{ Name, Value string }
)

// Row and view keys of the servers and skills.
const (
	mcpPrefix     = "mcp\x00"
	skillPrefix   = "skill\x00"
	statePrefix   = "state:"
	disabledKey   = "show-disabled"
	allBuiltinKey = "all-builtin"
	childIndent   = "└ "
	kindPlugin    = "Plugin  "
	kindMCP       = "MCP     "
	kindSkill     = "Skill   "
	reconnectWord = "Reconnecting "
)

// installed is what the tab shows besides the plugins.
type installed struct {
	servers []mcpdlg.Server
	skills  []skillsdlg.Skill
	// view renders a server's views (Claude Code shows /mcp's server
	// view here).
	view *mcpdlg.Dialog
	// values are the skill states chosen and not yet read back.
	values map[string]string
	// showDisabled expands "Show disabled (N)".
	showDisabled bool
	// favorites are Claude Code's favoritePlugins ids.
	favorites []string
	// focused is the row under the cursor at the last draw (the hint).
	focused string
}

// SetServers replaces the MCP servers (mcp.list).
func (d *Dialog) SetServers(servers []mcpdlg.Server) {
	d.inst.servers = servers
	if d.inst.view == nil {
		d.inst.view = mcpdlg.New(mcpdlg.List{Servers: servers})
	} else {
		d.inst.view.Set(mcpdlg.List{Servers: servers})
	}
}

// SetSkills replaces the skills (skills.list); the states chosen meanwhile
// that the list now reflects are dropped.
func (d *Dialog) SetSkills(skills []skillsdlg.Skill) {
	d.inst.skills = skills
	for _, s := range skills {
		if v, ok := d.inst.values[s.Name]; ok && v == skillCurrent(s) {
			delete(d.inst.values, s.Name)
		}
	}
}

// Server returns the server called name.
func (d *Dialog) Server(name string) (mcpdlg.Server, bool) {
	for _, s := range d.inst.servers {
		if s.Name == name {
			return s, true
		}
	}
	return mcpdlg.Server{}, false
}

// ShowServers returns to the list with the cursor on a server (after it
// was turned on or off from its view, as Claude Code does).
func (d *Dialog) ShowServers(env dialogs.Env, name string) {
	d.Open("")
	d.Focus(env, mcpPrefix+name)
}

func skillCurrent(s skillsdlg.Skill) string {
	if s.Override == "" {
		return "on"
	}
	return s.Override
}

func (d *Dialog) skillValue(s skillsdlg.Skill) string {
	if v, ok := d.inst.values[s.Name]; ok {
		return v
	}
	return skillCurrent(s)
}

// listedSkill: the tab lists the skills of the user's and the project's
// folders; a plugin's skills come with the plugin, and the built-in ones
// are not listed.
func listedSkill(s skillsdlg.Skill) bool {
	switch skillsdlg.Source(s) {
	case "plugin", "built-in", "mcp":
		return false
	}
	return true
}

func (d *Dialog) listedSkills() []skillsdlg.Skill {
	var out []skillsdlg.Skill
	for _, s := range d.inst.skills {
		if listedSkill(s) {
			out = append(out, s)
		}
	}
	return out
}

// SkillTokens is Claude Code's estimate in the tab: the skill's name,
// description and when-to-use text, four characters a token, rounded.
func SkillTokens(s skillsdlg.Skill) int {
	var parts []string
	for _, x := range []string{s.Name, s.Description, s.WhenToUse} {
		if x != "" {
			parts = append(parts, x)
		}
	}
	n := len(strings.Join(parts, " "))
	return (n + 2) / 4
}

func tokenCount(n int) string { return "~" + kit.Tokens(int64(n)) }

// usageWhen is "today", "yesterday" or "<d>d ago".
func usageWhen(lastUsedAt int64, now time.Time) string {
	last := time.UnixMilli(lastUsedAt).In(now.Location())
	y, m, day := now.Date()
	midnight := time.Date(y, m, day, 0, 0, 0, 0, now.Location())
	if now.IsZero() || !last.Before(midnight) {
		return "today"
	}
	days := int(midnight.Sub(last)/(24*time.Hour)) + 1
	if days == 1 {
		return "yesterday"
	}
	return strconv.Itoa(days) + "d ago"
}

// UsageDetail is the skill view's Usage: "1× · last used today" or
// "never used".
func UsageDetail(count int, lastUsedAt int64, now time.Time) string {
	if count <= 0 || lastUsedAt <= 0 {
		return "never used"
	}
	return strconv.Itoa(count) + "× · last used " + usageWhen(lastUsedAt, now)
}

// stateWord is a skill state in the row ("" for on).
func stateWord(v string) string {
	switch v {
	case "name-only", "off":
		return v
	case "user-invocable-only":
		return "user-only"
	}
	return ""
}

func stateGlyph(env dialogs.Env, v string) (string, theme.Token) {
	g := env.Glyphs
	switch v {
	case "name-only":
		return g.Bullet, theme.Text
	case "user-invocable-only", "off":
		return g.RadioOff, theme.Subtle
	}
	return g.Check, theme.Success
}

func (d *Dialog) skillRow(env dialogs.Env, s skillsdlg.Skill) kit.Row {
	v := d.skillValue(s)
	g, tok := stateGlyph(env, v)
	var meta []string
	if w := stateWord(v); w != "" {
		meta = append(meta, w)
	}
	meta = append(meta, skillsdlg.Source(s), tokenCount(SkillTokens(s))+" tok")
	if env.HasGate("skill_usage") {
		meta = append(meta, skillsdlg.UsageText(s.UsageCount, s.LastUsedAt, env.Now))
	}
	// By its frontmatter name here ("other-name" for the folder
	// "named"; Claude Code 2.1.358, live), by its folder's in /skills.
	name := s.Name
	if s.DisplayName != "" {
		name = s.DisplayName
	}
	return kit.Row{Key: skillPrefix + s.Name, Glyph: g, Tok: tok, Text: kit.Clean(name), Detail: kindSkill + strings.Join(meta, " · ")}
}

// serverOff: turned off (or declined), listed under "Show disabled".
func serverOff(s mcpdlg.Server) bool {
	return s.Status == "disabled" || s.Status == "denied" || (!s.Enabled && s.Status != "pending_approval")
}

// serverAttention: Claude Code's "Needs attention" servers.
func serverAttention(s mcpdlg.Server) bool {
	switch s.Status {
	case "failed", "needs_auth", "pending_approval":
		return !serverOff(s)
	}
	return false
}

func serverGlyph(env dialogs.Env, s mcpdlg.Server) (string, theme.Token) {
	g := env.Glyphs
	switch {
	case serverOff(s):
		return g.RadioOff, theme.Subtle
	case s.Status == "connected":
		return g.Check, theme.Success
	case s.Status == "failed":
		return g.Cross, theme.Error
	case s.Status == "pending_approval" || s.Status == "needs_auth":
		return g.Warning, theme.Warning
	}
	return g.RadioOff, theme.Subtle
}

// serverMeta is the text after "MCP": nothing for a connected server.
func serverMeta(s mcpdlg.Server, from bool) string {
	var word string
	switch {
	case serverOff(s):
		word = "off"
	case s.Status == "connected":
	case s.Status == "connecting":
		word = "connecting…"
	case s.Status == "needs_auth":
		word = "needs authentication"
	default:
		word = s.StatusWord()
	}
	if from && s.Plugin != "" {
		return kit.Join(word, "from "+kit.Clean(s.Plugin))
	}
	return word
}

func (d *Dialog) serverRow(env dialogs.Env, s mcpdlg.Server, child, from bool) kit.Row {
	g, tok := serverGlyph(env, s)
	text := kit.Clean(serverLabel(s))
	if child {
		text = childIndent + text
	}
	return kit.Row{Key: mcpPrefix + s.Name, Glyph: g, Tok: tok, Text: text,
		Detail: strings.TrimRight(kindMCP+serverMeta(s, from && !child), " ")}
}

// serverLabel: a plugin's server is listed by its own name ("echoer" for
// "plugin:hello:echoer").
func serverLabel(s mcpdlg.Server) string {
	if s.Plugin != "" {
		if i := strings.LastIndex(s.Name, ":"); i >= 0 && i < len(s.Name)-1 {
			return s.Name[i+1:]
		}
		// The daemon's name of it is "plugin_<plugin>_<server>"
		// (Claude Code 2.1.358, live: "✘ asrv  MCP  failed · from alpha").
		if own, ok := strings.CutPrefix(s.Name, "plugin_"+s.Plugin+"_"); ok && own != "" {
			return own
		}
	}
	return s.Name
}

// serverGroup is the scope group a server is listed in.
func serverGroup(s mcpdlg.Server) string {
	switch s.Scope {
	case "enterprise":
		return "managed"
	case "":
		return "other"
	}
	return s.Scope
}

// Sections of the tab, in Claude Code's order: Needs attention,
// Favorites, Not used recently, the scopes, Skills; turned-off items
// last, under "Show disabled (N)".
const (
	secAttention = "\x00attention"
	secFavorites = "\x00favorites"
	secUnused    = "\x00unused"
	secSkills    = "\x00skills"
	secOff       = "\x00off"
	secPlugin    = "plugin" // servers of a plugin that is not listed
)

// Not used recently, measured on Claude Code 2.1.339: an enabled plugin
// last used at least 14 days and 10 client starts ago.
const (
	unusedAfter         = 14 * 24 * time.Hour
	unusedAfterStartups = 10
)

// unusedDays is how many days ago an enabled plugin was last used, when
// that makes it "Not used recently" (ok false otherwise).
func (d *Dialog) unusedDays(env dialogs.Env, p Plugin) (int, bool) {
	if p.Status != "enabled" || attention(p) || p.LastUsedAt <= 0 || env.Now.IsZero() {
		return 0, false
	}
	ago := env.Now.Sub(time.UnixMilli(p.LastUsedAt))
	if ago < unusedAfter || d.list.NumStartups-p.LastUsedNumStartups < unusedAfterStartups {
		return 0, false
	}
	return int(ago / (24 * time.Hour)), true
}

func (d *Dialog) pluginSection(env dialogs.Env, p Plugin) string {
	switch {
	case attention(p):
		return secAttention
	case pluginOff(p):
		return secOff
	case d.IsFavorite(PluginFavorite(p)):
		return secFavorites
	}
	if _, ok := d.unusedDays(env, p); ok {
		return secUnused
	}
	return p.Scope
}

func (d *Dialog) serverSection(s mcpdlg.Server) string {
	switch {
	case serverAttention(s):
		return secAttention
	case serverOff(s):
		return secOff
	case d.IsFavorite(ServerFavorite(s)):
		return secFavorites
	}
	if s.Plugin != "" {
		if p, ok := d.pluginNamed(s.Plugin); ok {
			return p.Scope
		}
		return secPlugin
	}
	return serverGroup(s)
}

func (d *Dialog) skillSection(s skillsdlg.Skill) string {
	if d.IsFavorite(SkillFavorite(s)) {
		return secFavorites
	}
	return secSkills
}

func sectionLabel(sec string) string {
	switch sec {
	case secAttention:
		return "Needs attention"
	case secFavorites:
		return "Favorites"
	case secUnused:
		return "Not used recently"
	case secSkills:
		return "Skills"
	case secPlugin:
		return "Plugin"
	}
	return scopeLabel(sec)
}

// sectionRows lists one section: each plugin with its servers of the same
// section under it ("└ name"), then the other servers ("· from <plugin>"
// for a plugin's), then the skills.
func (d *Dialog) sectionRows(env dialogs.Env, sec string) []kit.Row {
	var rows []kit.Row
	placed := map[string]bool{}
	for _, p := range d.list.Plugins {
		if d.pluginSection(env, p) != sec {
			continue
		}
		rows = append(rows, d.pluginRow(env, p))
		for _, s := range d.inst.servers {
			if s.Plugin == p.Name && d.serverSection(s) == sec {
				rows = append(rows, d.serverRow(env, s, true, false))
				placed[s.Name] = true
			}
		}
	}
	for _, s := range d.inst.servers {
		if !placed[s.Name] && d.serverSection(s) == sec {
			rows = append(rows, d.serverRow(env, s, false, true))
		}
	}
	for _, s := range d.listedSkills() {
		if d.skillSection(s) == sec {
			rows = append(rows, d.skillRow(env, s))
		}
	}
	return rows
}

// installedRows builds the Installed tab.
func (d *Dialog) installedRows(env dialogs.Env) []kit.Row {
	if d.Query() != "" {
		return d.searchRows(env)
	}
	scopes := []string{"project", "local", "user"}
	add := func(scope string) {
		if !slicesContains(scopes, scope) {
			scopes = append(scopes, scope)
		}
	}
	for _, p := range d.list.Plugins {
		add(p.Scope)
	}
	for _, s := range d.inst.servers {
		if s.Plugin == "" {
			add(serverGroup(s))
		}
	}
	add(secPlugin)
	var out []kit.Row
	order := append(append([]string{secAttention, secFavorites, secUnused}, scopes...), secSkills)
	for _, sec := range order {
		if rows := d.sectionRows(env, sec); len(rows) > 0 {
			out = append(out, kit.Row{Text: sectionLabel(sec)})
			out = append(out, rows...)
		}
	}
	offPlugins, offServers := d.offPlugins(), d.offServers()
	if n := len(offPlugins) + len(offServers); n > 0 {
		word := "Show"
		if d.inst.showDisabled {
			word = "Hide"
		}
		// A spacer: Claude Code leaves one blank line before the row.
		out = append(out, kit.Row{Spacer: true}, kit.Row{Key: disabledKey, Free: true, Text: word + " disabled (" + itoa(n) + ")"})
		if d.inst.showDisabled {
			first := true
			for _, scope := range scopes {
				var rows []kit.Row
				for _, p := range offPlugins {
					if p.Scope == scope {
						rows = append(rows, d.pluginRow(env, p))
					}
				}
				for _, s := range offServers {
					if offGroup(s) == scope {
						rows = append(rows, d.serverRow(env, s, false, false))
					}
				}
				if len(rows) > 0 {
					// The first heading sits right under "Hide disabled".
					out = append(out, kit.Row{Text: sectionLabel(scope), Tight: first})
					out = append(out, rows...)
					first = false
				}
			}
		}
	}
	// Claude Code 2.1.358 (live) ends the tab with the way to the
	// Built-in tab: "All 12 built-in plugins →" (sxh counts its own).
	out = append(out, kit.Row{Spacer: true}, kit.Row{Key: allBuiltinKey, Free: true, Text: "All " + itoa(d.builtinCount()) + " built-in plugins →"})
	return out
}

// builtinCount is the number of rows of the Built-in tab.
func (d *Dialog) builtinCount() int {
	n := 0
	for _, b := range Builtins {
		if !b.Sub {
			n++
		}
	}
	if d.guard {
		n++
	}
	return n
}

// offGroup is the group of a turned-off server.
func offGroup(s mcpdlg.Server) string {
	if s.Plugin != "" {
		return secPlugin
	}
	return serverGroup(s)
}

func (d *Dialog) pluginNamed(name string) (Plugin, bool) {
	for _, p := range d.list.Plugins {
		if p.Name == name {
			return p, true
		}
	}
	return Plugin{}, false
}

// searchRows: every kind flat, a plugin's servers under it.
func (d *Dialog) searchRows(env dialogs.Env) []kit.Row {
	var out []kit.Row
	for _, p := range d.list.Plugins {
		out = append(out, d.pluginRow(env, p))
		out = append(out, d.pluginServers(env, p, func(mcpdlg.Server) bool { return true })...)
	}
	for _, s := range d.inst.servers {
		if s.Plugin == "" || !d.hasPlugin(s.Plugin) {
			out = append(out, d.serverRow(env, s, false, false))
		}
	}
	for _, s := range d.listedSkills() {
		out = append(out, d.skillRow(env, s))
	}
	return out
}

func (d *Dialog) hasPlugin(name string) bool {
	for _, p := range d.list.Plugins {
		if p.Name == name {
			return true
		}
	}
	return false
}

func (d *Dialog) pluginServers(env dialogs.Env, p Plugin, keep func(mcpdlg.Server) bool) []kit.Row {
	var out []kit.Row
	for _, s := range d.inst.servers {
		if s.Plugin == p.Name && keep(s) {
			out = append(out, d.serverRow(env, s, true, false))
		}
	}
	return out
}

// pluginOff: a disabled plugin is listed under "Show disabled".
func pluginOff(p Plugin) bool { return p.Status == "disabled" && !attention(p) }

func (d *Dialog) offPlugins() []Plugin {
	var out []Plugin
	for _, p := range d.list.Plugins {
		if pluginOff(p) {
			out = append(out, p)
		}
	}
	return out
}

func (d *Dialog) offServers() []mcpdlg.Server {
	var out []mcpdlg.Server
	for _, s := range d.inst.servers {
		if serverOff(s) {
			out = append(out, s)
		}
	}
	return out
}

func (d *Dialog) findSkill(name string) (skillsdlg.Skill, bool) {
	for _, s := range d.inst.skills {
		if s.Name == name {
			return s, true
		}
	}
	return skillsdlg.Skill{}, false
}

// installedMatches reports whether a server or skill matches the search.
func (d *Dialog) installedMatches(q string) bool {
	for _, s := range d.inst.servers {
		if strings.Contains(strings.ToLower(serverLabel(s)), q) {
			return true
		}
	}
	for _, s := range d.listedSkills() {
		if strings.Contains(strings.ToLower(s.Name), q) {
			return true
		}
	}
	return false
}

// installedDetail builds the views of servers and skills (mine false for
// other keys).
func (d *Dialog) installedDetail(env dialogs.Env, w int, k string) (kit.Doc, bool, bool) {
	if rest, ok := strings.CutPrefix(k, mcpPrefix); ok {
		if d.inst.view == nil {
			return kit.Doc{}, false, true
		}
		doc, found := d.inst.view.Browser.Detail(env, w, rest)
		return doc, found, true
	}
	if rest, ok := strings.CutPrefix(k, skillPrefix); ok {
		s, found := d.findSkill(rest)
		if !found {
			return kit.Doc{}, false, true
		}
		return d.skillDoc(env, w, s), true, true
	}
	return kit.Doc{}, false, false
}

// skillDoc is Claude Code's skill view: the name, its description,
// Source, Usage, Path, then "State:" with the current state first.
func (d *Dialog) skillDoc(env dialogs.Env, w int, s skillsdlg.Skill) kit.Doc {
	var head []string
	if desc := strings.TrimSpace(s.Description); desc != "" {
		head = append(head, kit.Para(env, desc, w, 2, theme.Text)...)
		head = append(head, "")
	}
	rows := [][2]string{{"Source", skillsdlg.Source(s) + " · " + tokenCount(SkillTokens(s)) + " tokens"}}
	if env.HasGate("skill_usage") {
		rows = append(rows, [2]string{"Usage", UsageDetail(s.UsageCount, s.LastUsedAt, env.Now)})
	}
	path := s.Dir
	if path == "" {
		path = s.Path
	}
	if path != "" {
		rows = append(rows, [2]string{"Path", term.ElidePath(kit.Clean(path), max(w-12, 10))})
	}
	head = append(head, kit.Columns(env, rows, w, 2)...)
	head = append(head, "", "  "+env.Theme.Render(theme.TextStrong, "State:"))
	cur := d.skillValue(s)
	doc := kit.Doc{Title: kit.Clean(s.Name), Head: head, HideIndexes: true, NoGap: true}
	doc.Actions = append(doc.Actions, dialogs.Option{Label: env.Glyphs.Check + " " + cur, Value: statePrefix + cur})
	for _, v := range skillsdlg.States {
		if v != cur {
			doc.Actions = append(doc.Actions, dialogs.Option{Label: "  " + v, Value: statePrefix + v})
		}
	}
	return doc
}

// installedChoose handles an action of a server or skill view (mine false
// for other keys).
func (d *Dialog) installedChoose(k string, o dialogs.Option) (tea.Cmd, bool) {
	if rest, ok := strings.CutPrefix(k, mcpPrefix); ok {
		if d.inst.view == nil {
			return nil, true
		}
		d.inst.view.Open("")
		cmd := d.inst.view.Browser.Choose(rest, o)
		if next := d.inst.view.Opened(); next != "" {
			d.Open(mcpPrefix + next)
		}
		if cmd == nil {
			return nil, true
		}
		msg := cmd()
		name := rest
		switch v := msg.(type) {
		case mcpdlg.Restart:
			name = v.Name
			d.Flash(reconnectWord+kit.Clean(v.Name)+"…", theme.Subtle)
		case mcpdlg.SetEnabled:
			name = v.Name
		}
		return func() tea.Msg { return MCPAction{Name: name, Msg: msg} }, true
	}
	if rest, ok := strings.CutPrefix(k, skillPrefix); ok {
		v, isState := strings.CutPrefix(o.Value, statePrefix)
		if !isState {
			return nil, true
		}
		cmd := d.setSkill(rest, v)
		d.Open(k) // the current state moves to the top, under the cursor
		return cmd, true
	}
	return nil, false
}

func (d *Dialog) setSkill(name, v string) tea.Cmd {
	s, ok := d.findSkill(name)
	if !ok || d.skillValue(s) == v {
		return nil
	}
	if d.inst.values == nil {
		d.inst.values = map[string]string{}
	}
	d.inst.values[name] = v
	return func() tea.Msg { return SkillState{Name: name, Value: v} }
}

// installedParent: a server's nested views (its tools, a tool) return to
// the view above them.
func (d *Dialog) installedParent(k string) (string, bool) {
	rest, ok := strings.CutPrefix(k, mcpPrefix)
	if !ok || d.inst.view == nil || d.inst.view.Browser.Parent == nil {
		return "", ok
	}
	if p := d.inst.view.Browser.Parent(rest); p != "" {
		return mcpPrefix + p, true
	}
	return "", true
}

// installedSpace is Space on a server (off or on) or a skill (the next
// state); handled false for other rows.
func (d *Dialog) installedSpace(env dialogs.Env) (tea.Cmd, bool) {
	k := d.Current(env)
	if rest, ok := strings.CutPrefix(k, mcpPrefix); ok {
		s, found := d.Server(rest)
		if !found || s.Status == "pending_approval" {
			return nil, true
		}
		msg := mcpdlg.SetEnabled{Name: s.Name, Enabled: serverOff(s)}
		return func() tea.Msg { return MCPAction{Name: s.Name, Msg: msg} }, true
	}
	if rest, ok := strings.CutPrefix(k, skillPrefix); ok {
		s, found := d.findSkill(rest)
		if !found {
			return nil, true
		}
		v := d.skillValue(s)
		next := skillsdlg.States[0]
		for i, x := range skillsdlg.States {
			if x == v {
				next = skillsdlg.States[(i+1)%len(skillsdlg.States)]
			}
		}
		return d.setSkill(s.Name, next), true
	}
	return nil, false
}

// SkillSaveFailed drops a state that could not be written.
func (d *Dialog) SkillSaveFailed(name string) { delete(d.inst.values, name) }

// Favorites, as Claude Code 2.1.339 keeps them in its global state file
// (favoritePlugins: "<name>@<marketplace>" for a plugin, "mcp:<server>"
// for an MCP server, "skill:<source>:<name>" for a skill, with Claude
// Code's source names userSettings, projectSettings, policySettings).
// "f" adds the focused item or takes it out; favorites are listed in
// their own group after "Needs attention".

// ToggleFavorite asks the app to save Favorites, the new list.
type ToggleFavorite struct{ Favorites []string }

// PluginFavorite is a plugin's favorite id.
func PluginFavorite(p Plugin) string {
	if p.ID != "" {
		return p.ID
	}
	if p.Marketplace != "" {
		return p.Name + "@" + p.Marketplace
	}
	return p.Name
}

// ServerFavorite is an MCP server's favorite id.
func ServerFavorite(s mcpdlg.Server) string { return "mcp:" + s.Name }

// SkillFavorite is a skill's favorite id.
func SkillFavorite(s skillsdlg.Skill) string {
	source := s.Scope
	switch s.Scope {
	case "user":
		source = "userSettings"
	case "project":
		source = "projectSettings"
	case "managed":
		source = "policySettings"
	}
	return "skill:" + source + ":" + s.Name
}

// SetFavorites replaces the favorites (the app reads them from the global
// state file).
func (d *Dialog) SetFavorites(ids []string) { d.inst.favorites = append([]string(nil), ids...) }

// Favorites returns the favorites.
func (d *Dialog) Favorites() []string { return append([]string(nil), d.inst.favorites...) }

// IsFavorite reports whether id is a favorite.
func (d *Dialog) IsFavorite(id string) bool { return slicesContains(d.inst.favorites, id) }

// favoriteOf is the favorite id of a row or view key ("" for none).
func (d *Dialog) favoriteOf(k string) string {
	if rest, ok := strings.CutPrefix(k, mcpPrefix); ok {
		if s, found := d.Server(rest); found {
			return ServerFavorite(s)
		}
		return ""
	}
	if rest, ok := strings.CutPrefix(k, skillPrefix); ok {
		if s, found := d.findSkill(rest); found {
			return SkillFavorite(s)
		}
		return ""
	}
	if p, ok := d.find(k); ok {
		return PluginFavorite(p)
	}
	return ""
}

// toggleFavorite adds id to the favorites or takes it out, and asks the
// app to save the list.
func (d *Dialog) toggleFavorite(id string) tea.Cmd {
	if id == "" {
		return nil
	}
	var next []string
	found := false
	for _, f := range d.inst.favorites {
		if f == id {
			found = true
			continue
		}
		next = append(next, f)
	}
	if !found {
		next = append(next, id)
	}
	if next == nil {
		next = []string{}
	}
	d.inst.favorites = next
	list := append([]string(nil), next...)
	return func() tea.Msg { return ToggleFavorite{Favorites: list} }
}
