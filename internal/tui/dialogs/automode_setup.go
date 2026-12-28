package dialogs

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/layout"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The dialogs of /auto-mode-setup, as Claude Code 2.1.339 draws them
// (docs/cc-parity/commands-audit.md, /auto-mode-setup): the consent
// form, the question about existing entries, the proposal review, the
// review of permissions.allow rules that skip checks, the offer after
// repeated blocks, and the detail of the running scan.

// Dialog ids.
const (
	SetupConsentID  = "auto-mode-setup"
	SetupExistingID = "auto-mode-setup-existing"
	SetupReviewID   = "auto-mode-setup-review"
	SetupFlaggedID  = "auto-mode-setup-flagged"
	SetupOfferID    = "auto-mode-setup-offer"
	SetupScanID     = "auto-mode-setup-scan"
)

// The dialogs' sentences (Claude Code 2.1.339, with sxh's names).
const (
	SetupTitle       = "Teach auto mode about your environment?"
	setupConsentBody = "sxh reads this project, your recent sxh sessions, and optionally your shell history and other repositories. The model analyzes this data and customizes auto mode to make better decisions."
	setupPostureRow  = "How you use sxh here"
	setupExistingQ   = "You already have auto-mode entries — add to them, or start fresh?"
	setupReviewTitle = "Review proposed auto-mode setup"
	setupFlagTitle   = "Review rules that skip checks"
	setupFlagBody    = "These permissions.allow entries in your user settings are broad enough that auto mode either ignores them at runtime, or auto-approves destructive commands with no check. Removing one means matching commands prompt again outside auto mode too."
	setupFlagNote    = "Removed entries can be restored by re-adding them verbatim. Your setup is saved either way."
	setupPickTitle   = "Pick which to remove"
	setupPickSub     = "your setup is saved either way"
	setupOfferBody   = "Auto mode works better when it knows your environment. Takes about a minute."
	SetupScanTitle   = "Auto mode setup scan"
	// SetupScanRow is the scan's row in the background tasks list, and
	// SetupPillText its footer pill and the list's subtitle when it runs
	// alone.
	SetupScanRow  = "scanning for auto-mode setup"
	SetupPillText = "auto-mode scan"
	setupScanBody = "Scanning your repo and recent sessions, then drafting an auto mode proposal. The review opens when it’s ready."
)

// SetupPostures are the answers of "How you use sxh here".
var SetupPostures = []struct{ Value, Label string }{
	{"enterprise", "Work"}, {"open-source", "Open source"}, {"personal", "Hobby"}, {"mixed", "Mixed"},
}

// SetupConsentMsg is the consent form's outcome.
type SetupConsentMsg struct {
	Cancelled    bool
	Posture      string
	ShellHistory bool
	HomeRepos    bool
}

// SetupExistingMsg answers the question about existing entries: Mode is
// "append", "replace" or "" (cancel).
type SetupExistingMsg struct{ Mode string }

// SetupReviewMsg is the review's outcome. Declined: "Discard and exit"
// was chosen (false with Accept false: Esc).
type SetupReviewMsg struct{ Accept, Declined bool }

// SetupFlaggedMsg lists the rules to remove from permissions.allow
// (none: leave them, or Esc).
type SetupFlaggedMsg struct{ Remove []string }

// SetupOfferMsg answers the offer: "yes", "later" or "never".
type SetupOfferMsg struct{ Choice string }

// SetupScanStopMsg stops the running scan.
type SetupScanStopMsg struct{}

// setupLook is how a dialog of the setup draws its frame (Claude Code
// 2.1.339): the consent form and the question about existing entries sit
// under an upper rule (▔), the review and the flagged rules under a
// line (─), both in the permission colour; the question's title is not
// coloured.
type setupLook struct {
	upper      bool // ▔ instead of ─
	plainTitle bool // bold without the permission colour
}

