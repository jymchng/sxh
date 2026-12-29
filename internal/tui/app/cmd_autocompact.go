package app

import (
	"encoding/json"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	acdlg "github.com/sxh-io/sxh/internal/tui/dialogs/autocompact"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// /autocompact [auto|<tokens>] (Claude Code 2.1.337: autocompact.js
// Ect/M, ac_jsx.js De). With an argument it sets the auto-compact window
// of the current model (the user setting
// modelSettings.<model>.autoCompactWindow, "auto" or a number of tokens)
// and prints the outcome as a plain ⎿ line; without one it opens the
// "Auto-compact window" dialog. The window in force comes from
// session.context (the daemon's compaction policy: the model's window,
// the configured window and its source).
//
// sxh has no tuned "auto" windows (Claude Code's experiments and client
// data are Anthropic services) and no 1M "lower auto" offer: the offer's
// answers (auto all, auto model, keep all, not now) get "Autocompact
// unchanged · /autocompact to set a size", as Claude Code says when no
// model is offered.

const acNoOffer = "Autocompact unchanged · /autocompact to set a size"

func init() {
	commands.Register(&commands.Command{
		Name: "autocompact", ArgHint: "[auto|<tokens>]",
		Description: "Set how full the context gets before auto-summarizing",
		Gate:        string(daemonlink.GateContext),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.runAutocompact(args)
		},
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(acdlg.Done); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd { return m.autocompactDone(msg.(acdlg.Done)) }
	})
}

// acPolicy is the part of session.context /autocompact reads.
type acPolicy struct {
	Model         string `json:"model"`
	ContextWindow int64  `json:"context_window"`
	WindowSource  string `json:"context_window_source"`
	AutoCompact   bool   `json:"auto_compact"`
	Configured    int64  `json:"auto_compact_window"`
	ConfigSource  string `json:"auto_compact_window_source"`
	// AutoWindow is the window "auto" stands for (400k for Claude Code's
	// 1M models; 0: the model's window); ModelDefault words the window
	// as the model's default (Sonnet 4.6).
	AutoWindow   int64 `json:"auto_compact_auto_window"`
	ModelDefault bool  `json:"context_window_model_default"`
	// LoadRaise is present while the window is raised for the load.
	LoadRaise *struct {
		From int64 `json:"from_window"`
		To   int64 `json:"to_window"`
	} `json:"load_raise,omitempty"`
}

// source is Claude Code's Ag(...).source: env, settings, unknown-model
// (the daemon does not know the model's window) or auto.
func (p acPolicy) source() string {
	switch {
	case p.ConfigSource == "env" || p.ConfigSource == "settings":
		return p.ConfigSource
	case p.WindowSource == "default":
		return "unknown-model"
	case p.ModelDefault:
		return "model-default"
	}
	return "auto"
}

// autoLabel is "auto", with the tuned window when there is one
// (Claude Code 2.1.341: "auto (400k tokens)").
func (p acPolicy) autoLabel() string {
	if p.AutoWindow > 0 {
		return "auto (" + ccTokens(p.AutoWindow) + " tokens)"
	}
	return "auto"
}

// configured is the window the source sets.
func (p acPolicy) configured() int64 {
	if p.source() == "unknown-model" {
		return p.ContextWindow
	}
	return p.Configured
}

// state is Claude Code's description of the setting in force ("auto",
// "200k tokens (from settings)", … " · capped to X by model").
func (p acPolicy) state() string {
	src := p.source()
	if src == "auto" {
		return p.autoLabel()
	}
	labels := map[string]string{"env": "from CLAUDE_CODE_AUTO_COMPACT_WINDOW", "settings": "from settings",
		"unknown-model": "default for an unrecognized model", "model-default": "default for this model"}
	c := p.configured()
	capped := ""
	if c > p.ContextWindow && p.ContextWindow > 0 {
		capped = " · capped to " + ccTokens(p.ContextWindow) + " by model"
	}
	return ccTokens(c) + " tokens (" + labels[src] + ")" + capped
}

// effective is the window in force: the configured one, at most the
// model's.
func (p acPolicy) effective() int64 {
	c := p.configured()
	if c <= 0 && p.AutoWindow > 0 && p.source() == "auto" {
		return p.AutoWindow
	}
	if c <= 0 || (p.ContextWindow > 0 && c > p.ContextWindow) {
		return p.ContextWindow
	}
	return c
}

// ccTokens is Claude Code's ir: a compact count (200000 → "200k",
// 1000000 → "1m", 1500000 → "1.5m").
func ccTokens(n int64) string {
	if n < 1000 {
		return strconv.FormatInt(n, 10)
	}
	r := int64(1000)
	for _, unit := range "kmbt" {
		i := (n*10 + r/2) / r
		if i < 10000 {
			s := strconv.FormatInt(i/10, 10) + "." + strconv.FormatInt(i%10, 10) + string(unit)
			return strings.Replace(s, ".0", "", 1)
		}
		r *= 1000
	}
	return strconv.FormatInt(n, 10)
}

