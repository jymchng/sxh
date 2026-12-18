package dialogs

import (
	"fmt"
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
	// Repository trust (feature repository_trust): the repository's
	// root is trusted, holds the home folder; the folders above the
	// path that hold skills or commands.
	RepoTrusted   bool     `json:"repo_trusted"`
	RepoHoldsHome bool     `json:"repo_holds_home"`
	RepoHigherUp  []string `json:"repo_higher_up"`
	// Inherited: the folder is trusted through the decision of a folder
	// above it.
	Inherited bool `json:"inherited"`
}

// InheritedRules reports Claude Code 2.1.341's question for a folder
// trusted only through a folder above it whose own settings pre-approve
// tools or add directories: those apply only once the folder itself is
// trusted ("No, continue without these permissions" at start, "Now in a
// new directory:" after /cd).
func (i TrustInfo) InheritedRules() bool {
	d := i.Disclosures
	return i.Trusted && i.Inherited && d != nil && (d.AllowRules.Count > 0 || d.AdditionalDirectories.Count > 0)
}

// Continues reports that the dialog's No goes on with the folder (the
// repository or the folder's own rules stay untrusted).
func (i TrustInfo) Continues() bool { return i.OffersContinue() || i.InheritedRules() }

// AsksRepository reports that the dialog is about the folder's
// repository (Claude Code 2.1.341): the folder is part of a repository
// it is not the root of, and that repository is not trusted.
func (i TrustInfo) AsksRepository() bool { return i.RepoRoot != "" && !i.RepoTrusted }

// OffersContinue reports Claude Code 2.1.341's question for a trusted
// folder of a repository that is not trusted, with skills or commands
// higher up: "No, continue without trusting the repository" goes on
// with those restricted.
func (i TrustInfo) OffersContinue() bool {
	return i.Trusted && i.AsksRepository() && len(i.RepoHigherUp) > 0
}

// TrustPath is the folder a Yes records: the repository's root when the
// dialog asks about the repository, else the folder.
func (i TrustInfo) TrustPath() string {
	if i.InheritedRules() {
		return i.Path
	}
	if i.AsksRepository() {
		return i.RepoRoot
	}
	return i.Path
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
	EnvSources            []string    `json:"env_sources"`
	SettingsFiles         []string    `json:"settings_files"`
	Unreadable            bool        `json:"unreadable"`
	// Adds: what else the folder brings once trusted ("skills",
	// "agents", "plugins", "mcp_servers", "memory"; feature trust_adds).
	Adds []string `json:"adds"`
}

// trustAddsPhrases are Claude Code 2.1.351's words for disclosures.adds
// ("⚠ This folder adds skills or plugins, adds agents, configures
// plugins, pre-approves MCP servers, and changes where memory is saved";
// live, captures/cc-2.1.351/screens/trust-adds-*).
var trustAddsPhrases = map[string]string{
	"skills":      "adds skills or plugins",
	"agents":      "adds agents",
	"plugins":     "configures plugins",
	"mcp_servers": "pre-approves MCP servers",
	"memory":      "changes where memory is saved",
}

// TrustDecisionMsg is the trust dialog's answer: Trusted false means
// "No, exit" (or Esc); Continue is "No, continue without trusting the
// repository" (or Esc there). Path is the folder to record (TrustPath).
type TrustDecisionMsg struct {
	Path     string
	Trusted  bool
	Continue bool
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
	no, yes := Option{Label: "No, exit", Value: "no"}, Option{Label: "Yes, I trust this folder", Value: "yes"}
	if info.AsksRepository() {
		yes.Label = trustYesRepo
	}
	if info.OffersContinue() {
		no = Option{Label: trustContinue, Value: "continue"}
	}
	if info.InheritedRules() {
		// Claude Code 2.1.341 (live, cc-start-subperms).
		no, yes = Option{Label: "No, continue without these permissions", Value: "continue"}, Option{Label: "Yes, I trust this folder", Value: "yes"}
	}
	t.sel = NewSelect([]Option{no, yes})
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
		return true, intent(TrustDecisionMsg{Path: t.info.TrustPath(), Continue: t.info.Continues()})
	case SelectChosen:
		o, _ := t.sel.Current()
		t.sent = true
		return true, intent(TrustDecisionMsg{Path: t.info.TrustPath(), Trusted: o.Value == "yes", Continue: o.Value == "continue"})
	}
	return a == keymap.ConfirmAmend, nil
}

