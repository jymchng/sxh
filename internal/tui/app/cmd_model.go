package app

import (
	"errors"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/claudemodel"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/dialogs/modelpick"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /model, /effort, Alt+P and the ultrathink keyword (CMD-06, CMD-07,
// HEAD-14). Data: model.list (BE-C); switching: session.configure
// {provider, model, effort}, which applies from the next model call.
//
// /model as Claude Code 2.1.337 (CONF-130..134, docs/cc-parity/
// source-notes/configuration-2.1.337.md §8.4-8.6): Enter in the picker
// and `/model <name>` switch the session and save the pick as the
// default for new sessions (user settings "model"; Default removes the
// key; the effort goes to modelSettings.<model id>.effortLevel), s uses
// the pick for this session only. availableModels hides the models it
// does not allow and refuses their names. The outcomes are kept in the
// conversation as Claude Code keeps them: "Set model to X and saved as
// your default for new sessions", "Set model to X for this session
// only", "Kept model as X".

// modelList is the model.list result (BE-C dto.ModelListResult).
type modelList struct {
	Default struct {
		Provider string `json:"provider"`
		Model    string `json:"model"`
	} `json:"default"`
	Models       []state.ModelInfo `json:"models"`
	EffortLevels []string          `json:"effort_levels"`
	Providers    []struct {
		Name         string `json:"name"`
		DefaultModel string `json:"default_model"`
		Kind         string `json:"type"`
		BaseURL      string `json:"base_url"`
		// Authoritative: the provider's list is complete (configured
		// or discovered models); nil from a daemon that does not say.
		Authoritative *bool `json:"authoritative"`
		Discovery     *struct {
			State string `json:"state"`
			Error string `json:"error"`
		} `json:"discovery"`
		// KeyHint: why the provider's models cannot be listed for lack
		// of a key or a refused one (model.list key_hint).
		KeyHint string `json:"key_hint"`
	} `json:"providers"`
	Session *struct {
		Provider   string `json:"provider"`
		Model      string `json:"model"`
		Configured string `json:"configured"`
		// FastModel and FastPreview: the model /fast uses (feature
		// fast_mode).
		FastModel   string `json:"fast_model"`
		FastPreview bool   `json:"fast_preview"`
		FastPrice   string `json:"fast_price"`
		Effort      string `json:"effort"`
		// EffortEnv: CLAUDE_CODE_EFFORT_LEVEL when it sets the effort.
		EffortEnv      string `json:"effort_env"`
		EffortEnvLevel string `json:"effort_env_level"`
		// EffortLevel and EffortSource: the level the calls use and where
		// it comes from ("locked": the managed lockedEffortLevel).
		EffortLevel  string `json:"effort_level"`
		EffortSource string `json:"effort_source"`
		// AssumedContextWindow: the window sxh-daemon assumes for a
		// model whose window it does not know.
		AssumedContextWindow int64 `json:"assumed_context_window"`
	} `json:"session"`
}

// pickerProviders are the group headers of the picker.
func (l modelList) pickerProviders() []modelpick.Provider {
	var out []modelpick.Provider
	for _, p := range l.Providers {
		pr := modelpick.Provider{Name: p.Name, Default: p.Name == l.Default.Provider}
		if p.Discovery != nil {
			pr.Discovery, pr.Error = p.Discovery.State, p.Discovery.Error
		}
		pr.KeyHint = p.KeyHint
		out = append(out, pr)
	}
	return out
}

func init() {
	commands.Register(&commands.Command{
		Name: "model", ArgHint: "[model]",
		// Claude Code 2.1.337: `Switch model (currently ${name})`.
		Description: "Switch model",
		Describe: func(h commands.Host) string {
			if m := modelOf(h); m != nil {
				if name := m.currentModelLabel(); name != "" {
					return "Switch model (currently " + name + ")"
				}
			}
			return "Switch model"
		},
		Gate: string(daemonlink.GateModelSwitch),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			args = strings.TrimSpace(args)
			if args == "" {
				feature[modelPickState](m, "modelpick").from = pickFromCommand
				return m.openModelPicker()
			}
			// Claude Code 2.1.337 (Pr): the list words record the model in
			// use, the help words the usage line.
			if slices.Contains(listWords, args) {
				return m.loadModels(func(m *Model, l modelList) tea.Cmd {
					text := m.currentModelText(l)
					return m.record("model", args, text, recUser, noticeFallback(text))
				})
			}
			if slices.Contains(helpWords, args) {
				text := "Run /model to pick a model, or /model [modelName] to set one."
				return m.record("model", args, text, recSystem, noticeFallback(text))
			}
			return m.switchModelArgs(args)
		},
	})
	commands.Register(&commands.Command{
		Name: "effort", ArgHint: "[low|medium|high|xhigh|max|auto]",
		// Claude Code 2.1.339 (a8n): `[${levels of the model}|auto]`,
		// with `|ultracode [on|off]` when the model takes ultracode.
		Hint: func(h commands.Host) string {
			if m := modelOf(h); m != nil {
				lv := m.currentEffortLevels()
				if len(lv) == 0 {
					lv = defaultEffortLevels
				}
				ultra := ""
				if m.ultracodeAvailable(effortTarget{levels: lv}) {
					ultra = "|ultracode [on|off]"
				}
				return "[" + strings.Join(lv, "|") + "|auto" + ultra + "]"
			}
			return "[low|medium|high|xhigh|max|auto]"
		},
		Description: "Set the model's effort level",
		Gate:        string(daemonlink.GateSessionConfigure),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.effortCommand(strings.TrimSpace(args))
		},
	})
	RegisterActionHandler(keymap.AppModelPicker, func(m *Model, _ string) tea.Cmd {
		if !m.gate(string(daemonlink.GateModelSwitch)) {
			return m.unavailable("switching models", string(daemonlink.GateModelSwitch))
		}
		if m.dlg.Top() != nil && m.dlg.Top().Modal() {
			return nil
		}
		feature[modelPickState](m, "modelpick").from = pickFromKey
		return m.openModelPicker()
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case modelpick.Chosen:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.applyModelChoice(msg.(modelpick.Chosen)) }
		case modelpick.Refresh:
			return func(m *Model, _ tea.Msg) tea.Cmd { return m.refreshModels() }
		case modelpick.EffortChosen:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				return m.effortChosen(msg.(modelpick.EffortChosen))
			}
		}
		return nil
	})
	// Esc (or Enter on the model in use) closes the picker with "Kept model
	// as X": a system record.
	closeRecorders[modelpick.ID] = func(m *Model, toast string) tea.Cmd {
		if toast == "" || feature[modelPickState](m, "modelpick").from != pickFromCommand {
			if feature[modelPickState](m, "modelpick").from == pickFromConfig {
				return nil
			}
			if toast != "" {
				m.toast(toast, 4*time.Second)
			}
			return nil
		}
		// Claude Code: "Kept model as `X`", a system line.
		rec, o := toast, recUser
		if name, ok := strings.CutPrefix(toast, "Kept model as "); ok {
			rec, o = "Kept model as "+codeSpan(name), recSystem
			m.showMidTurn(toast)
		}
		return m.record("model", "", rec, o, toastFallback(toast, 4*time.Second))
	}
	// Esc in the effort slider: Claude Code's "Cancelled" (user).
	closeRecorders[modelpick.EffortID] = func(m *Model, toast string) tea.Cmd {
		if toast == "" {
			return nil
		}
		return m.record("effort", "", toast, recUser, toastFallback(toast, 4*time.Second))
	}
	// The catalogue feeds the footer's ctx N% (context window per model).
	RegisterAttachHook(func(m *Model) tea.Cmd {
		if !m.gate(string(daemonlink.GateModelSwitch)) {
			return nil
		}
		return m.loadModels(nil)
	})
	RegisterSubmitOptionsHook(ultrathink)
	// The keyword is drawn as a rainbow in the composer only while it
	// will apply (a prompt, and ultrathinkApplies), as in Claude Code.
	RegisterSetupHook(func(m *Model) tea.Cmd {
		m.comp.AddMarker(func(buf []rune) []composer.Mark {
			if len(buf) == 0 || buf[0] == '!' || !ultrathinkText(string(buf)) || !m.ultrathinkApplies() {
				return nil
			}
			return ultrathinkMarks(buf)
		})
		return nil
	})
	RegisterSubmitHook(pathPrompt)
}

