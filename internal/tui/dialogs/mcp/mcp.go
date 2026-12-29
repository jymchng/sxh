// Package mcp is the /mcp dialog (requirements CMD-39, EXT-09): the MCP servers of the
// session grouped by scope with their source file, each with its status
// and tool count, and a detail view with the server's tools, prompts,
// resources and error and the actions restart and enable/disable. The
// servers of the project's .mcp.json that wait for approval or were
// rejected are listed under their own headings and do not open (Claude
// Code 2.1.352): the approval is asked when sxh starts. Data: mcp.list
// (docs/protocol/extensions.md). The dialog returns intents; the app
// calls mcp.restart and mcp.set_enabled.
package mcp

import (
	"encoding/json"
	"os"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ID is the dialog id.
const ID = "mcp"

// Tool is one tool of a connected server.
type Tool struct {
	Name         string `json:"name"`
	ToolName     string `json:"tool_name"`
	Title        string `json:"title"`
	Description  string `json:"description"`
	ReadOnlyHint bool   `json:"read_only_hint"`
	// DestructiveHint, OpenWorldHint and InputSchema: the tool view.
	DestructiveHint bool            `json:"destructive_hint"`
	OpenWorldHint   bool            `json:"open_world_hint"`
	InputSchema     json.RawMessage `json:"input_schema"`
}

// Arg is one prompt argument.
type Arg struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Required    bool   `json:"required"`
}

// LeftOut is a tool left out, with its schema error.
type LeftOut struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// Prompt is one prompt of a connected server (a slash command).
type Prompt struct {
	Name        string `json:"name"`
	Command     string `json:"command"`
	Description string `json:"description"`
	Arguments   []Arg  `json:"arguments"`
}

// Resource is one resource of a connected server.
type Resource struct {
	Server   string `json:"server"`
	URI      string `json:"uri"`
	Name     string `json:"name"`
	MimeType string `json:"mime_type"`
	Mention  string `json:"mention"`
}

// Server is the protocol's MCPServerInfo.
type Server struct {
	Name          string     `json:"name"`
	Scope         string     `json:"scope"`
	Source        string     `json:"source"`
	Plugin        string     `json:"plugin"`
	Transport     string     `json:"transport"`
	Summary       string     `json:"summary"`
	Status        string     `json:"status"`
	Enabled       bool       `json:"enabled"`
	Approval      string     `json:"approval"`
	Error         string     `json:"error"`
	ServerName    string     `json:"server_name"`
	ServerVersion string     `json:"server_version"`
	Instructions  string     `json:"instructions"`
	Tools         []Tool     `json:"tools"`
	Prompts       []Prompt   `json:"prompts"`
	Resources     []Resource `json:"resources"`
	Restarts      int        `json:"restarts"`
	NextRetryAt   string     `json:"next_retry_at"`
	// ToolsError: connected, but its tools/list was invalid (Claude
	// Code 2.1.341: "⚠ demo   couldn't load tools · connected").
	ToolsError string `json:"tools_error"`
	// ToolsLeftOut: tools not given to the model because their input
	// schema fails the check (Claude Code: "4 tools · 1 tool left out").
	ToolsLeftOut []LeftOut `json:"tools_left_out"`
	// LogPath is the server's JSONL log (feature mcp_log), shown as
	// the Log line beside an Issue.
	LogPath string `json:"log_path"`
	// Issue is Claude Code's wording of Error, when it has one
	// ("CONNECTION_CLOSED: Connection closed").
	Issue string `json:"issue"`
	// RetryingAfter: the daemon is trying the failed server again on
	// its own; the lists keep it failed (see UnmarshalJSON).
	RetryingAfter string `json:"retrying_after"`
	// Auth is the OAuth state of a remote server (none, needs_auth,
	// signing_in, authenticated); AuthURL the sign-in page.
	Auth      string `json:"auth"`
	AuthURL   string `json:"auth_url"`
	AuthError string `json:"auth_error"`
}

// List is the mcp.list result.
type List struct {
	kit.State
	Servers  []Server      `json:"servers"`
	Problems []kit.Problem `json:"problems"`
}

