package app

// Mods (area 5): what the mods draw on the screen. The view hooks in
// view.go call modsLive (the inline pane and the band above the prompt),
// modsOverlay (the toast box), modsSide and modsJoin (the docked pane)
// and modsUnderPrompt (status lines and the StatusLine site).

import (
	"cmp"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/mods"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// Render sites the TUI draws.
const (
	siteBand       = "AbovePrompt"
	sitePane       = "Pane"
	siteStatusLine = "StatusLine"
	siteWelcome    = "Welcome"
	sitePlaced     = "Placed"
	siteBeside     = "BesidePrompt"
	siteUnderlay   = "Underlay"
	bandRequestID  = "AbovePrompt"
)

// modsPlan is where the mods' surfaces go at w×h.
type modsPlan struct {
	w, h   int
	cw     int        // the transcript's width
	dock   *mods.Pane // the pane docked on the right
	inline *mods.Pane // the pane above the prompt
}

func (m *Model) modsPlan(w, h int) modsPlan {
	p := modsPlan{w: w, h: h, cw: w}
	if !m.modsOn() {
		return p
	}
	seated := modsOf(m).st.Seated()
	if len(seated) == 0 {
		return p
	}
	if cw := mods.DockSplit(w); cw > 0 {
		p.dock, p.cw = seated[0], cw
	} else {
		p.inline = seated[0]
	}
	return p
}

// siteReq is one site to draw.
type siteReq struct {
	key mods.SiteKey
	req daemonlink.ModsRenderRequest
}

func (m *Model) site(component, requestID, plugin string, props map[string]any, vp *daemonlink.ModsViewport) siteReq {
	return siteReq{
		key: mods.SiteKey{Component: component, RequestID: requestID, Plugin: plugin, Props: mods.Digest([]any{props, vp})},
		req: daemonlink.ModsRenderRequest{SessionID: m.sid(), Surface: "terminal", Component: component,
			RequestID: requestID, Plugin: plugin, Props: props, Viewport: vp},
	}
}

// bandSite is the band's request at transcript width cw.
func (m *Model) bandSite(p modsPlan) (siteReq, bool) {
	st := modsOf(m).st
	if !st.Hooked(siteBand) || p.inline != nil {
		return siteReq{}, false
	}
	props := map[string]any{"maxRows": mods.BandMaxRows, "bodyColumns": mods.BandColumns(p.cw),
		"isWorking": m.busy(), "hasSurvey": false, "isCollapsed": st.Collapsed,
		// True while the person has given the band the keyboard (AbovePrompt's
		// isFocused in Claude Code's claude-code.d.ts).
		"isFocused": st.Focus.Area == "band"}
	return m.site(siteBand, bandRequestID, "", props, &daemonlink.ModsViewport{Columns: p.cw, Rows: p.h, IsFullscreen: true}), true
}

// paneGeom is a seated pane's body size.
func (m *Model) paneGeom(p modsPlan, pane *mods.Pane) (placement string, bodyW, bodyRows int, vp *daemonlink.ModsViewport) {
	if pane == p.dock {
		return "dock", p.w - p.cw - 1, max(m.modsUpperRows(p)-1, 1), &daemonlink.ModsViewport{Columns: p.cw, Rows: p.h, IsFullscreen: true}
	}
	return "inline", mods.InlineBodyColumns(p.w), mods.InlineBodyRows(p.h, pane.Rows), &daemonlink.ModsViewport{Columns: p.w, Rows: p.h, IsFullscreen: true}
}

// modsUpperRows is how many rows stand above the prompt's rule (the
// docked pane's height): the screen less the prompt's rules and lines,
// the rows under it and the footer.
func (m *Model) modsUpperRows(p modsPlan) int {
	lines, _, _ := m.comp.View(p.w, max(3, p.h/3))
	rows := p.h - 2 - len(lines) - 1 - len(modsOf(m).st.Statuses())
	return max(rows, 1)
}

func (m *Model) paneSite(p modsPlan, pane *mods.Pane) (siteReq, bool) {
	if !modsOf(m).st.HookedFor(sitePane, pane.ID) {
		return siteReq{}, false
	}
	placement, bodyW, bodyRows, vp := m.paneGeom(p, pane)
	st := modsOf(m).st
	focused := st.Focus.Area == "pane" && st.Focus.Pane == pane.ID
	props := map[string]any{"title": pane.Title, "placement": placement, "bodyColumns": bodyW, "isFocused": focused,
		"scroll": map[string]any{"offset": pane.Scroll, "bodyRows": bodyRows}}
	return m.site(sitePane, pane.ID, pane.Plugin, props, vp), true
}

func (m *Model) statusLineSite(w int) (siteReq, bool) {
	if !modsOf(m).st.Hooked(siteStatusLine) {
		return siteReq{}, false
	}
	var text any
	if last := m.cfg.sl.last; last != nil && last.Text != "" {
		text = last.Text
	}
	return m.site(siteStatusLine, "", "", map[string]any{"text": text}, &daemonlink.ModsViewport{Columns: w, Rows: m.h, IsFullscreen: true}), true
}

// modsSites lists the sites drawn now.
func (m *Model) modsSites() []siteReq {
	if m.w <= 0 || m.h <= 0 {
		return nil
	}
	p := m.modsPlan(m.w, m.h)
	var out []siteReq
	if s, ok := m.bandSite(p); ok && !modsOf(m).st.Collapsed {
		out = append(out, s)
	}
	for _, pane := range []*mods.Pane{p.dock, p.inline} {
		if pane == nil {
			continue
		}
		if s, ok := m.paneSite(p, pane); ok {
			out = append(out, s)
		}
	}
	if s, ok := m.statusLineSite(m.w); ok {
		out = append(out, s)
	}
	if s, ok := m.welcomeSite(p.cw); ok {
		out = append(out, s)
	}
	if s, ok := m.besideSite(m.w, m.h); ok {
		out = append(out, s)
	}
	out = append(out, m.placedSites(p.cw)...)
	return out
}

// modsFetch asks the daemon for the drawings not answered yet.
func (m *Model) modsFetch() tea.Cmd {
	u := modsOf(m)
	if !u.listed || len(u.st.Sites) == 0 {
		return m.modsClientEvents()
	}
	if m.w != u.lastW {
		m.modsReseat()
	}
	var cmds []tea.Cmd
	for _, s := range m.modsSites() {
		_, _, ask := u.st.Answer(s.key)
		if !ask {
			continue
		}
		u.st.Asked(s.key)
		cmds = append(cmds, m.modsRender(s))
	}
	cmds = append(cmds, m.modsClientEvents())
	return tea.Batch(cmds...)
}

func (m *Model) modsRender(s siteReq) tea.Cmd {
	link, ctx := m.o.Link, m.ctx
	return func() tea.Msg {
		ans, err := daemonlink.ModsRender(ctx, link, s.req)
		return later(func(m *Model) tea.Cmd {
			st := modsOf(m).st
			if err != nil {
				st.Failed(s.key)
				return nil
			}
			a, derr := mods.DecodeAnswer(ans)
			if derr != nil {
				st.Failed(s.key)
				return nil
			}
			st.Put(s.key, a)
			if s.key.Component == siteWelcome || s.key.Component == sitePlaced {
				m.modsTranscriptSites(m.modsPlan(m.w, m.h).cw)
			}
			return nil
		})
	}
}

// modsCtx is a drawing context for plugin's tree.
func (m *Model) modsCtx(plugin string, site mods.Site) mods.Ctx {
	u := modsOf(m)
	return mods.Ctx{Theme: m.th, Glyphs: m.g, Plugin: plugin, Hyperlinks: m.o.Term.Hyperlinks, Frame: u.frame,
		Client: func(n *mods.Node, w int) (*mods.Node, error) {
			s := site
			s.Plugin = cmp.Or(n.Plugin, s.Plugin, plugin)
			return u.clients.Draw(s, n, w)
		}}
}

// answer returns a site's drawing (nil: the engine's own).
func (m *Model) answer(s siteReq) *mods.Answer {
	a, _, _ := modsOf(m).st.Answer(s.key)
	if a == nil || a.Engine {
		return nil
	}
	return a
}

// modsBandDrawing is the band's drawing at transcript width cw: each
// plugin's row in chain order.
func (m *Model) modsBandDrawing(p modsPlan) *mods.Drawing {
	s, ok := m.bandSite(p)
	if !ok {
		return nil
	}
	a := m.answer(s)
	if a == nil {
		return nil
	}
	st := modsOf(m).st
	plugin := a.Plugin()
	c := m.modsCtx(plugin, mods.Site{Component: siteBand, RequestID: bandRequestID})
	if st.Focus.Area == "band" {
		c = st.Focus.Ctx(c)
	}
	d := mods.Draw(a.Tree, mods.BandColumns(p.cw), mods.BandMaxRows, c)
	if d.H == 0 {
		return nil
	}
	return d
}

// modsBandRows draws the band: the rows, `[-]` on the first, or the
// folded row.
func (m *Model) modsBandRows(p modsPlan) []string {
	st := modsOf(m).st
	if !st.Hooked(siteBand) || p.inline != nil {
		return nil
	}
	if st.Collapsed {
		return []string{mods.BandCollapsed(m.th, m.modsKeyText(actBandToggle, "ctrl+x ctrl+a"), p.cw)}
	}
	d := m.modsBandDrawing(p)
	if d == nil {
		return nil
	}
	return mods.BandRows(m.th, [][]string{d.Lines}, p.cw)
}

func (m *Model) modsKeyText(a keymap.Action, def string) string {
	ks := m.keys.KeysFor(keymap.Global, a)
	if len(ks) == 0 {
		return def
	}
	return keymap.FormatKeys(ks[0])
}

// modsPaneDrawing draws a seated pane's body.
func (m *Model) modsPaneDrawing(p modsPlan, pane *mods.Pane) (*mods.Drawing, int, int) {
	_, bodyW, bodyRows, _ := m.paneGeom(p, pane)
	s, ok := m.paneSite(p, pane)
	if !ok {
		return nil, bodyW, bodyRows
	}
	a := m.answer(s)
	if a == nil || a.Tree == nil {
		return nil, bodyW, bodyRows
	}
	st := modsOf(m).st
	plugin := cmp.Or(a.Plugin(), pane.Plugin)
	c := m.modsCtx(plugin, mods.Site{Plugin: plugin, Component: sitePane, RequestID: pane.ID})
	if st.Focus.Area == "pane" && st.Focus.Pane == pane.ID {
		c = st.Focus.Ctx(c)
	}
	// A fill Box (overflowY "scroll") takes the rows the rest leaves
	// and is the part that scrolls.
	c.Fill, c.FillScroll = bodyRows, pane.Scroll
	return mods.Draw(a.Tree, bodyW, 0, c), bodyW, bodyRows
}

// paneBody is the visible rows of a pane drawing, scrolled.
func paneBody(d *mods.Drawing, pane *mods.Pane, rows int) []string {
	if d == nil {
		return nil
	}
	if d.FillContent > 0 || d.FillRows > 0 {
		// The fill scrolled; the rest stays put.
		pane.Scroll = d.FillScroll
		return d.Lines[:min(rows, d.H)]
	}
	maxOff := max(d.H-rows, 0)
	pane.Scroll = min(max(pane.Scroll, 0), maxOff)
	end := min(pane.Scroll+rows, d.H)
	return d.Lines[pane.Scroll:end]
}

// modsLive adds the inline pane and the band to the rows above the
// prompt (before its trailing blank row).
func (m *Model) modsLive(live []string, cw, w int) []string {
	if !m.modsOn() {
		return live
	}
	p := m.modsPlan(w, m.h)
	var add []string
	if p.inline != nil {
		d, _, rows := m.modsPaneDrawing(p, p.inline)
		st := modsOf(m).st
		focused := st.Focus.Area == "pane" && st.Focus.Pane == p.inline.ID
		body := paneBody(d, p.inline, rows)
		if d != nil || !st.HookedFor(sitePane, p.inline.ID) {
			add = append(add, mods.InlinePane(m.th, m.g, body, w, focused)...)
		}
	}
	add = append(add, m.modsBandRows(p)...)
	if len(add) == 0 {
		return live
	}
	n := len(live)
	if n > 0 && live[n-1] == "" {
		out := append([]string{}, live[:n-1]...)
		if n == 1 {
			out = nil
		}
		out = append(out, add...)
		return append(out, "")
	}
	return append(append(live, add...), "")
}

// modsOverlay draws the toast box at the top right of the transcript
// column (capture 04: flush with its right edge, over the logo).
func (m *Model) modsOverlay(upper []string, cw int) []string {
	if !m.modsOn() {
		return upper
	}
	t := modsOf(m).st.CurrentToast(m.now, "")
	if t == nil {
		return upper
	}
	box := mods.ToastBox(m.th, t.Plugin, t.Text, cw)
	for i, row := range box {
		if i >= len(upper) {
			break
		}
		bw := term.Width(row)
		left := term.PadRight(term.Truncate(upper[i], cw-bw), cw-bw)
		upper[i] = left + row
	}
	return upper
}

// modsSide is the docked pane's columns (separator included) when one
// is docked; else side, the diff panel's.
func (m *Model) modsSide(w, side int) int {
	if !m.modsOn() {
		return side
	}
	p := m.modsPlan(w, m.h)
	if p.dock == nil {
		return side
	}
	return w - p.cw
}

// modsJoin puts the docked pane right of the rows above the prompt; ok
// false leaves them to the diff panel.
func (m *Model) modsJoin(upper []string, cw, side int) bool {
	if !m.modsOn() {
		return false
	}
	p := m.modsPlan(cw+side, m.h)
	if p.dock == nil || p.cw != cw {
		return false
	}
	d, bodyW, _ := m.modsPaneDrawing(p, p.dock)
	st := modsOf(m).st
	focused := st.Focus.Area == "pane" && st.Focus.Pane == p.dock.ID
	body := paneBody(d, p.dock, max(len(upper)-1, 1))
	rows := mods.DockRows(m.th, m.g, body, bodyW, len(upper), focused)
	for i := range upper {
		upper[i] = term.PadRight(term.Truncate(upper[i], cw), cw) + rows[i]
	}
	return true
}

// modsUnderPrompt are the rows under the prompt's bottom rule: each
// mod's status line (`⚠ <plugin>: <text>` in yellow, load order), then
// the StatusLine site's drawing.
func (m *Model) modsUnderPrompt(w int) []string {
	if !m.modsOn() {
		return nil
	}
	st := modsOf(m).st
	var out []string
	for _, s := range st.Statuses() {
		out = append(out, mods.StatusRow(m.th, m.g, s.Plugin, s.Text, w))
	}
	if s, ok := m.statusLineSite(w); ok {
		if a := m.answer(s); a != nil && a.Tree != nil {
			c := m.modsCtx(a.Plugin(), mods.Site{Component: siteStatusLine})
			// The engine's status line is the statusLine command's
			// output, which sxh draws at the footer's right.
			c.Engine = func(string, int) []string { return nil }
			d := mods.Draw(a.Tree, max(w-2, 1), 0, c)
			for _, l := range d.Lines {
				out = append(out, "  "+strings.TrimRight(l, " "))
			}
		}
	}
	return out
}

// modsFocusText publishes the focus for the footer: the mode line drops
// `(shift+tab to cycle)` while the band or a pane has the keys.
func init() {
	RegisterStatusValue("mods.focus", func(m *Model) string {
		if !m.modsOn() {
			return ""
		}
		return modsOf(m).st.Focus.Area
	})
	RegisterFrameHook(func(m *Model) tea.Cmd {
		if !m.modsOn() {
			return nil
		}
		u := modsOf(m)
		u.frame++
		if u.clients.Tick(m.now) {
			u.st.Gen++
		}
		return nil
	})
	RegisterDeadlineHook(func(m *Model) time.Time {
		if !m.modsOn() {
			return time.Time{}
		}
		return modsOf(m).clients.NextTick()
	})
}
