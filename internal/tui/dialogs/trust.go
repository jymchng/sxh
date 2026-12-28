package dialogs

import (
	"path/filepath"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/layout"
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
// trusted ("No, continue without its permissions" at start, "Now in a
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
// it is not the root of, and that repository is not trusted. The home
// folder itself is asked about as a folder, also inside a repository
// (Claude Code 2.1.353, live: "Trust this folder?" and "This is your
// home folder, so Yes lasts for this session only.").
func (i TrustInfo) AsksRepository() bool { return i.RepoRoot != "" && !i.RepoTrusted && !i.Home }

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
}

// TrustDecisionMsg is the trust dialog's answer: Trusted false means
// "No, exit" (or Esc); Continue is "No, continue without trusting the
// repository" (or Esc there). Path is the folder to record (TrustPath).
type TrustDecisionMsg struct {
	Path     string
	Trusted  bool
	Continue bool
	// Cancelled: Esc, not an option (the launch then ends with status
	// 0, where "No, exit" ends with 1: Claude Code 2.1.358, live).
	Cancelled bool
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
	_, _, no, yes := trustWords(info)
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
		return true, intent(TrustDecisionMsg{Path: t.info.TrustPath(), Continue: t.info.Continues(), Cancelled: true})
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

// The folder trust dialog's words (Claude Code 2.1.353, live:
// docs/cc-parity/captures/cc-2.1.353/trust). It names only what is
// trusted: no lists of rules, hooks or settings files.
const (
	trustFolderQ   = "Trust this folder?"
	trustRepoQ     = "Trust this repository?"
	trustRepoHomeQ = "Trust this repository and your home folder?"
	trustOpened    = "Opened from "
	// trustFiles is the one warning, with the link after it.
	trustFiles = "Files here can run code without asking."
	// trustFilesCd is what /cd still writes before the link.
	trustFilesCd = "Files here can run code and change settings without asking."
	// trustGuide is the dim link: "Learn more: <address>" from 64
	// columns, "Learn more" below; the link's target is the section.
	trustGuide       = "Learn more"
	trustGuideShown  = "https://code.claude.com/docs/en/permissions"
	trustGuideURL    = trustGuideShown + "#project-allow-rules-and-workspace-trust"
	trustHome        = "This is your home folder, so Yes lasts for this session only."
	trustEarlier     = "An earlier Yes doesn't cover it."
	trustEarlierOwn  = trustEarlier + " Yes lets it pre-approve tools, add folders and run header commands."
	trustNo          = "No, exit"
	trustYes         = "Yes, I trust this folder"
	trustYesRepo     = "Yes, I trust this repository"
	trustYesRepoHome = "Yes, I trust this repository and my home folder"
	trustContinue    = "No, continue without trusting the repository"
	trustContinueOwn = "No, continue without its permissions"
	// trustTrusting leads the short dialog's last row.
	trustTrusting = "Trusting: "
)

// trustWords are the dialog's title, sentences and answers for info.
// Claude Code 2.1.353: "Trust this repository?" with the repository's
// root when the folder is below that root or is a linked worktree;
// "Trust this repository and your home folder?" when that repository
// holds the home folder; "Trust this folder?" otherwise, also for the
// home folder itself inside a repository (live: cwd = HOME below a
// repository's root).
func trustWords(info TrustInfo) (title string, sentences []string, no, yes Option) {
	title = trustFolderQ
	no, yes = Option{Label: trustNo, Value: "no"}, Option{Label: trustYes, Value: "yes"}
	switch {
	case info.InheritedRules():
		sentences = append(sentences, trustEarlierOwn)
		no = Option{Label: trustContinueOwn, Value: "continue"}
	case info.AsksRepository():
		title, yes.Label = trustRepoQ, trustYesRepo
		if info.RepoHoldsHome {
			title, yes.Label = trustRepoHomeQ, trustYesRepoHome
		}
		if info.OffersContinue() {
			sentences = append(sentences, trustEarlier)
			no = Option{Label: trustContinue, Value: "continue"}
		}
	case info.Home:
		sentences = append(sentences, trustHome)
	}
	return title, sentences, no, yes
}

// trustOpenedFrom is the folder sxh was opened in, shown under the
// repository's root when the dialog is about a repository that holds
// the home folder or whose folder does not hold the opened one (a
// linked worktree); "" otherwise (a subfolder of the repository).
func trustOpenedFrom(info TrustInfo) string {
	if info.InheritedRules() || !info.AsksRepository() {
		return ""
	}
	if info.RepoHoldsHome {
		return info.Path
	}
	if r, err := filepath.Rel(info.RepoRoot, info.Path); err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return ""
	}
	return info.Path
}

// TrustText is the trust question as plain paragraphs, for an interface
// without dialogs (the linear interface asks it on a line): the title,
// the folder or repository, where it was opened from, the sentences,
// and the warning with its link (Claude Code 2.1.353's screen reader
// form, live: "Permission Required: Trust this repository?", "> <root>",
// "> Opened from <cwd>", "Files here can run code without asking.",
// "Learn more: <address>").
func TrustText(info TrustInfo, home string) []string {
	title, sentences, _, _ := trustWords(info)
	out := []string{title, term.Sanitize(info.TrustPath(), term.Inline)}
	if from := trustOpenedFrom(info); from != "" {
		out = append(out, trustOpened+term.Sanitize(from, term.Inline))
	}
	out = append(out, sentences...)
	return append(out, trustFiles, trustGuide+": "+trustGuideShown)
}

