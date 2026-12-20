// Package btw is the /btw side-question pane (CMD-26, CMD-81; capture
// cc/17, docs/cc-parity/research/btw.md, docs/cc-parity/knowledge/14-tui.md
// "The /btw pane"): as in Claude Code 2.1.341 a modal pane that replaces
// the composer and the footer under a `▔` rule, with the earlier side
// questions of this session, the question and the answer from
// session.side_query in a scroll box. The answer is not part of the
// conversation. Every key goes to the pane; keys it has no use for are
// dropped.
package btw

import (
	"math"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/layout"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ID is the dialog id.
const ID = "btw"

// Claude Code's sizes (research note §1, §3).
const (
	// ScrollStep is the rows one ↑/↓ scrolls.
	ScrollStep = 3
	// MaxListed is how many earlier questions the panel lists.
	MaxListed = 5
	// MinBox is the smallest answer box.
	MinBox = 5
	// reservedRows is the rows the answer box leaves the rest of the
	// screen: rows − 14 − the history lines (2.1.341, live).
	reservedRows = 14
	// KeepRows is the rows the pane leaves the transcript, at any
	// height (2.1.341 keeps 4 at 12 rows).
	KeepRows = 4
	// WaitingNote is the row shown while a request waits under the pane.
	WaitingNote = "A request is waiting for your answer. It shows once this panel closes."
	// CopiedFor is how long the footer says "Copied to clipboard".
	CopiedFor = 2 * time.Second
)

// Key context and actions.
const (
	Context         keymap.Context = "btw"
	ActCopy         keymap.Action  = "btw:copy"
	ActFork         keymap.Action  = "btw:fork"
	ActClose        keymap.Action  = "btw:close"
	ActScrollUp     keymap.Action  = "btw:scrollUp"
	ActScrollDown   keymap.Action  = "btw:scrollDown"
	ActPageUp       keymap.Action  = "btw:pageUp"
	ActPageDown     keymap.Action  = "btw:pageDown"
	ActTop          keymap.Action  = "btw:top"
	ActBottom       keymap.Action  = "btw:bottom"
	ActOlder        keymap.Action  = "btw:older"
	ActNewer        keymap.Action  = "btw:newer"
	ActCycleOlder   keymap.Action  = "btw:cycleOlder"
	ActCycleNewer   keymap.Action  = "btw:cycleNewer"
	ActClearHistory keymap.Action  = "btw:clearHistory"
)

func init() {
	keymap.RegisterContext(Context, keymap.Global)
	for _, b := range []struct {
		a    keymap.Action
		keys []string
		desc string
	}{
		{ActCopy, []string{"c"}, "Copy the side answer"},
		{ActFork, []string{"f"}, "Fork the session with the side question"},
		{ActClose, []string{"esc", "enter", "space"}, "Close the side question"},
		{ActScrollUp, []string{"up", "ctrl+p"}, "Scroll the side answer up"},
		{ActScrollDown, []string{"down", "ctrl+n"}, "Scroll the side answer down"},
		{ActPageUp, []string{"pgup"}, "Scroll the side answer up a page"},
		{ActPageDown, []string{"pgdown"}, "Scroll the side answer down a page"},
		{ActTop, []string{"home"}, "Go to the top of the side answer"},
		{ActBottom, []string{"end"}, "Go to the bottom of the side answer"},
		{ActOlder, []string{"[", "shift+left"}, "Show the older side question"},
		{ActNewer, []string{"]", "shift+right"}, "Show the newer side question"},
		{ActCycleOlder, []string{"tab"}, "Cycle to the older side question"},
		{ActCycleNewer, []string{"shift+tab"}, "Cycle to the newer side question"},
		{ActClearHistory, []string{"x"}, "Clear the earlier side questions"},
	} {
		if b.a != ActClose {
			keymap.RegisterAction(keymap.ActionInfo{Name: b.a, Description: b.desc})
		}
		for _, k := range b.keys {
			keymap.RegisterBinding(keymap.Binding{Context: Context, Keys: k, Action: b.a})
		}
	}
}

// Exchange is one answered side question.
type Exchange struct {
	Question string
	Answer   string
}

// Markdown renders an answer as the transcript renders an assistant
// message's text: lines of at most w cells, without indent.
type Markdown func(text string, w int) []string

// Intents for the app.
type (
	// Copy asks the app to copy the answer.
	Copy struct{ Text string }
	// Fork asks the app to fork the session with the question and its
	// answer as context (Claude Code's forked subagent, forkOrigin
	// "btw"); the app closes the panel when the fork is done.
	Fork struct {
		Question, Answer string
		// MidTurn: the question was asked while a turn ran.
		MidTurn bool
	}
	// Closed reports that the panel closed (cancel a running query);
	// AbortFork: it closed while a fork ran (Esc or Ctrl+C abort the
	// fork, as in Claude Code).
	Closed struct {
		QueryID   string
		AbortFork bool
	}
	// ClearHistory asks the app to drop these earlier exchanges from the
	// session's history.
	ClearHistory struct{ Exchanges []Exchange }
	// Agents reports ← in the pane while LeftAgents is set: the app runs
	// its ← gesture into the agents view (Claude Code 2.1.337: the pane
	// closes and the agents view opens).
	Agents struct{}
)

// Seg is a piece of the agents hint in its colour.
type Seg struct {
	Text string
	Tok  theme.Token
}

// Panel is the side-question overlay.
type Panel struct {
	QueryID  string
	Question string
	Answer   string
	Done     bool
	Err      string
	Model    string
	CanFork  bool
	// Synthetic: the answer is not the model's (Claude Code's "(API
	// error: …)" of a failed request and "(Side questions can't run
	// tools. …)" of a tool call): it can be copied but not forked.
	Synthetic bool
	// Markdown renders the answer (set by the app: the transcript's
	// renderer, as Claude Code's pane uses its Markdown component: bold,
	// italic, highlighted code, tables). Nil: the panes' subset.
	Markdown Markdown
	// MidTurn: the question was asked while a turn ran (the app reports
	// the fork's outcome as a notice then, as Claude Code does).
	MidTurn bool
	// Waiting is set by the app while a request (a permission, a
	// question) waits under the pane: Claude Code shows WaitingNote.
	Waiting bool
	// Rows is the terminal height, set by the app (0: unknown, the box
	// is then as tall as the room the app gives the panel).
	Rows int
	// Motion and Started drive the Answering… spinner.
	Motion  anim.Motion
	Started time.Time
	// Retry is the side query's last announced retry (side_query.retrying;
	// nil while none is pending).
	Retry *Retry
	// Earlier holds the earlier exchanges of this session, oldest first.
	Earlier []Exchange
	// Agents is the agents hint after the key hints (`← for agents`,
	// `← 2 agents`, `← 1 done`), set by the app: Claude Code shows it
	// while its background service holds the session (2.1.337 btw pane:
	// `Re && " · "`, then ZGi, the footer hint that never expires).
	// LeftAgents: ← leads to the agents view.
	Agents     []Seg
	LeftAgents bool

	browse   int // -1: the current exchange; else an index into Earlier
	scroll   int
	copiedAt time.Time
	forking  bool
	// From the last View: the answer's rows and the box height.
	contentH, boxH int
}

// Retry is a retry of the side query: Claude Code's "<API error> ·
// retrying in Ns · attempt N/M" row.
type Retry struct {
	Attempt, MaxRetries int
	Status              int
	At                  time.Time // when the request is sent again
}

// retryLabel is Claude Code's label for a failed request's status.
func retryLabel(status int) string {
	switch status {
	case 429:
		return "Rate limited"
	case 529:
		return "API overloaded"
	case 401, 403:
		return "Authentication failed"
	}
	return "API error"
}

// New opens a panel for a question.
func New(queryID, question string, canFork bool) *Panel {
	return &Panel{QueryID: queryID, Question: question, CanFork: canFork, browse: -1}
}

func (p *Panel) ID() string                   { return ID }
func (p *Panel) Placement() dialogs.Placement { return dialogs.Pane }
func (p *Panel) Modal() bool                  { return true }

// KeepRows: the pane leaves the transcript 4 rows at any height (no
// full-screen switch on short terminals).
func (p *Panel) KeepRows() int { return KeepRows }

// StaysOnTop: a dialog opened while the pane is up (a permission request,
// a question) waits under it until the pane closes.
func (p *Panel) StaysOnTop() bool { return true }

func (p *Panel) Contexts() []keymap.Context { return []keymap.Context{Context} }

// Delta appends streamed answer text. The pane shows it once the answer
// is whole: Claude Code 2.1.353 keeps `Answering…` until then (live).
func (p *Panel) Delta(s string) {
	if !p.Done {
		p.Answer += s
	}
}

// Finish stores the final answer (or the error).
func (p *Panel) Finish(answer, model, errText string) {
	p.Done = true
	if answer != "" {
		p.Answer = answer
	}
	p.Model, p.Err = model, errText
	p.scroll = 0
}

// Browsing reports the index into Earlier being shown, or -1.
func (p *Panel) Browsing() int { return p.browse }

// Scroll is the answer box's first visible row.
func (p *Panel) Scroll() int { return p.scroll }

// Forking reports that a fork is under way (the footer says Forking…).
func (p *Panel) Forking() bool { return p.forking }

// CopiedUntil is when the "Copied to clipboard" footer ends (zero: none).
func (p *Panel) CopiedUntil() time.Time {
	if p.copiedAt.IsZero() {
		return time.Time{}
	}
	return p.copiedAt.Add(CopiedFor)
}

// listed is the earlier exchanges shown above the question.
func (p *Panel) listed() (first int, shown []Exchange) {
	first = max(len(p.Earlier)-MaxListed, 0)
	return first, p.Earlier[first:]
}

// histLines is the rows above the current question.
func (p *Panel) histLines() int {
	first, shown := p.listed()
	n := len(shown)
	if first > 0 {
		n++
	}
	return n
}

// shown returns the answer on screen (the browsed one while browsing).
func (p *Panel) shown() string {
	if p.browse >= 0 && p.browse < len(p.Earlier) {
		return p.Earlier[p.browse].Answer
	}
	if p.Done && p.Err == "" {
		return p.Answer
	}
	return ""
}

// canFork: on the current, finished answer only, not while browsing.
func (p *Panel) canFork() bool {
	return p.CanFork && p.browse < 0 && p.Done && p.Err == "" && p.Answer != "" && !p.Synthetic
}

func (p *Panel) close() tea.Cmd {
	q := p.QueryID
	if p.Done {
		q = ""
	}
	abort := p.forking
	return tea.Batch(dialogs.Close(ID, ""), func() tea.Msg { return Closed{QueryID: q, AbortFork: abort} })
}

// ScrollBy moves the answer box by n rows (the mouse wheel uses it).
func (p *Panel) ScrollBy(n int) {
	p.scroll = max(min(p.scroll+n, p.maxScroll()), 0)
}

func (p *Panel) maxScroll() int { return max(p.contentH-p.boxH, 0) }

// move browses: older (+1) or newer (-1), wrapping when cyclic (Claude
// Code's Ae: 0 is the current exchange, up to 5 back).
func (p *Panel) move(dir int, cyclic bool) {
	l := len(p.Earlier)
	t := min(l, MaxListed)
	b := 0
	if p.browse >= 0 {
		b = l - p.browse
	}
	var s int
	if cyclic {
		s = ((b+dir)%(t+1) + t + 1) % (t + 1)
	} else {
		s = min(max(b+dir, 0), t)
	}
	if s == b {
		return
	}
	if s == 0 {
		p.browse = -1
	} else {
		p.browse = l - s
	}
	p.scroll = 0
}

// Interrupt closes the panel on Ctrl+C.
func (p *Panel) Interrupt(env dialogs.Env) (bool, tea.Cmd) { return true, p.close() }

func (p *Panel) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	switch a {
	case ActClose, keymap.AppEscape, keymap.AppExit:
		return true, p.close()
	}
	if p.forking {
		return true, nil // keys wait for the fork
	}
	switch a {
	case ActScrollUp:
		p.ScrollBy(-ScrollStep)
	case ActScrollDown:
		p.ScrollBy(ScrollStep)
	case ActPageUp:
		p.ScrollBy(-max(p.boxH/2, 1)) // half the box, as Claude Code
	case ActPageDown:
		p.ScrollBy(max(p.boxH/2, 1))
	case ActTop:
		p.scroll = 0
	case ActBottom:
		p.scroll = p.maxScroll()
	case ActOlder:
		p.move(1, false)
	case ActNewer:
		p.move(-1, false)
	case ActCycleOlder:
		p.move(1, true)
	case ActCycleNewer:
		p.move(-1, true)
	case ActClearHistory:
		if len(p.Earlier) == 0 {
			return false, nil // typing x starts a draft
		}
		gone := p.Earlier
		p.Earlier, p.browse, p.scroll = nil, -1, 0
		return true, func() tea.Msg { return ClearHistory{Exchanges: gone} }
	case ActCopy:
		t := p.shown()
		if t == "" {
			return true, nil
		}
		p.copiedAt = env.Now
		return true, func() tea.Msg { return Copy{Text: t} }
	case ActFork:
		if p.canFork() {
			p.forking = true
			q, a, mid := p.Question, p.shown(), p.MidTurn
			return true, func() tea.Msg { return Fork{Question: q, Answer: a, MidTurn: mid} }
		}
		return true, nil
	default:
		return false, nil
	}
	return true, nil
}

