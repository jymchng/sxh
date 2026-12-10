package settings

import (
	"regexp"
	"strings"
)

// What the daemon reads from a session's merged settings beyond single
// values: the effort of a model call, the model allowlist and denylist,
// the language section of the system prompt and the auto mode switch,
// each with Claude Code 2.1.337's rules (docs/config.md).

// Efforts lists the reasoning efforts, lowest first.
var Efforts = []string{"low", "medium", "high", "xhigh", "max"}

func effortRank(e string) int {
	for i, x := range Efforts {
		if x == e {
			return i
		}
	}
	return -1
}

// modelEntry returns the modelSettings entry of a model: its own name,
// else the canonical name it extends (a dated or [1m] spelling, a
// provider prefix).
func (s *Snapshot) modelEntry(model string) map[string]any {
	ms, _ := s.Lookup(KeyModelSettings)
	m, ok := ms.(map[string]any)
	if !ok || model == "" {
		return nil
	}
	if e, ok := m[model].(map[string]any); ok {
		return e
	}
	canon := canonicalModel(model)
	for name, e := range m {
		if canonicalModel(name) == canon {
			if em, ok := e.(map[string]any); ok {
				return em
			}
		}
	}
	return nil
}

var (
	modelDateRE   = regexp.MustCompile(`-\d{8}$`)
	modelSuffixRE = regexp.MustCompile(`(\[1m\]|-fast|-latest|-v\d+(:\d+)?)$`)
)

// canonicalModel strips what does not name a model version: a provider
// or route prefix ("route/", "anthropic.", "us."), a date, "[1m]",
// "-fast", "-latest" and a Bedrock version tag.
func canonicalModel(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	if i := strings.LastIndexByte(id, '/'); i >= 0 {
		id = id[i+1:]
	}
	if i := strings.Index(id, "claude-"); i > 0 {
		id = id[i:]
	}
	for {
		next := modelSuffixRE.ReplaceAllString(modelDateRE.ReplaceAllString(id, ""), "")
		if next == id {
			return id
		}
		id = next
	}
}

// Effort resolves the reasoning effort of a call to model: explicit (the
// session's own choice) when set, else modelSettings.<model>.effortLevel,
// else effortLevel; then clamped to the ceiling: the lower of
// maxEffortLevel (the lowest value of any source) and the model's own
// maxEffortLevel ("max" exempts the model from the top-level one).
func (s *Snapshot) Effort(model, explicit string) string {
	e, _ := s.EffortSource(model, explicit)
	return e
}

// Effort sources reported by EffortSource (model.list's effort_source).
const (
	EffortFromSession      = "session"       // the session's own pick (/effort, --effort, the picker)
	EffortFromModelSetting = "model_setting" // modelSettings.<model>.effortLevel
	EffortFromSetting      = "setting"       // effortLevel
	EffortFromCap          = "cap"           // clamped by maxEffortLevel
	EffortFromLocked       = "locked"        // the managed lockedEffortLevel
)

// LockedEffort is the managed lockedEffortLevel ("" when unset): the
// level that applies instead of /effort, --effort, the environment,
// effortLevel and the effort of skills and agents (Claude Code 2.1.340).
// The table reads the key from the managed settings only.
func (s *Snapshot) LockedEffort() string {
	if v, sc := s.String(KeyLockedEffort); sc == ScopeManaged && effortRank(v) >= 0 && v != "max" {
		return v
	}
	return ""
}

// EffortSource is Effort with the source of the level: one of the
// EffortFrom* names, or "" when no level is set (the model's default).
func (s *Snapshot) EffortSource(model, explicit string) (string, string) {
	e, src := explicit, EffortFromSession
	if l := s.LockedEffort(); l != "" {
		e, src = l, EffortFromLocked
	}
	entry := s.modelEntry(model)
	if e == "" {
		if v, ok := entry["effortLevel"].(string); ok && effortRank(v) >= 0 {
			e, src = v, EffortFromModelSetting
		}
	}
	if e == "" {
		e, _ = s.String(KeyEffort)
		src = EffortFromSetting
	}
	if e == "" {
		return "", ""
	}
	ceiling := s.MaxEffort(model)
	if r := effortRank(ceiling); r >= 0 && effortRank(e) > r {
		return ceiling, EffortFromCap
	}
	return e, src
}

// MaxEffort is the effort ceiling of model ("" = none): the model's own
// maxEffortLevel, else maxEffortLevel.
func (s *Snapshot) MaxEffort(model string) string {
	if v, ok := s.modelEntry(model)["maxEffortLevel"].(string); ok && effortRank(v) >= 0 {
		if v == "max" {
			return ""
		}
		return v
	}
	if v, _ := s.String(KeyMaxEffort); effortRank(v) >= 0 {
		return v
	}
	return ""
}

// Language is the "language" setting, trimmed ("" when unset).
func (s *Snapshot) Language() string {
	lang, _ := s.String(KeyLanguage)
	return strings.TrimSpace(lang)
}