// slashPathRe is the first word of a text that starts with "/" and is a
// file path, not a slash command, for the ultrathink keyword (Claude
// Code 2.1.353, D353-62, measured live on the composer's rainbow mark):
// two or more path segments, the last with an extension, then an
// optional line and column and one "," or ":". `/src/x.go`,
// `/a/.env`, `/a/b.c:12:3` and `/a/b.c,` are paths; `/a/b`, `/x.go`,
// `/a/b.c/`, `/a//b.c`, `/a/b.c-d` and `/a/b.c;` are not.
var slashPathRe = regexp.MustCompile(`^(?:/[^/\s]+)+/[^/\s]*\.\w+(?::\d+){0,2}[,:]?$`)

// ultrathinkText reports whether the ultrathink keyword counts in text:
// any prompt that does not start with "/", and one whose first word is
// a file path (slashPathRe). A slash command gets neither the mark nor
// the effort, and nor does any other text that starts with "/", even
// when it is sent as a prompt (`/a/b ultrathink` goes out at the
// session's effort in Claude Code 2.1.353).
func ultrathinkText(text string) bool {
	if !strings.HasPrefix(text, "/") {
		return true
	}
	first := text
	if i := strings.IndexFunc(text, unicode.IsSpace); i >= 0 {
		first = text[:i]
	}
	return slashPathRe.MatchString(first)
}

// commandNameRe is Claude Code's test of a typed name that is no
// command: a name of these characters only is reported as unknown; any
// other is taken for a file path and the text is sent as a prompt.
var commandNameRe = regexp.MustCompile(`^[a-zA-Z0-9:_-]+$`)

// pathPrompt sends a text that starts with "/" as a prompt when its
// first word is no command and is a file path: it has a character no
// command name has (`/src/x.go fix this`, `/a/b`), or the path exists
// (`/tmp is full`). Claude Code 2.1.353, live: `/a/b hello`,
// `/x.go hello` and `/a/b.c hello` are sent as typed, while `/foo hello`
// and `/Tmp hello` give `Unknown command`.
func pathPrompt(m *Model, sub composer.Submission) (tea.Cmd, bool) {
	text := strings.TrimRight(sub.Text, "\n")
	if sub.Command == "" || sub.Shell || sub.Builtin || !strings.HasPrefix(text, "/") {
		return nil, false
	}
	name := sub.Command
	if _, ok := commands.Lookup(name); ok {
		return nil, false
	}
	st := feature[customCmds](m, "custom")
	if _, ok := st.kinds[name]; ok {
		return nil, false
	}
	if _, ok := st.aliases[name]; ok {
		return nil, false
	}
	if m.modelOnlyText(name) != "" || m.serviceCommandText(name) != "" || m.disabledSkillText(name) != "" {
		return nil, false
	}
	// The name as typed (sub.Command is in lower case).
	typed := text[1:]
	if i := strings.IndexFunc(typed, unicode.IsSpace); i >= 0 {
		typed = typed[:i]
	}
	if commandNameRe.MatchString(typed) {
		if _, err := os.Stat("/" + typed); err != nil {
			return nil, false
		}
	}
	m.comp.CloseMenu()
	m.rememberPastes(text, sub.Parts)
	m.rememberImages(text, sub.Images)
	return m.sendPrompt(text, sub.Queue), true
}

// helpWords and listWords are Claude Code's argument words that ask for
// help and for the current value (yG and DOe, shared by /model and
// /output-style).
var (
	helpWords = []string{"help", "-h", "--help"}
	listWords = []string{"list", "show", "display", "current", "view", "get", "check", "describe", "print", "version", "about", "status", "?"}
)

// currentModelText is Claude Code's gzo: "Current model: `X` (effort:
// high)", or with a model picked for this session only "Current model:
// `X` (this session only) (effort: high)\nBase model: `Y`".
func (m *Model) currentModelText(l modelList) string {
	p, mod := state.EffectiveModel(m.s)
	effort := state.Effort(m.s)
	if l.Session != nil {
		if l.Session.Model != "" {
			p, mod = l.Session.Provider, l.Session.Model
		}
		effort = l.Session.Effort
	}
	name := modelpick.ModelName(state.ModelInfo{Model: mod})
	info, known := state.FindModel(l.Models, p, mod)
	if known {
		name = displayName(info)
	}
	if l.Session != nil && strings.EqualFold(l.Session.Configured, "opusplan") {
		name = ccprompt.OpusPlanName
	}
	eff := ""
	if !known || info.SupportsEffort {
		if effort == "" && known {
			effort = info.DefaultEffort
		}
		if effort != "" {
			eff = " (effort: " + effort + ")"
		}
	}
	if feature[modelPickState](m, "modelpick").sessionOnly {
		return "Current model: " + codeSpan(name) + " (this session only)" + eff + "\nBase model: " + codeSpan(m.baseModelName(l))
	}
	return "Current model: " + codeSpan(name) + eff
}

// baseModelName names the model new sessions use: the model setting,
// else the daemon's default.
func (m *Model) baseModelName(l modelList) string {
	ref := m.prefs.String(prefs.Model)
	if ref == "" {
		if info, ok := state.FindModel(l.Models, l.Default.Provider, l.Default.Model); ok {
			return displayName(info)
		}
		return l.Default.Model
	}
	if info, ok := findModelRef(l, ref); ok {
		return displayName(info)
	}
	return ref
}

// modelPickState says where the open model picker came from: /model (its
// outcome is recorded), Alt+P (a toast) or the /config Model row (the
// outcome joins /config's record).
type modelPickState struct {
	from pickFrom
	// picker is the open picker (refresh updates it).
	picker *modelpick.Picker
	// sessionOnly: the session's model was picked for this session only
	// (Claude Code's mainLoopModelForSession); a saved pick clears it.
	sessionOnly bool
	// told are the models whose "isn't recognized" note went into the
	// record of the /model that switched to them: no warning row then.
	told map[string]bool
	// warning is the warning about the session's model that the header
	// shows (transcript.Header.ModelWarning).
	warning string
	// retiredTold is the retired model whose second notice was shown.
	retiredTold string
}

type pickFrom uint8

const (
	pickFromKey pickFrom = iota
	pickFromCommand
	pickFromConfig
)

// rainbow is the per-letter colour cycle of the ultrathink highlight.
var rainbow = []theme.Token{theme.Error, theme.Accent, theme.Warning, theme.Success, theme.ModePlan, theme.ModeAcceptEdits}

// ultrathinkMarks colours each letter of every "ultrathink" word (the
// same word rule as ultrathinkRe).
func ultrathinkMarks(buf []rune) []composer.Mark {
	const kw = "ultrathink"
	n := len(kw)
	word := func(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }
	var out []composer.Mark
	for i := 0; i+n <= len(buf); i++ {
		if !strings.EqualFold(string(buf[i:i+n]), kw) || (i > 0 && word(buf[i-1])) || (i+n < len(buf) && word(buf[i+n])) {
			continue
		}
		for j := 0; j < n; j++ {
			out = append(out, composer.Mark{Start: i + j, End: i + j + 1, Tok: rainbow[j%len(rainbow)]})
		}
		i += n - 1
	}
	return out
}

// loadModels fetches model.list for the session, stores the catalogue and
// runs then with the result.
//
// The request is for the session's provider and model as they are now:
// /fast's change hook asks again only when they change (PERF-WIRE-17;
// before, the first session change after the attach, a turn's start,
// fetched the list the attach had just read).
func (m *Model) loadModels(then func(m *Model, l modelList) tea.Cmd) tea.Cmd {
	if m.s != nil {
		cfg := m.s.Info().Config
		feature[fastState](m, "fast").seen = cfg["provider"] + "/" + cfg["model"]
	}
	return call(m, "model.list", map[string]any{"session_id": m.sid()}, func(m *Model, l modelList, err error) tea.Cmd {
		if err != nil {
			if then != nil {
				return m.failed("model.list", err)
			}
			return nil
		}
		p, mod := l.Default.Provider, l.Default.Model
		if l.Session != nil && l.Session.Model != "" {
			p, mod = l.Session.Provider, l.Session.Model
		}
		state.SetModelCatalog(m.s, l.Models, p, mod)
		m.noteProviders(l)
		if hb := m.hub(); hb != nil {
			id := m.newSessionModelID()
			hb.SetNewSessionModel(id, m.newSessionEffort(id), m.hubPickModels())
		}
		if l.Session != nil {
			fs := feature[fastState](m, "fast")
			fs.model, fs.preview, fs.price = l.Session.FastModel, l.Session.FastPreview, l.Session.FastPrice
		}
		m.warnUnknownModel(l, p, mod)
		if then != nil {
			return then(m, l)
		}
		return nil
	})
}