// TrustLinear is the trust question as Claude Code 2.1.353's screen
// reader mode writes it (live, --ax-screen-reader): "Permission
// Required: <title>", the path rows behind "> ", the sentences, the
// warning, the link with its address, "y. <Yes>", "n. <No>"; the caller
// then asks "Enter y/n: ".
func TrustLinear(info TrustInfo, home string) []string {
	title, sentences, no, yes := trustWords(info)
	out := []string{"Permission Required: " + title, "> " + term.Sanitize(info.TrustPath(), term.Inline)}
	if from := trustOpenedFrom(info); from != "" {
		out = append(out, "> "+trustOpened+term.Sanitize(from, term.Inline))
	}
	out = append(out, sentences...)
	return append(out, trustFiles, trustGuide+": "+trustGuideShown, "y. "+yes.Label, "n. "+no.Label)
}

// SecurityGuide is the dim link of the trust prompts in a dialog w
// columns wide. Claude Code 2.1.353 (live, the folder trust dialog,
// /cd, /add-dir): "Learn more: https://code.claude.com/docs/en/permissions",
// also where the terminal draws no links; below 64 columns only "Learn
// more" (the link alone). 2.1.351 wrote "Security guide: …/security".
func SecurityGuide(env Env, w int) string {
	return Link(env, theme.Subtle, securityGuideText(w), trustGuideURL)
}

func securityGuideText(w int) string {
	if w >= 64 {
		return trustGuide + ": " + trustGuideShown
	}
	return trustGuide
}

// trustFilesGuide is the folder trust dialog's last paragraph: "Files
// here can run code without asking." and the link. Live 2.1.353: one
// row with the address from 97 columns, the address on its own row at
// 64-96, one row with "Learn more" alone at 52-63, two rows below.
func trustFilesGuide(env Env, w int) []string {
	guide := securityGuideText(w)
	link := Link(env, theme.Subtle, guide, trustGuideURL)
	if ansi.StringWidth(trustFiles)+1+ansi.StringWidth(guide) <= w-2 {
		return []string{" " + trustFiles + " " + link}
	}
	return append(trustWrap(trustFiles, w), " "+link)
}

// trustWrap wraps a sentence of the dialog at spaces within a margin of
// one column on each side (live 2.1.353 at 40, 24 and 20 columns).
func trustWrap(text string, w int) []string {
	var out []string
	for _, l := range spaceWrap(text, max(w-2, 1)) {
		out = append(out, " "+l)
	}
	return out
}