// setupFrame draws a dialog of the setup: the rule, the bold title (and
// a dim subtitle), a blank row, the body, a blank row and the hint, two
// cells in from the left edge.
func setupFrame(env Env, look setupLook, title, subtitle string, body []string, hint []string, w, h int) []string {
	th := env.Theme
	glyph := env.Glyphs.Rule
	if look.upper {
		glyph = env.Glyphs.UpperRule
	}
	rule := th.Render(theme.Suggestion, layout.Rule(w, glyph))
	sp := th.Spec(theme.Suggestion)
	if look.plainTitle {
		sp = th.Spec(theme.Text)
	}
	sp.Bold = true
	head := []string{"  " + sp.Render(term.Sanitize(title, term.Inline))}
	if subtitle != "" {
		head = append(head, "  "+th.Render(theme.Subtle, subtitle))
	}
	head = append(head, "")
	tail := []string{""}
	for _, l := range setupHintRows(env.Glyphs, hint, w) {
		tail = append(tail, th.Render(theme.Subtle, l))
	}
	room := max(h-1-len(head)-len(tail), 0)
	if len(body) > room {
		body = body[:room]
	}
	out := append([]string{rule}, head...)
	out = append(out, body...)
	out = append(out, tail...)
	return layout.Fit(out, w, -1)
}

// setupText wraps a paragraph of a dialog two cells in, leaving two
// cells on the right.
func setupText(text string, w int) []string {
	return Indent(text, max(w-2, 8), 2)
}

func setupBold(env Env, s string) string {
	sp := env.Theme.Spec(theme.Text)
	sp.Bold = true
	return sp.Render(s)
}

// setupHintRows lays out the hint: its parts joined with " · "; when the
// line does not fit, the "↑/↓ to navigate" part goes first, then it
// wraps (Claude Code 2.1.339 at 50 columns).
func setupHintRows(g *term.GlyphSet, parts []string, w int) []string {
	line := strings.Join(parts, " "+g.Sep+" ")
	if term.Width(line)+4 > w && len(parts) > 1 && strings.HasSuffix(parts[0], " to navigate") {
		line = strings.Join(parts[1:], " "+g.Sep+" ")
	}
	return setupText(line, w)
}

// selectOnly ignores the digit keys of a Select without numbers.
func digitKey(key string) bool { return len(key) == 1 && key[0] >= '0' && key[0] <= '9' }

// ---- consent ----

// SetupConsent is the form that starts the setup.
type SetupConsent struct {
	focus   int // 0 posture, 1 shell history, 2 other repos, 3 Continue
	posture int
	shell   bool
	repos   bool
	sent    bool
}

// NewSetupConsent builds the form: "Mixed", shell history on, other
// repos off, the focus on the shell history row.
func NewSetupConsent() *SetupConsent {
	return &SetupConsent{focus: 1, posture: len(SetupPostures) - 1, shell: true}
}

func (d *SetupConsent) ID() string                 { return SetupConsentID }
func (d *SetupConsent) Placement() Placement       { return Pane }
func (d *SetupConsent) Modal() bool                { return true }
func (d *SetupConsent) Contexts() []keymap.Context { return []keymap.Context{keymap.Select} }
func (d *SetupConsent) Sync(Env, state.Change) tea.Cmd {
	return nil
}
func (d *SetupConsent) Height(env Env, w int) int { return len(d.View(env, w, 1<<20)) }

func (d *SetupConsent) done(m SetupConsentMsg) tea.Cmd {
	d.sent = true
	return tea.Batch(Close(SetupConsentID, ""), intent(m))
}

func (d *SetupConsent) press() tea.Cmd {
	switch d.focus {
	case 1:
		d.shell = !d.shell
	case 2:
		d.repos = !d.repos
	case 3:
		return d.done(SetupConsentMsg{Posture: SetupPostures[d.posture].Value, ShellHistory: d.shell, HomeRepos: d.repos})
	}
	return nil
}

// HandleAction implements Dialog.
func (d *SetupConsent) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if d.sent {
		return true, nil
	}
	switch a {
	case keymap.SelectPrev:
		if key != "k" {
			d.focus = max(d.focus-1, 0)
		}
	case keymap.SelectNext:
		if key != "j" {
			d.focus = min(d.focus+1, 3)
		}
	case keymap.SelectAccept:
		return true, d.press()
	case keymap.SelectCancel:
		return true, d.done(SetupConsentMsg{Cancelled: true})
	}
	return true, nil
}