// Intents.
type (
	// Restart asks for mcp.restart.
	Restart struct{ Name string }
	// SetEnabled asks for mcp.set_enabled.
	SetEnabled struct {
		Name    string
		Enabled bool
	}
	// Refresh asks the app to read mcp.list again.
	Refresh struct{}
	// Authenticate asks for mcp.authenticate (an OAuth sign-in).
	Authenticate struct{ Name string }
	// ClearAuth asks for mcp.clear_auth.
	ClearAuth struct{ Name string }
)

// Gated reports whether the server waits behind a gate (no restart).
func (s Server) Gated() bool {
	switch s.Status {
	case "pending_approval", "denied", "disabled":
		return true
	}
	return false
}

// UnmarshalJSON reads a server of mcp.list. One the daemon is trying
// again on its own after a failure ("connecting" with retrying_after)
// stays "failed" with that failure's error: Claude Code 2.1.358 (live)
// lists a stdio server whose process ended as "✘ … failed" under "Needs
// attention" and never as connecting.
func (s *Server) UnmarshalJSON(b []byte) error {
	type plain Server
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*s = Server(p)
	if s.Status == "connecting" && s.RetryingAfter != "" {
		s.Status, s.Error = "failed", s.RetryingAfter
	}
	return nil
}

// StatusWord is the server's status in words.
func (s Server) StatusWord() string {
	switch s.Status {
	case "connected", "failed", "denied", "disabled", "connecting":
		return s.Status
	case "pending_approval":
		return "pending approval"
	case "needs_auth":
		return "needs authentication"
	case "idle":
		return "not started"
	case "":
		return "unknown"
	}
	return kit.Clean(s.Status)
}

// Outcome is the result line of an action on a server, and whether the
// server is in a good state ("test: connected · 2 tools").
func Outcome(s Server) (string, bool) {
	text := kit.Clean(s.Name) + ": " + s.StatusWord()
	switch s.Status {
	case "connected":
		return text + " · " + kit.Plural(len(s.Tools), "tool"), true
	case "failed":
		if e := kit.FirstLine(s.Error); e != "" {
			text += " · " + e
		}
		return text, false
	case "needs_auth":
		return text + " · run /mcp to sign in", false
	}
	return text, true
}

// Docs is the "Learn more" link of the panel (Claude Code:
// https://code.claude.com/docs/en/mcp).
const Docs = "https://github.com/jymchng/sxh/blob/main/docs/extensions.md#mcp-servers"

// EmptyText is Claude Code's record when /mcp finds no server ("claude"
// → "sxh", its docs link → sxh's).
const EmptyText = "No MCP servers loaded. If you just added one, restart sxh. If you declined a project's server, run `sxh mcp reset-project-choices`, then restart. For config problems, run `sxh doctor`. To add one, run `sxh mcp --help` or see " + Docs

// remote reports whether the server is reached over the network.
func (s Server) remote() bool {
	switch s.Transport {
	case "http", "sse", "ws":
		return true
	}
	return false
}

// glyph is the list's status mark (Claude Code: ✔ connected, ✘ failed,
// ⚠ needs sign-in or a warning, ◯ off).
func glyph(env dialogs.Env, s Server) (string, theme.Token) {
	g := env.Glyphs
	switch s.Status {
	case "connected":
		if s.ToolsError != "" {
			return g.Warning, theme.Warning
		}
		return g.Check, theme.Success
	case "failed":
		return g.Cross, theme.Error
	case "pending_approval", "needs_auth":
		return g.Warning, theme.Warning
	case "denied":
		return g.Cross, theme.Subtle
	}
	return g.RadioOff, theme.Subtle
}

// displayName is a server's name in the list: a plugin's server is
// "plugin:<plugin>:<server>" (Claude Code 2.1.358, live, captures
// cc-2.1.358/extensions-tui).
func displayName(s Server) string {
	if own, ok := strings.CutPrefix(s.Name, "plugin_"+s.Plugin+"_"); ok && s.Plugin != "" {
		return "plugin:" + s.Plugin + ":" + own
	}
	return s.Name
}

// meta is the dim text after a server's name in the list.
func meta(s Server) string {
	switch s.Status {
	case "connected":
		if s.ToolsError != "" {
			return "couldn't load tools · connected"
		}
		if n := len(s.ToolsLeftOut); n > 0 {
			return kit.Plural(len(s.Tools), "tool") + " · " + kit.Plural(n, "tool") + " left out"
		}
		if len(s.Tools) > 0 {
			return kit.Plural(len(s.Tools), "tool")
		}
	case "failed":
		// Claude Code 2.1.341 (live): a failed server has no detail in
		// the list; the retry shows in its Status row.
	case "needs_auth":
		return "needs sign-in"
	case "connecting":
		return "connecting…"
	case "idle":
		return "not started"
	case "pending_approval":
		return "needs approval"
	case "denied":
		return "declined"
	}
	return ""
}