func (m *Model) openModelPicker() tea.Cmd {
	return m.loadModels(func(m *Model, l modelList) tea.Cmd {
		o := m.pickerOptions(l)
		p := modelpick.New(o)
		feature[modelPickState](m, "modelpick").picker = p
		return m.Push(p)
	})
}

// pickerOptions builds the picker from model.list: the models
// availableModels allows, the model in use, and whether it was picked
// (the session's own model or the model setting) or is the default.
func (m *Model) pickerOptions(l modelList) modelpick.Options {
	provider, model := state.EffectiveModel(m.s)
	effort := state.Effort(m.s)
	configured := m.s.Info().Config["model"] != "" || m.prefs.String(prefs.Model) != ""
	if l.Session != nil {
		if l.Session.Model != "" {
			provider, model = l.Session.Provider, l.Session.Model
		}
		effort = l.Session.Effort
	}
	if provider == l.Default.Provider && model == l.Default.Model && m.s.Info().Config["model"] == "" && m.prefs.String(prefs.Model) == "" {
		configured = false
	} else if model != "" && (provider != l.Default.Provider || model != l.Default.Model) {
		// The session runs another model than the default (a model
		// setting, ANTHROPIC_MODEL): Claude Code marks it, as a Custom
		// model row when no list names it.
		configured = true
	}
	setting := ""
	if l.Session != nil {
		setting = l.Session.Configured
	}
	allow := m.availableModels()
	var models []state.ModelInfo
	for _, mi := range l.Models {
		if allow.allows(mi) {
			models = append(models, mi)
		}
	}
	sessionModel, base := "", ""
	if feature[modelPickState](m, "modelpick").sessionOnly && model != "" {
		sessionModel = model
		if info, ok := state.FindModel(l.Models, provider, model); ok {
			sessionModel = displayName(info)
		}
		base = m.baseModelName(l)
	}
	return modelpick.Options{
		SessionModel: sessionModel, BaseModel: base,
		Models: models, Providers: l.pickerProviders(),
		DefaultProvider: l.Default.Provider, DefaultModel: l.Default.Model,
		Provider: provider, Model: model, Configured: configured, Setting: setting,
		Effort: effort, Levels: l.EffortLevels,
		FromConfig: feature[modelPickState](m, "modelpick").from == pickFromConfig,
		CanRefresh: m.gate(string(daemonlink.GateModelRefresh)),
		FastNote:   m.fastPickerNote(),
		Ultracode:  m.ultracodeOn() && m.gate(string(GateUltracode)) && m.gate(string(GateWorkflows)),
	}
}

// refreshModels fetches the providers' model lists again (model.list
// {refresh: true}) and updates the open picker.
func (m *Model) refreshModels() tea.Cmd {
	return call(m, "model.list", map[string]any{"session_id": m.sid(), "refresh": true}, func(m *Model, l modelList, err error) tea.Cmd {
		st := feature[modelPickState](m, "modelpick")
		if err != nil {
			if st.picker != nil {
				st.picker.Update(st.picker.Models(), l.pickerProviders())
			}
			return m.failed("model.list", err)
		}
		p, mod := l.Default.Provider, l.Default.Model
		if l.Session != nil && l.Session.Model != "" {
			p, mod = l.Session.Provider, l.Session.Model
		}
		state.SetModelCatalog(m.s, l.Models, p, mod)
		if st.picker != nil && m.dlg.Get(modelpick.ID) == st.picker {
			o := m.pickerOptions(l)
			st.picker.Update(o.Models, o.Providers)
		}
		return nil
	})
}

// defaultEffortLevels are Claude Code's levels (Kt), used when the
// daemon does not list the model's.
var defaultEffortLevels = []string{"low", "medium", "high", "xhigh", "max"}

// effortDescriptions are Claude Code's $9a, the tail of "Set effort
// level to X: …" and "Current effort level: X (…)".
var effortDescriptions = map[string]string{
	"low":    "Quick, straightforward implementation with minimal overhead",
	"medium": "Balanced approach with standard implementation and testing",
	"high":   "Comprehensive implementation with extensive testing and documentation",
	"xhigh":  "Deeper reasoning than high, just below maximum (on supported models)",
	"max":    "Maximum capability with deepest reasoning. " + modelpick.MaxWarning,
}

// effortUsageLines are Claude Code's rUr level lines of /effort help.
var effortUsageLines = map[string]string{
	"low":    "Quick, straightforward implementation",
	"medium": "Balanced approach with standard testing",
	"high":   "Comprehensive implementation with extensive testing",
	"xhigh":  "Extended reasoning with thorough analysis (on supported models)",
	"max":    "Maximum capability with deepest reasoning (on supported models)",
}

func effortDescription(l string) string {
	if d, ok := effortDescriptions[l]; ok {
		return d
	}
	return effortDescriptions["medium"]
}

// effortTarget is the session's model as /effort sees it.
type effortTarget struct {
	id, name string
	// current is the session's effort ("" = auto).
	current string
	known   bool
	info    state.ModelInfo
	levels  []string
	// locked is the level the managed lockedEffortLevel fixes.
	locked string
	// env and envLevel: CLAUDE_CODE_EFFORT_LEVEL's value and the level it
	// means ("auto"), when it overrides the session's effort.
	env, envLevel string
}

// resolvedModel is the family row of models that stands for the model
// id name (its Resolved), on provider when one is given.
func resolvedModel(models []state.ModelInfo, provider, name string) (state.ModelInfo, bool) {
	if name == "" {
		return state.ModelInfo{}, false
	}
	for _, m := range models {
		if m.Resolved == name && (provider == "" || m.Provider == provider) {
			return m, true
		}
	}
	return state.ModelInfo{}, false
}

// effortModel resolves the session's model and its effort levels.
func (m *Model) effortModel(then func(m *Model, t effortTarget) tea.Cmd) tea.Cmd {
	resolve := func(m *Model, l *modelList, levels []string) tea.Cmd {
		p, name := state.EffectiveModel(m.s)
		models := state.ModelCatalog(m.s)
		if l != nil {
			models = l.Models
			if l.Session != nil && l.Session.Model != "" {
				p, name = l.Session.Provider, l.Session.Model
			}
		}
		t := effortTarget{id: name, name: name, levels: levels, current: state.Effort(m.s)}
		if l != nil && l.Session != nil {
			t.current = l.Session.Effort
			t.env, t.envLevel = l.Session.EffortEnv, l.Session.EffortEnvLevel
		}
		if info, ok := state.FindModel(models, p, name); ok {
			t.known, t.info, t.name, t.id = true, info, displayName(info), info.Model
			if len(info.EffortLevels) > 0 {
				t.levels = info.EffortLevels
			}
		} else if info, ok := resolvedModel(models, p, name); ok {
			// The session's model is the one a family row stands for
			// (the list has "opus", the session claude-opus-5-6): its
			// levels and default are the row's. Claude Code 2.1.358,
			// live: /effort opens on medium for Opus 5.6 and "/effort
			// current" says "Effort level: auto (currently medium)".
			t.known, t.info = true, info
			t.info.Model = name
			if cm, ok := ccprompt.LookupClaudeModel(name); ok {
				t.name = cm.Name
			}
			if len(info.EffortLevels) > 0 {
				t.levels = info.EffortLevels
			}
		}
		if len(t.levels) == 0 {
			t.levels = defaultEffortLevels
		}
		if l != nil && l.Session != nil && l.Session.EffortSource == "locked" && l.Session.EffortLevel != "" {
			// lockedEffortLevel: no other level is offered (Claude Code
			// 2.1.340).
			t.locked = l.Session.EffortLevel
			t.levels, t.current = []string{t.locked}, t.locked
		}
		return then(m, t)
	}
	if m.gate(string(daemonlink.GateModelSwitch)) {
		return m.loadModels(func(m *Model, l modelList) tea.Cmd {
			return resolve(m, &l, l.EffortLevels)
		})
	}
	// Older daemons list their effort levels in runtime.capabilities.
	return call(m, "runtime.capabilities", nil, func(m *Model, c struct {
		EffortLevels []string `json:"effort_levels"`
	}, err error) tea.Cmd {
		if err != nil {
			return m.failed("runtime.capabilities", err)
		}
		return resolve(m, nil, c.EffortLevels)
	})
}