// parseACWindow is Claude Code's u4o: "auto", or a size of at least 100k
// ("200k", "1m", "200000", or 100–1000 read as thousands).
func parseACWindow(s string) (auto bool, tokens int64, ok bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "auto" {
		return true, 0, true
	}
	n, kind := parseWindowSize(s, true)
	return false, n, kind == "in_range"
}

// parseWindowSize is Claude Code's gTi: the kind is "in_range",
// "below_minimum" or "unusable".
func parseWindowSize(s string, bareThousands bool) (int64, string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, "unusable"
	}
	mult := 0.0
	switch strings.ToLower(s[len(s)-1:]) {
	case "m":
		mult = 1e6
	case "k":
		mult = 1000
	}
	var f float64
	if mult > 0 {
		v, err := strconv.ParseFloat(strings.TrimSpace(s[:len(s)-1]), 64)
		if err != nil {
			return 0, "unusable"
		}
		f = v * mult
	} else {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return 0, "unusable"
		}
		f = v
		if bareThousands && f >= 100 && f <= 1000 {
			f *= 1000
		}
	}
	r := math.Round(f)
	if math.IsNaN(r) || r > 1<<53 || f < 1 {
		return 0, "unusable"
	}
	if r < acdlg.Step {
		return min(acdlg.Step-1, int64(r)), "below_minimum"
	}
	return int64(r), "in_range"
}

// acEnvWarning is Claude Code's s6t: the warning about a
// CLAUDE_CODE_AUTO_COMPACT_WINDOW that is set but not a usable size
// ("" when unset or usable).
func acEnvWarning(v string, set bool) string {
	if !set {
		return ""
	}
	n, kind := parseWindowSize(v, false)
	if kind == "in_range" {
		return ""
	}
	shown := v
	if r := []rune(shown); len(r) > 32 {
		shown = string(r[:32])
	}
	shown = sanitizeEnvShown(shown)
	if len([]rune(v)) > 32 {
		shown += "…"
	}
	lead := `CLAUDE_CODE_AUTO_COMPACT_WINDOW="` + shown + `"`
	tail := "Set it to a size of at least 100k, such as 200k or 200000, or unset it."
	if kind == "below_minimum" {
		noun := "tokens"
		if n == 1 {
			noun = "token"
		}
		return lead + " reads as " + groupThousands(n) + " " + noun + ", so sxh treats it as the 100k minimum. " + tail
	}
	return lead + " isn't a usable size, so sxh ignores it. " + tail
}

// sanitizeEnvShown replaces what Claude Code's /[^\w.,+ $%{}=;-]+/g
// replaces with "?".
func sanitizeEnvShown(s string) string {
	var b strings.Builder
	bad := false
	for _, r := range s {
		ok := r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(".,+ $%{}=;-", r)
		if ok {
			b.WriteRune(r)
			bad = false
		} else if !bad {
			b.WriteByte('?')
			bad = true
		}
	}
	return b.String()
}

func groupThousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	var out []string
	for len(s) > 3 {
		out = append([]string{s[len(s)-3:]}, out...)
		s = s[:len(s)-3]
	}
	return strings.Join(append([]string{s}, out...), ",")
}

// acEnv is CLAUDE_CODE_AUTO_COMPACT_WINDOW as the daemon reads it: the
// env of the settings, else this client's environment (the daemon
// usually runs with the same).
func (m *Model) acEnv() (string, bool) {
	if raw, ok := m.prefs.Raw(prefs.U("env", "CLAUDE_CODE_AUTO_COMPACT_WINDOW")); ok {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return s, true
		}
	}
	for _, k := range []string{"CLAUDE_CODE_AUTO_COMPACT_WINDOW", "SXH_AUTO_COMPACT_WINDOW"} {
		if v, ok := os.LookupEnv(k); ok {
			return v, true
		}
	}
	return "", false
}

// modelLabel is the model's name as /autocompact shows it.
func modelLabel(s *state.Session, fallback string) string {
	provider, name := state.EffectiveModel(s)
	if name == "" {
		name = fallback
	}
	// Claude Code names the model by its display name ("Opus 5.5").
	return kit.Clean(headerModelName(state.ModelCatalog(s), provider, name))
}

func (m *Model) acOut(args, text string) tea.Cmd {
	return m.record("autocompact", args, text, recUser, toastFallback(text, 6*time.Second))
}

func (m *Model) runAutocompact(args string) tea.Cmd {
	args = strings.TrimSpace(args)
	return call(m, "session.context", map[string]any{"session_id": m.sid()}, func(m *Model, p acPolicy, err error) tea.Cmd {
		if err != nil {
			return m.recordFailed("autocompact", args, "session.context", err)
		}
		if args != "" {
			return m.applyAutocompact(args, args, p)
		}
		return m.openAutocompact(p)
	})
}