// leftOutLines are Claude Code 2.1.341's lines under Capabilities when
// tools were left out (live, cc-bad-string_property-detail): a bold
// "Issue:", two spaces and the dim sentence wrapped under itself, then
// one dim line per tool, “name”: “reason”.
func leftOutLines(env dialogs.Env, left []LeftOut, w int) []string {
	n := len(left)
	what := "its input schema"
	if n > 1 {
		what = "their input schemas"
	}
	text := "The model wasn't given " + kit.Plural(n, "tool") + " because the API would reject " + what + ". Once the server is fixed, choose Reconnect."
	const label = "Issue:"
	indent := 2 + len(label) + 2
	var out []string
	for i, l := range term.Wrap(text, max(w-2-indent, 10)) {
		if i == 0 {
			out = append(out, "  "+theme.Spec{Bold: true}.Render(label)+"  "+kit.Dim(env, l))
		} else {
			out = append(out, strings.Repeat(" ", indent)+kit.Dim(env, l))
		}
	}
	for _, l := range left {
		out = append(out, "  "+kit.Dim(env, term.Truncate("“"+kit.Clean(l.Name)+"”: “"+kit.Clean(l.Reason)+"”", max(w-2, 10))))
	}
	return out
}

// statusValue is the detail's Status row.
func statusValue(env dialogs.Env, s Server) string {
	g, tok := glyph(env, s)
	word := s.StatusWord()
	switch s.Status {
	case "needs_auth":
		word = "needs sign-in"
	case "connected":
		if s.ToolsError != "" {
			word += " · couldn't load tools"
		}
	}
	return env.Theme.Render(tok, g) + " " + word
}

// groupOf is the list group of a scope, in Claude Code's order: project,
// local, user, enterprise, managed; then plugin servers and the rest.
var groupOrder = []string{"project", "local", "user", "enterprise", "managed", "plugin", ""}

func groupKey(s Server) string {
	if s.Plugin != "" || s.Scope == "plugin" {
		return "plugin"
	}
	for _, g := range groupOrder[:5] {
		if s.Scope == g {
			return g
		}
	}
	return ""
}

// heading is Claude Code's group heading and the config path shown with
// it ("Project MCPs (/abs/.mcp.json)").
func (d *Dialog) heading(g string, first Server) (string, string) {
	src := kit.Clean(first.Source)
	switch g {
	case "project":
		return "Project MCPs", src
	case "user":
		return "User MCPs", src
	case "local":
		if src != "" && !strings.Contains(src, "[project: ") && d.list.Workspace != "" {
			src += " [project: " + kit.Clean(d.list.Workspace) + "]"
		}
		return "Local MCPs", src
	case "enterprise":
		return "Enterprise MCPs", ""
	case "managed":
		return "Managed MCPs", "provided by your organization"
	case "plugin":
		return "Plugin MCPs", "/plugin to manage"
	}
	return "Other MCPs", ""
}

// scopeDynamic is the scope of a server of --mcp-config.
const scopeDynamic = "dynamic"

// Dialog is the /mcp pane: Claude Code's "MCP servers" list, a server
// view (Status, Issue, Log, Command or URL, Config location or Plugin,
// Capabilities, Auth; View tools, sign-in actions, Reconnect, Disable in
// this project / Enable, Back), a server's tools and a tool's view.
type Dialog struct {
	*kit.Browser
	list List
}

// Detail keys of the nested views.
const (
	toolsPrefix = "tools\x00" // tools\x00<server>
	toolPrefix  = "tool\x00"  // tool\x00<server>\x00<tool>
)