// HandleKey drops every other key: typed text does not reach the
// composer while the pane is up (Claude Code 2.1.341).
func (p *Panel) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if msg.Keystroke() == "left" && p.LeftAgents && !p.forking {
		return true, func() tea.Msg { return Agents{} }
	}
	return true, nil
}

// Close closes the pane as Esc does (a running query is cancelled).
func (p *Panel) Close() tea.Cmd { return p.close() }

func (p *Panel) Sync(env dialogs.Env, ch state.Change) tea.Cmd { return nil }

// Hint is the footer (research note §5), on one line.
func (p *Panel) Hint(env dialogs.Env) string {
	out := ""
	for i, h := range p.hintParts(env) {
		if i > 0 && !h.glue {
			out += env.Theme.Render(theme.Subtle, " · ")
		}
		out += env.Theme.Render(h.tok, h.text)
	}
	return out
}

// inner is the pane's text width: Claude Code lays the pane out two
// columns short of the screen (the scroll arrows sit in the last one).
func inner(w int) int { return max(w-2, 10) }

// footer word-wraps the hint into rows indented 2, within the pane's
// text width (Claude Code wraps it as prose: `x to` / `clear history`).
func (p *Panel) footer(env dialogs.Env, w int) []string {
	// Wrap the plain words, then colour each word by its part.
	parts := p.hintParts(env)
	type word struct {
		text string
		tok  theme.Token
	}
	var words []word
	for i, part := range parts {
		if i > 0 && !part.glue {
			words = append(words, word{"·", theme.Subtle})
		}
		for _, f := range strings.Fields(part.text) {
			words = append(words, word{f, part.tok})
		}
	}
	room := max(inner(w)-2, 1)
	var rows []string
	var line []word
	lineW := 0
	flush := func() {
		// One colour run per token; a space goes with the word before it.
		out, run := "", ""
		var tok theme.Token
		for i, wd := range line {
			if i > 0 && wd.tok != tok {
				out += env.Theme.Render(tok, run+" ")
				run = ""
			} else if i > 0 {
				run += " "
			}
			run, tok = run+wd.text, wd.tok
		}
		rows = append(rows, "  "+out+env.Theme.Render(tok, run))
		line, lineW = nil, 0
	}
	for _, wd := range words {
		ww := term.Width(wd.text)
		if lineW > 0 && lineW+1+ww > room {
			flush()
		}
		if lineW > 0 {
			lineW++
		}
		line = append(line, wd)
		lineW += ww
	}
	flush()
	return rows
}