// AutoModeDisabled reports whether the settings turn the auto mode off
// ("disableAutoMode" or "permissions.disableAutoMode" set to "disable"
// by any source, as Claude Code reads both), the scope that does and
// the key it uses.
func (s *Snapshot) AutoModeDisabled() (bool, Scope, string) {
	for _, key := range []string{KeyDisableAuto, KeyDisableAutoTop} {
		if e := s.Entry(key); e != nil && e.Set {
			for _, sc := range append(append([]Scope(nil), Precedence...), ScopeSystem) {
				if e.ByScope[sc] == "disable" {
					return true, sc, key
				}
			}
		}
	}
	return false, "", ""
}

// releaseAliases are the aliases whose model depends on the release or
// the settings: availableModels and deniedModels ignore them.
var releaseAliases = map[string]bool{"best": true, "opusplan": true, "default": true}

// familyAliases are the model families an entry may name.
var familyAliases = map[string]bool{"opus": true, "sonnet": true, "haiku": true, "fable": true}

// matchesModel reports whether an availableModels or deniedModels entry
// covers a model id. exact stops a model id entry from allowing longer
// ids (other versions).
func matchesModel(entry, model string, exact, deny bool) bool {
	entry = strings.ToLower(strings.TrimSpace(entry))
	if entry == "" || releaseAliases[entry] {
		return false
	}
	id := strings.ToLower(strings.TrimSpace(model))
	if entry == id {
		return true
	}
	if familyAliases[entry] {
		return strings.Contains(canonicalModel(id), "-"+entry) || strings.HasPrefix(canonicalModel(id), entry)
	}
	// An entry with a route before the model allows only that route.
	if strings.Contains(entry, "/") {
		return strings.HasPrefix(id, entry) && !exact
	}
	ce, cm := canonicalModel(entry), canonicalModel(id)
	if strings.Contains(id, "/") && !deny {
		// A routed id is not allowed by a plain entry.
		return false
	}
	if ce == cm {
		return true
	}
	if exact && !deny {
		return false
	}
	// A prefix allows (or blocks) the ids that extend it: "claude-opus-5"
	// covers "claude-opus-5-5".
	if strings.HasPrefix(cm, ce+"-") {
		return true
	}
	if !strings.HasPrefix(ce, "claude-") && strings.HasPrefix(cm, "claude-"+ce) {
		return true
	}
	return false
}

// ModelRestricted is Claude Code's refusal of a model the settings do not
// allow (/model, session.configure).
func ModelRestricted(model string) string {
	return "Model '" + model + "' is not available. Your organization restricts model selection."
}

// ModelRestrictedNotice is the line Claude Code prints in print mode when
// --model names a restricted model, before it runs on the default model.
func ModelRestrictedNotice(model, def string) string {
	return "Model \"" + model + "\" is restricted by your organization's settings. Using " + def + " instead."
}

// ModelAllowed reports whether a session may select model, with Claude
// Code's refusal when it may not (study §8.6): deniedModels (managed
// only) blocks it whatever availableModels says; availableModels unset
// allows everything, a list allows what it names (family aliases the
// whole family, a version prefix the ids that extend it, exactly with
// availableModelsMatch "exact"), an empty list only the default model.
// isDefault marks the default model, exempt from availableModels unless
// enforceAvailableModels is true.
func (s *Snapshot) ModelAllowed(model string, isDefault bool) (bool, string) {
	if model == "" {
		return true, ""
	}
	exact := false
	if v, _ := s.String(KeyAvailMatch); v == "exact" {
		exact = true
	}
	for _, d := range s.Strings(KeyDeniedModels) {
		if matchesModel(d, model, exact, true) {
			return false, ModelRestricted(model)
		}
	}
	e := s.Entry(KeyAvailable)
	if e == nil || !e.Set {
		return true, ""
	}
	avail := s.Strings(KeyAvailable)
	if isDefault {
		if v, set := s.Bool(KeyEnforceAvail); !set || !v || len(avail) == 0 {
			return true, ""
		}
	}
	for _, a := range avail {
		if matchesModel(a, model, exact, false) {
			return true, ""
		}
	}
	return false, ModelRestricted(model)
}

// FallbackModels lists fallbackModel: the models tried in order when the
// session's model is overloaded or unavailable ("default" is the default
// model). The flag scope's list (--fallback-model) wins over every file,
// managed included, as Claude Code's "CLI --fallback-model takes
// precedence".
func (s *Snapshot) FallbackModels() []string {
	if e := s.Entry(KeyFallbackModel); e != nil {
		if v, ok := e.ByScope[ScopeFlag]; ok {
			if l := toStrings(v); len(l) > 0 {
				return l
			}
		}
	}
	return s.Strings(KeyFallbackModel)
}

func toStrings(v any) []string {
	switch t := v.(type) {
	case []string:
		return t
	case []any:
		var out []string
		for _, x := range t {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}
