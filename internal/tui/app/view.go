package app

import (
	"fmt"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/layout"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/statusline"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// View implements tea.Model.
func (m *Model) View() tea.View {
	v := tea.View{AltScreen: true, ReportFocus: true}
	if m.o.Term.Mouse {
		v.MouseMode = tea.MouseModeCellMotion
	}
	if m.o.Title {
		v.WindowTitle = m.title()
	}
	if m.quiting {
		return v
	}
	lines, cur := m.Render(m.w, m.h)
	v.Content = strings.Join(lines, "\n")
	if cur != nil {
		v.Cursor = tea.NewCursor(cur[0], cur[1])
	}
	return v
}

func (m *Model) title() string {
	name := m.s.Info().Name
	if name == "" {
		name = m.s.ID()
	}
	t := "sxh · " + name
	for _, d := range titleDecorators {
		t = d(m, t)
	}
	return term.SanitizeTitle(t)
}

func (m *Model) trOptions() transcript.Options {
	return transcript.Options{
		Theme: m.th, Glyphs: m.g, Now: m.now, Motion: m.o.Motion, Detailed: m.verbose,
		Header: m.o.Header, Clock24: m.o.Clock24, PlainVerbs: m.o.PlainVerbs,
	}
}

// Render composes the screen: exactly h lines of at most w cells, plus the
// composer cursor position (nil when hidden). Pure given the model.
func (m *Model) Render(w, h int) ([]string, *[2]int) {
	if (layout.Size{W: w, H: h}).TooSmall() {
		return m.tooSmallView(w, h), nil
	}
	if d := m.dlg.Top(); d != nil && d.Placement() == dialogs.Screen {
		return m.screenView(d, w, h)
	}
	var bottom []string // rows below the transcript, top to bottom
	var cursor *[2]int
	cursorRow := -1

	pane := m.dlg.TopAt(dialogs.Pane)
	env := m.env()
	warning := statusline.WarningRow(m.statusCtx(), w)

	if pane != nil {
		// A modal pane replaces the composer, its rules and the footer.
		ph := pane.Height(env, w)
		maxH := h - 3 - 1 // keep 3 transcript rows and the blank above
		if warning != "" {
			maxH--
		}
		if ph > maxH {
			ph = max(maxH, 1)
			if pane.Height(env, w) > h/2 && h < 24 {
				ph = h // full screen below ~24 rows
				if warning != "" {
					ph--
				}
			}
		}
		bottom = append(bottom, pane.View(env, w, ph)...)
		if warning != "" {
			bottom = append(bottom, warning)
		}
		live := m.liveArea(w, true)
		transH := h - len(bottom) - len(live)
		if transH < 3 {
			live = nil
			transH = h - len(bottom)
		}
		top := []string{}
		if transH > 0 {
			top = m.tr.View(m.s, w, transH, m.trOptions())
		}
		out := append(append(top, live...), bottom...)
		return layout.Fit(out, w, h), nil
	}

	// Composer block.
	compMax := max(3, h/3)
	compLines, cx, cy := m.comp.View(w, compMax)
	// A below-footer panel (the ? panel, the slash menu) takes the footer
	// row's place (Claude Code tui/04, tui/05); otherwise footer, then the
	// warning row.
	var below []string
	if d := m.dlg.TopAt(dialogs.Below); d != nil {
		below = d.View(env, w, max(h/2-1, 3))
	} else if m.comp.MenuOpen() {
		below = m.comp.MenuView(w, max(h/2-1, 3))
	}
	if len(below) == 0 && m.comp.Searching() {
		below = []string{m.comp.SearchLine(w)} // `search prompts (<scope>): <query>`
	}
	if len(below) == 0 {
		below = []string{statusline.Footer(m.statusCtx(), m.toasts.Current(m.now), w)}
		if warning != "" {
			below = append(below, warning)
		}
		for _, fn := range belowFooter {
			below = append(below, fn(m, w)...)
		}
	}
	live := m.liveArea(w, false)
	// A Panel dialog (diff, side question, result notices) sits right
	// above the composer rule, sized to leave the transcript 3 rows.
	var panel []string
	if d := m.dlg.TopAt(dialogs.Panel); d != nil {
		room := max(h-(2+len(compLines)+len(below)+len(live))-3, 3)
		panel = d.View(env, w, min(d.Height(env, w), room))
	}

	// Shed rows until the transcript keeps 3 (design §2.1 allocation).
	fixed := func() int { return 2 + len(compLines) + len(below) + len(live) + len(panel) }
	for h-fixed() < 3 && len(below) > 3 { // menus keep 3 rows
		below = below[:len(below)-1]
	}
	for h-fixed() < 3 && len(live) > 0 {
		live = live[:len(live)-1]
	}
	for h-fixed() < 3 && len(panel) > 1 {
		panel = panel[1:]
	}
	for h-fixed() < 3 && len(compLines) > 1 {
		// Keep the caret line.
		if cy > 0 {
			compLines = compLines[1:]
			cy--
		} else {
			compLines = compLines[:len(compLines)-1]
		}
	}
	for h-fixed() < 3 && len(below) > 1 {
		below = below[:len(below)-1]
	}

	bottom = append(bottom, m.composerRule(w))
	cursorRow = len(bottom) + cy
	bottom = append(bottom, compLines...)
	bottom = append(bottom, m.renderRule(layout.Rule(w, m.g.Rule)))
	bottom = append(bottom, below...)

	live = append(live, panel...)
	transH := h - len(bottom) - len(live)
	top := m.tr.View(m.s, w, max(transH, 0), m.trOptions())
	out := append(append(top, live...), bottom...)
	if cx >= 0 && cy >= 0 && m.comp.Disabled() == "" {
		cursor = &[2]int{cx, len(top) + len(live) + cursorRow}
	}
	return layout.Fit(out, w, h), cursor
}

// composerRule is the top rule: the composer's mode label on the left
// (`-- INSERT --` in vim mode), the session name right-aligned, or
// "History N/M" while browsing history.
func (m *Model) composerRule(w int) string {
	title := m.comp.RuleTitle()
	if n := m.s.Info().Name; title == "" && n != "" {
		title = term.Sanitize(n, term.Inline)
	}
	rule := layout.TitledRule(w, m.g.Rule, title)
	if label := m.comp.RuleLabel(); label != "" && w-term.Width(title) >= term.Width(label)+12 {
		// "── -- INSERT -- ─────── calc-mod ─"
		lead := m.g.Rule + m.g.Rule + " " + label + " "
		rule = lead + layout.TitledRule(w-term.Width(lead), m.g.Rule, title)
	}
	return m.renderRule(rule)
}

// renderRule styles a composer rule: the shellBorder colour in "!" mode,
// else the session colour (/color), else the theme's rule colour.
func (m *Model) renderRule(rule string) string {
	if m.comp.ShellMode() {
		return m.th.Render(theme.ShellBorder, rule)
	}
	if sp, ok := m.sessionColor(); ok {
		return sp.Render(rule)
	}
	return m.th.Render(theme.Rule, rule)
}

// statusCtx builds the footer context.
func (m *Model) statusCtx() statusline.Ctx {
	return statusline.Ctx{
		S: m.s, Theme: m.th, Glyphs: m.g, Now: m.now,
		Keys: func(a string) string {
			ks := m.keys.KeysFor(keymap.Global, keymap.Action(a))
			if len(ks) == 0 {
				return ""
			}
			return keymap.FormatKeys(ks[0])
		},
		Gate:          m.gate,
		ComposerEmpty: m.comp.Empty(),
		Busy:          m.busy(),
		Chord:         m.keys.PendingKeys(m.now),
		Role:          string(m.o.Role),
		Input:         m.comp.Mode(),
		Value:         m.statusValue,
	}
}

// StatusCtx returns the footer context (for features drawing footer-like
// rows, such as a focused footer).
func (m *Model) StatusCtx() statusline.Ctx { return m.statusCtx() }

// screenView draws a full-screen dialog (the hub). A dialog that also
// implements Cursor places the terminal cursor.
func (m *Model) screenView(d dialogs.Dialog, w, h int) ([]string, *[2]int) {
	env := m.env()
	lines := layout.Fit(d.View(env, w, h), w, h)
	if c, ok := d.(interface {
		Cursor(env dialogs.Env, w, h int) (x, y int, ok bool)
	}); ok {
		if x, y, ok := c.Cursor(env, w, h); ok {
			return lines, &[2]int{x, y}
		}
	}
	return lines, nil
}

// liveArea renders the rows pinned between the transcript and the
// composer: queued prompts, the spinner row, blank separators.
func (m *Model) liveArea(w int, paneOpen bool) []string {
	out := []string{""}
	if rows := m.liveRows(w); len(rows) > 0 {
		out = append(out, rows...)
		out = append(out, "")
	}
	var queued []string
	if t := m.optimistic(); t != "" {
		out = append(out, m.promptBlock(w, t, "")...)
		out = append(out, "")
	}
	for _, t := range m.s.QueuedTurns() {
		queued = append(queued, t.Input)
	}
	queued = append(queued, m.queue...)
	if len(queued) > 0 {
		for i, q := range queued {
			glyph := m.g.Prompt + " "
			if i > 0 {
				glyph = "  "
			}
			for j, l := range term.WrapIndent(term.Sanitize(firstLines(q, 2), term.Prose), w, glyph, "  ") {
				if j > 0 || i > 0 {
					l = "  " + strings.TrimPrefix(l, "  ")
				}
				out = append(out, m.th.Render(theme.Subtle, l))
			}
		}
		out = append(out, m.th.Render(theme.Subtle, "  "+m.g.Gutter+"  Queued"+m.queuedHint()))
		out = append(out, "")
	}
	spinner := !paneOpen && m.busy()
	if spinner {
		out = append(out, m.spinnerRow(w))
	}
	for _, sec := range liveSections {
		out = append(out, sec.Render(m, w, LiveOpts{Spinner: spinner, PaneOpen: paneOpen})...)
	}
	if spinner {
		out = append(out, "")
	}
	return out
}

// LiveOpts tells a live section what else the live area shows.
type LiveOpts struct {
	Spinner  bool // the spinner row is directly above the section
	PaneOpen bool // a modal pane replaces the composer
}

// LiveSection is a block of rows in the live area (extension seam: the
// todo checklist, the plan-file header). Sections render in priority
// order after the spinner row; rows are shed from the bottom when the
// screen is short.
type LiveSection struct {
	Name     string
	Priority int
	Render   func(m *Model, w int, o LiveOpts) []string
}

var liveSections []LiveSection

// RegisterLiveSection adds a live-area section. Call from init().
func RegisterLiveSection(s LiveSection) {
	liveSections = append(liveSections, s)
	sort.SliceStable(liveSections, func(i, j int) bool { return liveSections[i].Priority < liveSections[j].Priority })
}

// TitleDecorator rewrites the terminal title (extension seam: badges).
type TitleDecorator func(m *Model, title string) string

var titleDecorators []TitleDecorator

// RegisterTitleDecorator adds a title decorator. Call from init().
func RegisterTitleDecorator(d TitleDecorator) { titleDecorators = append(titleDecorators, d) }

func (m *Model) promptBlock(w int, text, suffix string) []string {
	var out []string
	for _, l := range term.WrapIndent(term.Sanitize(firstLines(text, 3), term.Prose), w, m.g.Prompt+" ", "  ") {
		out = append(out, m.th.Render(theme.Subtle, l))
	}
	return out
}

func firstLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = append(lines[:n], fmt.Sprintf("… +%d lines", len(lines)-n))
	}
	return strings.Join(lines, "\n")
}