// New builds the dialog over an mcp.list result.
func New(l List) *Dialog {
	d := &Dialog{list: l}
	d.Browser = &kit.Browser{
		PaneID:   ID,
		Heading:  func() string { return "MCP servers" },
		Subtitle: func() string { return kit.Plural(d.loaded(), "server") },
		Rows:     d.rows,
		Notes:    d.notes,
		Detail:   d.detail,
		Choose:   d.choose,
		Parent:   d.parent,
		Hint:     d.hint,
		Watch:    kit.ExtRevKey,
		Changed:  func() tea.Cmd { return func() tea.Msg { return Refresh{} } },
		// Claude Code 2.1.341 (live): "✔ demo   5 tools", the detail
		// three cells after each name, not in a column; group headings
		// bold ("User MCPs" and its dim path).
		Unaligned: true,
		DetailGap: 3,
		GroupBold: true,
	}
	return d
}

// Set replaces the list (after an action or a daemon event).
func (d *Dialog) Set(l List) { d.list = l }

func (d *Dialog) find(name string) (Server, bool) {
	for _, s := range d.list.Servers {
		if s.Name == name {
			return s, true
		}
	}
	return Server{}, false
}

func (d *Dialog) hint(w int, detail bool) string {
	switch {
	case detail && strings.HasPrefix(d.Opened(), toolPrefix):
		return "esc to go back"
	case detail && strings.HasPrefix(d.Opened(), toolsPrefix):
		return "↑/↓ to navigate · enter to view · esc to go back"
	case detail:
		return "↑/↓ to navigate · enter to select · esc to go back"
	case d.loaded() > 1:
		return "↑/↓ to navigate · enter to view · esc to close"
	case d.loaded() == 0 && len(d.list.Problems) == 0:
		// Claude Code 2.1.352: only servers that wait for approval or
		// were rejected, none of which opens.
		return "esc to close"
	}
	return "enter to view · esc to close"
}

func (d *Dialog) parent(key string) string {
	switch {
	case strings.HasPrefix(key, toolPrefix):
		server, _, _ := strings.Cut(strings.TrimPrefix(key, toolPrefix), "\x00")
		return toolsPrefix + server
	case strings.HasPrefix(key, toolsPrefix):
		return strings.TrimPrefix(key, toolsPrefix)
	}
	return ""
}

// Unapproved returns "pending" or "rejected" for a server of the
// project's .mcp.json that waits for its approval question or was
// declined, and "" for every other server. Claude Code 2.1.352 lists
// these under their own headings, outside the count, and they cannot be
// opened: the question is asked when sxh starts.
func (s Server) Unapproved() string {
	switch {
	case s.Status == "pending_approval" || s.Approval == "pending":
		return "pending"
	case s.Status == "denied" || s.Approval == "denied":
		return "rejected"
	}
	return ""
}

// loaded counts the servers that are not waiting for approval or
// rejected (Claude Code's "N servers").
func (d *Dialog) loaded() int {
	n := 0
	for _, s := range d.list.Servers {
		if s.Unapproved() == "" {
			n++
		}
	}
	return n
}

// Claude Code 2.1.353 (live, captures cc-2.1.353/mcp-pending): the two
// groups under the loaded servers, "Pending approval" first, each with
// what to do in dim parentheses and one row per server, "<name> · ◯
// from this project's .mcp.json" ("claude" and "Claude Code" read
// "sxh").
const (
	pendingHeading  = "Pending approval"
	pendingDo       = "(restart sxh and approve when asked)"
	rejectedHeading = "Rejected"
	rejectedDo      = "(run `sxh mcp reset-project-choices`, restart, and approve)"
	unapprovedFrom  = "from this project's .mcp.json"
)

// unapprovedRows are the rows of the servers in state ("pending" or
// "rejected").
func (d *Dialog) unapprovedRows(env dialogs.Env, state, heading, do string) []kit.Row {
	var names []string
	for _, s := range d.list.Servers {
		if s.Unapproved() == state {
			names = append(names, kit.Clean(s.Name))
		}
	}
	if len(names) == 0 {
		return nil
	}
	sort.Strings(names)
	out := []kit.Row{{Text: "  " + heading, Detail: do}}
	for _, n := range names {
		out = append(out, kit.Row{Note: true, Text: "  " + n, Detail: " · " + env.Glyphs.RadioOff + " " + unapprovedFrom})
	}
	return out
}