// HandleKey implements Dialog: Space and the arrows of the posture row.
func (d *SetupConsent) HandleKey(env Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if d.sent {
		return true, nil
	}
	n := len(SetupPostures)
	switch msg.Keystroke() {
	case "space":
		return true, d.press()
	case "left":
		if d.focus == 0 {
			d.posture = (d.posture + n - 1) % n
		}
	case "right":
		if d.focus == 0 {
			d.posture = (d.posture + 1) % n
		}
	}
	return true, nil
}

// View implements Dialog.
func (d *SetupConsent) View(env Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	labels := []string{setupPostureRow, "Also scan shell history", "Also scan your other repos"}
	col := 0
	for _, l := range labels {
		col = max(col, term.Width(l))
	}
	onOff := func(v bool) string {
		if v {
			return "on"
		}
		return "off"
	}
	values := []string{SetupPostures[d.posture].Label, onOff(d.shell), onOff(d.repos)}
	sug := func(s string) string { return th.Render(theme.Suggestion, s) }
	// The focused row: ❯, the label and the value in the permission
	// colour; the posture's value between dim ‹ › arrows.
	row := func(i int, label, value string) string {
		pad := ""
		if value != "" {
			pad = strings.Repeat(" ", col-term.Width(label)+2)
		}
		if i != d.focus {
			return "    " + label + pad + value
		}
		switch {
		case i == 0 && g.ASCII:
			value = th.Render(theme.Subtle, "< ") + sug(value) + th.Render(theme.Subtle, " >")
		case i == 0:
			value = th.Render(theme.Subtle, "‹ ") + sug(value) + th.Render(theme.Subtle, " ›")
		case value != "":
			value = sug(value)
		}
		return "  " + sug(g.Prompt) + " " + sug(label) + pad + value
	}
	body := setupText(setupConsentBody, w)
	body = append(body, "")
	for i, l := range labels {
		body = append(body, row(i, l, values[i]))
	}
	body = append(body, "", row(3, "Continue", ""))
	mid := "space to toggle"
	switch d.focus {
	case 0:
		mid = g.Left + "/" + g.Right + " to adjust"
	case 3:
		mid = "enter to continue"
	}
	return setupFrame(env, setupLook{upper: true}, SetupTitle, "", body, []string{g.Up + "/" + g.Down + " to navigate", mid, "esc to cancel"}, w, h)
}

// ---- a question with options (existing entries, the offer) ----

// SetupChoice is a titled option list: the question about existing
// entries and the offer.
type SetupChoice struct {
	id, title, body string
	// esc is the hint's Esc part ("esc to cancel" when empty).
	esc    string
	look   setupLook
	sel    *Select
	sent   bool
	answer func(value string, esc bool) tea.Msg
	// typeThrough: a typed character closes the question unanswered and
	// goes to the prompt (the auto mode default question, automode_default.go).
	typeThrough bool
	// waiting: Space was pressed on a typeThrough question; the hint
	// says it is not answered yet.
	waiting bool
	spaces  int
}

// NewSetupExisting asks whether to add to the user's autoMode entries or
// to start fresh.
func NewSetupExisting() *SetupChoice {
	d := &SetupChoice{id: SetupExistingID, title: setupExistingQ, look: setupLook{upper: true, plainTitle: true}}
	d.sel = NewSelect([]Option{
		{Label: "Add to them (keeps your existing entries)", Value: "append"},
		{Label: "Start fresh (replaces the environment section)", Value: "replace"},
		{Label: "Cancel", Value: ""},
	})
	d.answer = func(v string, _ bool) tea.Msg { return SetupExistingMsg{Mode: v} }
	return d
}

// NewSetupOffer offers the setup after auto mode blocked several calls.
func NewSetupOffer() *SetupChoice {
	d := &SetupChoice{id: SetupOfferID, title: SetupTitle, body: setupOfferBody, look: setupLook{upper: true}}
	d.sel = NewSelect([]Option{
		{Label: "Yes", Value: "yes"},
		{Label: "Not now", Value: "later"},
		{Label: "Don't show again", Value: "never"},
	})
	d.answer = func(v string, esc bool) tea.Msg {
		if esc {
			v = "later"
		}
		return SetupOfferMsg{Choice: v}
	}
	return d
}