// effortCommand is /effort as Claude Code 2.1.337 (vl): help, current,
// auto, a level, or the slider.
func (m *Model) effortCommand(args string) tea.Cmd {
	rec := func(text string) tea.Cmd {
		return m.record("effort", args, text, recUser, noticeFallback(text))
	}
	return m.effortModel(func(m *Model, t effortTarget) tea.Cmd {
		if slices.Contains(helpWords, args) {
			ultra := m.ultracodeAvailable(t)
			text := "Usage: /effort [" + strings.Join(t.levels, "|") + "|auto"
			if ultra {
				text += "|ultracode [on|off]"
			}
			text += "]\n\nEffort levels:\n"
			for _, l := range t.levels {
				text += "- " + l + ": " + effortUsageLines[l] + "\n"
			}
			text += "- auto: Use the default effort level for your model"
			if ultra {
				text += "\n\nUltracode (any effort level, this session only):\n- ultracode [on|off]: Dynamic workflows on every task, this session only"
			}
			return rec(text)
		}
		// Claude Code 2.1.339 says "Effort is fixed on <model>" only for
		// a model its served model list marks as taking no effort; for a
		// model it does not know it opens the slider. sxh's counterpart
		// of that list is a model declared in the configuration or a
		// modelPicker row; a model only discovered or guessed gets the
		// slider.
		if t.known && !t.info.SupportsEffort && effortDeclared(t.info) {
			return rec("Effort is fixed on " + t.name)
		}
		lower := strings.ToLower(args)
		if lower == "med" {
			lower = "medium"
		}
		if t.locked != "" && lower != "" && lower != "current" && lower != "status" && lower != t.locked {
			if _, ok := ultracodeArg(lower); !ok {
				return rec("Effort is fixed at " + t.locked + " by your organization's managed settings (lockedEffortLevel)")
			}
		}
		if on, ok := ultracodeArg(lower); ok {
			return m.setUltracode(args, on, t)
		}
		ultra := ""
		if m.ultracodeOn() && m.ultracodeAvailable(t) {
			ultra = " · Ultracode on"
		}
		switch lower {
		case "current", "status":
			if cur := t.current; cur != "" {
				return rec("Current effort level: " + cur + " (" + effortDescription(cur) + ")" + ultra)
			}
			if d := t.info.DefaultEffort; d != "" {
				return rec("Effort level: auto (currently " + d + ")" + ultra)
			}
			return rec("Effort level: auto" + ultra)
		case "":
			*feature[effortTarget](m, "effort") = t
			return m.effortSlider(t, t.current)
		case "auto", "unset":
			return m.setEffortChecked(args, "", false, &t, false)
		}
		if lower == "med" {
			lower = "medium"
		}
		if !slices.Contains(defaultEffortLevels, lower) {
			return rec("Unknown option: " + args + ". Options: " + m.effortOptions(t))
		}
		if capped, _ := effortCapped(t); !slices.Contains(capped, lower) && slices.Contains(t.levels, lower) {
			// Claude Code: the level is clamped to the cap and says so.
			to := capped[len(capped)-1]
			effortState(m).capped = "Effort '" + lower + "' exceeds the cap for " + t.name + " set by your settings or organization; set to '" + to + "' instead"
			lower = to
		}
		return m.setEffortChecked(args, lower, false, &t, false)
	})
}

// setEffortChecked is setEffortLevel behind Claude Code's cache-miss
// question: a change of the applied level while the prompt cache may be
// warm asks first. No records "Kept effort level as <level>" for a typed
// /effort, and goes back to the slider from the slider.
func (m *Model) setEffortChecked(args, level string, sessionOnly bool, t *effortTarget, fromSlider bool) tea.Cmd {
	cur := state.Effort(m.s)
	applied := func(l string) string {
		if l == "" {
			if t != nil && t.info.DefaultEffort != "" {
				return t.info.DefaultEffort
			}
			return "high"
		}
		return l
	}
	if t == nil || !t.known || !t.info.SupportsEffort || applied(level) == applied(cur) || !m.cacheMissAsks() {
		return m.setEffortLevel(args, level, sessionOnly, t)
	}
	return m.confirmCacheMiss("effort", level, false, func(m *Model) tea.Cmd {
		return m.setEffortLevel(args, level, sessionOnly, t)
	}, func(m *Model) tea.Cmd {
		effortState(m).suffix, effortState(m).capped = "", ""
		if fromSlider {
			return m.effortSlider(*t, cur)
		}
		kept := cur
		if kept == "" {
			kept = "auto"
		}
		text := "Kept effort level as " + kept
		return m.record("effort", args, text, recUser, toastFallback(text, 4*time.Second))
	})
}

// setEffortLevel applies level ("" = auto) to the session and, unless
// sessionOnly (or a level Claude Code never saves, max), saves it as the
// model's effort for new sessions; the outcome is Claude Code's record:
// "Set effort level to X (saved as your default for new sessions): …",
// "Effort level set to auto", or "Couldn't set effort level: …".
func (m *Model) setEffortLevel(args, level string, sessionOnly bool, t *effortTarget) tea.Cmd {
	if level == "max" || m.o.Prefs == nil {
		sessionOnly = true
	}
	return m.configureThen(map[string]any{"effort": level}, func(m *Model) tea.Cmd {
		var save tea.Cmd
		if !sessionOnly && t.id != "" {
			save = m.setPrefs(effortChange(t.id, level))
		}
		var text string
		capped := effortState(m).capped
		effortState(m).capped = ""
		shown := level
		if shown == "" {
			shown = "auto"
		}
		switch {
		case t != nil && t.env != "" && t.envLevel != shown && level == "max":
			// Claude Code's /effort under CLAUDE_CODE_EFFORT_LEVEL.
			text = "Not applied: CLAUDE_CODE_EFFORT_LEVEL=" + t.env + " overrides effort this session, and " + shown + " is session-only (nothing saved)"
		case t != nil && t.env != "" && t.envLevel != shown:
			text = "CLAUDE_CODE_EFFORT_LEVEL=" + t.env + " overrides this session — clear it and " + shown + " takes over"
		case capped != "" && sessionOnly:
			text = capped + " (this session only): " + effortDescription(level)
		case capped != "":
			text = capped + " (saved as your default for new sessions): " + effortDescription(level)
		case level == "" && sessionOnly:
			text = "Effort level set to auto (this session only)"
		case level == "":
			text = "Effort level set to auto"
		case sessionOnly:
			text = "Set effort level to " + level + " (this session only): " + effortDescription(level)
		default:
			text = "Set effort level to " + level + " (saved as your default for new sessions): " + effortDescription(level)
		}
		if t == nil || t.env == "" || t.envLevel == shown {
			// Applied: while a turn runs Claude Code 2.1.341 shows no
			// text, only the effort notice "<glyph> <level> · may wait
			// for your next message" (effortText).
			m.showMidTurn("")
		}
		text += m.takeEffortSuffix()
		return tea.Batch(save, m.record("effort", args, text, recUser, toastFallback(text, 5*time.Second)))
	}, func(m *Model, err error) tea.Cmd {
		effortState(m).suffix, effortState(m).capped = "", ""
		text := "Couldn't set effort level: " + errText(err)
		return m.record("effort", args, text, recUser, toastFallback(text, 6*time.Second))
	})
}

// switchModelArgs handles `/model <name> [effort]`: the session switches
// and the name is saved as the default for new sessions, as Claude Code
// does. The name is a model reference (provider/model, provider/, an id
// or an alias); the daemon resolves it.
func (m *Model) switchModelArgs(args string) tea.Cmd {
	return m.loadModels(func(m *Model, l modelList) tea.Cmd {
		return m.switchModel(args, l)
	})
}

// isProvider reports whether model.list names provider p.
func (l modelList) isProvider(p string) bool {
	for _, x := range l.Providers {
		if x.Name == p {
			return true
		}
	}
	for _, x := range l.Models {
		if x.Provider == p {
			return true
		}
	}
	return false
}

// modelNotAvailable is Claude Code's refusal of a model availableModels
// does not allow.
func modelNotAvailable(name string) string {
	return "Model '" + name + "' is not available. Your organization restricts model selection."
}

// switchModel is the typed `/model <name> [effort]`. A switch to another
// model while the prompt cache is warm asks first (Claude Code's typed
// route draws JIe kind "model": `Switch model?`); "No, go back" records
// "Kept model as `X`" as a system line.
func (m *Model) switchModel(args string, l modelList) tea.Cmd {
	f := strings.Fields(args)
	name := f[0]
	if strings.EqualFold(name, "haiku[1m]") {
		// Claude Code 2.1.351 refuses the 1M form of haiku typed here
		// (--model takes it).
		text := "'" + name + "' isn't available: the haiku setting switches models in plan mode and has no 1M form. Run /model haiku, or /model sonnet[1m] for a 1M context window."
		return m.record("model", args, text, recSystem, toastFallback(text, 6*time.Second))
	}
	allow := m.availableModels()
	if name != "default" && !allow.allowsTyped(name, l) {
		text := modelNotAvailable(name)
		return m.record("model", args, text, recSystem, toastFallback(text, 6*time.Second))
	}
	if target, changes := m.typedModelTarget(name, l); changes && m.cacheMissAsks() {
		return m.confirmCacheMiss("model", target, false, func(m *Model) tea.Cmd {
			return m.switchModelNow(args, l)
		}, func(m *Model) tea.Cmd {
			kept := m.currentModelLabel()
			m.showMidTurn("Kept model as " + kept)
			return m.record("model", args, "Kept model as "+codeSpan(kept), recSystem, toastFallback("Kept model as "+kept, 4*time.Second))
		})
	}
	return m.switchModelNow(args, l)
}

