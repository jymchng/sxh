package app

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/claudemodel"
	"github.com/sxh-io/sxh/internal/envx"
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
	// noticeDefaultFor is Claude Code's default notice time (HRo, 8 s):
	// what a call site without timeoutMs gets
	// (docs/cc-parity/research/notice-timeouts.md).
	noticeDefaultFor = 8 * time.Second
	cacheMissID      = "cache-miss-confirm"
	// promptCacheTTL is the cache lifetime the warm check assumes
	// (Claude Code's main-thread TTL; 1h with
	// CLAUDE_CODE_PROMPT_CACHE_TTL=1h).
	promptCacheTTL   = 5 * time.Minute
	promptCacheTTL1h = time.Hour
)

type effortUI struct {
	shown string // the effort notice last shown ("" = none yet)
	// displayed is that notice as it showed (effortNoticeText).
	displayed string
	pending   string // a notice waiting for the notifications row
	suffix    string // added to the next effort record (" · Ultracode on")
	capped    string // the next effort record's cap text
	// openUntil is until when the notice of a young session opened
	// from the agents view shows (effortNoticeOnOpen; zero: none due).
	openUntil time.Time
}

func effortState(m *Model) *effortUI { return feature[effortUI](m, "effort_ui") }

// effortInfo is the session's model as the effort features see it: its
// levels and default, and whether it takes effort at all (known: the
// model is in the catalogue).
func (m *Model) effortInfo() (levels []string, def string, supports, known bool) {
	info, ok := m.currentModelInfo()
	if !ok {
		// A Claude model the provider's list leaves out: Claude Code
		// knows its own models (2.1.351, harness model/id-tui:
		// "● high · /effort" for --model claude-sonnet-4-6).
		if _, name := state.EffectiveModel(m.s); name != "" {
			if _, known := ccprompt.LookupClaudeModel(name); known {
				def, supports := claudeEffort(name, strings.Contains(feature[modelPickState](m, "modelpick").warning, "now runs as the latest Opus"))
				return defaultEffortLevels, def, supports, true
			}
		}
		// A model nobody knows, on Anthropic's API: Claude Code sends
		// it effort high and says so (2.1.358, live, OWN-122: "● high ·
		// /effort" after /model nonsense; sxh sent high and showed
		// nothing).
		if _, name := state.EffectiveModel(m.s); name != "" && m.anthropicWire() {
			return defaultEffortLevels, "high", true, true
		}
		return defaultEffortLevels, "", true, false
	}
	levels = info.EffortLevels
	if len(levels) == 0 {
		levels = defaultEffortLevels
	}
	return levels, info.DefaultEffort, info.SupportsEffort, true
}

