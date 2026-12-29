package app

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/claudemodel"
	"github.com/sxh-io/sxh/internal/tui/dialogs/modelpick"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// The welcome header follows the attached session (model-at-launch). A
// session on the daemon's default model has no config.model in
// session.get, so cmd/sxh builds the header without a model; the
// effective model arrives with model.list's session entry (the attach
// hook in cmd_model.go) or a usage event, and the header takes it then.
// After /clear, /resume or a fork the header also takes the new
// session's working directory. Nothing is invented: an unknown model
// leaves the header line out.

type headerState struct{ session string }

func init() {
	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd {
		m.syncHeader()
		return nil
	})
}

func (m *Model) syncHeader() {
	if m.o.Header.IsZero() {
		return // no header (tests, embedded use)
	}
	hs := feature[headerState](m, "tui4.header")
	switch id := m.s.ID(); {
	case hs.session == "":
		hs.session = id // the header cmd/sxh built is this session's
	case hs.session != id:
		hs.session = id
		if ws := m.s.Info().WorkspacePath; ws != "" {
			m.o.Header.Cwd = term.HomeRel(ws, m.o.Term.Home)
		}
		m.o.Header.Model, m.o.Header.Provider = "", ""
	}
	m.o.Header.Mark = state.HeaderMark(m.s.Info())
	if p, model := state.EffectiveModel(m.s); model != "" {
		m.o.Header.Model = headerModelName(state.ModelCatalog(m.s), p, model)
	}
	if m.o.Header.Model != "" || m.o.Header.Provider != "" {
		// Claude Code 2.1.339 names the billing, not the provider:
		// "Opus 5.5 · API Usage Billing" with an API key, which is how
		// sxh reaches every provider.
		m.o.Header.Provider = billingLabel
	}
	m.o.Header.Effort = m.headerEffort()
	m.o.Header.AutoModeNotice = autoNoticeState(m).show
	m.o.Header.ModelWarning = feature[modelPickState](m, "modelpick").warning
	if w := m.o.Header.ModelWarning; w != "" {
		// Told under the header now: not in the start-up warning row
		// as well (it went there while there was no header yet).
		m.o.Warnings = slices.DeleteFunc(m.o.Warnings, func(x string) bool { return x == w })
	}
	m.o.Header.MemoryOver = memoryLimit(feature[memoryOverUI](m, "memory_over").start)
}

// headerModelName is the model as the header names it: the catalog's
// display name, else Claude Code's name for a Claude model or family
// alias ("Opus 5.5" for claude-opus-5-5 or opus, as Claude Code 2.1.339
// draws it), else the id.
func headerModelName(catalog []state.ModelInfo, provider, model string) string {
	// Claude Code 2.1.351 names opusplan "Opus Plan" and an alias by its
	// model ("best" is "Opus 5.5"); haiku[1m] and opusplan[1m], which
	// its alias list leaves out, by the name itself.
	if strings.EqualFold(model, "opusplan") {
		return "Opus Plan"
	}
	if strings.EqualFold(model, "default") {
		// The provider's default model ("Opus 5.5").
		for _, m := range catalog {
			if m.Default && (provider == "" || m.Provider == provider) {
				return modelpick.ModelName(m)
			}
		}
	}
	if claudemodel.IsAlias(model) && !strings.EqualFold(model, "default") && slices.Contains(claudemodel.Aliases, strings.ToLower(model)) {
		l := modelList{Models: catalog}
		l.Default.Provider = provider
		if info, ok := l.claudeAliasModel(model); ok && info.Display != "" {
			return info.Display
		}
	}
	if info, ok := state.FindModel(catalog, provider, model); ok && (info.Display != "" || info.Source == state.SourceAlias) {
		return modelpick.ModelName(info)
	}
	id := model
	if full, ok := ccFamilyModels[strings.ToLower(model)]; ok {
		id = full
	}
	if cm, ok := ccprompt.LookupClaudeModel(id); ok {
		return cm.Name
	}
	return model
}

// billingLabel is Claude Code's header text for API key billing.
const billingLabel = "API Usage Billing"

// modelDistance is the edit distance of two model names.
func modelDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur := make([]int, len(rb)+1)
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(rb)]
}

// headerEffort is the effort level the header names: the level set for
// the session (--effort, /effort), else the one saved for its model
// (modelSettings.<id>.effortLevel) or for every model (effortLevel); ""
// when nothing sets one, or the model takes no effort (Claude Code
// 2.1.339: "Opus 5.5 with high effort · …", and no effort words on
// auto).
func (m *Model) headerEffort() string {
	if m.s == nil || !m.s.Loaded() {
		return ""
	}
	info, known := m.currentModelInfo()
	if known && !info.SupportsEffort {
		return ""
	}
	level := state.Effort(m.s)
	if level == "" && m.prefs != nil {
		level = m.prefs.SavedEffort(m.currentModelID())
	}
	if level == "auto" || level == "unset" {
		level = ""
	}
	if level == "" && headerNamesEffort() {
		// Claude Code under tengu_eager_garden: the level in use.
		level, _ = m.appliedEffort()
	}
	return level
}
