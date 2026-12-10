// Package btw is the /btw side-question overlay (CMD-26; capture cc/17,
// docs/cc-parity/research/btw.md): a panel above the composer with the
// earlier side questions of this session, the question and the answer
// from session.side_query in a scroll box. The answer is not part of the
// conversation. The composer stays usable: the panel takes its keys only
// while the draft is empty and hands every other key back to the app.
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
	// screen: rows − 5 − 6 − the history lines.
	reservedRows = 5 + 6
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

// Intents for the app.
type (
	// Copy asks the app to copy the answer.
	Copy struct{ Text string }
	// Fork asks the app to fork the session with the question and its
	// answer as context (Claude Code's forked subagent, forkOrigin
	// "btw"); the app closes the panel when the fork is done.
	Fork struct{ Question, Answer string }
	// Closed reports that the panel closed (cancel a running query);
	// AbortFork: it closed while a fork ran (Esc or Ctrl+C abort the
	// fork, as in Claude Code).
	Closed struct {
		QueryID   string
		AbortFork bool
	}
	// Forward hands a key back to the app (composer or app action).
	Forward struct{ Key tea.KeyPressMsg }
	// ClearHistory asks the app to drop these earlier exchanges from the
	// session's history.
	ClearHistory struct{ Exchanges []Exchange }
)

// Panel is the side-question overlay.
type Panel struct {
	QueryID  string
	Question string
	Answer   string
	Done     bool
	Err      string
	Model    string
	CanFork  bool
	// DraftEmpty is set by the app before each key: the panel takes its
	// keys only when the composer is empty.
	DraftEmpty bool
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
	return &Panel{QueryID: queryID, Question: question, CanFork: canFork, DraftEmpty: true, browse: -1}
}

func (p *Panel) ID() string                   { return ID }
func (p *Panel) Placement() dialogs.Placement { return dialogs.Panel }
func (p *Panel) Modal() bool                  { return p.DraftEmpty }
func (p *Panel) Contexts() []keymap.Context   { return []keymap.Context{Context} }

// Delta appends streamed answer text.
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
	return p.CanFork && p.browse < 0 && p.Done && p.Err == "" && p.Answer != ""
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
		p.ScrollBy(-max(p.boxH, 1))
	case ActPageDown:
		p.ScrollBy(max(p.boxH, 1))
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
			q, a := p.Question, p.shown()
			return true, func() tea.Msg { return Fork{Question: q, Answer: a} }
		}
		return true, nil
	default:
		return false, nil
	}
	return true, nil
}

func (p *Panel) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if p.forking {
		return true, nil
	}
	switch msg.String() {
	case "left", "right":
		return true, nil // Claude Code swallows plain ←/→
	}
	return true, func() tea.Msg { return Forward{Key: msg} }
}

func (p *Panel) Sync(env dialogs.Env, ch state.Change) tea.Cmd { return nil }

// Hint is the footer (research note §5), on one line.
func (p *Panel) Hint(env dialogs.Env) string {
	return strings.Join(p.hintParts(env), env.Theme.Render(theme.Subtle, " · "))
}

// footer packs the hint parts into rows of at most w cells, indented 2.
func (p *Panel) footer(env dialogs.Env, w int) []string {
	sep := env.Theme.Render(theme.Subtle, " · ")
	var rows []string
	cur := ""
	for _, part := range p.hintParts(env) {
		if cur != "" && 2+term.Width(cur+sep+part) > w {
			rows = append(rows, "  "+cur)
			cur = ""
		}
		if cur != "" {
			cur += sep
		}
		cur += part
	}
	return append(rows, "  "+cur)
}

