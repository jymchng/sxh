package app

import (
	"math/rand/v2"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	cfgdlg "github.com/sxh-io/sxh/internal/tui/dialogs/config"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/dialogs/usageview"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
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
}

// Activate loads session.usage the first time the tab shows.
func (t *usageTab) Activate() tea.Cmd {
	if t.asked || !t.m.o.Caps.Gate(daemonlink.GateUsage) {
		return nil
	}
	t.asked = true
	p := map[string]any{"session_id": t.m.sid(), "include_children": true}
	return call(t.m, "session.usage", p, func(m *Model, u usageview.Usage, err error) tea.Cmd {
		if err != nil {
			t.err = err
			return nil
		}
		t.u = &u
		return nil
	})
}

func (t *usageTab) block() []string {
	if t.u != nil {
		u := *t.u
		u.Now = t.m.clock.Now()
		return usageview.SessionBlock(u)
	}
	// Without session.usage: the totals usage.recorded carries.
	u := usageview.Usage{}
	if tot := state.SessionTotals(t.m.s); tot != nil {
		u.Totals, u.APIMS = *tot, tot.APIMS
	}
	u.PromptCache = state.SessionPromptCache(t.m.s)
	u.Now = t.m.clock.Now()
	return usageview.SessionBlock(u)
}

func (t *usageTab) render(env dialogs.Env, w int) []string {
	out := []string{"  " + theme.Spec{Bold: true}.Render("Session")}
	switch {
	case t.asked && t.u == nil && t.err == nil:
		out = append(out, "  "+kit.Dim(env, "Loading usage…"))
	default:
		for _, l := range t.block() {
			out = append(out, kit.Para(env, l, w, 2, theme.Subtle)...)
		}
		if t.err != nil {
			out = append(out, kit.Para(env, "Couldn't load usage data: "+t.err.Error(), w, 2, theme.Error)...)
		}
	}
	return append(out, "", "  "+kit.Dim(env, usageview.SpendLimit))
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
}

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
	if msg.String() == "r" && t.data != nil {
		t.rng = (t.rng + 1) % len(usageview.Ranges)
		return true, t.load()
	}
	return false, nil
}

func (t *statsTab) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if key == "r" && t.data != nil {
		t.rng = (t.rng + 1) % len(usageview.Ranges)
		return true, t.load()
	}
	return t.linesTab.HandleAction(env, a, key)
}

func (t *statsTab) render(env dialogs.Env, w int) []string {
	switch {
	case t.err != nil:
		return append([]string{"  " + env.Theme.Render(theme.Error, "Couldn't load stats")},
			kit.Para(env, t.err.Error(), w, 2, theme.Subtle)...)
	case t.data == nil:
		return []string{"  Loading your sxh stats…"}
	case t.rng == 0 && (t.data.Stats == nil || t.data.Stats.Sessions == 0) && t.data.Sessions == 0:
		return []string{"  No stats yet", "  " + kit.Dim(env, "Stats appear after your first conversation")}
	}
	return usageview.StatsLines(env, usageview.StatsView{Usage: t.data, Range: t.rng, Fact: t.fact, Now: t.m.now}, w)
}

func (t *statsTab) Lines(env dialogs.Env, w, h int) []string {
	t.lines = t.render
	return t.linesTab.Lines(env, w, h)
}

func (t *statsTab) Height(env dialogs.Env, w int) int { return len(t.render(env, w)) }

func (t *statsTab) Hint(multi, narrow bool) string {
	switch {
	case narrow:
		return "r · ←/→ · Esc"
	case multi:
		return "r to cycle dates · ←/→ to switch · ↑/↓ to scroll · Esc to close"
	}
	return "r to cycle dates · ↑/↓ to scroll · Esc to close"
}