func (t *Trust) HandleKey(Env, tea.KeyPressMsg) (bool, tea.Cmd) { return false, nil }
func (t *Trust) Sync(Env, state.Change) tea.Cmd                 { return nil }
func (t *Trust) Height(env Env, w int) int                      { return len(t.View(env, w, 1<<20)) }

// trustLine is one line of the dialog's warning block.
type trustLine struct {
	text string
	kind int // trustWarn (⚠, bold warning), trustItems (indented), trustNote (dim)
	// grant: the folder's own permission grants (kept when the folder
	// is trusted through one above it).
	grant bool
}

const (
	trustWarn = iota
	trustItems
	trustNote
)

// trustBlock is Claude Code 2.1.341's warning block and "loads" line
// (live, captures/cc-2.1.341/slash-mz/cc-trust-*): the tool permissions and
// directories the project's settings pre-approve, each with its items
// and then "These will apply without asking…"; the hooks (a status line
// command counts); then "Trusting this folder loads <settings files,
// "(runs commands)" after those with hooks or helper commands, "(sets
// environment variables)" after those with env, both joined by "and">
// and .mcp.json here or above (MCP servers)." Instruction files, skills and
// commands are not named. Without disclosures (an older daemon), the
// listing's hooks and permissions stand in.
func trustBlock(info TrustInfo, home string) (block []trustLine, loads string) {
	rel := func(p string) string {
		if r, err := filepath.Rel(info.Path, p); err == nil && !strings.HasPrefix(r, "..") {
			return r
		}
		return term.HomeRel(p, home)
	}
	clean := func(xs []string) []string {
		out := make([]string, 0, len(xs))
		for _, x := range xs {
			out = append(out, term.Sanitize(x, term.Inline))
		}
		return out
	}
	var files []string
	runs, envs := map[string]bool{}, map[string]bool{}
	addFile := func(f string) {
		for _, x := range files {
			if x == f {
				return
			}
		}
		files = append(files, f)
	}
	if d := info.Disclosures; d != nil {
		for _, f := range clean(d.SettingsFiles) {
			addFile(f)
		}
		grant := func(g TrustGrants, one, many, what, where string) {
			if g.Count == 0 {
				return
			}
			noun := one
			if g.Count != 1 {
				noun = many
			}
			block = append(block,
				trustLine{fmt.Sprintf("This folder %s %d %s %s %s:", what, g.Count, noun, where, joinList(clean(g.Sources))), trustWarn, true},
				trustLine{joinList(clean(g.Items)), trustItems, true})
			for _, f := range clean(g.Sources) {
				addFile(f)
			}
		}
		grant(d.AllowRules, "tool permission", "tool permissions", "pre-approves", "in")
		grant(d.AdditionalDirectories, "directory", "directories", "adds", "to the workspace in")
		if d.AllowRules.Count > 0 || d.AdditionalDirectories.Count > 0 {
			block = append(block, trustLine{"These will apply without asking. Only proceed if you trust this configuration.", trustNote, true})
		}
		if len(d.HookSources) > 0 {
			block = append(block, trustLine{text: "This folder configures hooks that can run commands without asking, declared in " + joinList(clean(d.HookSources)), kind: trustWarn})
		}
		var adds []string
		for _, k := range d.Adds {
			if p, ok := trustAddsPhrases[k]; ok {
				adds = append(adds, p)
			}
		}
		if len(adds) > 0 {
			block = append(block, trustLine{text: "This folder " + joinList(adds), kind: trustWarn})
		}
		for _, f := range append(clean(d.HookSources), clean(d.HelperSources)...) {
			runs[f] = true
			addFile(f)
		}
		for _, f := range clean(d.EnvSources) {
			envs[f] = true
			addFile(f)
		}
	} else {
		for _, l := range info.Loads {
			p := term.Sanitize(rel(l.Path), term.Inline)
			switch l.Kind {
			case "permissions":
				block = append(block, trustLine{"This folder pre-approves tool permissions in " + p + ":", trustWarn, true})
				addFile(p)
			case "hooks":
				block = append(block, trustLine{text: "This folder configures hooks that can run commands without asking, declared in " + p, kind: trustWarn})
				runs[p] = true
				addFile(p)
			case "settings":
				addFile(p)
			}
		}
	}
	var parts []string
	for _, f := range files {
		switch {
		case runs[f] && envs[f]:
			f += " (runs commands and sets environment variables)"
		case runs[f]:
			f += " (runs commands)"
		case envs[f]:
			f += " (sets environment variables)"
		}
		parts = append(parts, f)
	}
	for _, l := range info.Loads {
		if l.Kind != "mcp" {
			continue
		}
		p := term.Sanitize(rel(l.Path), term.Inline)
		if p == ".mcp.json" {
			parts = append(parts, ".mcp.json here or above (MCP servers)")
		} else {
			parts = append(parts, p+" (MCP servers)")
		}
	}
	if len(parts) > 0 {
		loads = "Trusting this folder loads " + joinList(parts) + "."
	}
	if info.InheritedRules() {
		// Trusted through a folder above: only the folder's own grants
		// wait for the answer; no loads line (cc-start-subperms).
		var grants []trustLine
		for _, l := range block {
			if l.grant {
				grants = append(grants, l)
			}
		}
		return grants, ""
	}
	return block, loads
}