func (d *SetupChoice) ID() string                 { return d.id }
func (d *SetupChoice) Placement() Placement       { return Pane }
func (d *SetupChoice) Modal() bool                { return true }
func (d *SetupChoice) Contexts() []keymap.Context { return []keymap.Context{keymap.Select} }
func (d *SetupChoice) HandleKey(_ Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	text := msg.Text
	if text == "" && msg.Keystroke() == "space" {
		text = " "
	}
	if cmd, ok := d.typed(text, msg); ok {
		return true, cmd
	}
	return true, nil
}

// typed handles a character typed at a typeThrough question as Claude
// Code 2.1.358 does (live): a letter, a digit or a sign closes it with no
// answer recorded and is typed into the prompt ("/" opens the command
// menu); Space keeps it and changes the hint, and is typed into the
// prompt with the character that closes the question ("❯  jx").
func (d *SetupChoice) typed(text string, msg tea.KeyPressMsg) (tea.Cmd, bool) {
	if !d.typeThrough || d.sent {
		return nil, false
	}
	if text == " " || text == "space" {
		d.waiting = true
		d.spaces++ // typed into the prompt once the question closes
		return nil, true
	}
	r := []rune(text)
	if len(r) != 1 || r[0] < 0x20 || r[0] == 0x7f {
		return nil, false
	}
	d.sent = true
	if msg.Text == "" {
		msg = tea.KeyPressMsg{Code: r[0], Text: text}
	}
	cmds := []tea.Cmd{Close(d.id, "")}
	for i := 0; i < d.spaces; i++ {
		cmds = append(cmds, func() tea.Msg { return tea.KeyPressMsg{Code: ' ', Text: " "} })
	}
	return tea.Sequence(append(cmds, func() tea.Msg { return msg })...), true
}
func (d *SetupChoice) Sync(Env, state.Change) tea.Cmd { return nil }
func (d *SetupChoice) Height(env Env, w int) int      { return len(d.View(env, w, 1<<20)) }

// HandleAction implements Dialog.
func (d *SetupChoice) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if cmd, ok := d.typed(key, tea.KeyPressMsg{}); ok {
		return true, cmd
	}
	if d.sent || (d.sel.HideIndexes && digitKey(key)) {
		return true, nil
	}
	switch d.sel.Action(a, key) {
	case SelectCancel:
		d.sent = true
		return true, tea.Batch(Close(d.id, ""), intent(d.answer("", true)))
	case SelectChosen:
		o, _ := d.sel.Current()
		d.sent = true
		return true, tea.Batch(Close(d.id, ""), intent(d.answer(o.Value, false)))
	}
	return true, nil
}

// View implements Dialog.
func (d *SetupChoice) View(env Env, w, h int) []string {
	g := env.Glyphs
	var body []string
	if d.body != "" {
		body = append(setupText(d.body, w), "")
	}
	for _, l := range d.sel.View(env.Theme, g, max1(w-1)) {
		body = append(body, " "+l)
	}
	esc := d.esc
	if esc == "" {
		esc = "esc to cancel"
	}
	hints := []string{"enter to confirm", esc}
	if d.waiting {
		hints = []string{"Not answered yet", "↑/↓ to choose", esc}
	}
	return setupFrame(env, d.look, d.title, "", body, hints, w, h)
}

// ---- review ----

// SetupProposal is the proposal the review shows.
type SetupProposal struct {
	Environment, Allow, SoftDeny, HardDeny, Notes []string
}

// SetupReview shows a proposal and asks whether to save it.
type SetupReview struct {
	p      SetupProposal
	sel    *Select
	scroll int
	sent   bool
}

// NewSetupReview builds the review of a proposal.
func NewSetupReview(p SetupProposal) *SetupReview {
	d := &SetupReview{p: p}
	d.sel = NewSelect([]Option{
		{Label: "Looks good — save it", Value: "accept"},
		{Label: "Discard and exit", Value: "decline"},
	})
	d.sel.HideIndexes = true
	return d
}

