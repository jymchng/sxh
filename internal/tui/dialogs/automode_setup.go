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
	setupScanBody    = "Scanning your repo and recent sessions, then drafting an auto mode proposal. The review opens when it’s ready."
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

// setupFrame draws a dialog of the setup: the upper rule and the bold
// title in the permission colour, the body, a blank row and the hint.
func setupFrame(env Env, title, subtitle string, body []string, hint string, w, h int) []string {
	th := env.Theme
	rule := th.Render(theme.Suggestion, layout.Rule(w, env.Glyphs.UpperRule))
	sp := th.Spec(theme.Suggestion)
	sp.Bold = true
	head := []string{" " + sp.Render(title)}
	if subtitle != "" {
		head = append(head, " "+th.Render(theme.Subtle, subtitle))
	}
	tail := []string{"", " " + th.Render(theme.Subtle, hint)}
	room := max(h-1-len(head)-len(tail), 0)
	if len(body) > room {
		body = body[:room]
	}
	out := append([]string{rule}, head...)
	out = append(out, body...)
	out = append(out, tail...)
	return layout.Fit(out, w, -1)
}

func setupBold(env Env, s string) string {
	sp := env.Theme.Spec(theme.Text)
	sp.Bold = true
	return sp.Render(s)
}

func setupHint(g *term.GlyphSet, parts ...string) string {
	return strings.Join(parts, " "+g.Sep+" ")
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
	if d.focus == 0 {
		values[0] = "‹ " + values[0] + " ›"
		if g.ASCII {
			values[0] = "< " + SetupPostures[d.posture].Label + " >"
		}
	}
	row := func(i int, text string) string {
		if i == d.focus {
			return " " + th.Render(theme.Suggestion, g.Prompt+" "+text)
		}
		return "   " + text
	}
	body := Indent(setupConsentBody, w, 1)
	body = append(body, "")
	for i, l := range labels {
		body = append(body, row(i, l+strings.Repeat(" ", col-term.Width(l)+2)+values[i]))
	}
	body = append(body, "", row(3, "Continue"))
	mid := "Space to toggle"
	switch d.focus {
	case 0:
		mid = g.Left + "/" + g.Right + " to adjust"
	case 3:
		mid = "Enter to continue"
	}
	hint := setupHint(g, g.Up+"/"+g.Down+" to navigate", mid, "Esc to cancel")
	return setupFrame(env, SetupTitle, "", body, hint, w, h)
}

// ---- a question with options (existing entries, the offer) ----

// SetupChoice is a titled option list: the question about existing
// entries and the offer.
type SetupChoice struct {
	id, title, body string
	sel             *Select
	sent            bool
	answer          func(value string, esc bool) tea.Msg
}