func (p *Panel) hintParts(env dialogs.Env) []string {
	if p.forking {
		return []string{env.Theme.Render(theme.Subtle, "Forking"+env.Glyphs.Ellipsis)}
	}
	var parts []string
	sub := func(s string) { parts = append(parts, env.Theme.Render(theme.Subtle, s)) }
	if p.contentH > p.boxH {
		sub(env.Glyphs.Up + "/" + env.Glyphs.Down + " to scroll")
	}
	if len(p.Earlier) > 0 {
		shift := "⇧"
		if env.Glyphs.ASCII {
			shift = "shift+"
		}
		sub(shift + env.Glyphs.Left + "/" + env.Glyphs.Right + " to browse")
	}
	if p.shown() != "" {
		if !p.copiedAt.IsZero() && env.Now.Before(p.CopiedUntil()) {
			parts = append(parts, env.Theme.Render(theme.Success, "Copied to clipboard"))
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
	qw := max(20, w-7)
	q := func(s string) string {
		return term.Truncate(term.Sanitize(strings.Join(strings.Fields(s), " "), term.Inline), qw)
	}
	var out []string
	first, shown := p.listed()
	if first > 0 {
		out = append(out, "  "+env.Theme.Render(theme.Subtle, "(+"+strconv.Itoa(first)+" earlier /btw)"))
	}
	for i, e := range shown {
		tok := theme.Subtle
		if first+i == p.browse {
			tok = theme.TextStrong
		}
		out = append(out, "  "+env.Theme.Render(tok, "/btw "+q(e.Question)))
	}
	prefix := env.Theme.Render(theme.TextStrong, "/btw ")
	if p.browse >= 0 {
		prefix = env.Theme.Render(theme.Subtle, "/btw ")
	}
	return append(out, "  "+prefix+env.Theme.Render(theme.Subtle, q(p.Question)))
}

// body returns the answer box's content, indented 4.
func (p *Panel) body(env dialogs.Env, w int) []string {
	const pad = "    "
	switch {
	case p.browse >= 0:
		return dialogs.PaneMarkdown(env.Theme, p.shown(), w, len(pad))
	case p.Err != "":
		var out []string
		for _, l := range term.WrapIndent(term.Sanitize(p.Err, term.Prose), w, pad, pad) {
			out = append(out, env.Theme.Render(theme.Error, l))
		}
		return out
	case p.Answer == "" && p.Retry != nil:
		g := anim.SpinnerGlyph(env.Glyphs.Spinner, env.Now.Sub(p.Started), p.Motion)
		secs := int(math.Ceil(p.Retry.At.Sub(env.Now).Seconds()))
		when := " · retrying in " + strconv.Itoa(secs) + "s"
		if secs <= 0 {
			when = " · retrying" + env.Glyphs.Ellipsis
		}
		return []string{pad + env.Theme.Render(theme.Warning, g) + " " + env.Theme.Render(theme.Warning, retryLabel(p.Retry.Status)) +
			env.Theme.Render(theme.Subtle, when+" · attempt "+strconv.Itoa(p.Retry.Attempt)+"/"+strconv.Itoa(p.Retry.MaxRetries))}
	case p.Answer == "" && p.Done:
		// Claude Code's text for an empty reply.
		return []string{pad + env.Theme.Render(theme.Subtle, "No response received")}
	case p.Answer == "":
		g := anim.SpinnerGlyph(env.Glyphs.Spinner, env.Now.Sub(p.Started), p.Motion)
		return []string{pad + env.Theme.Render(theme.Accent, g) + " " + env.Theme.Render(theme.Subtle, "Answering"+env.Glyphs.Ellipsis)}
	}
	out := dialogs.PaneMarkdown(env.Theme, p.Answer, w, len(pad))
	if !p.Done {
		out = append(out, pad+env.Theme.Render(theme.Subtle, env.Glyphs.Ellipsis))
	}
	return out
}

// Height is the natural height: blank, history, question, blank, box,
// blank, footer.
func (p *Panel) Height(env dialogs.Env, w int) int {
	n := len(p.body(env, w))
	return 1 + p.histLines() + 1 + 1 + min(n, p.maxBox()) + 1 + len(p.footer(env, w))
}

func (p *Panel) View(env dialogs.Env, w, h int) []string {
	head := p.head(env, w)
	body := p.body(env, w)
	// The footer row count depends on the "to scroll" hint, which depends
	// on the box: size the box with the scroll hint counted.
	p.contentH, p.boxH = len(body), 0
	foot := p.footer(env, w)
	// Rows around the box: the blank above the panel, the head, the
	// blank above the box, the blank and the footer below it. On a short
	// screen the blanks go first, then the earlier questions.
	blank := []string{""}
	chrome := 1 + len(head) + 1 + 1 + len(foot)
	if h-chrome < 1 {
		blank = nil
		chrome = len(head) + len(foot)
	}
	if h-chrome < 1 {
		head = head[len(head)-1:]
		chrome = len(head) + len(foot)
	}
	box := min(len(body), p.maxBox(), max(h-chrome, 1))
	p.boxH = box
	p.scroll = max(min(p.scroll, p.maxScroll()), 0)
	foot = p.footer(env, w)
	out := append(append([]string(nil), blank...), head...)
	out = append(out, blank...)
	out = append(out, body[p.scroll:p.scroll+box]...)
	out = append(out, blank...)
	out = append(out, foot...)
	if h >= 0 && len(out) > h {
		out = out[len(out)-h:] // keep the footer
	}
	return layout.Fit(out, w, -1)
}