func (d *SetupReview) ID() string                 { return SetupReviewID }
func (d *SetupReview) Placement() Placement       { return Pane }
func (d *SetupReview) Modal() bool                { return true }
func (d *SetupReview) Contexts() []keymap.Context { return []keymap.Context{keymap.Select} }
func (d *SetupReview) Sync(Env, state.Change) tea.Cmd {
	return nil
}
func (d *SetupReview) Height(env Env, w int) int { return len(d.View(env, w, 1<<20)) }

// HandleKey implements Dialog: the page keys scroll the proposal.
func (d *SetupReview) HandleKey(env Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	switch msg.Keystroke() {
	case "pgup", "ctrl+u":
		d.scroll = max(d.scroll-5, 0)
	case "pgdown", "ctrl+d":
		d.scroll += 5
	}
	return true, nil
}

// HandleAction implements Dialog.
func (d *SetupReview) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if d.sent || digitKey(key) {
		return true, nil
	}
	switch d.sel.Action(a, key) {
	case SelectCancel:
		d.sent = true
		return true, tea.Batch(Close(SetupReviewID, ""), intent(SetupReviewMsg{}))
	case SelectChosen:
		o, _ := d.sel.Current()
		d.sent = true
		return true, tea.Batch(Close(SetupReviewID, ""), intent(SetupReviewMsg{Accept: o.Value == "accept", Declined: o.Value != "accept"}))
	}
	return true, nil
}

// lines are the proposal's rows: a bold heading per section and its
// entries as "  · entry" paragraphs that wrap back to the margin, as
// Claude Code 2.1.339 draws them.
func (d *SetupReview) lines(env Env, w int) []string {
	th := env.Theme
	dim := func(s string) string { return th.Render(theme.Subtle, s) }
	var out []string
	section := func(title string, list []string, empty string, notes bool) {
		if len(out) > 0 {
			out = append(out, "")
		}
		out = append(out, "  "+setupBold(env, title))
		shown := 0
		for _, e := range list {
			e = term.Sanitize(e, term.Inline)
			if e == "$defaults" {
				continue
			}
			for _, r := range setupText("  "+env.Glyphs.Sep+" "+e, w) {
				if notes {
					r = "  " + dim(strings.TrimPrefix(r, "  "))
				}
				out = append(out, r)
			}
			shown++
		}
		if shown == 0 {
			out = append(out, "  "+dim(" "+empty))
		}
	}
	section("Environment", d.p.Environment, "none", false)
	section("Allow carve-outs", d.p.Allow, "none suggested — defaults look like they cover your usage", false)
	section("Extra soft blocks", d.p.SoftDeny, "none suggested", false)
	section("Extra hard blocks", d.p.HardDeny, "none suggested", false)
	if len(d.p.Notes) > 0 {
		section("Notes", d.p.Notes, "none", true)
	}
	return out
}

// View implements Dialog.
func (d *SetupReview) View(env Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	lines := d.lines(env, w)
	opts := []string{""}
	for _, l := range d.sel.View(th, g, max1(w-1)) {
		opts = append(opts, " "+l)
	}
	// rule, title, blank, hint blank and hint: 5 rows of chrome.
	room := max(h-5-len(opts), 3)
	var body []string
	if len(lines) > room {
		d.scroll = min(max(d.scroll, 0), len(lines)-(room-2))
		end := min(d.scroll+room-2, len(lines))
		more := func(n int, arrow string) string {
			if n <= 0 {
				return ""
			}
			return th.Render(theme.Subtle, "  "+arrow+" "+itoa(n)+" more "+pluralWord(n, "line", "lines"))
		}
		body = append(body, more(d.scroll, g.Up))
		body = append(body, lines[d.scroll:end]...)
		body = append(body, more(len(lines)-end, g.Down))
	} else {
		d.scroll = 0
		body = append(body, lines...)
	}
	body = append(body, opts...)
	return setupFrame(env, setupLook{}, setupReviewTitle, "", body, []string{"enter to confirm", "esc to cancel"}, w, h)
}