// NewSetupExisting asks whether to add to the user's autoMode entries or
// to start fresh.
func NewSetupExisting() *SetupChoice {
	d := &SetupChoice{id: SetupExistingID, title: setupExistingQ}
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
	d := &SetupChoice{id: SetupOfferID, title: SetupTitle, body: setupOfferBody}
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
func (d *SetupChoice) HandleKey(Env, tea.KeyPressMsg) (bool, tea.Cmd) {
	return true, nil
}
func (d *SetupChoice) Sync(Env, state.Change) tea.Cmd { return nil }
func (d *SetupChoice) Height(env Env, w int) int      { return len(d.View(env, w, 1<<20)) }

// HandleAction implements Dialog.
func (d *SetupChoice) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if d.sent {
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
		body = append(Indent(d.body, w, 1), "")
	}
	for _, l := range d.sel.View(env.Theme, g, max1(w-1)) {
		body = append(body, " "+l)
	}
	return setupFrame(env, d.title, "", body, setupHint(g, "Enter to confirm", "Esc to cancel"), w, h)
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

// lines are the proposal's rows.
func (d *SetupReview) lines(env Env, w int) []string {
	th := env.Theme
	dim := func(s string) string { return th.Render(theme.Subtle, s) }
	var out []string
	section := func(title string, list []string, empty string, notes bool) {
		if len(out) > 0 {
			out = append(out, "")
		}
		out = append(out, " "+setupBold(env, title))
		shown := 0
		for _, e := range list {
			e = term.Sanitize(e, term.Inline)
			switch {
			case e == "$defaults":
				continue
			case strings.HasPrefix(e, "### "):
				out = append(out, dim("   "+strings.TrimPrefix(e, "### ")))
			default:
				rows := term.WrapIndent(e, w, "   "+env.Glyphs.Sep+" ", "     ")
				for i := range rows {
					if notes {
						rows[i] = dim(rows[i])
					}
				}
				out = append(out, rows...)
			}
			shown++
		}
		if shown == 0 {
			out = append(out, dim("  "+empty))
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
	body := []string{""}
	if len(lines) > room {
		d.scroll = min(max(d.scroll, 0), len(lines)-(room-2))
		end := min(d.scroll+room-2, len(lines))
		more := func(n int, arrow string) string {
			if n <= 0 {
				return ""
			}
			return th.Render(theme.Subtle, " "+arrow+" "+itoa(n)+" more "+pluralWord(n, "line", "lines"))
		}
		body = append(body, more(d.scroll, g.Up))
		body = append(body, lines[d.scroll:end]...)
		body = append(body, more(len(lines)-end, g.Down))
	} else {
		d.scroll = 0
		body = append(body, lines...)
	}
	body = append(body, opts...)
	return setupFrame(env, setupReviewTitle, "", body, setupHint(g, "Enter to confirm", "Esc to cancel"), w, h)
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
	if d.picking {
		first := 0
		if at := min(d.cursor, len(d.rules)-1); at >= setupPickVisible {
			first = at - setupPickVisible + 1
		}
		end := min(first+setupPickVisible, len(d.rules))
		body := []string{""}
		for i := first; i < end; i++ {
			box := "[ ]"
			if d.picked[i] {
				box = "[" + g.Check + "]"
			}
			lead := "  "
			switch {
			case i == d.cursor:
				lead = th.Render(theme.Suggestion, g.Prompt) + " "
			case i == first && first > 0:
				lead = dim(g.Up) + " "
			case i == end-1 && end < len(d.rules):
				lead = dim(g.Down) + " "
			}
			text := box + " " + term.Truncate(term.Sanitize(d.rules[i], term.Inline), max(w-8, 8))
			if i == d.cursor {
				text = th.Render(theme.Suggestion, text)
			}
			body = append(body, " "+lead+text)
		}
		button := "   Remove selected"
		if d.cursor == len(d.rules) {
			button = " " + th.Render(theme.Suggestion, g.Prompt+" Remove selected")
		}
		body = append(body, "", button)
		mid := "Space to toggle"
		if d.cursor == len(d.rules) {
			mid = "Enter to confirm"
		}
		return setupFrame(env, setupPickTitle, setupPickSub, body, setupHint(g, g.Up+"/"+g.Down+" to navigate", mid, "Esc to skip"), w, h)
	}
	body := []string{""}
	for _, l := range Indent(setupFlagBody, w, 1) {
		body = append(body, dim(l))
	}
	body = append(body, "")
	for _, r := range d.rules {
		body = append(body, term.WrapIndent(term.Sanitize(r, term.Inline), w, " "+g.Sep+" ", "   ")...)
	}
	body = append(body, "")
	for _, l := range Indent(setupFlagNote, w, 1) {
		body = append(body, dim(l))
	}
	body = append(body, "")
	for _, l := range d.sel.View(th, g, max1(w-1)) {
		body = append(body, " "+l)
	}
	return setupFrame(env, setupFlagTitle, "", body, setupHint(g, "Enter to confirm", "Esc to skip"), w, h)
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
		"  " + th.Render(theme.TextStrong, SetupScanTitle),
		"  " + th.Render(theme.Subtle, itoa(secs)+"s"),
		"",
		"  " + th.Render(theme.Subtle, "Status:") + "  running",
		"",
	}
	body = append(body, Indent(setupScanBody, w, 2)...)
	f := Frame{RuleTok: theme.Rule, Margin: 2, Hint: setupHint(g, g.Left+" to go back", "x to stop", "Enter/Space to close", "Esc to close")}
	return f.Render(env, body, w, h)
}