// joinList is "a", "a and b", "a, b, and c" (Claude Code's list format).
func joinList(xs []string) string {
	switch len(xs) {
	case 0:
		return ""
	case 1:
		return xs[0]
	case 2:
		return xs[0] + " and " + xs[1]
	}
	return strings.Join(xs[:len(xs)-1], ", ") + ", and " + xs[len(xs)-1]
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
	// trustFiles leads the guide's line (Claude Code 2.1.347 and later,
	// live 2.1.351: captures/cc-2.1.351/behav/trust-dialog.txt).
	trustFiles = "Files here can run code and change settings without asking."
	// trustHome follows trustAble in the home folder (live 2026-12-07,
	// HOME = the folder).
	trustHome = " This is your home folder, so Yes lasts for this session only."

	// The repository's paragraph and answers (Claude Code 2.1.341,
	// captures docs/cc-parity/captures/cc-2.1.341/trust).
	trustRepoAt       = "This folder is part of the repository at:"
	trustRepoYes      = "Saying yes trusts that whole repository, including anything added there later, and its settings can run commands."
	trustRepoHomeYes  = "This repository holds your home folder. Saying yes trusts every folder in it, including anything added later, but not other repositories. This repository's settings can run commands."
	trustYesRepo      = "Yes, I trust this folder and its repository"
	trustContinue     = "No, continue without trusting the repository"
	trustCheckRepo    = "Quick safety check: Is this a project you created or one you trust? (Like your own code, a well-known open source project, or work from your team). If not, take a moment to review what's in this repository first."
	trustHigherUpNote = " Skills and commands higher up in this repository can't run shell commands, pre-approve tools, or set hooks until you trust the repository."
)

// trustParagraphs are the safety check and what sxh can do, for info.
func trustParagraphs(info TrustInfo) (check, able string) {
	check, able = trustCheck, trustAble
	if info.Home {
		able += trustHome
	}
	if info.OffersContinue() {
		check, able = trustCheckRepo, able+trustHigherUpNote
	}
	return check, able
}

// trustRepoParagraph is the repository's paragraph after the guide.
func trustRepoParagraph(info TrustInfo) []string {
	if !info.AsksRepository() {
		return nil
	}
	yes := trustRepoYes
	if info.RepoHoldsHome {
		yes = trustRepoHomeYes
	}
	return []string{trustRepoAt, term.Sanitize(info.RepoRoot, term.Inline), yes}
}