func (d *Dialog) rows(env dialogs.Env) []kit.Row {
	var out []kit.Row
	// Claude Code 2.1.358 (live): the details stand in one column over
	// all groups, three cells after the longest name that has one
	// ("✔ srv    17 tools" over "✔ usrv   17 tools"); a name without a
	// detail does not widen it.
	nameW := 0
	for _, s := range d.list.Servers {
		if s.Unapproved() == "" && meta(s) != "" {
			nameW = max(nameW, term.Width(kit.Clean(displayName(s))))
		}
	}
	for _, g := range groupOrder {
		var group []Server
		for _, s := range d.list.Servers {
			if s.Unapproved() != "" {
				continue
			}
			if groupKey(s) == g {
				group = append(group, s)
			}
		}
		if len(group) == 0 {
			continue
		}
		sort.SliceStable(group, func(i, j int) bool { return group[i].Name < group[j].Name })
		label, path := d.heading(g, group[0])
		head := kit.Row{Text: "  " + label}
		if path != "" {
			head.Detail = "(" + path + ")"
		}
		out = append(out, head)
		for _, s := range group {
			gl, tok := glyph(env, s)
			text, detail := kit.Clean(displayName(s)), meta(s)
			if detail != "" {
				text += strings.Repeat(" ", max(nameW-term.Width(text), 0))
			}
			out = append(out, kit.Row{Key: s.Name, Glyph: gl, Tok: tok, Text: text, Detail: detail})
		}
	}
	out = append(out, d.unapprovedRows(env, "pending", pendingHeading, pendingDo)...)
	out = append(out, d.unapprovedRows(env, "rejected", rejectedHeading, rejectedDo)...)
	return append(out, kit.ProblemsRow(env, d.list.Problems)...)
}

func (d *Dialog) notes(env dialogs.Env, w int) []string {
	out := kit.StateNotes(env, w, d.list.State, "project servers (.mcp.json)", "")
	return append(out, "  "+kit.Dim(env, "Learn more: "+Docs))
}