// appliedEffort is the level the session's calls use: the session's
// effort, else the saved one (modelSettings.<model>.effortLevel, then
// effortLevel), else the model's default, else high (Claude Code's Eue).
func (m *Model) appliedEffort() (string, bool) {
	levels, def, supports, known := m.effortInfo()
	if !known || !supports {
		return "", false
	}
	if e := state.Effort(m.s); e != "" {
		return e, true
	}
	if e := m.savedEffort(); e != "" && slices.Contains(levels, e) {
		return e, true
	}
	if def == "" || !slices.Contains(levels, def) {
		def = "high"
	}
	// maxEffortLevel caps the default as well.
	if info, ok := m.currentModelInfo(); ok {
		if i := slices.Index(levels, info.MaxEffort); i >= 0 && slices.Index(levels, def) > i {
			def = info.MaxEffort
		}
	}
	return def, true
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

// effortNoticeText is the effort notice as it shows: effortText, whose
// hint reads "may wait for your next message" while a turn runs (the
// change applies from the next request; Claude Code 2.1.341, live:
// "○ low · may wait for your next message" after /effort low typed
// mid-turn).
func (m *Model) effortNoticeText(text string) string {
	if m.busy() {
		return strings.TrimSuffix(text, " · /effort") + " · " + effortWaitHint
	}
	return text
}

// envHeaderEffort makes the header name the effort level in use even
// when none is set ("Opus 5.6 with medium effort · API Usage Billing"),
// and leaves out the effort notice of the start. Claude Code 2.1.358 does
// both under its server flag tengu_eager_garden (off in the binary, on
// for the signed-in account measured 2026-12-28:
// docs/cc-parity/diff-2.1.355-2.1.358.md); a later change of the level
// shows the notice as before.
const envHeaderEffort = "SXH_HEADER_EFFORT"

func headerNamesEffort() bool { return envx.Truthy(envHeaderEffort) }

// effortWaitHint is the effort notice's hint while a turn runs.
const effortWaitHint = "may wait for your next message"

// effortNoticeFrame shows the effort notice when the applied level
// changed (and at start), once the notifications row is free.
func (m *Model) effortNoticeFrame() tea.Cmd {
	if m.s == nil || !m.s.Loaded() || (state.ModelCatalog(m.s) == nil && effortState(m).shown != "") {
		// Not before the model list is known again (a /clear's new
		// session): the level it shows did not change, and Claude Code
		// 2.1.341 shows no notice after /clear.
		return nil
	}
	st := effortState(m)
	level, ok := m.appliedEffort()
	text := ""
	if ok {
		text = m.effortText(level)
	}
	if text != st.shown {
		first := st.shown == ""
		st.shown = text
		st.pending = text
		if first && headerNamesEffort() {
			// The header names the level, so the start has no notice.
			st.pending = ""
		}
	}
	if !st.openUntil.IsZero() && ok {
		// Opened from the agents view while young (effortNoticeOnOpen):
		// the notice of its start, for what is left of its time.
		if cur := m.toasts.Current(m.now); m.now.Before(st.openUntil) && (cur == "" || cur == st.displayed) {
			st.displayed, st.pending = text, ""
			m.toasts.Show(st.displayed, m.now, st.openUntil.Sub(m.now))
		}
		st.openUntil = time.Time{}
	}
	if cur := m.toasts.Current(m.now); st.pending != "" && (cur == "" || cur == st.displayed) {
		st.displayed = m.effortNoticeText(st.pending)
		m.toasts.Show(st.displayed, m.now, effortNoticeFor)
		st.pending = ""
	}
	// CLAUDE_CODE_MAX_EFFORT_REMINDER (Claude Code 2.1.337 `Iot`, `ite`:
	// the pinned "max-effort" notification): while the level is max
	// the reminder stays on the row whenever nothing else is there.
	if ok && level == "max" && m.maxEffortReminder() {
		if cur := m.toasts.Current(m.now); cur == "" || cur == maxEffortReminderText {
			m.toasts.Show(maxEffortReminderText, m.now, effortNoticeFor)
		}
	}
	m.fastStartNotice(st.pending != "")
	return nil
}

// effortNoticeOnOpen shows the effort notice in a session opened from
// the agents view while it is young: started (or moved to the
// background by this client) at since, less than the notice's 10 s ago.
// Claude Code 2.1.358 (live, captures cc-2.1.358/session-marks:
// agents-opened-working.txt and bg-opened-working.txt, opened a moment
// after the task was sent, and moved-reopened.txt, a moment after ←,
// have `◐ medium · /effort` over the rule; agents-opened-working-10s.txt
// and agent-row2-opened.txt, 38 s into the turn, do not): a job is a
// process of its own, and the notice of its start is still up when it
// is opened that soon. sxh showed none: its notice follows a change of
// the level, and the level is the same from one session to the next.
func (m *Model) effortNoticeOnOpen(since time.Time) {
	st := effortState(m)
	st.openUntil = time.Time{}
	if since.IsZero() || headerNamesEffort() || !m.now.Before(since.Add(effortNoticeFor)) || m.now.Before(since) {
		return
	}
	// Shown by the next frame that knows the session's model
	// (effortNoticeFrame).
	st.openUntil = since.Add(effortNoticeFor)
}

// maxEffortReminderText is Claude Code's max-effort notification.
const maxEffortReminderText = "Max effort · " + modelpick.MaxWarning + " · /effort to change"

// maxEffortReminder reads CLAUDE_CODE_MAX_EFFORT_REMINDER: any value
// turns the reminder on (Claude Code's server flag for it is off).
func (m *Model) maxEffortReminder() bool {
	v, _ := m.ccEnv("CLAUDE_CODE_MAX_EFFORT_REMINDER")
	return v != ""
}

// savedEffort is the effort saved for new sessions of the session's
// model: modelSettings.<model>.effortLevel, else effortLevel ("" = none,
// or auto).
func (m *Model) savedEffort() string {
	if m.prefs == nil {
		return ""
	}
	return m.prefs.SavedEffort(m.currentModelID())
}

// currentModelID is the session's model id, also for a model the
// provider's list leaves out; the id a Claude Code alias ("sonnet",
// "opusplan" outside plan mode) names.
func (m *Model) currentModelID() string {
	p, name := state.EffectiveModel(m.s)
	if claudemodel.IsAlias(name) {
		l := modelList{Models: state.ModelCatalog(m.s)}
		l.Default.Provider = p
		if info, ok := l.claudeAliasModel(claudemodel.AliasFor(name, false)); ok {
			return info.Model
		}
	}
	if info, ok := m.currentModelInfo(); ok {
		return info.Model
	}
	return name
}

// effortRuleText is the composer rule's effort label: shown while the
// session's level differs from its default (the saved level, else the
// model's) and the notice is not on the notifications row. Claude Code
// 2.1.341 shows none after "/effort high (saved as your default for new
// sessions)".
func (m *Model) effortRuleText() string {
	e := state.Effort(m.s)
	if e == "" {
		return ""
	}
	_, def, supports, known := m.effortInfo()
	if saved := m.savedEffort(); saved != "" {
		def = saved
	}
	if !known || !supports || e == def || (def == "" && e == "high") {
		return ""
	}
	text := m.effortText(e)
	if cur := m.toasts.Current(m.now); cur == text || cur != "" && cur == effortState(m).displayed {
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
// confirmation and the prompt cache is warm. The daemon's prompt-cache
// state decides (state.CacheMissNeedsConfirm, usage.recorded
// prompt_cache); the time since the last response stands in only when
// the daemon reports none.
func (m *Model) cacheMissAsks() bool {
	if state.SessionPromptCache(m.s) != nil {
		return state.CacheMissNeedsConfirm(m.s, m.serverNow())
	}
	out := state.OutputTokens(m.s)
	if out == 0 || out == state.CacheAckedAt(m.s) {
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
		state.AckCacheMiss(m.s)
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
		Hint:   "enter to confirm · esc to cancel",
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
		// No timeout of its own in Claude Code: the 8 s default.
		m.toasts.Show(key+" stops below max · /effort max to set it", m.now, noticeDefaultFor)
		return nil
	}
	apply := func(m *Model) tea.Cmd {
		return m.configureThen(map[string]any{"effort": target}, func(m *Model) tea.Cmd {
			if target == "max" {
				m.toasts.ShowLead("max", theme.Accent, "", m.now, effortMaxBurstFor)
			}
			return nil
		}, func(m *Model, err error) tea.Cmd {
			m.toasts.Show("Couldn't set effort level: "+errText(err), m.now, noticeDefaultFor)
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

// The ? panel's hint of the effort keys, "shift+↑/↓ to change effort",
// third in the middle column: Claude Code 2.1.358 lists it under its
// server flag tengu_velvety_kay (off in the binary;
// docs/cc-parity/captures/cc-2.1.358/flags/terminal.diff).
// SXH_HELP_EFFORT_KEYS=1 lists it in sxh.
const (
	gateEffortKeysHint = "tui:effort_keys_hint"
	envHelpEffortKeys  = "SXH_HELP_EFFORT_KEYS"
)

func init() {
	keymap.RegisterHint(keymap.Hint{Keys: "shift+↑/↓", Text: "to change effort", Feature: gateEffortKeysHint, Order: 225})
	clientGates[gateEffortKeysHint] = func(*Model) bool { return envx.Truthy(envHelpEffortKeys) }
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
		if text != st.shown || st.pending != "" && (m.toasts.Current(m.now) == "" || m.toasts.Current(m.now) == st.displayed) {
			return m.now
		}
		return time.Time{}
	})
	RegisterRuleText(func(m *Model) string { return m.effortRuleText() })
}

// ultracodeOn reports the session's ultracode switch (session config
// "ultracode": "true").
func (m *Model) ultracodeOn() bool { return m.s.Info().Config["ultracode"] == "true" }

// GateUltracode is session.configure ultracode (feature
// "ultracode_toggle").
const GateUltracode daemonlink.Gate = "ultracode_toggle"

func init() {
	daemonlink.RegisterGate(GateUltracode, nil, "ultracode_toggle")
	RegisterActionHandler(keymap.ComposerWorkflowKeyword, func(m *Model, _ string) tea.Cmd { return m.toggleWorkflowKeyword() })
}

// ultracodeAvailable is Claude Code's k6(model): dynamic workflows are
// on and the model takes xhigh effort.
func (m *Model) ultracodeAvailable(t effortTarget) bool {
	return m.gate(string(GateUltracode)) && m.gate(string(GateWorkflows)) && slices.Contains(t.levels, "xhigh")
}

// effortCapped cuts levels at the session's maxEffortLevel for the
// model (Claude Code's Ct): the levels shown and the cap note.
func effortCapped(t effortTarget) ([]string, string) {
	cap := t.info.MaxEffort
	i := slices.Index(t.levels, cap)
	if cap == "" || i < 0 || i == len(t.levels)-1 {
		return t.levels, ""
	}
	return t.levels[:i+1], "Higher effort levels are capped by your settings or organization."
}

// effortCostRatio is Claude Code's fAr: "~2x", "~1.5x", "~0.25x".
func effortCostRatio(r float64) string {
	if r < 0.1 {
		return "~" + strconv.FormatFloat(max(0.01, math.Round(r*100)/100), 'f', 2, 64) + "x"
	}
	u := math.Round(r*10) / 10
	if u == math.Trunc(u) {
		return "~" + strconv.FormatFloat(u, 'f', 0, 64) + "x"
	}
	return "~" + strconv.FormatFloat(u, 'f', 1, 64) + "x"
}

// effortLevelLine is Claude Code's mo: the slider's line for a level
// when the model's cost index is known.
func effortLevelLine(t effortTarget) func(string) string {
	idx, def := t.info.EffortCostIndex, t.info.DefaultEffort
	if def == "" {
		def = "high"
	}
	if len(idx) == 0 || idx[def] == 0 {
		return nil
	}
	return func(l string) string {
		v, ok := idx[l]
		switch {
		case l == "max":
			if !ok {
				return modelpick.MaxWarning
			}
			return modelpick.MaxWarning + " (" + effortCostRatio(v/idx[def]) + ")"
		case l == def:
			return "The default effort for this model"
		case !ok:
			return ""
		}
		return effortCostRatio(v/idx[def]) + " the estimated cost of " + def + " (the default)"
	}
}

// effortSlider opens the /effort slider for t.
func (m *Model) effortSlider(t effortTarget, current string) tea.Cmd {
	levels, note := effortCapped(t)
	return m.Push(modelpick.NewEffortWith(levels, current, t.info.DefaultEffort, modelpick.EffortOpts{
		CapNote: note, LevelLine: effortLevelLine(t),
		UltracodeAvailable: m.ultracodeAvailable(t), Ultracode: m.ultracodeOn(),
	}))
}

// effortChosen applies the slider's choice: the level (behind the
// cache-miss question) and the Ultracode row, as one message.
func (m *Model) effortChosen(c modelpick.EffortChosen) tea.Cmd {
	t := feature[effortTarget](m, "effort")
	if c.UltracodeChanged && !c.LevelChanged {
		return m.setUltracode("", c.Ultracode, *t)
	}
	if c.UltracodeChanged {
		effortState(m).suffix = " · Ultracode off"
		if c.Ultracode {
			effortState(m).suffix = " · Ultracode on"
		}
		return m.configureThen(map[string]any{"ultracode": strconv.FormatBool(c.Ultracode)}, func(m *Model) tea.Cmd {
			return m.setEffortChecked("", c.Level, c.SessionOnly, t, true)
		}, func(m *Model, err error) tea.Cmd {
			effortState(m).suffix = ""
			text := "Couldn't set effort level: " + errText(err)
			return m.record("effort", "", text, recUser, toastFallback(text, 6*time.Second))
		})
	}
	return m.setEffortChecked("", c.Level, c.SessionOnly, t, true)
}

// takeEffortSuffix returns and clears the text added to the next effort
// record (the slider's " · Ultracode on").
func (m *Model) takeEffortSuffix() string {
	st := effortState(m)
	s := st.suffix
	st.suffix = ""
	return s
}

// setUltracode is /effort ultracode [on|off] (Claude Code's N).
func (m *Model) setUltracode(args string, on bool, t effortTarget) tea.Cmd {
	rec := func(text string) tea.Cmd {
		return m.record("effort", args, text, recUser, toastFallback(text, 5*time.Second))
	}
	opts := m.effortOptions(t)
	if on && !m.gate(string(GateWorkflows)) {
		return rec("Ultracode needs dynamic workflows turned on (see /config). Options: " + opts)
	}
	if on && !slices.Contains(t.levels, "xhigh") {
		return rec("Ultracode isn't available on " + t.name + ". Options: " + opts)
	}
	stays := t.current
	if stays == "" {
		stays = "auto"
	}
	return m.configureThen(map[string]any{"ultracode": strconv.FormatBool(on)}, func(m *Model) tea.Cmd {
		if on {
			return rec("Ultracode on (this session only): " + modelpick.UltracodeDescription + ". Effort stays " + stays + ".")
		}
		return rec("Ultracode off. Effort stays " + stays + ".")
	}, func(m *Model, err error) tea.Cmd {
		msg := errText(err)
		if strings.HasPrefix(msg, "Ultracode needs dynamic workflows") {
			return rec("Ultracode needs dynamic workflows turned on (see /config). Options: " + opts)
		}
		return rec("Couldn't set effort level: " + msg)
	})
}

// effortOptions is Claude Code's v: "low, medium, high, xhigh, max,
// auto[, ultracode [on|off]]".
func (m *Model) effortOptions(t effortTarget) string {
	if t.locked != "" {
		return t.locked
	}
	s := strings.Join(t.levels, ", ") + ", auto"
	if m.ultracodeAvailable(t) {
		s += ", ultracode [on|off]"
	}
	return s
}

// ultracodeArg is Claude Code's P: "ultracode" (on), "ultracode on",
// "ultracode off"; ok=false for anything else.
func ultracodeArg(args string) (on, ok bool) {
	f := strings.Fields(strings.ToLower(args))
	if len(f) == 0 || f[0] != "ultracode" || len(f) > 2 {
		return false, false
	}
	if len(f) == 1 || f[1] == "on" {
		return true, true
	}
	return false, f[1] == "off"
}

// claudeEffort is the default effort and whether an effort is sent at
// all for a Claude model the provider's list leaves out, as Claude Code
// 2.1.358 marks it at start (live, parity runs oddcli2/model-*-tui): no
// mark for a model that takes no effort (Haiku 3.5), and for a replaced
// model (replaced: the header says it "now runs as the latest Opus")
// the mark of the model that runs ("◐ medium" for Opus 4.1).
func claudeEffort(name string, replaced bool) (def string, supports bool) {
	def = claudemodel.DefaultEffort(name)
	if replaced {
		if d := claudemodel.RunsAsDefaultEffort(name); d != "" {
			def = d
		}
	}
	return def, claudemodel.SupportsEffort(name)
}