// TrustText is the trust question as plain paragraphs, for an interface
// without dialogs (the linear interface asks it on a line): the heading,
// the path, the safety check, what sxh can do, the warnings and what
// trusting loads.
func TrustText(info TrustInfo, home string) []string {
	check, able := trustParagraphs(info)
	out := []string{trustHeading, term.Sanitize(info.Path, term.Inline), check, able}
	block, loads := trustBlock(info, home)
	for _, l := range block {
		if l.kind == trustItems {
			out = append(out, "  "+l.text)
			continue
		}
		out = append(out, l.text)
	}
	if loads != "" {
		out = append(out, loads)
	}
	out = append(out, trustFiles+" "+trustGuide+": "+trustGuideURL)
	return append(out, trustRepoParagraph(info)...)
}

// SecurityGuide is the dim security guide link of the trust prompts in
// a dialog w columns wide. Claude Code 2.1.348 and later (live 2.1.351,
// captures/cc-2.1.351/tui/trust-*) write the address after the words,
// "Security guide: https://…", also where the terminal draws no links;
// below 64 columns only "Security guide" (the link alone).
func SecurityGuide(env Env, w int) string {
	return Link(env, theme.Subtle, securityGuideText(w), trustGuideURL)
}

func securityGuideText(w int) string {
	long := trustGuide + ": " + trustGuideURL
	if w >= ansi.StringWidth(long)+8 {
		return long
	}
	return trustGuide
}

// trustFilesGuide is the folder trust dialog's last paragraph: "Files
// here can run code and change settings without asking." and the guide
// (live 2.1.351 at 58-120 columns).
func trustFilesGuide(env Env, w int) []string {
	var out []string
	for _, l := range FilesGuide(env, w-2, w) {
		out = append(out, " "+l)
	}
	return out
}