func pluralWord(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// ---- flagged permissions.allow rules ----

// SetupFlagged asks which flagged permissions.allow rules to remove.
type SetupFlagged struct {
	rules   []string
	sel     *Select
	picking bool
	picked  []bool
	cursor  int // rules, then the "Remove selected" button
	sent    bool
}

// setupPickVisible is the number of rules the pick list shows at once.
const setupPickVisible = 5

// NewSetupFlagged builds the dialog for the rules a saved proposal
// offered to remove.
func NewSetupFlagged(rules []string) *SetupFlagged {
	d := &SetupFlagged{rules: rules, picked: make([]bool, len(rules))}
	d.sel = NewSelect([]Option{
		{Label: "Remove them all", Value: "all"},
		{Label: "Pick which to remove", Value: "pick"},
		{Label: "Leave them", Value: "leave"},
	})
	d.sel.HideIndexes = true
	return d
}

func (d *SetupFlagged) ID() string                 { return SetupFlaggedID }
func (d *SetupFlagged) Placement() Placement       { return Pane }
func (d *SetupFlagged) Modal() bool                { return true }
func (d *SetupFlagged) Contexts() []keymap.Context { return []keymap.Context{keymap.Select} }
func (d *SetupFlagged) Sync(Env, state.Change) tea.Cmd {
	return nil
}
func (d *SetupFlagged) Height(env Env, w int) int { return len(d.View(env, w, 1<<20)) }

func (d *SetupFlagged) done(remove []string) tea.Cmd {
	d.sent = true
	return tea.Batch(Close(SetupFlaggedID, ""), intent(SetupFlaggedMsg{Remove: remove}))
}

func (d *SetupFlagged) selected() []string {
	var out []string
	for i, r := range d.rules {
		if d.picked[i] {
			out = append(out, r)
		}
	}
	return out
}

// HandleKey implements Dialog: Space marks a rule.
func (d *SetupFlagged) HandleKey(env Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if d.sent || !d.picking || msg.Keystroke() != "space" {
		return true, nil
	}
	if d.cursor < len(d.rules) {
		d.picked[d.cursor] = !d.picked[d.cursor]
		return true, nil
	}
	return true, d.done(d.selected())
}

// HandleAction implements Dialog.
func (d *SetupFlagged) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if d.sent || digitKey(key) {
		return true, nil
	}
	if d.picking {
		switch a {
		case keymap.SelectPrev:
			d.cursor = max(d.cursor-1, 0)
		case keymap.SelectNext:
			d.cursor = min(d.cursor+1, len(d.rules))
		case keymap.SelectAccept:
			if d.cursor < len(d.rules) {
				d.picked[d.cursor] = !d.picked[d.cursor]
				return true, nil
			}
			return true, d.done(d.selected())
		case keymap.SelectCancel:
			return true, d.done(nil)
		}
		return true, nil
	}
	switch d.sel.Action(a, key) {
	case SelectCancel:
		return true, d.done(nil)
	case SelectChosen:
		switch o, _ := d.sel.Current(); o.Value {
		case "all":
			return true, d.done(append([]string(nil), d.rules...))
		case "pick":
			d.picking, d.cursor = true, 0
		default:
			return true, d.done(nil)
		}
	}
	return true, nil
}