// hintPart is one entry of the footer.
type hintPart struct {
	text string
	tok  theme.Token
	// glue: no ` · ` before it (the runs of the agents hint).
	glue bool
}

func (p *Panel) hintParts(env dialogs.Env) []hintPart {
	if p.forking {
		return []hintPart{{text: "Forking" + env.Glyphs.Ellipsis, tok: theme.Subtle}}
	}
	var parts []hintPart
	sub := func(s string) { parts = append(parts, hintPart{text: s, tok: theme.Subtle}) }
	if p.contentH > p.boxH {
		sub(env.Glyphs.Up + "/" + env.Glyphs.Down + " to scroll")
	}
	if len(p.Earlier) > 0 {
		// Claude Code 2.1.341: tab cycles (⇧←/→ and [ ] still browse).
		sub("tab to browse")
	}
	if p.shown() != "" {
		if !p.copiedAt.IsZero() && env.Now.Before(p.CopiedUntil()) {
			parts = append(parts, hintPart{text: "Copied to clipboard", tok: theme.Success})
		} else {
			sub("c to copy")
		}
	}
	if p.canFork() {
		sub("f to fork")
	}
	if len(p.Earlier) > 0 {
		sub("x to clear history")
	}
	sub("esc to close")
	for i, a := range p.Agents {
		parts = append(parts, hintPart{text: a.Text, tok: a.Tok, glue: i > 0})
	}
	return parts
}