// FilesGuide is "Files here can run code and change settings without
// asking." and the security guide link, wrapped at tw for a screen w
// wide: one line when both fit in tw, the guide on its own line
// otherwise (Claude Code 2.1.351, the folder trust dialog and /cd).
func FilesGuide(env Env, tw, w int) []string {
	guide := securityGuideText(w)
	link := Link(env, theme.Subtle, guide, trustGuideURL)
	if ansi.StringWidth(trustFiles)+1+ansi.StringWidth(guide) <= tw {
		return []string{trustFiles + " " + link}
	}
	return append(term.Wrap(trustFiles, max(tw, 1)), link)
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
	bold := func(tok theme.Token, text string) string {
		sp := th.Spec(tok)
		sp.Bold = true
		return sp.Render(text)
	}
	var body []string
	body = append(body, " "+bold(theme.Warning, trustHeading), "")
	for _, l := range Indent(path, w, 1) {
		body = append(body, " "+bold(theme.Text, strings.TrimPrefix(l, " ")))
	}
	body = append(body, "")
	check, able := trustParagraphs(t.info)
	body = append(body, Indent(check, w, 1)...)
	body = append(body, "")
	body = append(body, Indent(able, w, 1)...)
	// Claude Code 2.1.341 (live): a blank line, the warning block, a
	// blank line, the "loads" line, and the guide right under it.
	block, loads := trustBlock(t.info, t.home)
	body = append(body, "")
	warnSp := th.Spec(theme.Warning)
	warnSp.Bold = true
	for _, bl := range block {
		switch bl.kind {
		case trustWarn:
			// "⚠ " and the text wrap together at the margin, all bold.
			for _, l := range Indent(g.Warning+" "+bl.text, w, 1) {
				body = append(body, " "+warnSp.Render(strings.TrimPrefix(l, " ")))
			}
		case trustItems:
			body = append(body, term.WrapIndent(bl.text, w, "   ", "   ")...)
		default:
			for _, l := range Indent(bl.text, w, 1) {
				body = append(body, " "+th.Render(theme.Subtle, strings.TrimPrefix(l, " ")))
			}
		}
	}
	if len(block) > 0 {
		body = append(body, "")
	}
	if loads != "" {
		body = append(body, Indent(loads, w, 1)...)
	}
	body = append(append(body, trustFilesGuide(env, w)...), "")
	if rp := trustRepoParagraph(t.info); rp != nil {
		body = append(body, Indent(rp[0], w, 1)...)
		for _, l := range Indent(rp[1], w, 1) {
			body = append(body, " "+bold(theme.Text, strings.TrimPrefix(l, " ")))
		}
		body = append(body, Indent(rp[2], w, 1)...)
		body = append(body, "")
	}
	hint := "enter to confirm · esc to cancel"
	if t.sent {
		hint = "Saving…"
	}
	f := Frame{RuleTok: theme.Suggestion, Margin: 1, Hint: hint}
	tail := func(sel *Select) []string {
		out := append(append([]string{}, body...), sel.View(th, g, w)...)
		if t.err != "" {
			out = append(out, Indent(th.Render(theme.Error, t.err), w, 1)...)
		}
		return out
	}
	natural := f.Render(env, tail(t.sel), w, 1<<20)
	if h <= 0 || len(natural) <= h {
		return natural
	}
	// Claude Code 2.1.341 (live, 60x12, 60x9, 40x8, 24x6; captures
	// cc-2.1.341/small): on a short screen the options shrink to the
	// rows past eight (one at least) and the dialog shows its end, an
	// empty row under the key row.
	// The empty rows between its blocks go too, the one above the
	// options staying ("Accessing workspace:" / the path / "Quick
	// safety check…").
	var packed []string
	for _, l := range body {
		if strings.TrimSpace(term.StripANSI(l)) != "" {
			packed = append(packed, l)
		}
	}
	body = append(packed, "")
	s := *t.sel
	s.Room, s.ArrowMarks = min(max(h-8, 1), len(s.Options)), true
	all := f.Render(env, tail(&s), w, 1<<20)
	t.sel.Offset = s.Offset
	if h == 1 {
		return all[len(all)-1:]
	}
	return append(all[max(len(all)-(h-1), 0):], "")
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
	d.sel.HideIndexes = true // Claude Code 2.1.341: no numbers, digits do nothing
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
	if len(key) == 1 && key[0] >= '0' && key[0] <= '9' {
		return true, nil // no numbers are shown: a digit must not approve a server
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
	// Claude Code 2.1.341 (live, captures/cc-2.1.341/slash-mz/cc-trust-mcp-yes):
	// the rule and the title in bold warning colour, no command line, and
	// "Learn more in the MCP documentation." with the last two words a link.
	warn := th.Spec(theme.Warning)
	warn.Bold = true
	body := []string{"  " + warn.Render("New MCP server found in this project: "+term.Sanitize(d.req.Name, term.Inline)), ""}
	const mcpDocs = "https://code.claude.com/docs/en/mcp"
	for _, l := range term.WrapIndent("MCP servers may execute code or access system resources. All tool calls require approval. Learn more in the MCP documentation.", w, "  ", "  ") {
		if env.Hyperlinks {
			l = linkWords(l, mcpDocs, "MCP documentation", "MCP", "documentation")
		}
		body = append(body, l)
	}
	body = append(body, "")
	for _, l := range d.sel.View(th, g, w) {
		body = append(body, " "+l)
	}
	hint := "enter to confirm · esc to reject"
	switch {
	case d.inert:
		hint = "Waiting for an approver · you are attached as " + nonEmptyStr(d.role, "observer")
	case d.sent:
		hint = "Saving…"
	}
	f := Frame{RuleTok: theme.Warning, Margin: 2, Hint: hint}
	return f.Render(env, body, w, h)
}

// linkWords turns the end of a wrapped line into a link: whole, or the
// part of it that landed on this line (first at the line's end, last at
// its start).
func linkWords(l, url, whole, first, last string) string {
	link := func(t string) string { return ansi.SetHyperlink(url) + t + ansi.ResetHyperlink() }
	if i := strings.LastIndex(l, whole); i >= 0 {
		return l[:i] + link(whole) + l[i+len(whole):]
	}
	if strings.HasSuffix(strings.TrimRight(l, " "), " "+first) {
		i := strings.LastIndex(l, first)
		return l[:i] + link(first) + l[i+len(first):]
	}
	if t := strings.TrimLeft(l, " "); strings.HasPrefix(t, last) {
		i := len(l) - len(t)
		return l[:i] + link(last) + l[i+len(last):]
	}
	return l
}