// View implements Dialog.
func (d *SetupFlagged) View(env Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	dim := func(s string) string { return th.Render(theme.Subtle, s) }
	sug := func(s string) string { return th.Render(theme.Suggestion, s) }
	if d.picking {
		first := 0
		if at := min(d.cursor, len(d.rules)-1); at >= setupPickVisible {
			first = at - setupPickVisible + 1
		}
		end := min(first+setupPickVisible, len(d.rules))
		var body []string
		for i := first; i < end; i++ {
			box := "[ ]"
			if d.picked[i] {
				box = th.Render(theme.Success, "["+g.Check+"]")
			}
			lead := "  "
			switch {
			case i == d.cursor:
				lead = sug(g.Prompt) + " "
			case i == first && first > 0:
				lead = dim(g.Up) + " "
			case i == end-1 && end < len(d.rules):
				lead = dim(g.Down) + " "
			}
			text := term.Truncate(term.Sanitize(d.rules[i], term.Inline), max(w-10, 8))
			if i == d.cursor {
				text = sug(text)
			}
			body = append(body, "  "+lead+box+" "+text)
		}
		// The button follows the rules without a blank row, in bold.
		bold := th.Spec(theme.Text)
		mid := "space to toggle"
		if d.cursor == len(d.rules) {
			bold = th.Spec(theme.Suggestion)
			mid = "enter to confirm"
			body = append(body, "  "+sug(g.Prompt)+"    "+bold.Merge(theme.Spec{Bold: true}).Render("Remove selected"))
		} else {
			body = append(body, "       "+bold.Merge(theme.Spec{Bold: true}).Render("Remove selected"))
		}
		return setupFrame(env, setupLook{}, setupPickTitle, setupPickSub, body, []string{g.Up + "/" + g.Down + " to navigate", mid, "esc to skip"}, w, h)
	}
	var body []string
	for _, l := range setupText(setupFlagBody, w) {
		body = append(body, "  "+dim(strings.TrimPrefix(l, "  ")))
	}
	body = append(body, "")
	for _, r := range d.rules {
		body = append(body, setupText(" "+g.Sep+" "+term.Sanitize(r, term.Inline), w)...)
	}
	body = append(body, "")
	for _, l := range setupText(setupFlagNote, w) {
		body = append(body, "  "+dim(strings.TrimPrefix(l, "  ")))
	}
	body = append(body, "")
	for _, l := range d.sel.View(th, g, max1(w-1)) {
		body = append(body, " "+l)
	}
	return setupFrame(env, setupLook{}, setupFlagTitle, "", body, []string{"enter to confirm", "esc to skip"}, w, h)
}

// ---- the running scan ----

// SetupScan is the detail of the running scan (the background tasks
// list opens it).
type SetupScan struct {
	Started time.Time
	// FromList: opened from the tasks list (← goes back to it).
	FromList bool
}

// SetupScanBackMsg reopens the tasks list.
type SetupScanBackMsg struct{}

func (d *SetupScan) ID() string           { return SetupScanID }
func (d *SetupScan) Placement() Placement { return Pane }
func (d *SetupScan) Modal() bool          { return true }
func (d *SetupScan) Contexts() []keymap.Context {
	return []keymap.Context{keymap.Tasks, keymap.Select}
}
func (d *SetupScan) HandleKey(Env, tea.KeyPressMsg) (bool, tea.Cmd) { return true, nil }
func (d *SetupScan) Sync(Env, state.Change) tea.Cmd                 { return nil }
func (d *SetupScan) Height(env Env, w int) int                      { return len(d.View(env, w, 1<<20)) }

// HandleAction implements Dialog.
func (d *SetupScan) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	switch a {
	case TaskStop:
		return true, tea.Batch(Close(SetupScanID, ""), intent(SetupScanStopMsg{}))
	case TaskBack:
		return true, tea.Batch(Close(SetupScanID, ""), intent(SetupScanBackMsg{}))
	case TaskClose, keymap.SelectAccept, keymap.SelectCancel:
		return true, Close(SetupScanID, "")
	}
	return true, nil
}

// View implements Dialog.
func (d *SetupScan) View(env Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	secs := int(env.Now.Sub(d.Started) / time.Second)
	if d.Started.IsZero() || secs < 0 {
		secs = 0
	}
	body := []string{
		th.Render(theme.Text, layout.Rule(w, g.UpperRule)),
		"  " + setupBold(env, SetupScanTitle),
		"  " + th.Render(theme.Subtle, itoa(secs)+"s"),
		"",
		"  " + setupBold(env, "Status:") + "  running",
		"",
	}
	for _, l := range setupText(setupScanBody, w) {
		body = append(body, "  "+th.Render(theme.Subtle, strings.TrimPrefix(l, "  ")))
	}
	tail := []string{""}
	for _, l := range setupHintRows(g, []string{g.Left + " to go back", "x to stop", "enter/space to close", "esc to close"}, w) {
		tail = append(tail, th.Render(theme.Subtle, l))
	}
	if room := max(h-len(tail), 1); len(body) > room {
		body = body[:room]
	}
	return layout.Fit(append(body, tail...), w, -1)
}
