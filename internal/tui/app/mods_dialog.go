package app

// Mods (area 5): the hot-reload question (Claude Code 2.1.339 captures
// 44, 45, 46). When Claude writes a mod in a session whose permission
// mode does not turn hot-reloading on by itself, the daemon asks; the
// dialog takes the prompt's place:
//
//	  Ask · Mods
//
//	  │ Turn on the mods Claude writes in this session?
//	  │ They'll load now, and they'll reload whenever they change.
//
//	  ❯ 1. How does this work?
//	    2. Turn them on
//	    3. Not now
//	       New and changed mods load without asking the next time this session starts.
//
//	  ↑/↓ to navigate · Enter to select · Esc to cancel

import (
	"encoding/json"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

const modsHotReloadID = "mods:hot-reload"

// Texts of the question.
const (
	HotReloadQuestion = "Turn on the mods Claude writes in this session?"
	hotReloadNow      = "They'll load now, and they'll reload whenever they change."
	hotReloadInTurn   = "They'll load when this turn ends, and they'll reload whenever they change."
	hotReloadHow      = "How does this work?"
	hotReloadOn       = "Turn them on"
	hotReloadNotNow   = "Not now"
	hotReloadNotNote  = "New and changed mods load without asking the next time this session starts."
)

// hotReloadExplained is the body after "How does this work?" (capture 45).
var hotReloadExplained = []string{
	"A mod is a small program that changes how Claude looks or behaves here.",
	"Claude wrote these mods, and they run with the same access you have.",
	"If you turn them on, they'll load now and reload whenever they change.",
	"That lasts for the rest of this session, even if it restarts.",
	"If you choose Not now, nothing new will load until this session next starts.",
	"You can see what's loaded, and turn it off, with /plugin.",
}

// modsHotReloadAnswer is the person's choice: "on" or "not_now".
type modsHotReloadAnswer struct{ answer string }

type hotReloadDialog struct {
	inTurn  bool
	how     bool
	sel     *dialogs.Select
	decided bool
}

func newHotReloadDialog(inTurn bool) *hotReloadDialog {
	return &hotReloadDialog{inTurn: inTurn, sel: dialogs.NewSelect([]dialogs.Option{
		{Label: hotReloadHow, Value: "how"},
		{Label: hotReloadOn, Value: "on"},
		{Label: hotReloadNotNow, Value: "not_now", Description: hotReloadNotNote},
	})}
}

func (d *hotReloadDialog) ID() string                   { return modsHotReloadID }
func (d *hotReloadDialog) Placement() dialogs.Placement { return dialogs.Pane }
func (d *hotReloadDialog) Modal() bool                  { return true }
func (d *hotReloadDialog) Contexts() []keymap.Context   { return []keymap.Context{keymap.Select} }

func (d *hotReloadDialog) HandleAction(_ dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	switch d.sel.Action(a, key) {
	case dialogs.SelectNone:
		return false, nil
	case dialogs.SelectCancel:
		return true, d.answer("not_now", false)
	case dialogs.SelectChosen:
		o, _ := d.sel.Current()
		if o.Value == "how" {
			d.how = true
			return true, nil
		}
		return true, d.answer(o.Value, true)
	}
	return true, nil
}

func (d *hotReloadDialog) answer(v string, _ bool) tea.Cmd {
	if d.decided {
		return nil
	}
	d.decided = true
	return tea.Batch(dialogs.Close(modsHotReloadID, ""), func() tea.Msg { return modsHotReloadAnswer{v} })
}

func (d *hotReloadDialog) HandleKey(dialogs.Env, tea.KeyPressMsg) (bool, tea.Cmd) { return true, nil }
func (d *hotReloadDialog) Sync(dialogs.Env, state.Change) tea.Cmd                 { return nil }

func (d *hotReloadDialog) body() []string {
	if d.how {
		return hotReloadExplained
	}
	if d.inTurn {
		return []string{hotReloadInTurn}
	}
	return []string{hotReloadNow}
}

func (d *hotReloadDialog) lines(env dialogs.Env, w int) []string {
	th, g := env.Theme, env.Glyphs
	bar := theme.Spec{Faint: true}.Render(g.Bar)
	out := []string{"  " + theme.Spec{Bold: true}.Render("Ask") + th.Render(theme.Subtle, " "+g.Sep+" ") + "Mods", ""}
	room := max(w-4, 8)
	for _, l := range term.Wrap(HotReloadQuestion, room) {
		out = append(out, "  "+bar+" "+l)
	}
	for _, para := range d.body() {
		for _, l := range term.Wrap(para, room) {
			if d.how {
				out = append(out, "  "+bar+" "+l)
			} else {
				out = append(out, "  "+bar+" "+th.Render(theme.Subtle, l))
			}
		}
	}
	out = append(out, "")
	for _, l := range d.sel.View(th, g, max(w-1, 8)) {
		out = append(out, " "+l)
	}
	out = append(out, "", "  "+th.Render(theme.Subtle, "↑/↓ to navigate · Enter to select · Esc to cancel"))
	return out
}

func (d *hotReloadDialog) View(env dialogs.Env, w, h int) []string {
	rule := strings.Repeat(env.Glyphs.Rule, max(w, 1))
	out := append([]string{rule}, d.lines(env, w)...)
	if h > 0 && len(out) > h {
		out = append(out[:1], out[len(out)-h+1:]...)
	}
	for i, l := range out {
		out[i] = term.Truncate(l, w)
	}
	return out
}

func (d *hotReloadDialog) Height(env dialogs.Env, w int) int { return 1 + len(d.lines(env, w)) }

// modsAskHotReload opens the question (once).
func (m *Model) modsAskHotReload(q daemonlink.ModsHotReloadQuestion) {
	if m.dlg.Get(modsHotReloadID) != nil {
		return
	}
	modsOf(m).hotReload = q.QuestionID
	m.dlg.Push(newHotReloadDialog(q.InTurn))
	m.comp.CloseMenu()
}

// modsHotReloadClosed: some client answered; the question goes.
func (m *Model) modsHotReloadClosed(questionID string) {
	u := modsOf(m)
	if u.hotReload == "" || u.hotReload == questionID {
		m.dlg.Remove(modsHotReloadID)
		u.hotReload = ""
	}
}

func init() {
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(modsHotReloadAnswer); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd { return m.modsHotReloadAnswered(msg.(modsHotReloadAnswer).answer) }
	})
}

// modsHotReloadAnswered tells the daemon; it writes the row
// `∷ Mods: Turn on the mods Claude writes in this session? → Turn them
// on` (or `→ Not now`, also for Esc) and sends mods.hot_reload_answered.
func (m *Model) modsHotReloadAnswered(answer string) tea.Cmd {
	u := modsOf(m)
	qid := u.hotReload
	u.hotReload = ""
	link, ctx, sid := m.o.Link, m.ctx, m.sid()
	return func() tea.Msg {
		_ = daemonlink.ModsHotReloadAnswer(ctx, link, sid, qid, answer)
		return nil
	}
}

// modsNotice adds a `∷ <plugin>: <text>` row of this client.
func (m *Model) modsNotice(plugin, text string) {
	var seq int64
	if items := m.s.Items(); len(items) > 0 {
		seq = items[len(items)-1].Seq
	}
	content, _ := json.Marshal(daemonlink.ModsNotice{Plugin: plugin, Text: text})
	it := state.Item{ID: "mod-notice-local-" + newQueryID(), SessionID: m.sid(), Type: itemModNotice,
		Content: content, Seq: seq, CreatedAt: m.now}
	m.tr.Sync(m.s, m.s.PutLocalItem(&it))
	m.tr.Bottom()
}
