package app

import (
	"encoding/json"
	"sort"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/hub"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/layout"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/statusline"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// View implements tea.Model. It returns the cached frame while no
// Update changed the model since it was drawn (frame.go, PERF-TUI-14).
func (m *Model) View() tea.View {
	if v, ok := m.cachedView(); ok {
		return v
	}
	v := m.drawView()
	m.keepView(v)
	return v
}

// drawView draws the frame.
func (m *Model) drawView() tea.View {
	v := tea.View{AltScreen: true, ReportFocus: true}
	if m.o.Term.Mouse {
		v.MouseMode = tea.MouseModeCellMotion
		if m.dlg.Get(hub.ID) != nil {
			// Claude Code's agents view asks for every motion (?1003h).
			v.MouseMode = tea.MouseModeAllMotion
		} else if d, ok := m.dlg.Top().(interface{ MouseMotion() bool }); ok && d.MouseMotion() {
			// So does a dialog that follows the mouse (the Ctrl+R
			// picker's hover preview), while it is open.
			v.MouseMode = tea.MouseModeAllMotion
		}
	}
	// CLAUDE_CODE_DISABLE_TERMINAL_TITLE (SXH_DISABLE_TERMINAL_TITLE)
	// leaves the terminal's title alone.
	if m.o.Title && !m.ccEnvTrue("CLAUDE_CODE_DISABLE_TERMINAL_TITLE") {
		v.WindowTitle = m.windowTitle()
	}
	v.ProgressBar = m.progressBar()
	if m.quiting {
		return v
	}
	lines, cur := m.Render(m.w, m.h)
	m.placeThumbs(lines)
	v.Content = strings.Join(lines, "\n")
	if cur != nil {
		v.Cursor = tea.NewCursor(cur[0], cur[1])
	}
	return v
}

// title is the window title (kept for callers of the TUI-3 seam).
func (m *Model) title() string { return m.windowTitle() }

func (m *Model) trOptions() transcript.Options {
	m.autoRows.SetView(m.verbose)
	from := ""
	if cv := childView(m); cv != nil && cv.typ != "fork" {
		// A fork's session starts with the copied conversation, whose
		// first prompt is the user's, not main's.
		from = "main"
		if len(m.panelSession().Agents().PathTo(cv.childID)) > 1 {
			// An agent started by another agent (Claude Code 2.1.353,
			// live: `› From another agent`, AGENT-37).
			from = "another agent"
		}
	}
	return transcript.Options{
		FromLabel: from,
		ClientID:  m.o.Link.ClientID(),
		Auto:      m.autoRows,
		Home:      m.o.Term.Home,
		Theme:     m.th, Glyphs: m.g, Now: m.now, Motion: m.motion(), Detailed: m.verbose,
		Header: m.o.Header, Clock: m.o.TimeFormat, Timestamps: m.prefs.Bool(prefs.Timestamps, false), MaxProseWidth: m.maxProseWidth(), PlainVerbs: m.plainVerbs(),
		Hyperlinks: m.o.Term.Hyperlinks, NoSyntax: m.o.NoSyntax, Focus: m.ti.focusView && !m.verbose, Chat: m.briefMode(),
		HideTurnDuration: display(m).hideTurnDuration, BackgroundHint: m.backgroundHint(),
		AutoCompactOff: !m.prefs.Bool(prefs.AutoCompact, true),
		Workspace:      m.s.Cwd(),
		Sideways:       m.sidewaysOn(),
		Thumbs:         m.thumbs(),
	}
}

// Render composes the screen: exactly h lines of at most w cells, plus the
// composer cursor position (nil when hidden). Pure given the model.
func (m *Model) Render(w, h int) ([]string, *[2]int) {
	// Rendering changes nothing the composer's menus depend on: work
	// them out once for the frame (PERF-TUI-04).
	defer m.comp.Frame()()
	if (layout.Size{W: w, H: h}).TooSmall() {
		m.ti.lay = screenLayout{compTop: -1}
		return m.tooSmallView(w, h), nil
	}
	if d := m.dlg.Top(); d != nil && d.Placement() == dialogs.Screen {
		// A full-screen dialog (transcript mode, agents and hub views): it
		// starts at the top row and leaves a rule and a footer; the dialog
		// may place the cursor.
		m.ti.lay = screenLayout{transH: max(h-2, 1), compTop: -1, screen: true}
		return m.screenView(d, w, h)
	}
	var bottom []string // rows below the transcript, top to bottom
	var cursor *[2]int
	cursorRow := -1

	pane := m.dlg.TopAt(dialogs.Pane)
	env := m.env()
	// The side diff panel takes its columns from everything above the
	// composer's rule (or above a pane); cw is what the conversation
	// keeps.
	side := m.modsSide(w, m.dockWidth(w)) // mods: a docked pane
	cw := w - side
	warning := statusline.WarningRow(m.statusCtx(), w)
	if warning == "" {
		warning = m.startupWarningRow(w) // LAUNCH-18
	}

	if pane != nil {
		// A modal pane replaces the composer, its rules and the footer.
		ph := pane.Height(env, w)
		maxH := h - 3 - 1 // keep 3 transcript rows and the blank above
		k, keep := pane.(interface{ KeepRows() int })
		if keep {
			maxH = h - k.KeepRows() // the Ctrl+R picker keeps 3 rows, as Claude Code
		}
		if warning != "" {
			maxH--
		}
		_, fills := pane.(interface{ FillsShortScreen() })
		if ph > maxH {
			ph = max(maxH, 1)
			switch {
			case !keep && fills && pane.Height(env, w) > h/2 && h < 24:
				ph = h // full screen below ~24 rows
				if warning != "" {
					ph--
				}
			case !keep && pane.Height(env, w) > h/2 && h < 24:
				// Claude Code 2.1.341 (live, /model, /export, /config;
				// captures cc-2.1.341/small): a picker leaves the
				// conversation two rows; what does not fit below is cut.
				ph = max(h-2, 0)
				if warning != "" {
					ph = max(ph-1, 0)
				}
			}
		}
		paneLines := m.againRows(pane, pane.View(env, w, ph))
		bottom = append(bottom, paneLines...)
		if warning != "" {
			bottom = append(bottom, warning)
		}
		live := m.paneLive(cw)
		transH := h - len(bottom) - len(live)
		if _, ok := pane.(*dialogs.QuestionPane); ok && transH < 3 {
			// Claude Code 2.1.358 (live, gen-oddscreen.py scrask3): the
			// row above the question stays blank; with one more row
			// there is nothing of the conversation either.
			transH = h - len(bottom)
			live = make([]string, min(transH, 1))
			if transH -= len(live); transH < 2 {
				live = append(live, make([]string, transH)...)
				transH = 0
			}
		} else if transH < 3 {
			live = nil
			transH = h - len(bottom)
		}
		top := []string{}
		if transH > 0 {
			top = m.tr.View(m.s, cw, transH, m.trOptions())
		}
		m.ti.lay = screenLayout{transH: len(top), compTop: -1, paneTop: len(top) + len(live)}
		upper := m.modsOverlay(append(top, live...), cw) // mods: toast box
		if side > 0 {
			upper = m.joinDock(upper, cw, side)
			m.ti.lay.dockX, m.ti.lay.dockW, m.ti.lay.dockH = cw, side, len(upper)
		}
		out := append(upper, bottom...)
		// A pane with a text field (the question's "Type something.")
		// places the terminal cursor on its caret.
		var paneCur *[2]int
		if c, ok := pane.(interface {
			Cursor(env dialogs.Env, w, h int) (x, y int, ok bool)
		}); ok {
			if x, y, ok := c.Cursor(env, w, ph); ok && y < len(paneLines) {
				if py := len(top) + len(live) + y; py < h {
					paneCur = &[2]int{x, py}
				}
			}
		}
		return layout.Fit(out, w, h), paneCur
	}

	// Composer block.
	compMax := max(3, h/3)
	m.comp.SetDrawCaret(m.drawsPromptCaret()) // caret_cursor.go
	beside := m.modsBeside(w, h)              // mods: the BesidePrompt cell
	pw := w - beside.Columns                  // what the prompt and its footer keep
	compLines, cx, cy := m.comp.View(pw, compMax)
	// A below-footer panel (the ? panel, the slash menu) takes the footer
	// row's place (Claude Code tui/04, tui/05); otherwise footer, then the
	// warning row.
	var below []string
	if d := m.dlg.TopAt(dialogs.Below); d != nil {
		below = d.View(env, w, max(h/2-1, 3))
	} else if m.comp.MenuOpen() && !m.comp.SlashMenuOpen() {
		below = m.comp.MenuView(w, max(h/2-1, 3))
	}
	footToast, noteToast := m.toastsByRow()
	if len(below) == 0 {
		if footToast != "" {
			// `ctrl+c again to exit` replaces the footer (Claude Code).
			below = []string{term.Truncate("  "+m.th.Render(theme.Subtle, term.Sanitize(footToast, term.Inline)), w)}
		} else {
			below = append(m.unsavedRow(pw), statusline.Footer(m.statusCtx(), "", pw))
		}
		if warning != "" {
			below = append(below, warning)
		}
		for _, fn := range belowFooter {
			below = append(below, fn(m, w)...)
		}
	}
	under := m.modsUnderPrompt(w) // mods: status lines
	below = append(under, below...)
	plain := m.liveArea(cw, false)
	live := m.modsLive(plain, cw, w) // mods: inline pane, band
	stacked := max(len(live)-len(plain), 0)
	// The notifications row (Claude Code 2.1.336): notices and the goal
	// indicator, right-aligned, on the blank row right above the composer.
	if notes := statusline.NoticeRows(m.statusCtx(), noteToast, cw); len(notes) > 0 {
		if n := len(live); n > 0 && live[n-1] == "" {
			live = live[:n-1]
		}
		live = append(live, notes...)
	}
	// A Panel dialog (diff, side question, result notices) sits right
	// above the composer rule, sized to leave the transcript 3 rows.
	var panel []string
	if d := m.dlg.TopAt(dialogs.Panel); d != nil {
		room := max(h-(2+len(compLines)+len(below)+len(live))-3, 3)
		panel = d.View(env, cw, min(d.Height(env, cw), room))
	}

	// Shed rows until the transcript keeps 3 (design §2.1 allocation).
	fixed := func() int { return 2 + len(compLines) + len(below) + len(live) + len(panel) }
	if h < smallRows {
		// Claude Code 2.1.341 (live, captures cc-2.1.341/small): below
		// the old minimum nothing sheds here; the rows under the
		// conversation are cut to half the screen less one, below.
		fixed = func() int { return h - 3 }
	}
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

	bottom = append(bottom, m.composerRule(pw))
	cursorRow = len(bottom) + cy
	bottom = append(bottom, compLines...)
	bottom = append(bottom, m.renderRule(layout.Rule(pw, m.g.Rule)))
	bottom = append(bottom, below...)
	bottom = modsBesideCell(bottom, beside, 2+len(compLines)+len(under), w) // mods: the BesidePrompt cell

	live = append(live, panel...)
	if h < smallRows {
		// Claude Code 2.1.341: the composer block takes at most half the
		// rows less one, cut from its end (the footer, the lower rule,
		// the input, the upper rule); the conversation, the spinner
		// rows included, keeps the rest, its latest rows.
		if c := max(h/2-1, 0); len(bottom) > c {
			bottom = bottom[:c]
		}
		if cursorRow >= len(bottom) {
			cy = -1
		}
		if up := h - len(bottom); len(live) > up {
			live = live[len(live)-up:]
		}
	}
	transH := h - len(bottom) - len(live)
	top := m.tr.View(m.s, cw, max(transH, 0), m.trOptions())
	m.ti.lay = screenLayout{transH: len(top), compTop: len(top) + len(live) + 1, compH: len(compLines), compMax: compMax, panelH: len(panel)}
	upper := m.modsOverlay(append(top, live...), cw)                 // mods: toast box
	upper = m.modsBesideFloat(upper, beside, cw, stacked+len(panel)) // mods: a BesidePrompt cell's floating Box
	if side > 0 {
		upper = m.joinDock(upper, cw, side)
		m.ti.lay.dockX, m.ti.lay.dockW, m.ti.lay.dockH = cw, side, len(upper)
	}
	upper = m.previewOver(upper, w)
	// The slash menu overlays the rows right above the composer, as
	// Claude Code's fullscreen renderer draws it (composer/slashview.go).
	if ov := m.comp.SlashMenuView(w); len(ov) > 0 && m.dlg.TopAt(dialogs.Below) == nil {
		ov = ov[max(0, len(ov)-len(upper)):]
		upper = append(upper[:len(upper)-len(ov):len(upper)-len(ov)], ov...)
		m.ti.lay.menuOver = min(max(len(ov)-len(live), 0), len(top))
	}
	out := append(upper, bottom...)
	// Claude Code hides the composer cursor while ↓ has moved the focus
	// to the footer (the background-tasks pill, the agent panel rows); ↑
	// back to the composer shows it again.
	if cx >= 0 && cy >= 0 && m.comp.Disabled() == "" && m.dlg.Get(footerFocusID) == nil {
		cursor = &[2]int{cx, len(top) + len(live) + cursorRow}
	}
	return fitScreen(out, w, h), cursor
}

// fitScreen is layout.Fit(lines, w, h) that measures only the rows that
// could be wider than w: measuring every row of a 250-column screen by
// grapheme cluster was half the cost of a frame (PERF-TUI-03).
func fitScreen(lines []string, w, h int) []string {
	out := make([]string, 0, max(h, len(lines)))
	for _, l := range lines {
		if widthBound(l) > w {
			l = layout.Fit([]string{l}, w, -1)[0]
		}
		out = append(out, l)
	}
	if h >= 0 {
		if len(out) > h {
			out = out[:h]
		}
		for len(out) < h {
			out = append(out, "")
		}
	}
	return out
}

// widthBound is an upper bound of a styled row's width in cells, found
// without grapheme segmentation: CSI and OSC sequences count nothing (as
// for the terminal), an ASCII byte one cell, any other rune two (no
// cluster is wider than two cells, and a cluster has at least one rune).
// Anything it does not recognise counts in full, so it never comes out
// below ansi.StringWidth.
func widthBound(s string) int {
	n := 0
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == 0x1b && i+1 < len(s) && s[i+1] == '[':
			j := i + 2
			for j < len(s) && s[j] >= 0x30 && s[j] <= 0x3f {
				j++
			}
			for j < len(s) && s[j] >= 0x20 && s[j] <= 0x2f {
				j++
			}
			if j >= len(s) || s[j] < 0x40 || s[j] > 0x7e {
				return len(s) * 2 // malformed: let the full measure decide
			}
			i = j + 1
		case c == 0x1b && i+1 < len(s) && s[i+1] == ']':
			// Printable ASCII up to BEL or ST (ESC \); anything else
			// (another escape, a control, a non-ASCII byte) is left to
			// the full measure.
			j := i + 2
			for j < len(s) && s[j] >= 0x20 && s[j] <= 0x7e {
				j++
			}
			switch {
			case j < len(s) && s[j] == 0x07:
				i = j + 1
			case j+1 < len(s) && s[j] == 0x1b && s[j+1] == '\\':
				i = j + 2
			default:
				return len(s) * 2
			}
		case c < utf8.RuneSelf:
			n++
			i++
		default:
			_, size := utf8.DecodeRuneInString(s[i:])
			n += 2
			i += size
		}
	}
	return n
}

