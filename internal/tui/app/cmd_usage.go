package app

import (
	"math/rand/v2"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	cfgdlg "github.com/sxh-io/sxh/internal/tui/dialogs/config"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/dialogs/usageview"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/statusline"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /usage (aliases /cost, /stats; SESS-13, SESS-24, CMD-14) as Claude Code
// 2.1.337: the Settings dialog on its Usage tab (/usage, /cost) or its
// Stats tab (/stats). Usage is the session's "Session" block
// (session.usage with sub-agent sessions rolled in) and the spend limit
// line; Stats is the daemon-wide activity (runtime.usage {stats: true}).
// Closing keeps nothing (Claude Code's "Settings dialog dismissed" and
// "Stats dialog dismissed" are dropped in fullscreen).

// gateUsageStats is runtime.usage's stats aggregate (feature usage_stats).
const gateUsageStats = daemonlink.Gate("usage_stats")

// gateUsageAttribution is runtime.usage's attribution (feature
// usage_attribution, SESS-25).
const gateUsageAttribution = daemonlink.Gate("usage_attribution")

func init() {
	commands.Register(&commands.Command{
		Name: "usage", Aliases: []string{"cost", "stats"},
		Description: "Show session cost, plan usage, and activity stats",
		Gate:        string(daemonlink.GateUsage),
		Run: func(h commands.Host, _ string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			name := m.invokedName("usage")
			tab := "Usage"
			if name == "stats" {
				tab = "Stats"
			}
			return m.openSettings(name, tab)
		},
	})
	RegisterConfigTab("Usage", 30, func(m *Model) cfgdlg.TabView { return &usageTab{m: m} })
	RegisterConfigTab("Stats", 40, func(m *Model) cfgdlg.TabView {
		if !m.o.Caps.Gate(gateUsageStats) {
			return nil
		}
		return &statsTab{m: m}
	})
}

// invokedCommand is the name a command was typed with (an alias such as
// /stats), set by runCommand.
type invokedCommand struct{ name string }

func (m *Model) setInvoked(name string) {
	feature[invokedCommand](m, "invoked_command").name = strings.ToLower(name)
}

// invokedName is the name the running command was typed with (def when
// unknown).
func (m *Model) invokedName(def string) string {
	if n := feature[invokedCommand](m, "invoked_command").name; n != "" {
		return n
	}
	return def
}

// usageTab is Claude Code's Usage tab: the bold "Session" title over the
// dim Session block, then the spend limit line.
type usageTab struct {
	linesTab
	m     *Model
	u     *usageview.Usage
	err   error
	asked bool
	// attr is runtime.usage's attribution (nil while it loads or without
	// the gate); week shows the 7-day period.
	attr    *usageview.Attribution
	attrErr error
	week    bool
	fixed   bool
}

// Activate loads session.usage the first time the tab shows.
func (t *usageTab) Activate() tea.Cmd {
	if t.asked || !t.m.o.Caps.Gate(daemonlink.GateUsage) {
		return nil
	}
	t.asked = true
	p := map[string]any{"session_id": t.m.sid(), "include_children": true}
	load := call(t.m, "session.usage", p, func(m *Model, u usageview.Usage, err error) tea.Cmd {
		if err != nil {
			t.err = err
			return nil
		}
		t.u = &u
		return nil
	})
	if !t.m.o.Caps.Gate(gateUsageAttribution) {
		return load
	}
	type attrResult struct {
		Attribution *usageview.Attribution `json:"attribution"`
	}
	attr := call(t.m, "runtime.usage", map[string]any{"attribution": true, "session_id": t.m.sid()},
		func(m *Model, r attrResult, err error) tea.Cmd {
			t.attrErr = err
			if err == nil && r.Attribution != nil {
				t.attr = r.Attribution
			} else if err == nil {
				t.attr = &usageview.Attribution{}
			}
			return nil
		})
	return tea.Batch(load, attr)
}

// attrShows is Claude Code's U: either period has something to show
// (the d, w and f keys are active only then).
func (t *usageTab) attrShows() bool {
	return t.attr != nil && (t.attr.Day.Shows() || t.attr.Week.Shows())
}

func (t *usageTab) period() usageview.AttrWindow {
	if t.week {
		return t.attr.Week
	}
	return t.attr.Day
}

// fix is Claude Code's settings:fixUsage: the dialog closes, the switch
// commands run, then the request to fix the rest is sent.
func (t *usageTab) fix() tea.Cmd {
	f := usageview.FixFor(t.period().Recommendations)
	if f == nil || t.fixed {
		return nil
	}
	t.fixed = true
	cmds := []tea.Cmd{dialogs.Close(cfgdlg.ID, "")}
	for _, msg := range f.Messages {
		if strings.HasPrefix(msg, "/") && !strings.Contains(msg, "\n") {
			name, args, _ := strings.Cut(strings.TrimPrefix(msg, "/"), " ")
			cmds = append(cmds, t.m.runCommand(name, args))
			continue
		}
		cmds = append(cmds, t.m.sendPrompt(msg, t.m.busy()))
	}
	return inOrder(cmds...)
}

// inOrder runs cmds one after another (each daemon call completes
// before the next starts: the switch is applied before the request is
// sent), then delivers their messages in order.
func inOrder(cmds ...tea.Cmd) tea.Cmd {
	return func() tea.Msg {
		var out tea.BatchMsg
		for _, c := range cmds {
			if c == nil {
				continue
			}
			msg := c()
			out = append(out, func() tea.Msg { return msg })
		}
		return out
	}
}

func (t *usageTab) attrKey(key string) (bool, tea.Cmd) {
	if !t.attrShows() {
		return false, nil
	}
	switch key {
	case "d":
		t.week = false
		return true, nil
	case "w":
		t.week = true
		return true, nil
	case "f":
		return true, t.fix()
	}
	return false, nil
}

func (t *usageTab) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	return t.attrKey(msg.String())
}