// maxBox is Claude Code's maxHeight: max(5, rows − 11 − history lines).
func (p *Panel) maxBox() int {
	if p.Rows <= 0 {
		return 1 << 20
	}
	return max(MinBox, p.Rows-reservedRows-p.histLines())
}

// head returns the rows above the answer box: the earlier questions and
// the current one.
func (p *Panel) head(env dialogs.Env, w int) []string {
	qw := max(20, inner(w)-9) // 2.1.341 cuts the question at w − 11
	q := func(s string) string {
		return term.Truncate(term.Sanitize(strings.Join(strings.Fields(s), " "), term.Inline), qw)
	}
	var out []string
	first, shown := p.listed()
	if first > 0 {
		out = append(out, "  "+env.Theme.Render(theme.Subtle, "(+"+strconv.Itoa(first)+" earlier /btw)"))
	}
	// Claude Code 2.1.341: bold in the terminal's own colour.
	for i, e := range shown {
		line := env.Theme.Render(theme.Subtle, "/btw "+q(e.Question))
		if first+i == p.browse {
			line = dialogs.TitleSpec.Render("/btw " + q(e.Question))
		}
		out = append(out, "  "+line)
	}
	prefix := dialogs.TitleSpec.Render("/btw ")
	if p.browse >= 0 {
		prefix = env.Theme.Render(theme.Subtle, "/btw ")
	}
	return append(out, "  "+prefix+env.Theme.Render(theme.Subtle, q(p.Question)))
}