// smallRows is the height below which the screen follows Claude Code
// 2.1.341's small-terminal layout (it has no minimum size): sxh's own
// allocation above, Claude Code's measured rows below (TERM-11).
const smallRows = 12

// toastsByRow splits the visible toast by where it shows: the footer
// (a double-press exit message) or the notifications row.
func (m *Model) toastsByRow() (footer, notice string) {
	t := m.toasts.Current(m.now)
	if m.toasts.InFooter() {
		return t, ""
	}
	return "", t
}

// composerRule is the top rule: the composer's mode label on the left
// (`-- INSERT --` in vim mode) and the session name right-aligned; while
// browsing history only "─── History N/M ───…", on the left (Claude Code
// 2.1.351, live: the name is not drawn then). Only a name the user gave
// (/rename, --name: name_source "user") is shown: Claude Code 2.1.339
// draws no generated title there.
func (m *Model) composerRule(w int) string {
	if h := m.comp.RuleTitle(); h != "" && w >= term.Width(h)+8 {
		lead := strings.Repeat(m.g.Rule, 3) + " " + h + " "
		return m.renderRule(lead + strings.Repeat(m.g.Rule, w-term.Width(lead)))
	}
	title := m.comp.RuleTitle()
	// A background session (one the agents view started) shows the
	// name its row has there, a generated one too: Claude Code 2.1.358
	// (live) draws `──── done. ─` over the prompt of such a session.
	// Not the name a session is created with (its prompt): a `--bg` job
	// the model has not labelled has a plain rule there (2.1.358, live).
	src := m.s.Info().Metadata["name_source"]
	if n := m.s.Info().Name; title == "" && n != "" && (src == "user" || (src == "auto" && m.s.Config("background") == "true")) {
		title = term.Sanitize(n, term.Inline)
	}
	// Until the session has such a name, the agent it runs as: Claude
	// Code 2.1.358 (live, captures cc-2.1.358/session-marks) draws
	// `──── claude ─` over the prompt of a task the agents view started
	// and `──── rev ─` under `--agent rev`, then `──── ok. ─` once the
	// model has labelled a background session, or the name /rename
	// gave. sxh writes its own name for Claude Code's "claude".
	if title == "" && m.comp.RuleTitle() == "" {
		title = term.Sanitize(state.SessionAgent(m.s.Info()), term.Inline)
	}
	if m.comp.RuleTitle() == "" {
		for _, fn := range ruleTexts {
			if t := fn(m); t != "" && w-term.Width(title)-term.Width(t) >= 12 {
				if title != "" {
					title += "  "
				}
				title += t
			}
		}
	}
	rule := layout.TitledRule(w, m.g.Rule, title)
	label := m.comp.RuleLabel()
	if sl := m.cfg.sl.cfg; sl.Enabled() && sl.HideVimModeIndicator {
		label = "" // statusLine.hideVimModeIndicator: the script shows vim.mode
	}
	if label != "" && w-term.Width(title) >= term.Width(label)+12 {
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
	c := statusline.Ctx{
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
		Busy:          m.busy() || m.shellHolding(),
		Chord:         m.keys.PendingKeys(m.now),
		Role:          string(m.o.Role),
		Input:         m.comp.Mode(),
		Value:         m.statusValue,
	}
	c.ToastLead, c.ToastTone = m.toasts.Lead()
	return c
}

// StatusCtx returns the footer context (for features drawing footer-like
// rows, such as a focused footer).
func (m *Model) StatusCtx() statusline.Ctx { return m.statusCtx() }

// screenView draws a full-screen dialog (the hub). A dialog that also
// implements Cursor places the terminal cursor.
func (m *Model) screenView(d dialogs.Dialog, w, h int) ([]string, *[2]int) {
	env := m.env()
	lines := layout.Fit(m.againRows(d, d.View(env, w, h)), w, h)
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
	if t := m.optimistic(); t != "" {
		out = append(out, transcript.UserPrompt(t, w, m.trOptions(), transcript.UserPromptStyle{Glyph: true, MaxLines: 3})...)
		out = append(out, "")
	}
	if rows := m.queueRows(w); len(rows) > 0 {
		out = append(out, rows...)
		out = append(out, "")
	}
	// The spinner row stays while answer text streams (Claude Code
	// 2.1.358, live; 2.1.341 dropped it).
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

// liveOverPane reports that the live area keeps its rows above a modal
// pane: Claude Code 2.1.341 (live) keeps the spinner, the queued prompts
// and the tip above a slash-command dialog or the /btw pane opened while
// a turn runs, and hides them while the turn waits for the user (a
// permission request, a question).
func (m *Model) liveOverPane() bool {
	return m.busy() && !m.awaitingUser()
}

// awaitingUser reports a request waiting for the user's answer: a
// permission, a question or another interaction of this session.
func (m *Model) awaitingUser() bool {
	return len(m.s.PendingApprovals()) > 0 || len(state.PendingInteractions(m.s)) > 0 || waitingCount(m.s) > 0 || m.paneRequestWaiting()
}

// paneLive is the live area drawn above a modal pane.
func (m *Model) paneLive(w int) []string {
	live := m.liveArea(w, !m.liveOverPane())
	// The pane's rule follows the last row, with or without a turn:
	// Claude Code 2.1.353 (live, /btw and /model over a conversation
	// longer than the screen; captures cc-2.1.353/btw) leaves no blank
	// row between the conversation's last row and the rule.
	for len(live) > 0 && live[len(live)-1] == "" {
		live = live[:len(live)-1]
	}
	if len(live) == 0 && m.requestPaneOnTop() {
		// A request of the turn (a permission prompt, a question) keeps
		// one empty row above its rule (Claude Code 2.1.358, live: Bash
		// and Write prompts and AskUserQuestion over a conversation
		// longer than the screen; /model there has none).
		live = []string{""}
	}
	return live
}

// requestPaneOnTop reports that the top pane is a request of the
// session waiting for the user (not a dialog opened over one).
func (m *Model) requestPaneOnTop() bool {
	if m.s == nil || m.paneRequestWaiting() {
		return false
	}
	d := m.dlg.Top()
	if d == nil || d.Placement() != dialogs.Pane {
		return false
	}
	id := d.ID()
	for _, a := range m.s.PendingApprovals() {
		if dialogs.PermissionID(a.ID) == id {
			return true
		}
	}
	for _, in := range state.PendingInteractions(m.s) {
		if dialogs.QuestionID(in.ID) == id {
			return true
		}
	}
	return false
}

// paneRequestWaiting reports a pane (a permission request, a question)
// under the top pane.
func (m *Model) paneRequestWaiting() bool {
	ds := m.dlg.All()
	for _, d := range ds[:max(len(ds)-1, 0)] {
		if d.Placement() == dialogs.Pane {
			return true
		}
	}
	return false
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

// RuleText adds a label to the right of the composer's top rule, after
// the session name (Claude Code's topBorderText: the effort label).
type RuleText func(m *Model) string

var ruleTexts []RuleText

// RegisterRuleText adds a composer rule label. Call from init().
func RegisterRuleText(fn RuleText) { ruleTexts = append(ruleTexts, fn) }

// TitleDecorator rewrites the terminal title (extension seam: badges).
type TitleDecorator func(m *Model, title string) string

var titleDecorators []TitleDecorator

// RegisterTitleDecorator adds a title decorator. Call from init().
func RegisterTitleDecorator(d TitleDecorator) { titleDecorators = append(titleDecorators, d) }

// spinnerRow is `✽ Unfurling… (41s · ↓ 1.2k tokens · thinking)`, drawn by
// statusline.SpinnerRow. Elapsed is server-based; tokens only from real
// usage; the interrupt hint is in the footer (design §4.4).
func (m *Model) spinnerRow(w int) string {
	return m.spinner().Render(w)
}

// tooSmallView draws a terminal with no cell to draw in: nothing.
func (m *Model) tooSmallView(w, h int) []string { return layout.Fit(nil, w, h) }

// maxProseWidth is maxProseWidth: an integer of at least 40 (anything
// else is the full width).
func (m *Model) maxProseWidth() int {
	raw, ok := m.prefs.Raw(prefs.MaxProseWidth)
	if !ok {
		return 0
	}
	var n float64
	if json.Unmarshal(raw, &n) != nil || n != float64(int(n)) || n < 40 {
		return 0
	}
	return int(n)
}