func (t *usageTab) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if ok, cmd := t.attrKey(key); ok {
		return true, cmd
	}
	return t.linesTab.HandleAction(env, a, key)
}

// Hint adds Claude Code's "f to fix this · d to show day · w to show
// week" while attribution shows.
func (t *usageTab) Hint(multi, narrow bool) string {
	base := t.linesTab.Hint(multi, narrow)
	if !t.attrShows() || narrow {
		return base
	}
	var keys []string
	if f := usageview.FixFor(t.period().Recommendations); f != nil && !t.fixed {
		keys = append(keys, "f to "+usageview.FixHint(len(f.Keys), len(t.period().Recommendations)))
	}
	keys = append(keys, "d to show day", "w to show week")
	return strings.Join(keys, " · ") + " · " + base
}

// attributionLines is the attribution section below the Session block.
func (t *usageTab) attributionLines(env dialogs.Env, w int) []string {
	switch {
	case !t.m.o.Caps.Gate(gateUsageAttribution):
		return nil
	case t.attrErr != nil:
		return append(append([]string{""}, usageview.AttrTitle(env, false)...), kit.Para(env, t.attrErr.Error(), w, 2, theme.Subtle)...)
	case t.attr == nil:
		return append(append([]string{""}, usageview.AttrTitle(env, true)...), "  "+kit.Dim(env, "Scanning local sessions…"))
	case !t.attrShows():
		return nil
	}
	return append([]string{""}, usageview.AttributionLines(env, t.period(), t.week, t.m.clock.Now(), w)...)
}

func (t *usageTab) block() []string {
	now := t.m.clock.Now()
	if t.u != nil {
		u := *t.u
		u.Now = now
		u.WallMS = max(u.WallMS, t.m.attachedFor(now))
		return usageview.SessionBlock(u)
	}
	// Without session.usage: the totals usage.recorded carries.
	u := usageview.Usage{}
	if tot := state.SessionTotals(t.m.s); tot != nil {
		u.Totals, u.APIMS = *tot, tot.APIMS
	}
	u.PromptCache = state.SessionPromptCache(t.m.s)
	u.Now = now
	u.WallMS = t.m.attachedFor(now)
	return usageview.SessionBlock(u)
}

// attachState is when this client first saw each session: Claude Code's
// "Total duration (wall)" counts from the session's start in this
// process (live 2.1.341: the time since launch with no turn yet), so
// sxh counts from the attach when that is longer than the session's
// turns.
type attachState struct{ at map[string]time.Time }

func init() {
	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd {
		st := feature[attachState](m, "usage.attach")
		if sid := m.sid(); sid != "" {
			if st.at == nil {
				st.at = map[string]time.Time{}
			}
			if _, ok := st.at[sid]; !ok {
				st.at[sid] = m.clock.Now()
			}
		}
		return nil
	})
}

