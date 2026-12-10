package dialogs

import (
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// TrustLoad is one project configuration file trusting would load
// (workspace.trust.get "loads").
type TrustLoad struct {
	Kind   string `json:"kind"`
	Path   string `json:"path"`
	Detail string `json:"detail,omitempty"`
}

// TrustInfo is the workspace.trust.get result the dialog shows.
type TrustInfo struct {
	Path     string `json:"path"`
	Trusted  bool   `json:"trusted"`
	Decided  bool   `json:"decided"`
	Required bool   `json:"required"`
	// Home: the home folder (or a folder containing it). Yes then lasts
	// for this run of sxh only and nothing is recorded, as Claude Code.
	Home  bool        `json:"home"`
	Loads []TrustLoad `json:"loads"`
	// RepoRoot and Disclosures: feature trust_disclosures (the directory
	// trust prompt of /cd and /add-dir).
	RepoRoot    string            `json:"repo_root"`
	Disclosures *TrustDisclosures `json:"disclosures"`
}

// TrustGrants are allow rules or directories a project's settings grant.
type TrustGrants struct {
	Count   int      `json:"count"`
	Items   []string `json:"items"`
	Sources []string `json:"sources"`
}

// TrustDisclosures is workspace.trust.get's disclosures.
type TrustDisclosures struct {
	AllowRules            TrustGrants `json:"allow_rules"`
	AdditionalDirectories TrustGrants `json:"additional_directories"`
	HookSources           []string    `json:"hook_sources"`
	HelperSources         []string    `json:"command_helper_sources"`
	SettingsFiles         []string    `json:"settings_files"`
	Unreadable            bool        `json:"unreadable"`
}

// TrustDecisionMsg is the trust dialog's answer: Trusted false means
// "No, exit" (or Esc).
type TrustDecisionMsg struct {
	Path    string
	Trusted bool
}

// Trust is the workspace trust dialog (capture tui/02 and cc/01,
// LAUNCH-05, LAUNCH-06), shown before a session loads project
// configuration. The record is daemon-owned (workspace.trust.set).
type Trust struct {
	info TrustInfo
	home string
	sel  *Select
	sent bool
	err  string
}

// NewTrust builds the dialog. As in Claude Code (2.1.337) "No, exit" is
// the first option and has the focus, and the options carry no numbers
// (LAUNCH-05).
func NewTrust(info TrustInfo, home string) *Trust {
	t := &Trust{info: info, home: home}
	t.sel = NewSelect([]Option{
		{Label: "No, exit", Value: "no"},
		{Label: "Yes, I trust this folder", Value: "yes"},
	})
	t.sel.HideIndexes = true
	return t
}

// Info returns what the dialog asks about.
func (t *Trust) Info() TrustInfo { return t.info }

// SetError shows a failed workspace.trust.set and re-enables input.
func (t *Trust) SetError(err string) { t.err, t.sent = err, false }

func (t *Trust) ID() string           { return "trust" }
func (t *Trust) Placement() Placement { return Pane }
func (t *Trust) Modal() bool          { return true }
func (t *Trust) Contexts() []keymap.Context {
	return []keymap.Context{keymap.Confirm, keymap.Select}
}

// HandleAction implements Dialog.
func (t *Trust) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if t.sent {
		return true, nil
	}
	if len(key) == 1 && key[0] >= '0' && key[0] <= '9' {
		return true, nil // no numbers are shown: a digit must not trust a folder
	}
	switch t.sel.Action(a, key) {
	case SelectMoved:
		return true, nil
	case SelectCancel:
		t.sent = true
		return true, intent(TrustDecisionMsg{Path: t.info.Path, Trusted: false})
	case SelectChosen:
		o, _ := t.sel.Current()
		t.sent = true
		return true, intent(TrustDecisionMsg{Path: t.info.Path, Trusted: o.Value == "yes"})
	}
	return a == keymap.ConfirmAmend, nil
}

func (t *Trust) HandleKey(Env, tea.KeyPressMsg) (bool, tea.Cmd) { return false, nil }
func (t *Trust) Sync(Env, state.Change) tea.Cmd                 { return nil }
func (t *Trust) Height(env Env, w int) int                      { return len(t.View(env, w, 1<<20)) }