// typedModelTarget names the model a typed `/model <name>` switches to
// as the question shows it, and reports whether it differs from the
// model in use. An unknown name is left to the daemon to judge: it
// counts as a change.
func (m *Model) typedModelTarget(name string, l modelList) (string, bool) {
	curP, curM := state.EffectiveModel(m.s)
	if l.Session != nil && l.Session.Model != "" {
		curP, curM = l.Session.Provider, l.Session.Model
	}
	if name == "default" {
		shown := headerModelName(l.Models, l.Default.Provider, l.Default.Model) + " (default)"
		return shown, l.Default.Model != curM || (l.Default.Provider != "" && curP != "" && l.Default.Provider != curP)
	}
	info, ok := findModelRef(l, name)
	if !ok {
		return ccprompt.ModelName(name), name != curM
	}
	return displayName(info), info.Model != curM || (info.Provider != "" && curP != "" && info.Provider != curP)
}

// switchModelNow applies a typed switch (after the cache-miss question,
// when one was asked).
func (m *Model) switchModelNow(args string, l modelList) tea.Cmd {
	f := strings.Fields(args)
	name := f[0]
	if name == "default" {
		return m.resetModel(args, l)
	}
	changes := map[string]any{"model": name}
	if !m.gate(string(daemonlink.GateModelRef)) {
		// An older daemon takes the provider apart.
		if p, mod, ok := strings.Cut(name, "/"); ok && l.isProvider(p) {
			changes["provider"], changes["model"] = p, mod
		}
	}
	effort, withEffort := "", len(f) > 1
	if withEffort {
		effort = strings.ToLower(f[1])
		if effort == "auto" || effort == "default" {
			effort = ""
		}
		changes["effort"] = effort
	}
	if m.gate("model_notice") {
		changes["typed_model"] = true
	}
	return m.configureModel(changes, func(m *Model, notice string) tea.Cmd {
		shown := ccprompt.ModelName(name) // "Sonnet 4.6 (1M context)"
		if info, ok := findModelRef(l, name); ok {
			shown = displayName(info)
		}
		if id := noticeModel(notice); id != "" {
			shown = ccprompt.ModelName(id)
			if info, ok := findModelRef(l, id); ok {
				shown = displayName(info)
			}
		}
		tail := " and saved as your default for new sessions"
		save := []prefs.Change{{Pref: prefs.Model, Value: name}}
		if info, ok := findModelRef(l, name); ok && withEffort {
			save = append(save, effortChange(info.Model, effort))
		}
		feature[modelPickState](m, "modelpick").sessionOnly = false
		if m.o.Prefs == nil {
			// Nowhere to save: the switch is this session's.
			tail, save = " for this session only", nil
		}
		if withEffort {
			tail += " with " + effortWord(effort) + " effort"
		}
		tail += m.fastSpeedNote(m.switchedModelID(l, name))
		text, rec := "Set model to "+shown+tail, "Set model to "+codeSpan(shown)+tail+modelEnvNote(save != nil)
		if notice != "" {
			rec = kit.Clean(notice) + "\n" + rec
		}
		// While a turn runs the notice shows the name without the code
		// span (Claude Code 2.1.341: "Set model to Sonnet 5.5 and saved
		// as your default for new sessions").
		m.showMidTurn(text)
		// A model nobody lists: Claude Code 2.1.358 says so in the
		// record, not on the warning row (live, OWN-122).
		st := feature[modelPickState](m, "modelpick")
		if st.told == nil {
			st.told = map[string]bool{}
		}
		st.told[name] = true
		done := func(m *Model, note string) tea.Cmd {
			if note != "" {
				rec += "\n" + note
			}
			return m.record("model", args, rec, recUser, toastFallback(text, 5*time.Second))
		}
		after := call(m, "model.list", map[string]any{"session_id": m.sid()}, func(m *Model, l2 modelList, err error) tea.Cmd {
			if err != nil || l2.Session == nil || l2.Session.Model == "" {
				return done(m, "")
			}
			st.told[l2.Session.Model] = true
			_, long := unknownModelTexts(l2, l2.Session.Provider, l2.Session.Model)
			return done(m, long)
		})
		return tea.Batch(m.setPrefs(save...), after)
	}, func(m *Model, err error) tea.Cmd {
		text := modelNotChanged(err)
		return m.record("model", args, text, recSystem, toastFallback(text, 6*time.Second))
	})
}

// switchedModelID is the id of the model a typed name switches to.
func (m *Model) switchedModelID(l modelList, name string) string {
	if info, ok := findModelRef(l, name); ok {
		return info.Model
	}
	return name
}

// modelEnvNote is Claude Code 2.1.341's second line when a saved default
// is overridden by the environment (live: "ANTHROPIC_MODEL is set to
// `gpt-6-luna` — new sessions use that while it is set"); sxh-daemon
// gives ANTHROPIC_MODEL (SXH_ANTHROPIC_MODEL) the same precedence.
func modelEnvNote(saved bool) string {
	if !saved {
		return ""
	}
	for _, n := range envx.Names("ANTHROPIC_MODEL") {
		if v := strings.TrimSpace(os.Getenv(n)); v != "" {
			return "\n     " + n + " is set to " + codeSpan(kit.Clean(v)) + " — new sessions use that while it is set"
		}
	}
	return ""
}

// resetModel is `/model default`: the session goes back to the daemon's
// default model and the model setting is removed, as Claude Code's
// default (model null) does.
func (m *Model) resetModel(args string, l modelList) tea.Cmd {
	changes := map[string]any{"provider": l.Default.Provider, "model": l.Default.Model}
	// Claude Code names the model ("Opus 5.5 (default)").
	shown := headerModelName(l.Models, l.Default.Provider, l.Default.Model) + " (default)"
	return m.configureThen(changes, func(m *Model) tea.Cmd {
		feature[modelPickState](m, "modelpick").sessionOnly = false
		tail := " and saved as your default for new sessions"
		var save []prefs.Change
		if m.o.Prefs == nil {
			tail = " for this session only"
		} else {
			save = []prefs.Change{{Pref: prefs.Model}}
		}
		tail += m.fastSpeedNote(l.Default.Model)
		text, rec := "Set model to "+shown+tail, "Set model to "+codeSpan(shown)+tail+modelEnvNote(m.o.Prefs != nil)
		// While a turn runs the notice shows the name without the code
		// span (Claude Code 2.1.341: "Set model to Sonnet 5.5 and saved
		// as your default for new sessions").
		m.showMidTurn(text)
		return tea.Batch(m.setPrefs(save...), m.record("model", args, rec, recUser, toastFallback(text, 5*time.Second)))
	}, func(m *Model, err error) tea.Cmd {
		text := modelNotChanged(err)
		return m.record("model", args, text, recSystem, toastFallback(text, 6*time.Second))
	})
}

// findModelRef finds the model a reference names in model.list. A
// Claude Code family alias (opus, sonnet, haiku, fable) the list does
// not name is, on an anthropic provider, the model sxh-daemon sends for
// it (Claude Code's alias table), named as Claude Code names it
// ("Sonnet 5.5").
func findModelRef(l modelList, ref string) (state.ModelInfo, bool) {
	if info, ok := l.claudeAliasModel(ref); ok {
		return info, true
	}
	if p, mod, ok := strings.Cut(ref, "/"); ok && l.isProvider(p) {
		if mod == "" {
			for _, x := range l.Providers {
				if x.Name == p {
					return state.FindModel(l.Models, p, x.DefaultModel)
				}
			}
		}
		return state.FindModel(l.Models, p, mod)
	}
	if info, ok := state.FindModel(l.Models, "", ref); ok {
		return info, true
	}
	return l.familyAliasModel(ref)
}