func (d *Dialog) detail(env dialogs.Env, w int, key string) (kit.Doc, bool) {
	if key == kit.ProblemsKey {
		return kit.ProblemsDoc(env, w, d.list.Problems), len(d.list.Problems) > 0
	}
	if strings.HasPrefix(key, toolPrefix) {
		return d.toolDoc(env, w, key)
	}
	if strings.HasPrefix(key, toolsPrefix) {
		s, ok := d.find(strings.TrimPrefix(key, toolsPrefix))
		if !ok {
			return kit.Doc{}, false
		}
		doc := kit.Doc{Title: "Tools for " + s.Name, Subtitle: kit.Plural(len(s.Tools), "tool"), HideIndexes: true}
		for _, t := range s.Tools {
			label := t.Name
			if t.Title != "" {
				label = t.Title
			}
			doc.Actions = append(doc.Actions, dialogs.Option{Label: label, Value: "tool:" + t.Name})
		}
		return doc, true
	}
	s, ok := d.find(key)
	if !ok {
		return kit.Doc{}, false
	}
	rows := [][2]string{{"Status", statusValue(env, s)}}
	if s.Status == "connected" && s.ToolsError != "" {
		// Claude Code 2.1.341 (live): the whole message, wrapped under
		// its value column; no Log line.
		rows = append(rows, [2]string{"Issue", kit.Clean(s.ToolsError)})
	}
	if (s.Status == "failed" || s.Status == "needs_auth") && s.Error != "" {
		issue := kit.FirstLine(s.Error)
		if s.Issue != "" {
			issue = kit.Clean(s.Issue)
		}
		rows = append(rows, [2]string{"Issue", issue})
		if s.LogPath != "" {
			home, _ := os.UserHomeDir()
			// Claude Code 2.1.358 (live, 80 and 120 columns): the
			// whole path, wrapped under its value column.
			rows = append(rows, [2]string{"Log", term.HomeRel(kit.Clean(s.LogPath), home)})
		}
	}
	if s.remote() && s.Status != "needs_auth" || s.Auth == "authenticated" {
		dot, word := env.Glyphs.RadioOff, "not authenticated"
		if s.Auth == "authenticated" {
			dot, word = env.Glyphs.RadioOn, "authenticated"
		}
		if s.remote() {
			rows = append(rows, [2]string{"Auth", dot + " " + word})
		}
	}
	if s.remote() {
		if u := kit.Clean(s.Summary); u != "" {
			rows = append(rows, [2]string{"URL", u})
		}
	} else if c := kit.Clean(s.Summary); c != "" && s.Scope != scopeDynamic {
		rows = append(rows, [2]string{"Command", c})
	}
	if s.Plugin != "" {
		rows = append(rows, [2]string{"Plugin", kit.Clean(s.Plugin)})
	} else if s.Scope == scopeDynamic {
		// A server of --mcp-config (Claude Code 2.1.358, live): no
		// Command row, and this in place of a file.
		rows = append(rows, [2]string{"Config location", "Dynamically configured"})
	} else if s.Source != "" {
		rows = append(rows, [2]string{"Config location", kit.Clean(s.Source)}) // whole, wrapped (2.1.358, live)
	}
	if s.Status == "connected" {
		var caps []string
		if n := len(s.Tools); n > 0 {
			caps = append(caps, kit.Plural(n, "tool"))
		}
		// Claude Code 2.1.341 (live): tools, resources, prompts, with
		// dim separators.
		if n := len(s.Resources); n > 0 {
			caps = append(caps, kit.Plural(n, "resource"))
		}
		if n := len(s.Prompts); n > 0 {
			caps = append(caps, kit.Plural(n, "prompt"))
		}
		if len(caps) == 0 {
			caps = []string{"none"}
		}
		rows = append(rows, [2]string{"Capabilities", strings.Join(caps, kit.Dim(env, " · "))})
	}
	head := kit.BoldColumns(env, rows, w-2, 2) // Claude Code keeps two columns free on the right
	if n := len(s.ToolsLeftOut); n > 0 && s.Status == "connected" {
		head = append(head, leftOutLines(env, s.ToolsLeftOut, w)...)
	}
	if s.AuthError != "" {
		head = append(head, "", "  "+env.Theme.Render(theme.Error, env.Glyphs.Cross+" "+kit.Clean(kit.FirstLine(s.AuthError))))
	}

	doc := kit.Doc{Title: s.Name, Subtitle: "MCP server", Head: head, HideIndexes: true}
	switch {
	case s.Unapproved() != "":
		// Not opened from the list (Claude Code 2.1.352); a server
		// whose approval changed while its view was open has no action
		// but Back.
	case s.Status == "disabled" || !s.Enabled:
		doc.Actions = append(doc.Actions, dialogs.Option{Label: "Enable", Value: "enable"})
	default:
		if s.Status == "connected" && len(s.Tools) > 0 {
			doc.Actions = append(doc.Actions, dialogs.Option{Label: "View tools", Value: "tools"})
		}
		if s.remote() {
			if s.Auth == "authenticated" {
				doc.Actions = append(doc.Actions, dialogs.Option{Label: "Re-authenticate", Value: "authenticate"},
					dialogs.Option{Label: "Clear authentication", Value: "clear_auth"})
			} else {
				doc.Actions = append(doc.Actions, dialogs.Option{Label: "Authenticate", Value: "authenticate"})
			}
		}
		if s.Status != "needs_auth" || s.Auth == "authenticated" {
			doc.Actions = append(doc.Actions, dialogs.Option{Label: "Reconnect", Value: "restart"})
		}
		doc.Actions = append(doc.Actions, dialogs.Option{Label: "Disable in this project", Value: "disable"})
		// Claude Code focuses the first action after Re-authenticate and
		// Clear authentication when they lead the list.
		if doc.Actions[0].Label == "Re-authenticate" {
			for i, a := range doc.Actions {
				if a.Value != "authenticate" && a.Value != "clear_auth" {
					doc.Default = i
					break
				}
			}
		}
	}
	doc.Actions = append(doc.Actions, kit.Back("Back"))
	return doc, true
}

