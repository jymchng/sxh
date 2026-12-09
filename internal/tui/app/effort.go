package app

import (
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/dialogs/modelpick"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Effort on screen and from the keys, as Claude Code 2.1.337:
//
//   - chat:increaseEffort (shift+up, ctrl+x =, ctrl+x ctrl+=) and
//     chat:decreaseEffort (shift+down, ctrl+x -, ctrl+x ctrl+-,
//     ctrl+x ctrl+_) step the session's effort one level of the model
//     (never saved). A step up stops below max ("shift+up stops below
//     max · /effort max to set it"); max flashes an animated "max". The
//     keys are ignored in bash mode and vim VISUAL, and on models without
//     effort.
//   - the effort notice "<glyph> <level>[ · ultracode] · /effort" shows on
//     the notifications row for 10 s at start and whenever the applied
//     level changes (its "effort-level" notification); the composer's top
//     rule carries it while the session's level differs from the model's
//     default.
//   - a change that loses a warm prompt cache asks first (JIe): "Change
//     effort level?" / "Switch model?", "Your next response will be slower
//     and use more tokens", "This conversation is cached for the current
//     <effort level|model>. Switching to <X> means the full history gets
//     re-read.", "Yes, switch to <X>" / "No, go back". Confirming marks the
//     session's output tokens so the next change in the same stretch does
//     not ask again.

const (
	effortNoticeFor   = 10 * time.Second
	effortMaxBurstFor = 2 * time.Second
	cacheMissID       = "cache-miss-confirm"
	// promptCacheTTL is the cache lifetime the warm check assumes
	// (Claude Code's main-thread TTL; 1h with
	// CLAUDE_CODE_PROMPT_CACHE_TTL=1h).
	promptCacheTTL   = 5 * time.Minute
	promptCacheTTL1h = time.Hour
)

type effortUI struct {
	shown   string // the effort notice last shown ("" = none yet)
	pending string // a notice waiting for the notifications row
	ackedAt int64  // output tokens when a cache miss was last confirmed (-1: never)
	acked   bool
}

func effortState(m *Model) *effortUI { return feature[effortUI](m, "effort_ui") }

// effortInfo is the session's model as the effort features see it: its
// levels and default, and whether it takes effort at all (known: the
// model is in the catalogue).
func (m *Model) effortInfo() (levels []string, def string, supports, known bool) {
	info, ok := m.currentModelInfo()
	if !ok {
		return defaultEffortLevels, "", true, false
	}
	levels = info.EffortLevels
	if len(levels) == 0 {
		levels = defaultEffortLevels
	}
	return levels, info.DefaultEffort, info.SupportsEffort, true
}

// appliedEffort is the level the session's calls use: the session's
// effort, else the model's default, else high (Claude Code's Eue).
func (m *Model) appliedEffort() (string, bool) {
	levels, def, supports, known := m.effortInfo()
	if !known || !supports {
		return "", false
	}
	if e := state.Effort(m.s); e != "" {
		return e, true
	}
	if def != "" && slices.Contains(levels, def) {
		return def, true
	}
	return "high", true
}

// effortText is Claude Code's CD: "◐ medium · /effort".
func (m *Model) effortText(level string) string {
	if level == "" {
		return ""
	}
	ultra := ""
	if m.ultracodeOn() {
		ultra = " · ultracode"
	}
	return modelpick.EffortGlyph(level, m.g.ASCII) + " " + level + ultra + " · /effort"
}

// effortNoticeFrame shows the effort notice when the applied level
// changed (and at start), once the notifications row is free.
func (m *Model) effortNoticeFrame() tea.Cmd {
	if m.s == nil || !m.s.Loaded() {
		return nil
	}
	st := effortState(m)
	level, ok := m.appliedEffort()
	text := ""
	if ok {
		text = m.effortText(level)
	}
	prev := st.shown
	if text != st.shown {
		st.shown = text
		st.pending = text
	}
	if cur := m.toasts.Current(m.now); st.pending != "" && (cur == "" || cur == prev) {
		m.toasts.Show(st.pending, m.now, effortNoticeFor)
		st.pending = ""
	}
	return nil
}

// effortRuleText is the composer rule's effort label: shown while the
// session's level differs from the model's default and the notice is not
// on the notifications row.
func (m *Model) effortRuleText() string {
	e := state.Effort(m.s)
	if e == "" {
		return ""
	}
	_, def, supports, known := m.effortInfo()
	if !known || !supports || e == def || (def == "" && e == "high") {
		return ""
	}
	text := m.effortText(e)
	if m.toasts.Current(m.now) == text {
		return ""
	}
	return text
}

// promptCacheMayBeWarm estimates Claude Code's Ome: the last model
// response came within the prompt cache lifetime.
func (m *Model) promptCacheMayBeWarm() bool {
	ttl := promptCacheTTL
	if v, _ := m.ccEnv("CLAUDE_CODE_PROMPT_CACHE_TTL"); strings.TrimSpace(v) == "1h" {
		ttl = promptCacheTTL1h
	}
	items := m.s.Items()
	for i := len(items) - 1; i >= 0; i-- {
		if it := items[i]; it.Type == state.ItemAssistant {
			return !it.CreatedAt.IsZero() && m.now.Sub(it.CreatedAt) < ttl
		}
	}
	return false
}

// cacheMissAsks reports whether a change of effort (or model) asks
// first (Claude Code's fVe/Uqd): output was produced since the last
// confirmation and the prompt cache may still be warm.
func (m *Model) cacheMissAsks() bool {
	out := m.s.Usage().Output
	st := effortState(m)
	if out == 0 || (st.acked && st.ackedAt == out) {
		return false
	}
	return m.promptCacheMayBeWarm()
}

// confirmCacheMiss is Claude Code's JIe. kind is "effort" or "model";
// target names the new level or model. overDraft (the step keys) focuses
// "No, go back" and hides the numbers.
func (m *Model) confirmCacheMiss(kind, target string, overDraft bool, yes, no func(m *Model) tea.Cmd) tea.Cmd {
	title, what := "Change effort level?", "effort level"
	if kind == "model" {
		title, what = "Switch model?", "model"
	}
	if target == "" {
		target = "auto"
	}
	th := m.env().Theme
	sel := dialogs.NewSelect([]dialogs.Option{
		{Label: "Yes, switch to " + target, Value: "yes"},
		{Label: "No, go back", Value: "no"},
	})
	if overDraft {
		sel.Cursor, sel.HideIndexes = 1, true
	}
	done := func(ok bool) tea.Cmd {
		closeCmd := dialogs.Close(cacheMissID, "")
		if !ok {
			if no == nil {
				return closeCmd
			}
			return tea.Batch(closeCmd, no(m))
		}
		st := effortState(m)
		st.acked, st.ackedAt = true, m.s.Usage().Output
		return tea.Batch(closeCmd, yes(m))
	}
	return m.Push(&kit.Menu{
		PaneID: cacheMissID, Heading: title, HeadingTok: theme.Warning, RuleTok: theme.Warning,
		Subtitle: []string{"  " + th.Render(theme.Subtle, "Your next response will be slower and use more tokens"), ""},
		Wrapped: func(env dialogs.Env, w int) []string {
			var out []string
			for _, l := range term.Wrap("This conversation is cached for the current "+what+". Switching to "+target+" means the full history gets re-read.", max(w-4, 10)) {
				out = append(out, "  "+l)
			}
			return append(out, "")
		},
		Sel:    sel,
		Hint:   "Enter to confirm · Esc to cancel",
		Choose: func(o dialogs.Option) tea.Cmd { return done(o.Value == "yes") },
		Cancel: func() tea.Cmd { return done(false) },
	})
}

// stepEffort is chat:increaseEffort (dir 1) and chat:decreaseEffort
// (dir -1).
func (m *Model) stepEffort(dir int) tea.Cmd {
	levels, _, _, _ := m.effortInfo()
	cur, _ := m.appliedEffort()
	i := slices.Index(levels, cur)
	if i < 0 {
		i = slices.Index(levels, "high")
	}
	next := i + dir
	if next < 0 || next >= len(levels) {
		return nil
	}
	target := levels[next]
	if target == "max" && dir > 0 {
		// Claude Code stops a step below max (tengu_polished_mountain
		// off): "<key> stops below max · /effort max to set it".
		key := "shift+up"
		if ks := m.keys.KeysFor(keymap.Composer, keymap.ComposerIncreaseEffort); len(ks) > 0 {
			key = ks[0]
		}
		m.toasts.Show(key+" stops below max · /effort max to set it", m.now, 4*time.Second)
		return nil
	}
	apply := func(m *Model) tea.Cmd {
		return m.configureThen(map[string]any{"effort": target}, func(m *Model) tea.Cmd {
			if target == "max" {
				m.toasts.ShowLead("max", theme.Accent, "", m.now, effortMaxBurstFor)
			}
			return nil
		}, func(m *Model, err error) tea.Cmd {
			m.toasts.Show("Couldn't set effort level: "+errText(err), m.now, 6*time.Second)
			return nil
		})
	}
	if m.cacheMissAsks() {
		return m.confirmCacheMiss("effort", target, true, apply, nil)
	}
	return apply(m)
}

// effortKeys routes the step keys: they are left to the composer in
// bash mode and vim VISUAL, and on a model without effort.
func effortKeys(m *Model, msg tea.KeyPressMsg, a keymap.Action) (tea.Cmd, bool) {
	dir := 0
	switch a {
	case keymap.ComposerIncreaseEffort:
		dir = 1
	case keymap.ComposerDecreaseEffort:
		dir = -1
	default:
		return nil, false
	}
	if m.comp.ShellMode() || m.comp.VimMode() == "visual" || !m.gate(string(daemonlink.GateSessionConfigure)) {
		return nil, true
	}
	if _, ok := m.appliedEffort(); !ok {
		return nil, true
	}
	return m.stepEffort(dir), true
}

func init() {
	RegisterKeyHook(effortKeys)
	RegisterFrameHook(func(m *Model) tea.Cmd { return m.effortNoticeFrame() })
	RegisterDeadlineHook(func(m *Model) time.Time {
		if m.s == nil || !m.s.Loaded() {
			return time.Time{}
		}
		st := effortState(m)
		text := ""
		if level, ok := m.appliedEffort(); ok {
			text = m.effortText(level)
		}
		if text != st.shown || st.pending != "" && (m.toasts.Current(m.now) == "" || m.toasts.Current(m.now) == st.shown) {
			return m.now
		}
		return time.Time{}
	})
	RegisterRuleText(func(m *Model) string { return m.effortRuleText() })
}

// ultracodeOn reports the session's ultracode switch (session config
// "ultracode": "true").
func (m *Model) ultracodeOn() bool { return m.s.Info().Config["ultracode"] == "true" }