// markdown renders an answer indented by pad within the pane's width.
func (p *Panel) markdown(env dialogs.Env, text string, w int, pad string) []string {
	if p.Markdown == nil {
		return dialogs.PaneMarkdown(env.Theme, text, inner(w), len(pad))
	}
	rows := p.Markdown(text, max(inner(w)-len(pad), 1))
	out := make([]string, len(rows))
	for i, l := range rows {
		if l != "" {
			out[i] = pad + l
		}
	}
	return out
}

// body returns the answer box's content, indented 4.
func (p *Panel) body(env dialogs.Env, w int) []string {
	const pad = "    "
	switch {
	case p.browse >= 0:
		return p.markdown(env, p.shown(), w, pad)
	case p.Err != "":
		var out []string
		for _, l := range term.WrapIndent(term.Sanitize(p.Err, term.Prose), inner(w), pad, pad) {
			out = append(out, env.Theme.Render(theme.Error, l))
		}
		return out
	case !p.Done && p.Retry != nil:
		g := anim.SpinnerGlyph(env.Glyphs.Spinner, env.Now.Sub(p.Started), p.Motion)
		secs := int(math.Ceil(p.Retry.At.Sub(env.Now).Seconds()))
		when := " · retrying in " + strconv.Itoa(secs) + "s"
		if secs <= 0 {
			when = " · retrying" + env.Glyphs.Ellipsis
		}
		return []string{pad + env.Theme.Render(theme.Warning, g) + " " + env.Theme.Render(theme.Warning, retryLabel(p.Retry.Status)) +
			env.Theme.Render(theme.Subtle, when+" · attempt "+strconv.Itoa(p.Retry.Attempt)+"/"+strconv.Itoa(p.Retry.MaxRetries))}
	case !p.Done:
		// Claude Code 2.1.353: the glyph in the text colour, the label in
		// the terminal's own; the answer shows when it is whole.
		g := anim.SpinnerGlyph(env.Glyphs.Spinner, env.Now.Sub(p.Started), p.Motion)
		return []string{pad + env.Theme.Render(theme.TextStrong, g) + " Answering" + env.Glyphs.Ellipsis}
	case p.Answer == "":
		// Claude Code's row for an empty reply, in the error colour.
		return []string{pad + env.Theme.Render(theme.Error, env.Glyphs.Cross) + " " + env.Theme.Render(theme.Error, "No response received")}
	}
	return p.markdown(env, p.Answer, w, pad)
}