// spinnerRow is `✽ Unfurling… (41s · ↓ 1.2k tokens · thinking · esc to
// interrupt)`. Elapsed is server-based; tokens only from real usage.
func (m *Model) spinnerRow(w int) string {
	t := m.s.ActiveTurn()
	var start time.Time
	turnID := ""
	now := m.serverNow()
	if t != nil {
		start, turnID = m.turnStart(t), t.ID
	} else if m.pending != nil {
		start, now = m.pending.at, m.now
		turnID = m.pending.turnID
	}
	elapsed := now.Sub(start)
	if elapsed < 0 {
		elapsed = 0
	}
	glyph := anim.SpinnerGlyph(m.g.Spinner, elapsed, m.o.Motion)
	verb := anim.VerbFor(turnID, m.o.PlainVerbs).Present + m.g.Ellipsis
	parts := []string{anim.FormatElapsed(elapsed.Truncate(time.Second))}
	if t != nil && t.Usage.Known && t.Usage.Output > 0 {
		parts = append(parts, "↓ "+anim.FormatTokens(t.Usage.Output)+" tokens")
	}
	if t != nil {
		switch {
		case t.Status == state.TurnWaitingForApproval:
			parts = append(parts, "waiting for approval")
		case t.Status == state.TurnWaitingForInput:
			parts = append(parts, "waiting for input")
		default:
			if st := m.s.Stream(t.ID); st != nil && st.Thinking != "" && st.ThinkingEnd.IsZero() {
				parts = append(parts, "thinking")
			}
		}
	}
	// The interrupt hint is the footer segment `esc to interrupt`, not
	// part of this row (design §4.4).
	paren := "(" + strings.Join(parts, " · ") + ")"
	row := m.th.Render(theme.Accent, glyph+" "+verb) + " " + m.th.Render(theme.Subtle, paren)
	if term.Width(row) > w {
		row = term.Truncate(row, w)
	}
	return row
}

// tooSmallView is mockup M6.
func (m *Model) tooSmallView(w, h int) []string {
	msg := []string{
		fmt.Sprintf("  Terminal too small: %d×%d", w, h),
		fmt.Sprintf("  sxh-tui needs at least %d×%d", layout.MinW, layout.MinH),
		"",
		"  The session keeps running.",
		"  ctrl+c twice to exit",
	}
	out := make([]string, 0, h)
	pad := max((h-len(msg))/2, 0)
	for i := 0; i < pad; i++ {
		out = append(out, "")
	}
	out = append(out, msg...)
	return layout.Fit(out, w, h)
}