// ccFamilyModels is Claude Code's family alias table on the Anthropic
// API (claudemodel.FamilyModel), for the names of a catalogue that has
// no alias rows yet.
var ccFamilyModels = map[string]string{
	"opus": claudemodel.FamilyModel("opus"), "sonnet": claudemodel.FamilyModel("sonnet"),
	"haiku": claudemodel.FamilyModel("haiku"), "fable": claudemodel.FamilyModel("fable"),
}

// sessionProvider is the provider of the session's model: the session's,
// else the daemon's default.
func (l modelList) sessionProvider() string {
	if l.Session != nil && l.Session.Provider != "" {
		return l.Session.Provider
	}
	return l.Default.Provider
}

// anthropicProvider reports whether the named provider is of type
// anthropic.
func (l modelList) anthropicProvider(name string) bool {
	for _, p := range l.Providers {
		if p.Name == name {
			return p.Kind == "anthropic"
		}
	}
	return false
}

// familyAliasModel is the model a Claude Code family alias names on the
// session's anthropic provider (false for any other name or provider).
func (l modelList) familyAliasModel(alias string) (state.ModelInfo, bool) {
	if !claudemodel.IsFamily(alias) {
		return state.ModelInfo{}, false
	}
	return l.claudeAliasModel(alias)
}

// claudeAliasModel is the model one of Claude Code's aliases (sonnet,
// best, opus[1m], opusplan, …) names on the session's provider, when
// that provider serves them (its alias rows, or an anthropic provider):
// Model is the id it resolves to outside plan mode ("opusplan" stays
// itself), Display Claude Code's name of it ("Sonnet 5.5", "Opus in
// plan mode, else Sonnet").
func (l modelList) claudeAliasModel(name string) (state.ModelInfo, bool) {
	if !claudemodel.IsAlias(name) || strings.EqualFold(strings.TrimSpace(name), "default") {
		return state.ModelInfo{}, false
	}
	prov := l.sessionProvider()
	rows := map[string]state.ModelInfo{}
	for _, m := range l.Models {
		if (prov == "" || m.Provider == prov) && m.Source == state.SourceAlias {
			rows[m.Model] = m
		}
	}
	if len(rows) == 0 && !l.anthropicProvider(prov) {
		return state.ModelInfo{}, false
	}
	if strings.EqualFold(strings.TrimSpace(name), "opusplan") {
		return state.ModelInfo{Provider: prov, Model: "opusplan", Display: ccprompt.OpusPlanName}, true
	}
	family, long := strings.CutSuffix(claudemodel.AliasFor(name, false), claudemodel.Long)
	info, ok := rows[family]
	id := info.Resolved
	if !ok || id == "" {
		info, id = state.ModelInfo{Provider: prov}, claudemodel.FamilyModel(family)
	}
	if long && !claudemodel.NativeLong(id) {
		id += claudemodel.Long
	}
	info.Model, info.Resolved, info.Source = id, "", ""
	info.Aliases, info.Description = nil, ""
	info.Display = ccprompt.ModelName(id)
	return info, true
}

// currentModelLabel names the session's model as Claude Code's /model
// description does: its display name from the catalogue, else its id.
func (m *Model) currentModelLabel() string {
	p, mod := state.EffectiveModel(m.s)
	if mod == "" {
		return ""
	}
	if info, ok := state.FindModel(state.ModelCatalog(m.s), p, mod); ok && info.Display != "" {
		return displayName(info)
	}
	// Claude Code's name of a Claude model ("Opus 5.5").
	return headerModelName(nil, p, mod)
}

// currentEffortLevels lists the effort levels of the session's model
// ("" when the catalogue does not say).
func (m *Model) currentEffortLevels() []string {
	p, mod := state.EffectiveModel(m.s)
	if info, ok := state.FindModel(state.ModelCatalog(m.s), p, mod); ok {
		return info.EffortLevels
	}
	return nil
}

// displayName names a model in messages (modelpick.ModelName): an
// alias row by its model, else its display name, else Claude Code's
// name of a Claude model, else its id.
func displayName(m state.ModelInfo) string { return modelpick.ModelName(m) }

// effortChange writes (or, for the default, removes) the effort of a
// model: modelSettings.<model id>.effortLevel.
func effortChange(modelID, effort string) prefs.Change {
	if effort == "" {
		return prefs.Change{Pref: prefs.ModelEffort(modelID)}
	}
	return prefs.Change{Pref: prefs.ModelEffort(modelID), Value: effort}
}

// configureRefusal is the daemon's reason for refusing a switch.
func configureRefusal(err error) string { return errText(err) }

// modelNotChanged is the line of a refused switch: Claude Code's
// "Couldn't switch model: <reason>", or its policy refusal alone ("Model
// 'x' is not available. Your organization restricts model selection.").
func modelNotChanged(err error) string {
	t := configureRefusal(err)
	if strings.HasSuffix(t, "Your organization restricts model selection.") || strings.HasPrefix(t, "Model switch ") {
		// A PreModelSwitch hook's refusal stands alone (Claude Code's S9).
		return t
	}
	return "Couldn't switch model: " + t
}

// modelRef is how a pick is saved in the model setting: the id, with
// its provider when that is not the default provider.
func modelRef(c modelpick.Chosen, defaultProvider string) string {
	if c.Provider != "" && c.Provider != defaultProvider {
		return c.Provider + "/" + c.Model
	}
	return c.Model
}

func (m *Model) applyModelChoice(c modelpick.Chosen) tea.Cmd {
	from := feature[modelPickState](m, "modelpick").from
	if (c.ModelChanged || c.EffortChanged) && m.cacheMissAsks() {
		kind, target := "effort", c.Effort
		if c.ModelChanged {
			kind, target = "model", c.Name
		}
		return m.confirmCacheMiss(kind, target, false, func(m *Model) tea.Cmd {
			return m.applyModelChoiceNow(c, from)
		}, func(m *Model) tea.Cmd {
			feature[modelPickState](m, "modelpick").from = from
			return m.openModelPicker()
		})
	}
	return m.applyModelChoiceNow(c, from)
}

// applyModelChoiceNow applies a picked model (after the cache-miss
// question, when one was asked).
func (m *Model) applyModelChoiceNow(c modelpick.Chosen, from pickFrom) tea.Cmd {
	changes := map[string]any{}
	if c.ModelChanged || !c.SessionOnly {
		changes["provider"] = c.Provider
		changes["model"] = c.Model
	}
	if c.EffortChanged {
		changes["effort"] = c.Effort
	}
	defaultProvider := ""
	for _, mi := range state.ModelCatalog(m.s) {
		if mi.Default && defaultProvider == "" {
			defaultProvider = mi.Provider
		}
	}
	if m.o.Prefs == nil {
		// Nowhere to save: the choice is this session's.
		c.SessionOnly = true
	}
	var save []prefs.Change
	if !c.SessionOnly {
		if c.Default {
			save = append(save, prefs.Change{Pref: prefs.Model})
		} else {
			save = append(save, prefs.Change{Pref: prefs.Model, Value: modelRef(c, defaultProvider)})
		}
		if c.EffortChanged && c.ID != "" {
			save = append(save, effortChange(c.ID, c.Effort))
		}
	}
	tail := " and saved as your default for new sessions"
	if c.SessionOnly {
		tail = " for this session only"
	}
	if c.EffortChanged {
		tail += " with " + effortWord(c.Effort) + " effort"
	}
	id := c.ID
	if id == "" {
		id = c.Model
	}
	tail += m.fastSpeedNote(id)
	text, rec := "Set model to "+c.Name+tail, "Set model to "+codeSpan(c.Name)+tail
	var applied func(m *Model) tea.Cmd
	failed := func(m *Model, err error) tea.Cmd {
		if reason, ok := modelSwitchAsk(err); ok {
			return m.confirmModelSwitch(c, reason, changes, applied, from)
		}
		text := modelNotChanged(err)
		if from != pickFromCommand {
			m.toast(text, 6*time.Second)
			return nil
		}
		return m.record("model", "", text, recSystem, toastFallback(text, 6*time.Second))
	}
	applied = func(m *Model) tea.Cmd {
		saved := m.setPrefs(save...)
		if c.ModelChanged || !c.SessionOnly {
			feature[modelPickState](m, "modelpick").sessionOnly = c.SessionOnly && m.o.Prefs != nil
		}
		switch from {
		case pickFromConfig:
			shown := c.Name
			if !c.Default {
				shown = modelRef(c, defaultProvider)
				if c.Name != c.Model {
					shown += " (" + c.Model + ")"
				}
			}
			// Claude Code 2.1.346: "Set model to **<model>**", first.
			m.noteConfigChange("model", "Set model to **"+shown+"**")
			m.refreshSettings()
			return saved
		case pickFromKey:
			m.toast(text, 5*time.Second)
			return saved
		}
		return tea.Batch(saved, m.record("model", "", rec, recUser, toastFallback(text, 5*time.Second)))
	}
	return m.configureThen(changes, applied, failed)
}