// toolDoc is a tool's view: its name, the server, "Tool name" (when the
// title differs), "Full name", "Behavior", the description and the
// parameters.
func (d *Dialog) toolDoc(env dialogs.Env, w int, key string) (kit.Doc, bool) {
	server, tool, _ := strings.Cut(strings.TrimPrefix(key, toolPrefix), "\x00")
	s, ok := d.find(server)
	if !ok {
		return kit.Doc{}, false
	}
	var t Tool
	found := false
	for _, x := range s.Tools {
		if x.Name == tool {
			t, found = x, true
		}
	}
	if !found {
		return kit.Doc{}, false
	}
	th := env.Theme
	title := t.Name
	if t.Title != "" {
		title = t.Title
	}
	var rows [][2]string
	if t.Title != "" && t.Title != t.Name {
		rows = append(rows, [2]string{"Tool name", kit.Clean(t.Name)})
	}
	full := t.ToolName
	if full == "" {
		full = "mcp__" + s.Name + "__" + t.Name
	}
	rows = append(rows, [2]string{"Full name", kit.Clean(full)})
	var behavior []string
	if t.ReadOnlyHint {
		behavior = append(behavior, "read-only")
	}
	if t.DestructiveHint {
		behavior = append(behavior, th.Render(theme.Warning, env.Glyphs.Warning)+" destructive")
	}
	if t.OpenWorldHint {
		behavior = append(behavior, "open-world")
	}
	if len(behavior) > 0 {
		rows = append(rows, [2]string{"Behavior", strings.Join(behavior, " · ")})
	}
	head := kit.BoldColumns(env, rows, w-2, 2) // Claude Code keeps two columns free on the right
	if desc := strings.TrimSpace(t.Description); desc != "" {
		head = append(head, "", "  "+theme.Spec{Bold: true}.Render("Description"))
		head = append(head, kit.Para(env, desc, w, 2, theme.Text)...)
	}
	if params := schemaParams(t.InputSchema); len(params) > 0 {
		head = append(head, "", "  "+theme.Spec{Bold: true}.Render("Parameters"))
		for _, p := range params {
			l := "    " + env.Glyphs.Bullet + " " + kit.Clean(p.name)
			if p.required {
				l += " " + kit.Dim(env, "(required)")
			}
			l += ": " + kit.Dim(env, kit.Clean(p.typ))
			if p.desc != "" {
				l += kit.Dim(env, " · "+kit.Clean(kit.FirstLine(p.desc)))
			}
			head = append(head, term.Truncate(l, w))
		}
	}
	return kit.Doc{Title: title, Subtitle: s.Name, Head: head, Top: true}, true
}

type param struct {
	name, typ, desc string
	required        bool
}

// schemaParams lists the properties of a tool's input schema in their
// order in the schema.
func schemaParams(raw json.RawMessage) []param {
	if len(raw) == 0 {
		return nil
	}
	var sch struct {
		Properties json.RawMessage `json:"properties"`
		Required   []string        `json:"required"`
	}
	if json.Unmarshal(raw, &sch) != nil || len(sch.Properties) == 0 {
		return nil
	}
	req := map[string]bool{}
	for _, r := range sch.Required {
		req[r] = true
	}
	dec := json.NewDecoder(strings.NewReader(string(sch.Properties)))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil
	}
	var out []param
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			return out
		}
		name, _ := k.(string)
		var prop struct {
			Type        any    `json:"type"`
			Description string `json:"description"`
		}
		if dec.Decode(&prop) != nil {
			return out
		}
		typ := "unknown"
		switch v := prop.Type.(type) {
		case string:
			typ = v
		case []any:
			var parts []string
			for _, x := range v {
				if s, ok := x.(string); ok {
					parts = append(parts, s)
				}
			}
			typ = strings.Join(parts, ",")
		}
		out = append(out, param{name: name, typ: typ, desc: prop.Description, required: req[name]})
	}
	return out
}

func (d *Dialog) choose(key string, o dialogs.Option) tea.Cmd {
	if strings.HasPrefix(key, toolsPrefix) {
		if name, ok := strings.CutPrefix(o.Value, "tool:"); ok {
			d.Open(toolPrefix + strings.TrimPrefix(key, toolsPrefix) + "\x00" + name)
		}
		return nil
	}
	var msg tea.Msg
	switch o.Value {
	case "tools":
		d.Open(toolsPrefix + key)
		return nil
	case "restart":
		msg = Restart{Name: key}
	case "enable":
		msg = SetEnabled{Name: key, Enabled: true}
	case "disable":
		msg = SetEnabled{Name: key}
	case "authenticate":
		msg = Authenticate{Name: key}
	case "clear_auth":
		msg = ClearAuth{Name: key}
	default:
		return nil
	}
	return func() tea.Msg { return msg }
}

// ShowList returns to the server list (after enabling or disabling a
// server, as Claude Code does).
func (d *Dialog) ShowList(env dialogs.Env, name string) {
	d.Open("")
	d.Focus(env, name)
}