// trustWarnings turns the daemon's listing into Claude Code's warning
// lines (cc/01), adapted to sxh's project configuration sources.
func trustWarnings(loads []TrustLoad, root, home string) (warn []string, loaded []string) {
	rel := func(p string) string {
		if r, err := filepath.Rel(root, p); err == nil && !strings.HasPrefix(r, "..") {
			return r
		}
		return term.HomeRel(p, home)
	}
	seen := map[string]bool{}
	for _, l := range loads {
		p := term.Sanitize(rel(l.Path), term.Inline)
		d := term.Sanitize(l.Detail, term.Inline)
		with := p
		if d != "" {
			with += " (" + d + ")"
		}
		switch l.Kind {
		case "permissions":
			warn = append(warn, "This folder pre-approves tool permissions in "+with)
		case "hooks":
			warn = append(warn, "This folder configures hooks that can run commands without asking, declared in "+with)
		case "mcp":
			warn = append(warn, "This folder declares MCP servers in "+with+"; each needs its own approval")
		}
		if !seen[p] {
			seen[p] = true
			loaded = append(loaded, p)
		}
	}
	return warn, loaded
}

// The dialog's sentences (Claude Code 2.1.337, with sxh's name).
const (
	trustHeading = "Accessing workspace:"
	trustCheck   = "Quick safety check: Is this a project you created or one you trust? (Like your own code, a well-known open source project, or work from your team). If not, take a moment to review what's in this folder first."
	trustAble    = "sxh'll be able to read, edit, and execute files here."
	// trustGuide is the dim link under it (Claude Code 2.1.339: "Security
	// guide", an OSC 8 link; "Security guide: <url>" where links are not
	// drawn).
	trustGuide    = "Security guide"
	trustGuideURL = "https://code.claude.com/docs/en/security"
	// trustHome follows trustAble in the home folder (live 2026-12-07,
	// HOME = the folder).
	trustHome = " This is your home folder, so Yes lasts for this session only."
)

// TrustText is the trust question as plain paragraphs, for an interface
// without dialogs (the linear interface asks it on a line): the heading,
// the path, the safety check, what sxh can do, the warnings and what
// trusting loads.
func TrustText(info TrustInfo, home string) []string {
	able := trustAble
	if info.Home {
		able += trustHome
	}
	out := []string{trustHeading, term.Sanitize(info.Path, term.Inline), trustCheck, able}
	warn, loaded := trustWarnings(info.Loads, info.Path, home)
	out = append(out, warn...)
	if len(loaded) > 0 {
		out = append(out, "Trusting this folder loads "+strings.Join(loaded, ", ")+".")
	}
	return append(out, trustGuide+": "+trustGuideURL)
}

// Link renders text as an OSC 8 hyperlink to url in tok's colour, or as
// the plain text when the terminal draws no links.
func Link(env Env, tok theme.Token, text, url string) string {
	t := env.Theme.Render(tok, text)
	if !env.Hyperlinks {
		return t
	}
	return ansi.SetHyperlink(url) + t + ansi.ResetHyperlink()
}

// View implements Dialog.
func (t *Trust) View(env Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	path := term.Sanitize(t.info.Path, term.Inline)
	var body []string
	body = append(body, " "+th.Render(theme.TextStrong, trustHeading), "")
	body = append(body, Indent(path, w, 1)...)
	body = append(body, "")
	body = append(body, Indent(trustCheck, w, 1)...)
	body = append(body, "")
	able := trustAble
	if t.info.Home {
		able += trustHome
	}
	body = append(body, Indent(able, w, 1)...)
	warn, loaded := trustWarnings(t.info.Loads, t.info.Path, t.home)
	if len(warn) > 0 || len(loaded) > 0 {
		body = append(body, "")
	}
	for _, wl := range warn {
		for i, l := range term.WrapIndent(wl, w, " "+g.Warning+" ", "   ") {
			if i == 0 {
				l = th.Render(theme.Warning, l)
			}
			body = append(body, l)
		}
	}
	if len(loaded) > 0 {
		if len(warn) > 0 {
			body = append(body, "")
		}
		body = append(body, Indent("Trusting this folder loads "+strings.Join(loaded, ", ")+".", w, 1)...)
	}
	body = append(body, "", " "+Link(env, theme.Subtle, trustGuide, trustGuideURL), "")
	body = append(body, t.sel.View(th, g, w)...)
	if t.err != "" {
		body = append(body, Indent(th.Render(theme.Error, t.err), w, 1)...)
	}
	hint := "Enter to confirm · Esc to cancel"
	if t.sent {
		hint = "Saving…"
	}
	f := Frame{RuleTok: theme.Suggestion, Margin: 1, Hint: hint}
	if h > 0 {
		// Keep the options visible: drop the explanation from the middle.
		if room := h - f.Height(0); len(body) > room {
			opts := t.sel.View(th, g, w)
			keep := max(room-len(opts)-1, 1)
			body = append(append(body[:keep:keep], ""), opts...)
		}
	}
	return f.Render(env, body, w, h)
}