// attachedFor is the time since this client attached to the session, in
// milliseconds (0 when unknown).
func (m *Model) attachedFor(now time.Time) int64 {
	at, ok := feature[attachState](m, "usage.attach").at[m.sid()]
	if !ok || now.Before(at) {
		return 0
	}
	return now.Sub(at).Milliseconds()
}

func (t *usageTab) render(env dialogs.Env, w int) []string {
	out := []string{"  " + theme.Spec{Bold: true}.Render("Session")}
	switch {
	case t.asked && t.u == nil && t.err == nil:
		out = append(out, "  "+kit.Dim(env, "Loading usage…"))
	default:
		for _, l := range usageview.StyledWrapped(t.block(), w-2) {
			out = append(out, kit.Para(env, l, w, 2, theme.Text)...)
		}
		if t.err != nil {
			out = append(out, kit.Para(env, "Couldn't load usage data: "+t.err.Error(), w, 2, theme.Error)...)
		}
	}
	now := t.m.clock.Now()
	limits := state.SessionRateLimits(t.m.s, now)
	if t.u != nil && t.u.RateLimits != nil {
		limits = limits[:0]
		for _, l := range t.u.RateLimits {
			if l.ResetsAt == nil || now.Unix() < *l.ResetsAt {
				limits = append(limits, l)
			}
		}
	}
	if lines := usageview.LimitLines(limits, now, func(at, now time.Time) string { return statusline.ResetTime(at, now, true) }); len(lines) > 0 {
		out = append(out, "", "  "+theme.Spec{Bold: true}.Render("Limits"))
		for _, l := range lines {
			out = append(out, kit.Para(env, l, w, 2, theme.Subtle)...)
		}
	}
	out = append(out, "", "  "+kit.Dim(env, usageview.SpendLimit))
	return append(out, t.attributionLines(env, w)...)
}

func (t *usageTab) Lines(env dialogs.Env, w, h int) []string {
	t.lines = t.render
	return t.linesTab.Lines(env, w, h)
}

func (t *usageTab) Height(env dialogs.Env, w int) int { return len(t.render(env, w)) }

// statsTab is Claude Code's Stats tab: the activity of every session on
// the daemon over a date range that "r" cycles.
type statsTab struct {
	linesTab
	m       *Model
	data    *usageview.StatsUsage
	err     error
	loading bool
	asked   bool
	rng     int
	fact    string
	// Claude Code 2.1.341's sub-tabs (live): Overview and Models under
	// the header; ↓ moves the focus to them (←/→ then switch them, r
	// cycles the dates), ↑ gives it back to the header.
	sub   int
	inner bool
	flash string
}

// ContentFocused: the focus is on the sub-tabs (the header is drawn blurred).
func (t *statsTab) ContentFocused() bool { return t.inner }

func (t *statsTab) Activate() tea.Cmd {
	if t.asked {
		return nil
	}
	t.asked = true
	return t.load()
}

// statsZone is the IANA name of the local zone ("" when unknown: the
// daemon then uses UTC).
func statsZone() string {
	if z := time.Local.String(); z != "" && z != "Local" {
		return z
	}
	return ""
}

func (t *statsTab) load() tea.Cmd {
	t.loading = true
	p := map[string]any{"stats": true}
	if s := usageview.Ranges[t.rng].Since; s != "" {
		p["since"] = s
	}
	if z := statsZone(); z != "" {
		p["timezone"] = z
	}
	rng := t.rng
	return call(t.m, "runtime.usage", p, func(m *Model, r usageview.StatsUsage, err error) tea.Cmd {
		if rng != t.rng {
			return nil
		}
		t.loading = false
		if err != nil {
			t.err = err
			return nil
		}
		t.err = nil
		t.data = &r
		t.fact = ""
		if facts := usageview.FunFacts(r.RuntimeUsage, r.Stats); len(facts) > 0 {
			t.fact = facts[rand.IntN(len(facts))]
		}
		return nil
	})
}

func (t *statsTab) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	return t.key(env, msg.String())
}

// key handles r (cycle the dates) and ctrl+s (copy) on the sub-tabs.
func (t *statsTab) key(env dialogs.Env, k string) (bool, tea.Cmd) {
	if !t.inner || t.data == nil || t.empty() {
		return false, nil
	}
	switch k {
	case "r":
		t.rng = (t.rng + 1) % len(usageview.Ranges)
		return true, t.load()
	case "ctrl+s":
		// Claude Code copies a picture of the stats; a terminal
		// clipboard carries text, so sxh copies the lines as text.
		text := term.StripANSI(strings.Join(t.render(env, 100), "\n"))
		t.flash = "Stats copied to clipboard"
		return true, tea.SetClipboard(text)
	}
	return false, nil
}