// spaceWrap wraps text at spaces only (a path keeps its hyphens
// together); a word wider than w is cut at w.
func spaceWrap(text string, w int) []string {
	var out []string
	line := ""
	for _, word := range strings.Fields(text) {
		for ansi.StringWidth(word) > w {
			if line != "" {
				out, line = append(out, line), ""
			}
			head := ansi.Truncate(word, w, "")
			out, word = append(out, head), word[len(head):]
		}
		switch {
		case line == "":
			line = word
		case ansi.StringWidth(line)+1+ansi.StringWidth(word) <= w:
			line += " " + word
		default:
			out, line = append(out, line), word
		}
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}

// FilesGuide is /cd's "Files here can run code and change settings
// without asking." and the link, wrapped at tw for a screen w wide: one
// line when both fit in tw, the link on its own line otherwise.
func FilesGuide(env Env, tw, w int) []string {
	guide := securityGuideText(w)
	link := Link(env, theme.Subtle, guide, trustGuideURL)
	if ansi.StringWidth(trustFilesCd)+1+ansi.StringWidth(guide) <= tw {
		return []string{trustFilesCd + " " + link}
	}
	return append(term.Wrap(trustFilesCd, max(tw, 1)), link)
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

// trustWhere is the dialog's path block: the bold folder or repository
// root and, under it, the dim "Opened from <cwd>". Claude Code 2.1.353
// (live, 50-95 columns): when a row does not fit in w-4 columns the
// block is drawn behind a dim "│ " bar, the path cut at w-4 columns and
// "Opened from <cwd>" wrapped at words.
func trustWhere(env Env, info TrustInfo, w int) []string {
	th := env.Theme
	path := term.Sanitize(info.TrustPath(), term.Inline)
	from := trustOpenedFrom(info)
	if from != "" {
		from = trustOpened + term.Sanitize(from, term.Inline)
	}
	bold := func(s string) string { return TitleSpec.Render(s) }
	dim := func(s string) string { return th.Render(theme.Subtle, s) }
	room := max(w-4, 1)
	if ansi.StringWidth(path) <= room && ansi.StringWidth(from) <= room {
		out := []string{" " + bold(path)}
		if from != "" {
			out = append(out, " "+dim(from))
		}
		return out
	}
	bar := " " + theme.Spec{Faint: true}.Render("│") + " "
	var out []string
	for _, l := range term.WrapHard(path, room) {
		out = append(out, bar+bold(l))
	}
	if from != "" {
		for _, l := range spaceWrap(from, room) {
			out = append(out, bar+dim(l))
		}
	}
	return out
}

// View implements Dialog.
func (t *Trust) View(env Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	title, sentences, _, _ := trustWords(t.info)
	warn := th.Spec(theme.Warning)
	warn.Bold = true
	var body, head, said []string
	for _, l := range trustWrap(title, w) {
		head = append(head, " "+warn.Render(strings.TrimPrefix(l, " ")))
	}
	for _, s := range sentences {
		said = append(said, trustWrap(s, w)...)
	}
	body = append(append(body, head...), "")
	body = append(body, trustWhere(env, t.info, w)...)
	body = append(append(body, ""), said...)
	body = append(append(body, trustFilesGuide(env, w)...), "")
	hint := "enter to confirm · esc to cancel"
	if t.sent {
		hint = "Saving…"
	}
	f := Frame{RuleTok: theme.Warning, Margin: 1, Hint: hint}
	tail := func(sel *Select) []string {
		out := append(append([]string{}, body...), sel.View(th, g, w)...)
		if t.err != "" {
			out = append(out, Indent(th.Render(theme.Error, t.err), w, 1)...)
		}
		return out
	}
	natural := f.Render(env, tail(t.sel), w, 1<<20)
	// Claude Code 2.1.353 (live at 60x13: an empty row above the rule
	// and one under the key row): the dialog is drawn whole when the
	// screen has two rows more than it needs.
	if h <= 0 || len(natural)+2 <= h {
		return natural
	}
	// On a shorter screen (live 2.1.353 at 60x12 down to 20x9,
	// captures cc-2.1.353/trust/short-*) the empty rows go, the path
	// rows are cut in the middle in place of the bar, and the options
	// shrink to the rows past eight (one at least). When that does not
	// leave three rows free, a bold "Trusting: <path>" row follows the
	// key row and the dialog shows its end, an empty row under it.
	packed := append([]string{f.rule(env, w)}, head...)
	path := term.Sanitize(t.info.TrustPath(), term.Inline)
	packed = append(packed, " "+TitleSpec.Render(trustCutRow("", path, w)))
	if from := trustOpenedFrom(t.info); from != "" {
		packed = append(packed, " "+th.Render(theme.Subtle, trustCutRow(trustOpened, term.Sanitize(from, term.Inline), w)))
	}
	packed = append(append(packed, said...), trustFilesGuide(env, w)...)
	s := *t.sel
	s.Room, s.ArrowMarks = min(max(h-8, 1), len(s.Options)), true
	packed = append(packed, s.View(th, g, w)...)
	t.sel.Offset = s.Offset
	if t.err != "" {
		packed = append(packed, Indent(th.Render(theme.Error, t.err), w, 1)...)
	}
	packed = append(packed, f.hintRows(env, w)...)
	packed = layout.Fit(packed, w, -1)
	if len(packed)+3 <= h {
		return packed
	}
	all := append(packed, layout.Fit([]string{" " + TitleSpec.Render(trustCutRow(trustTrusting, path, w))}, w, -1)...)
	if h == 1 {
		return all[len(all)-1:]
	}
	return append(all[max(len(all)-(h-1), 0):], "")
}

// trustCutRow is a path row of the short dialog: prefix and path whole
// when they fit in w-4 columns; else the path's middle is replaced by
// "… [+N chars] …" (four characters at least kept on each side) so that
// the row takes w-7 columns, and a row still wider than w-2 loses its
// own middle to "…". Live 2.1.353: "Opened from /var/tmp/… [+21 chars]
// …long-name" at 52 columns, "Opened from /var… [+31 chars] …name" at
// 40, "Opened from /var……+31 chars] …name" at 36, "Trusting: /var…
// …13 chars] …/p/r" at 34, "Trusting: /…ars] …/p/r" at 24.
func trustCutRow(prefix, path string, w int) string {
	row := prefix + path
	if ansi.StringWidth(row) <= w-4 {
		return row
	}
	rs := []rune(path)
	keep := 4
	for k := len(rs) / 2; k > 4; k-- {
		if 2*k < len(rs) && ansi.StringWidth(prefix+trustCutPath(rs, k)) <= w-7 {
			keep = k
			break
		}
	}
	if 2*keep < len(rs) {
		row = prefix + trustCutPath(rs, keep)
	}
	room := max(w-2, 1)
	if ansi.StringWidth(row) <= room {
		return row
	}
	all := []rune(row)
	if room == 1 || len(all) <= room {
		return string(all[:min(room, len(all))])
	}
	head := room / 2
	return string(all[:head]) + "…" + string(all[len(all)-(room-1-head):])
}

// trustCutPath keeps k characters at each end of a path.
func trustCutPath(rs []rune, k int) string {
	return string(rs[:k]) + "… [+" + strconv.Itoa(len(rs)-2*k) + " chars] …" + string(rs[len(rs)-k:])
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