// waiting is the rows of the waiting note: the note and a blank.
func (p *Panel) waiting(env dialogs.Env, w int) []string {
	if !p.Waiting {
		return nil
	}
	return []string{"  " + env.Theme.Render(theme.Subtle, term.Truncate(WaitingNote, max(inner(w)-2, 1))), ""}
}

// Height is the natural height: the rule, history, question, blank, box,
// blank, the waiting note, footer.
func (p *Panel) Height(env dialogs.Env, w int) int {
	n := len(p.body(env, w))
	box := min(n, p.maxBox())
	p.contentH, p.boxH = n, box // the footer's scroll hint follows this box
	return 1 + p.histLines() + 1 + 1 + box + 1 + len(p.waiting(env, w)) + len(p.footer(env, w))
}

// View draws the pane: a `▔` rule in the default colour, the questions,
// the answer box with ↑/↓ in the last column while there is more above or
// below, the waiting note and the footer.
func (p *Panel) View(env dialogs.Env, w, h int) []string {
	head := p.head(env, w)
	body := p.body(env, w)
	// The footer row count depends on the "to scroll" hint, which depends
	// on the box: start from the box the screen height allows.
	p.contentH, p.boxH = len(body), min(len(body), p.maxBox())
	foot := p.footer(env, w)
	wait := p.waiting(env, w)
	// Rows around the box: the rule, the head, the blank above the box,
	// the blank, the waiting note and the footer below it. On a short
	// screen the blanks go first, then the earlier questions.
	blank := []string{""}
	chrome := 1 + len(head) + 1 + 1 + len(wait) + len(foot)
	if h-chrome < 1 {
		blank = nil
		if len(wait) > 0 {
			wait = wait[:1]
		}
		chrome = 1 + len(head) + len(wait) + len(foot)
	}
	if h-chrome < 1 {
		head = head[len(head)-1:]
		chrome = 1 + len(head) + len(wait) + len(foot)
	}
	box := min(len(body), p.maxBox(), max(h-chrome, 1))
	p.boxH = box
	p.scroll = max(min(p.scroll, p.maxScroll()), 0)
	foot = p.footer(env, w)
	rows := append([]string(nil), body[p.scroll:p.scroll+box]...)
	arrow := func(i int, g string) {
		rows[i] = term.Truncate(rows[i], w-1)
		pad := w - 1 - term.Width(rows[i])
		rows[i] += strings.Repeat(" ", max(pad, 0)) + env.Theme.Render(theme.Subtle, g)
	}
	if box > 0 && p.scroll > 0 {
		arrow(0, env.Glyphs.Up)
	}
	if box > 0 && p.scroll+box < len(body) {
		arrow(box-1, env.Glyphs.Down)
	}
	out := []string{layout.Rule(w, env.Glyphs.UpperRule)}
	out = append(out, head...)
	out = append(out, blank...)
	out = append(out, rows...)
	out = append(out, blank...)
	out = append(out, wait...)
	out = append(out, foot...)
	if h <= 0 {
		return nil
	}
	if len(out) > h {
		out = append(out[:1:1], out[len(out)-h+1:]...) // keep the rule and the footer
	}
	return layout.Fit(out, w, -1)
}