// MCPDecisionIntent answers a project MCP server approval (mcp.approve).
// Server "*" means this and all future servers of the project.
type MCPDecisionIntent struct {
	Server   string
	Approved bool
	All      bool
}

// MCPApproval is the project MCP server approval pane (capture cc/02,
// LAUNCH-08). "Continue without using this MCP server" has the focus.
type MCPApproval struct {
	req   state.MCPRequest
	sel   *Select
	sent  bool
	inert bool
	role  string
}

// MCPApprovalID is the dialog id for a server.
func MCPApprovalID(name string) string { return "mcp-approval:" + name }

// NewMCPApproval builds the pane; canApprove false shows it inert.
func NewMCPApproval(req state.MCPRequest, canApprove bool, role string) *MCPApproval {
	d := &MCPApproval{req: req, inert: !canApprove, role: role}
	d.sel = NewSelect([]Option{
		{Label: "Use this MCP server", Value: "one"},
		{Label: "Use this and all future MCP servers in this project", Value: "all"},
		{Label: "Continue without using this MCP server", Value: "no"},
	})
	d.sel.Cursor = 2
	d.sel.Inert = !canApprove
	return d
}

// Failed re-enables input after a failed mcp.approve.
func (d *MCPApproval) Failed() { d.sent = false }

func (d *MCPApproval) ID() string           { return MCPApprovalID(d.req.Name) }
func (d *MCPApproval) Placement() Placement { return Pane }
func (d *MCPApproval) Modal() bool          { return true }
func (d *MCPApproval) Contexts() []keymap.Context {
	return []keymap.Context{keymap.Confirm, keymap.Select}
}

// HandleAction implements Dialog.
func (d *MCPApproval) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if d.sent {
		return true, nil
	}
	switch d.sel.Action(a, key) {
	case SelectMoved:
		return true, nil
	case SelectCancel:
		if d.inert {
			return true, Close(d.ID(), "")
		}
		d.sent = true
		return true, intent(MCPDecisionIntent{Server: d.req.Name})
	case SelectChosen:
		o, _ := d.sel.Current()
		d.sent = true
		return true, intent(MCPDecisionIntent{Server: d.req.Name, Approved: o.Value != "no", All: o.Value == "all"})
	}
	return a == keymap.ConfirmAmend, nil
}

func (d *MCPApproval) HandleKey(Env, tea.KeyPressMsg) (bool, tea.Cmd) { return false, nil }

// Sync closes the pane when the server is no longer waiting.
func (d *MCPApproval) Sync(env Env, ch state.Change) tea.Cmd {
	if env.Session == nil {
		return nil
	}
	for _, r := range state.PendingMCP(env.Session) {
		if r.Name == d.req.Name {
			return nil
		}
	}
	return Close(d.ID(), "")
}

func (d *MCPApproval) Height(env Env, w int) int { return len(d.View(env, w, 1<<20)) }

// View implements Dialog.
func (d *MCPApproval) View(env Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	body := []string{"  " + th.Render(theme.TextStrong, "New MCP server found in this project: "+term.Sanitize(d.req.Name, term.Inline)), ""}
	if def := d.req.Summary; def != "" {
		body = append(body, term.WrapIndent(th.Render(theme.Subtle, term.Sanitize(def, term.Subject)), w, "  ", "  ")...)
		body = append(body, "")
	}
	body = append(body, term.WrapIndent("MCP servers may execute code or access system resources. All tool calls require approval.", w, "  ", "  ")...)
	body = append(body, "")
	for _, l := range d.sel.View(th, g, w) {
		body = append(body, " "+l)
	}
	hint := "Enter to confirm · Esc to reject"
	switch {
	case d.inert:
		hint = "Waiting for an approver · you are attached as " + nonEmptyStr(d.role, "observer")
	case d.sent:
		hint = "Saving…"
	}
	f := Frame{RuleTok: theme.Suggestion, Margin: 2, Hint: hint}
	return f.Render(env, body, w, h)
}
