// Package mcp is the /mcp dialog (requirements CMD-39, EXT-09; capture
// claude-code/02 for the approval choices): the MCP servers of the
// session grouped by scope with their source file, each with its status
// and tool count, and a detail view with the server's tools, prompts,
// resources and error and the actions restart, enable/disable and (for
// project servers) approve/deny. Data: mcp.list (docs/protocol/extensions.md).
// The dialog returns intents; the app calls mcp.restart, mcp.set_enabled
// and mcp.approve.
package mcp

import (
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
}

// Arg is one prompt argument.
type Arg struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Required    bool   `json:"required"`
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
	// Approve asks for mcp.approve (All: this and all future servers of
	// the project).
	Approve struct {
		Name          string
		Approved, All bool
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
		return text + " · /mcp auth " + kit.Clean(s.Name) + " to sign in", false
	}
	return text, true
}

func glyph(env dialogs.Env, s Server) (string, theme.Token) {
	g := env.Glyphs
	switch s.Status {
	case "connected":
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

// authWord is the detail's Auth row.
func authWord(a string) string {
	switch a {
	case "authenticated":
		return "authenticated"
	case "needs_auth":
		return "needs authentication"
	case "signing_in":
		return "signing in…"
	case "none":
		return "not authenticated"
	}
	return ""
}

func scopeLabel(scope string) string {
	switch scope {
	case "local":
		return "Local"
	case "project":
		return "Project"
	case "user":
		return "User"
	case "plugin":
		return "Plugin"
	case "":
		return "Other"
	}
	return kit.Clean(scope)
}

// Dialog is the /mcp pane.
type Dialog struct {
	*kit.Browser
	list List
}

// New builds the dialog over an mcp.list result.
func New(l List) *Dialog {
	d := &Dialog{list: l}
	d.Browser = &kit.Browser{
		PaneID: ID,
		Heading: func() string {
			return "MCP servers · " + kit.Plural(len(d.list.Servers), "server")
		},
		Rows:    d.rows,
		Notes:   d.notes,
		Detail:  d.detail,
		Choose:  d.choose,
		Watch:   kit.ExtRevKey,
		Changed: func() tea.Cmd { return func() tea.Msg { return Refresh{} } },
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

func (d *Dialog) rows(env dialogs.Env) []kit.Row {
	var out []kit.Row
	done := map[[2]string]bool{}
	group := func(scope, source string) {
		k := [2]string{scope, source}
		if done[k] {
			return
		}
		done[k] = true
		head := kit.Row{Text: scopeLabel(scope) + " MCPs"}
		if source != "" {
			head.Detail = "(" + kit.Clean(source) + ")"
		}
		out = append(out, head)
		for _, s := range d.list.Servers {
			if s.Scope != scope || s.Source != source {
				continue
			}
			g, tok := glyph(env, s)
			detail := s.StatusWord()
			switch s.Status {
			case "connected":
				detail = kit.Plural(len(s.Tools), "tool") + " · " + detail
			case "failed":
				if e := kit.FirstLine(s.Error); e != "" {
					detail += " · " + e
				}
			}
			out = append(out, kit.Row{Key: s.Name, Glyph: g, Tok: tok, Text: kit.Clean(s.Name), Detail: detail})
		}
	}
	for _, scope := range []string{"local", "project", "user", "plugin"} {
		for _, s := range d.list.Servers {
			if s.Scope == scope {
				group(s.Scope, s.Source)
			}
		}
	}
	for _, s := range d.list.Servers {
		group(s.Scope, s.Source)
	}
	return append(out, kit.ProblemsRow(env, d.list.Problems)...)
}

func (d *Dialog) notes(env dialogs.Env, w int) []string {
	empty := ""
	if len(d.list.Servers) == 0 {
		empty = "No MCP servers are configured. Add them to .mcp.json in the workspace, to mcp-local.json in your sxh directory (private to this project) or to mcp.servers in the sxh-daemon configuration."
	}
	return kit.StateNotes(env, w, d.list.State, "project servers (.mcp.json)", empty)
}

func (d *Dialog) detail(env dialogs.Env, w int, key string) (kit.Doc, bool) {
	if key == kit.ProblemsKey {
		return kit.ProblemsDoc(env, w, d.list.Problems), len(d.list.Problems) > 0
	}
	s, ok := d.find(key)
	if !ok {
		return kit.Doc{}, false
	}
	th := env.Theme
	g, tok := glyph(env, s)
	rows := [][2]string{{"Status", th.Render(tok, g+" "+s.StatusWord())}}
	scope := scopeLabel(s.Scope)
	if s.Plugin != "" {
		scope += " · plugin " + kit.Clean(s.Plugin)
	}
	rows = append(rows, [2]string{"Scope", scope})
	if s.Source != "" {
		rows = append(rows, [2]string{"Source", term.ElidePath(kit.Clean(s.Source), max(w-13, 10))})
	}
	if t := kit.Join(kit.Clean(s.Transport), kit.Clean(s.Summary)); t != "" {
		rows = append(rows, [2]string{"Transport", t})
	}
	if s.ServerName != "" {
		rows = append(rows, [2]string{"Server", strings.TrimSpace(kit.Clean(s.ServerName) + " " + kit.Clean(s.ServerVersion))})
	}
	if s.Approval != "" && s.Approval != "not_required" {
		rows = append(rows, [2]string{"Approval", kit.Clean(s.Approval)})
	}
	if !s.Enabled && s.Status != "disabled" {
		rows = append(rows, [2]string{"Enabled", "no"})
	}
	if s.Restarts > 0 || s.NextRetryAt != "" {
		r := kit.Plural(s.Restarts, "restart")
		if s.NextRetryAt != "" {
			r += " · next retry " + kit.Clean(s.NextRetryAt)
		}
		rows = append(rows, [2]string{"Retries", r})
	}
	if a := authWord(s.Auth); a != "" {
		rows = append(rows, [2]string{"Auth", a})
	}
	head := kit.Columns(env, rows, w, 2)
	if s.Error != "" && s.Status != "needs_auth" {
		head = append(head, kit.Para(env, "Error: "+s.Error, w, 2, theme.Error)...)
	}
	if s.AuthError != "" {
		head = append(head, kit.Para(env, "Sign-in failed: "+s.AuthError, w, 2, theme.Error)...)
	}
	if s.Auth == "signing_in" && s.AuthURL != "" {
		head = append(head, kit.Para(env, "Waiting for the sign-in in your browser. If it did not open, open this URL:", w, 2, theme.Subtle)...)
		head = append(head, kit.Para(env, s.AuthURL, w, 4, theme.Text)...)
		head = append(head, kit.Para(env, "If the browser cannot reach this machine, run /mcp auth "+kit.Clean(s.Name)+" <the URL it was sent to>.", w, 2, theme.Subtle)...)
	}

	doc := kit.Doc{Title: s.Name, Head: head}
	pending := s.Status == "pending_approval" || s.Approval == "pending"
	denied := s.Status == "denied" || s.Approval == "denied"
	switch {
	case pending || denied:
		head = append(head, kit.Para(env, "MCP servers may execute code or access system resources. This project server runs only after you approve it.", w, 2, theme.Subtle)...)
		doc.Head = head
		doc.Actions = []dialogs.Option{
			{Label: "Use this MCP server", Value: "approve"},
			{Label: "Use this and all future MCP servers in this project", Value: "approve_all"},
		}
		if pending {
			doc.Actions = append(doc.Actions, dialogs.Option{Label: "Continue without using this MCP server", Value: "deny"})
			doc.Default = 2
		}
	default:
		switch s.Auth {
		case "needs_auth", "none":
			if s.Auth == "needs_auth" || s.Status == "failed" {
				doc.Actions = append(doc.Actions, dialogs.Option{Label: "Authenticate", Value: "authenticate"})
			}
		case "signing_in":
			doc.Actions = append(doc.Actions, dialogs.Option{Label: "Start the sign-in again", Value: "authenticate"})
		case "authenticated":
			doc.Actions = append(doc.Actions, dialogs.Option{Label: "Re-authenticate", Value: "authenticate"},
				dialogs.Option{Label: "Clear authentication", Value: "clear_auth"})
		}
		if !s.Gated() {
			doc.Actions = append(doc.Actions, dialogs.Option{Label: "Restart (reconnect now)", Value: "restart"})
		}
		if s.Enabled {
			doc.Actions = append(doc.Actions, dialogs.Option{Label: "Disable", Value: "disable"})
		} else {
			doc.Actions = append(doc.Actions, dialogs.Option{Label: "Enable", Value: "enable"})
		}
	}
	doc.Actions = append(doc.Actions, kit.Back("Back to the server list"))

	var tail []string
	section := func(name string, n int) {
		if len(tail) > 0 {
			tail = append(tail, "")
		}
		tail = append(tail, kit.Section(env, name, n))
	}
	if len(s.Tools) > 0 {
		section("Tools", len(s.Tools))
		for _, t := range s.Tools {
			detail := kit.FirstLine(t.Description)
			if t.ReadOnlyHint {
				detail = kit.Join(detail, "read-only hint")
			}
			tail = append(tail, kit.Item(env, t.Name, detail, w))
		}
	}
	if len(s.Prompts) > 0 {
		section("Prompts", len(s.Prompts))
		for _, p := range s.Prompts {
			name := "/" + p.Command
			if p.Command == "" {
				name = p.Name
			}
			for _, a := range p.Arguments {
				if a.Required {
					name += " <" + a.Name + ">"
				} else {
					name += " [" + a.Name + "]"
				}
			}
			tail = append(tail, kit.Item(env, name, p.Description, w))
		}
	}
	if len(s.Resources) > 0 {
		section("Resources", len(s.Resources))
		for _, r := range s.Resources {
			name := r.Mention
			if name == "" {
				name = r.URI
			}
			tail = append(tail, kit.Item(env, name, kit.Join(r.Name, r.MimeType), w))
		}
	}
	if s.Instructions != "" {
		if len(tail) > 0 {
			tail = append(tail, "")
		}
		tail = append(tail, "  "+th.Render(theme.TextStrong, "Instructions"))
		tail = append(tail, kit.Para(env, s.Instructions, w, 4, theme.Text)...)
	}
	if len(tail) == 0 && s.Status != "connected" {
		tail = append(tail, "  "+kit.Dim(env, term.Truncate("Tools, prompts and resources are listed once the server is connected.", max(w-2, 4))))
	}
	doc.Tail = tail
	return doc, true
}

func (d *Dialog) choose(key string, o dialogs.Option) tea.Cmd {
	var msg tea.Msg
	switch o.Value {
	case "restart":
		msg = Restart{Name: key}
	case "enable":
		msg = SetEnabled{Name: key, Enabled: true}
	case "disable":
		msg = SetEnabled{Name: key}
	case "approve":
		msg = Approve{Name: key, Approved: true}
	case "approve_all":
		msg = Approve{Name: key, Approved: true, All: true}
	case "deny":
		msg = Approve{Name: key}
	case "authenticate":
		msg = Authenticate{Name: key}
	case "clear_auth":
		msg = ClearAuth{Name: key}
	default:
		return nil
	}
	return func() tea.Msg { return msg }
}