func (m *Model) openAutocompact(p acPolicy) tea.Cmd {
	maxW := p.ContextWindow
	if src := p.source(); src == "env" || src == "settings" {
		maxW = max(maxW, p.Configured)
	}
	maxW = min(maxW, 10_000_000)
	stops := int((maxW + acdlg.Step - 1) / acdlg.Step)
	initial := 0
	if src := p.source(); src == "env" || src == "settings" {
		initial = int(min(int64(stops), max(1, int64(math.Round(float64(p.Configured)/acdlg.Step)))))
	}
	envV, envSet := m.acEnv()
	model := modelLabel(m.s, p.Model)
	autoWindow := p.ContextWindow
	if p.AutoWindow > 0 {
		autoWindow = p.AutoWindow
	}
	st := feature[acDialogState](m, "autocompact.dlg")
	st.policy = p
	return m.Push(acdlg.New(acdlg.Options{
		Model: model, State: p.state(), Stops: stops, Initial: initial, AutoWindow: p.AutoWindow,
		AutoOff:    !p.AutoCompact,
		EnvWarning: acEnvWarning(envV, envSet && p.source() != "env"),
		EnvSet:     p.source() == "env",
		Overrides:  func(n int64) bool { return min(p.ContextWindow, n) > autoWindow },
		Format:     ccTokens,
		Rows:       func() int { return m.h },
	}))
}

// acDialogState keeps the policy the dialog was opened with.
type acDialogState struct{ policy acPolicy }

func (m *Model) autocompactDone(d acdlg.Done) tea.Cmd {
	p := feature[acDialogState](m, "autocompact.dlg").policy
	if !d.Changed {
		text := "Auto-compact window for " + modelLabel(m.s, p.Model) + " unchanged: " + p.state()
		return m.acOut("", text)
	}
	return m.applyAutocompact("", d.Value, p)
}

// applyAutocompact is Claude Code's Ect: it parses value, writes the
// setting and words the outcome; args is what the record shows.
func (m *Model) applyAutocompact(args, value string, p acPolicy) tea.Cmd {
	if p.source() == "env" {
		return m.acOut(args, "CLAUDE_CODE_AUTO_COMPACT_WINDOW is set and takes precedence. Unset it to change this setting.")
	}
	v := strings.ToLower(strings.TrimSpace(value))
	switch v {
	case "auto all", "auto model", "keep all", "not now":
		return m.acOut(args, acNoOffer)
	case "reset", "unset", "default":
		v = "auto"
	}
	auto, n, ok := parseACWindow(v)
	if !ok {
		return m.acOut(args, "Couldn't parse '"+value+"'. Expected 'auto' or at least 100k tokens (e.g. 500k, 200000, or 200 as shorthand)")
	}
	model := modelLabel(m.s, p.Model)
	key := acModelKey(m.s, p.Model)
	var val any = "auto"
	if !auto {
		val = n
	}
	return m.setPrefsThen(func(m *Model, err error) tea.Cmd {
		if err != nil {
			return m.acOut(args, "Couldn't save setting: "+prefError(err))
		}
		return call(m, "session.context", map[string]any{"session_id": m.sid()}, func(m *Model, after acPolicy, err error) tea.Cmd {
			if err != nil {
				after = p
				after.ConfigSource, after.Configured = "settings", n
				if auto {
					after.ConfigSource, after.Configured = "", 0
				}
			}
			return m.acOut(args, acResult(model, auto, n, after))
		})
	}, prefs.Change{Pref: prefs.U("modelSettings", key, "autoCompactWindow"), Value: val})
}

// acResult words the outcome of a write as Ect does, from the policy in
// force after it.
func acResult(model string, auto bool, n int64, after acPolicy) string {
	head := "Auto-compact window for " + model
	var want int64
	if !auto {
		want = n
	}
	var got int64
	if after.source() == "settings" {
		got = after.Configured
	}
	overridden := got != want
	window := after.effective()
	if auto {
		if overridden {
			return head + " set to auto in settings, but a higher-priority override is active (" + ccTokens(window) + " tokens)"
		}
		return head + " set to " + after.autoLabel()
	}
	tail := ""
	switch {
	case overridden:
		tail = ", but a higher-priority override is active (" + ccTokens(window) + " tokens)"
	case window < n:
		tail = " (capped to model limit of " + ccTokens(window) + ")"
	}
	return head + " set to " + ccTokens(n) + " tokens" + tail
}

// acModelKey is the modelSettings key of the model (the daemon matches
// keys by canonical model id).
func acModelKey(s *state.Session, fallback string) string {
	_, id := state.EffectiveModel(s)
	if id == "" {
		id = fallback
	}
	// A family alias is saved under the model it stands for: Claude Code
	// 2.1.358 writes modelSettings.claude-sonnet-5-6.autoCompactWindow
	// for a session on "sonnet" (live, OWN-122).
	if p, _ := state.EffectiveModel(s); id != "" {
		if info, ok := state.FindModel(state.ModelCatalog(s), p, id); ok && info.Resolved != "" {
			id = info.Resolved
		}
	}
	id = strings.ToLower(strings.TrimSpace(id))
	if i := strings.LastIndexByte(id, '/'); i >= 0 {
		id = id[i+1:]
	}
	return id
}