// modelSwitchAsk reports a switch a PreModelSwitch hook asked the user
// to confirm (session.configure -32004 data reason "confirm_required"),
// with the hook's reason.
func modelSwitchAsk(err error) (string, bool) {
	var re *daemonlink.RPCError
	if !errors.As(err, &re) {
		return "", false
	}
	d, _ := re.Data.(map[string]any)
	if d["reason"] != "confirm_required" || d["hook_event"] != "PreModelSwitch" {
		return "", false
	}
	r, _ := d["message"].(string)
	return r, true
}

const modelSwitchConfirmID = "model-switch-confirm"

// confirmModelSwitch is Claude Code 2.1.337's confirmation of a picked
// model a PreModelSwitch hook asked about (JIe with hookReason):
//
//	Switch model?
//	A PreModelSwitch hook asked you to confirm
//
//	<the hook's reason, or "Confirm switching the model">
//
//	❯ 1. Yes, switch to <model>
//	  2. No, go back
//
// Yes sends the switch again with confirm_model_switch (the hooks do
// not run again) unless the model changed meanwhile ("The model changed
// while you were confirming; pick again"); No or Esc go back to the
// picker.
func (m *Model) confirmModelSwitch(c modelpick.Chosen, reason string, changes map[string]any, applied func(m *Model) tea.Cmd, from pickFrom) tea.Cmd {
	if reason == "" {
		reason = "Confirm switching the model"
	}
	vetted := m.s.Model()
	env := m.env()
	sub := []string{"  " + env.Theme.Render(theme.Subtle, "A PreModelSwitch hook asked you to confirm"), ""}
	lines := dialogs.Indent(term.Sanitize(reason, term.Prose), max(m.w-2, 10), 2)
	if len(lines) > 7 {
		lines = lines[:7] // Claude Code shows GRt+1 rows of the reason
	}
	sub = append(sub, lines...)
	sel := dialogs.NewSelect([]dialogs.Option{
		{Label: "Yes, switch to " + c.Name, Value: "yes"},
		{Label: "No, go back", Value: "no"},
	})
	back := func() tea.Cmd {
		feature[modelPickState](m, "modelpick").from = from
		return tea.Batch(dialogs.Close(modelSwitchConfirmID, ""), m.openModelPicker())
	}
	return m.Push(&kit.Menu{
		PaneID: modelSwitchConfirmID, Heading: "Switch model?", HeadingTok: theme.Warning, RuleTok: theme.Warning,
		Subtitle: sub,
		Sel:      sel,
		Hint:     "enter to confirm · esc to cancel",
		Choose: func(o dialogs.Option) tea.Cmd {
			if o.Value != "yes" {
				return back()
			}
			closeCmd := dialogs.Close(modelSwitchConfirmID, "")
			if m.s.Model() != vetted {
				text := "The model changed while you were confirming; pick again"
				return tea.Batch(closeCmd, m.record("model", "", text, recSystem, toastFallback(text, 6*time.Second)))
			}
			again := map[string]any{"confirm_model_switch": true}
			for k, v := range changes {
				again[k] = v
			}
			return tea.Batch(closeCmd, m.configureThen(again, applied, func(m *Model, err error) tea.Cmd {
				text := "Couldn't switch model: " + configureRefusal(err)
				return m.record("model", "", text, recSystem, toastFallback(text, 6*time.Second))
			}))
		},
		Cancel: back,
	})
}

// saveModelSetting is the /config Model row set with key=value: the
// session switches and the name is saved.
func (m *Model) saveModelSetting(name string) tea.Cmd {
	changes := map[string]any{"model": name}
	return m.configureThen(changes, func(m *Model) tea.Cmd {
		return m.setPref(prefs.Model, name)
	}, func(m *Model, err error) tea.Cmd {
		m.toast(configureRefusal(err)+" · model not changed", 6*time.Second)
		return nil
	})
}

func effortWord(e string) string { return strings.ToLower(modelpick.EffortLabel(e)) }

// configure sends session.configure; the mirror follows from the
// session.config_changed event.
func (m *Model) configure(changes map[string]any, done func(m *Model)) tea.Cmd {
	return m.configureThen(changes, func(m *Model) tea.Cmd {
		if done != nil {
			done(m)
		}
		return nil
	}, func(m *Model, err error) tea.Cmd { return m.failed("session.configure", err) })
}

// configureThen sends session.configure and runs done or fail with the
// outcome.
func (m *Model) configureThen(changes map[string]any, done func(m *Model) tea.Cmd, fail func(m *Model, err error) tea.Cmd) tea.Cmd {
	return m.configureModel(changes, func(m *Model, _ string) tea.Cmd { return done(m) }, fail)
}

// noticeModel is the model a notice of sxh-daemon says runs instead of
// the one named ("… Using claude-sonnet-4-6 instead.").
func noticeModel(notice string) string {
	_, rest, ok := strings.Cut(notice, " settings. Using ")
	if !ok {
		return ""
	}
	return strings.TrimSuffix(rest, " instead.")
}

// configureModel is configureThen for a change of model: done also gets
// the daemon's notice that the settings give another model than the one
// named ("" when they do not).
func (m *Model) configureModel(changes map[string]any, done func(m *Model, notice string) tea.Cmd, fail func(m *Model, err error) tea.Cmd) tea.Cmd {
	if len(changes) == 0 {
		return nil
	}
	if !m.gate(string(daemonlink.GateSessionConfigure)) {
		return m.unavailable("changing the session configuration", string(daemonlink.GateSessionConfigure))
	}
	link, ctx, sid := m.o.Link, m.ctx, m.sid()
	return func() tea.Msg {
		info, err := link.Configure(ctx, sid, changes)
		return later(func(m *Model) tea.Cmd {
			if err != nil {
				return fail(m, err)
			}
			return done(m, info.ModelNotice)
		})
	}
}

// ultrathinkRe matches the keyword as a word, case-insensitively.
var ultrathinkRe = regexp.MustCompile(`(?i)(^|[^\pL\pN_])ultrathink($|[^\pL\pN_])`)

// ultrathinkEffort is the per-turn effort the keyword asks for (Claude
// Code: "typing ultrathink runs the turn at xhigh effort").
const ultrathinkEffort = "xhigh"

// ultrathink maps the keyword to turn.submit{effort: "xhigh"} for this
// turn only (HEAD-14), when ultrathinkApplies.
func ultrathink(m *Model, text string, o *daemonlink.SubmitOptions) {
	if o.Effort != "" || !ultrathinkRe.MatchString(text) || !ultrathinkText(text) || !m.ultrathinkApplies() {
		return
	}
	o.Effort = ultrathinkEffort
	m.toast("ultrathink · xhigh effort for this turn", 3*time.Second)
}

// ultrathinkApplies reports whether the keyword changes the next turn:
// sxh-daemon takes a per-turn effort (GateTurnEffort), the session is not
// already at xhigh or max (the turn then stays as it is), and the
// session's model is not known to lack xhigh (model.list: no effort
// support, or a level list without xhigh). A model missing from the
// catalogue is not refused: sxh-daemon validates the level.
func (m *Model) ultrathinkApplies() bool {
	if !m.gate(string(daemonlink.GateTurnEffort)) || m.ccEnvTrue("CLAUDE_CODE_DISABLE_ULTRATHINK") {
		return false
	}
	switch state.Effort(m.s) {
	case "xhigh", "max":
		return false
	}
	p, name := state.EffectiveModel(m.s)
	if info, ok := state.FindModel(state.ModelCatalog(m.s), p, name); ok {
		if !info.SupportsEffort {
			return false
		}
		if len(info.EffortLevels) > 0 && !slices.Contains(info.EffortLevels, ultrathinkEffort) {
			return false
		}
	}
	return true
}

// codeSpan is name as inline code in a record, as Claude Code writes
// model names.
func codeSpan(name string) string { return "`" + name + "`" }