func (t *statsTab) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	t.flash = ""
	if ok, cmd := t.key(env, key); ok {
		return true, cmd
	}
	if t.data == nil || t.err != nil {
		return t.linesTab.HandleAction(env, a, key)
	}
	switch a {
	case keymap.SelectNext:
		if !t.inner {
			t.inner = true
			return true, nil
		}
	case keymap.SelectPrev:
		if t.inner && t.offset == 0 {
			t.inner = false
			return true, nil
		}
	case keymap.TabsPrev, keymap.TabsNext:
		if t.inner && !t.empty() {
			t.sub = 1 - t.sub
			t.offset = 0
			return true, nil
		}
		return false, nil
	}
	return t.linesTab.HandleAction(env, a, key)
}

// subTabs is the " Overview   Models" row: the chosen one bold reverse
// while the header has the focus, bold black on the accent colour once
// the focus is on it.
func (t *statsTab) subTabs(env dialogs.Env) string {
	var b strings.Builder
	b.WriteString("  ")
	for i, l := range []string{"Overview", "Models"} {
		if i == t.sub {
			sp := theme.Spec{Bold: true, Reverse: true}
			if t.inner && env.Theme.Colorful() {
				sp = theme.Spec{Bold: true, FG: ansi.IndexedColor(16), BG: env.Theme.Spec(theme.Accent).FG}
			}
			b.WriteString(sp.Render(" " + l + " "))
		} else {
			b.WriteString(" " + l + " ")
		}
		b.WriteString(" ")
	}
	return b.String()
}

func (t *statsTab) render(env dialogs.Env, w int) []string {
	switch {
	case t.err != nil:
		return append([]string{"  " + env.Theme.Render(theme.Error, "Couldn't load stats")},
			kit.Para(env, t.err.Error(), w, 2, theme.Subtle)...)
	case t.data == nil:
		return []string{"  Loading your sxh stats…"}
	case t.empty():
		return []string{"  No stats yet", "  " + kit.Dim(env, "Stats appear after your first conversation")}
	}
	v := usageview.StatsView{Usage: t.data, Range: t.rng, Fact: t.fact, Now: t.m.now}
	out := []string{t.subTabs(env), ""}
	if t.sub == 1 {
		out = append(out, usageview.ModelsLines(env, v, w)...)
	} else {
		out = append(out, usageview.StatsLines(env, v, w)...)
	}
	if t.flash != "" {
		out = append(out, "", "  "+env.Theme.Render(theme.Success, t.flash))
	}
	return out
}

// empty: nothing to show yet ("No stats yet").
func (t *statsTab) empty() bool {
	return t.data != nil && t.err == nil && t.rng == 0 && (t.data.Stats == nil || t.data.Stats.Sessions == 0) && t.data.Sessions == 0
}

func (t *statsTab) Lines(env dialogs.Env, w, h int) []string {
	t.lines = t.render
	return t.linesTab.Lines(env, w, h)
}

func (t *statsTab) Height(env dialogs.Env, w int) int { return len(t.render(env, w)) }

// Hint is Claude Code 2.1.341's (live): "↓ to navigate · ←/→ to switch ·
// esc to close" while the header has the focus, "↑ to navigate · ←/→ to
// switch · r to cycle dates · ctrl+s to copy · esc to close" on the
// sub-tabs.
func (t *statsTab) Hint(multi, narrow bool) string {
	switch {
	case t.data == nil || t.err != nil:
		if multi {
			return "←/→ to switch · esc to close"
		}
		return "esc to close"
	case t.empty() && t.inner:
		// Claude Code 2.1.341 (live, a fresh home): ↓ still moves the
		// focus off the header, with no dates to cycle or stats to copy.
		return "↑ to navigate · ←/→ to switch · esc to close"
	case t.empty():
		return "←/→ to switch · esc to close"
	case narrow && t.inner:
		return "↑ · ←/→ · r · Esc"
	case narrow:
		return "↓ · ←/→ · Esc"
	case t.inner:
		return "↑ to navigate · ←/→ to switch · r to cycle dates · ctrl+s to copy · esc to close"
	}
	return "↓ to navigate · ←/→ to switch · esc to close"
}