// warnUnknownModel adds Claude Code's banner warning for a session model
// its provider's list does not name (study §8.4, §8.7) to the start-up
// warning row, once: the model is used as given, without a known context
// window. A list still being fetched or that failed says nothing.
func (m *Model) warnUnknownModel(l modelList, provider, model string) {
	w := ""
	if !feature[modelPickState](m, "modelpick").told[model] {
		if w, _ = unknownModelTexts(l, provider, model); w == "" {
			w = modelNoticeRow(l, provider, model, time.Now())
		}
	}
	// Under the header, as Claude Code 2.1.358 draws it; it follows the
	// session's model. syncHeader takes it from here, also when the
	// header is only there later (the model list can answer first; the
	// row then moved to the start-up warnings for good: live, parity
	// run oddcli2/model-soon-tui).
	st := feature[modelPickState](m, "modelpick")
	if note := retiredModelNote(l, provider, model, time.Now()); note != "" && w != "" && st.retiredTold != model {
		// A retired model is also told above the prompt, once (Claude
		// Code 2.1.358, live, parity run oddcli2/model-retired-tui; a
		// model that retires later is not).
		st.retiredTold = model
		m.toasts.Show(note, m.now, 8*time.Second)
	}
	st.warning = w
	if !m.o.Header.IsZero() {
		m.syncHeader()
		return
	}
	if w == "" {
		return
	}
	// No header (embedded use): the start-up warning row.
	for _, x := range m.o.Warnings {
		if x == w {
			return
		}
	}
	m.o.Warnings = append(m.o.Warnings, w)
}

// UnknownModelDocs is where Claude Code sends the user to set the window
// of a model it does not know.
const UnknownModelDocs = "https://code.claude.com/docs/en/model-config#correct-the-window-for-a-gateway-or-custom-model-id"

// unknownModelRowDocs is the address the warning row ends with (Claude
// Code 2.1.358, live, parity run oddcli2/model-unknown-claude-tui: "…
// update Claude Code, or see https://code.claude.com/docs/en/model-config").
const unknownModelRowDocs = "https://code.claude.com/docs/en/model-config"

// unknownModelTexts are the two texts for a session model its
// provider's list does not name ("" when it is known, or the list is
// not there to tell): the warning row's, and the sentence Claude Code
// 2.1.358 adds to the record of the /model that switched to it (live:
// `Claude Code doesn't recognize the model "nonsense", so it assumes a
// context window of 1m tokens. Update Claude Code, or see <docs> to set
// the window.`; the bundle has `". Did you mean "` for a near miss).
func unknownModelTexts(l modelList, provider, model string) (row, sentence string) {
	if model == "" {
		return
	}
	if _, ok := ccFamilyModels[strings.ToLower(model)]; ok && l.anthropicProvider(provider) {
		// A family alias: sxh-daemon sends Claude Code's model for it,
		// which Claude Code recognizes.
		return
	}
	if info, ok := l.claudeAliasModel(model); ok && (info.Provider == provider || provider == "") {
		return // one of Claude Code's aliases on a provider that serves them
	}
	if _, known := ccprompt.LookupClaudeModel(model); (known || claudemodel.Recognized(model)) && l.anthropicProvider(provider) {
		// One of Claude Code's own models, which it knows without the
		// provider's list (2.1.351, harness model/id-tui: no warning for
		// --model claude-sonnet-4-6; 2.1.358, -p: claude-3-haiku-20240307
		// is recognized too).
		return
	}
	for _, pr := range l.Providers {
		// A list that is not complete cannot call a model unknown: only
		// a provider that speaks the Anthropic API is then asked Claude
		// Code's own list (above). A provider of another kind serves
		// models of its own, so a name outside its incomplete list is
		// normal (OWN-122).
		if pr.Name == provider && pr.Authoritative != nil && !*pr.Authoritative && pr.Kind != "anthropic" {
			return
		}
	}
	listed := false
	for _, mi := range l.Models {
		if mi.Provider != provider && provider != "" {
			continue
		}
		listed = true
		if mi.Model == model {
			return
		}
		if mi.Source == state.SourceAlias {
			// Claude Code's table: it knows its own models.
			base, _ := strings.CutSuffix(model, claudemodel.Long)
			if _, known := ccprompt.LookupClaudeModel(model); known || mi.Resolved == model || mi.Resolved == base {
				return
			}
		}
		for _, a := range mi.Aliases {
			if strings.EqualFold(a, model) {
				return
			}
		}
	}
	for _, pr := range l.Providers {
		if pr.Name == provider && pr.Discovery != nil && pr.Discovery.State != "" && pr.Discovery.State != "ready" {
			return
		}
	}
	if !listed {
		return
	}
	// Claude Code 2.1.339: `⚠ Model "gpt-6-luna" isn't recognized ·
	// context assumed to be 1m tokens · update Claude Code, or see the
	// docs`. An older sxh-daemon does not say what it assumes.
	w := `Model "` + model + `" isn't recognized · context window unknown · update sxh, or see ` + unknownModelRowDocs
	long := `sxh doesn't recognize the model "` + model + `". Update sxh, or see ` + UnknownModelDocs + ` to set the window.`
	if l.Session != nil && l.Session.AssumedContextWindow > 0 {
		n := ccTokens(l.Session.AssumedContextWindow)
		w = `Model "` + model + `" isn't recognized · context assumed to be ` + n + ` tokens · update sxh, or see ` + unknownModelRowDocs
		long = `sxh doesn't recognize the model "` + model + `", so it assumes a context window of ` + n + ` tokens. Update sxh, or see ` + UnknownModelDocs + ` to set the window.`
	}
	// A mistyped name: the closest listed model (Claude Code's docs:
	// `⚠ Model "<model>" isn't recognized · did you mean "<suggestion>"?`).
	best, bestD := "", 3
	for _, mi := range l.Models {
		if mi.Provider == provider && mi.Source != state.SourceAlias {
			if d := modelDistance(strings.ToLower(model), strings.ToLower(mi.Model)); d < bestD {
				best, bestD = mi.Model, d
			}
		}
	}
	if best != "" {
		w = `Model "` + model + `" isn't recognized · did you mean "` + best + `"?`
		long = `sxh doesn't recognize the model "` + model + `". Did you mean "` + best + `"?`
	}
	return w, long
}

// modelCodeSpan is a backticked run of a /model record.
var modelCodeSpan = regexp.MustCompile("`([^`\n]+)`")

func init() {
	// The record keeps Claude Code's text ("Set model to `Sonnet 5.5`
	// and saved as …"); the transcript draws the name as Markdown inline
	// code, without the backticks, as Claude Code does.
	styleRecords["model"] = func(th *theme.Theme, line string) string {
		return modelCodeSpan.ReplaceAllStringFunc(line, func(s string) string {
			return th.Render(theme.Suggestion, s[1:len(s)-1])
		})
	}
}

// effortDeclared reports whether a model's effort support is declared
// (a model of the configuration, or a modelPicker row) rather than
// guessed from its name.
func effortDeclared(info state.ModelInfo) bool {
	return info.Source == "config" || info.Source == "picker"
}

// retiredModelNote is Claude Code 2.1.358's second notice for a model
// that is retired already: `⚠ Claude 3.5 Haiku was retired on February
// 19, 2026. Consider switching to a newer model.` "" for any other
// model, one that retires later included, and on a provider that does
// not speak the Anthropic API.
func retiredModelNote(l modelList, provider, model string, now time.Time) string {
	if !l.anthropicProvider(provider) {
		return ""
	}
	asked := model
	if l.Session != nil && l.Session.Configured != "" {
		asked = l.Session.Configured
	}
	if _, on, ok := claudemodel.Retirement(asked); !ok || now.Before(on) {
		return ""
	}
	return claudemodel.RetirementNotice(asked, now)
}

// modelNoticeRow is Claude Code 2.1.358's start-up warning for a Claude
// model that is retired, soon to be, or replaced by the latest Opus
// (live, parity runs oddcli2/model-retired-tui, model-soon-tui and
// model-remap-tui): `Claude 3.5 Haiku retired February 19, 2026 ·
// /model to switch`, `Claude Opus 4.5 retires January 22, 2027 · /model
// to switch`, `Claude Opus 4.1 now runs as the latest Opus · /model to
// change`. "" for any other model, and on a provider that does not
// speak the Anthropic API.
func modelNoticeRow(l modelList, provider, model string, now time.Time) string {
	if !l.anthropicProvider(provider) {
		return ""
	}
	asked := model
	if l.Session != nil && l.Session.Configured != "" {
		asked = l.Session.Configured
	}
	if _, ok := claudemodel.LegacyRemap(asked); ok {
		if asked == model {
			return "" // kept: the provider lists it, or the switch is set
		}
		return "Claude " + ccprompt.ModelName(asked) + " now runs as the latest Opus · /model to change"
	}
	name, on, ok := claudemodel.Retirement(asked)
	if !ok {
		return ""
	}
	verb := "retired"
	if now.Before(on) {
		verb = "retires"
	}
	return name + " " + verb + " " + on.Format("January 2, 2006") + " · /model to switch"
}
