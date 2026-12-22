package settings

import (
	"regexp"
	"strings"

	"github.com/sxh-io/sxh/internal/claudemodel"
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
		var scope Scope
		if e, scope = s.String(KeyEffort); scope == ScopeUser && claudemodel.IgnoresSavedEffort(model) {
			e = ""
		}
		src = EffortFromSetting
	}
	ceiling := s.MaxEffort(model)
	if e == "" {
		// The model's default effort is capped too (Claude Code 2.1.354:
		// maxEffortLevel "low" sends low for a model whose default is
		// medium or high).
		if r := effortRank(ceiling); r >= 0 && effortRank(claudemodel.DefaultEffort(model)) > r {
			return ceiling, EffortFromCap
		}
		return "", ""
	}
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
// the settings. deniedModels ignores them, and so does availableModels
// with availableModelsMatch "exact"; otherwise best and opusplan allow
// the one model they stand for (Claude Code 2.1.354).
var releaseAliases = map[string]bool{"best": true, "opusplan": true, "default": true}

// normalEntry is an entry or a model name as they are compared: lower
// case, without the [1m] tag.
func normalEntry(name string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), claudemodel.Long)
}

// entryFamily is the model family an entry names ("opus",
// "claude-opus"), or "".
func entryFamily(entry string) string {
	if f := strings.TrimPrefix(entry, "claude-"); claudemodel.IsFamily(f) {
		return f
	}
	return ""
}

// inFamily reports a model of a family.
func inFamily(model, family string) bool {
	c := canonicalModel(model)
	return strings.Contains(c, "-"+family) || strings.HasPrefix(c, family)
}

// narrowed reports a family entry that the list narrows: beside "opus",
// an entry such as "claude-opus-4-8" leaves only the versions named
// (Claude Code 2.1.354).
func narrowed(family string, entries []string) bool {
	for _, e := range entries {
		e = normalEntry(e)
		if e != "" && !releaseAliases[e] && entryFamily(e) == "" && inFamily(e, family) {
			return true
		}
	}
	return false
}

// matchesModel reports whether an availableModels or deniedModels entry
// covers a model id. exact stops a model id entry from allowing longer
// ids (other versions).
func matchesModel(entry, model string, exact, deny bool) bool {
	entry = normalEntry(entry)
	if entry == "" {
		return false
	}
	id := normalEntry(model)
	if releaseAliases[entry] {
		if deny || exact || entry == "default" {
			return false
		}
		stands, _ := claudemodel.ResolveAlias(entry, false, nil)
		return normalEntry(stands) == id
	}
	if entry == id {
		return true
	}
	if f := entryFamily(entry); f != "" {
		return inFamily(id, f)
	}
	// An entry with a route before the model allows only that route.
	if strings.Contains(entry, "/") {
		return strings.HasPrefix(id, entry) && !exact
	}
	if strings.Contains(id, "/") && !deny {
		// A routed id is not allowed by a plain entry.
		return false
	}
	if !deny && modelDateRE.MatchString(entry) {
		// A dated entry allows that release, not the undated id.
		return strings.HasPrefix(id, entry+"-")
	}
	ce, cm := canonicalModel(entry), canonicalModel(id)
	for _, e := range []string{ce, "claude-" + ce} {
		// A prefix allows (or blocks) the ids that extend it:
		// "claude-opus-5" covers "claude-opus-5-5".
		if e == cm || (deny || !exact) && strings.HasPrefix(cm, e+"-") {
			return true
		}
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

// ModelsRestricted reports whether the settings restrict the models at
// all: without availableModels and deniedModels every choice of a model
// stays as it is.
func (s *Snapshot) ModelsRestricted() bool {
	e := s.Entry(KeyAvailable)
	return e != nil && e.Set || len(s.Strings(KeyDeniedModels)) > 0
}

// exactModels reports availableModelsMatch "exact".
func (s *Snapshot) exactModels() bool {
	v, _ := s.String(KeyAvailMatch)
	return v == "exact"
}

// ModelDenied reports a model deniedModels blocks.
func (s *Snapshot) ModelDenied(model string) bool {
	for _, d := range s.Strings(KeyDeniedModels) {
		if matchesModel(d, model, false, true) {
			return true
		}
	}
	return false
}

// AvailableModels is the availableModels list.
func (s *Snapshot) AvailableModels() []string { return s.Strings(KeyAvailable) }

// DefaultModelEnforced reports enforceAvailableModels with a list that
// is not empty: the default model is chosen from the list.
func (s *Snapshot) DefaultModelEnforced() bool {
	v, _ := s.Bool(KeyEnforceAvail)
	return v && len(s.AvailableModels()) > 0
}

// DefaultModelListed reports that the default model must be on the
// availableModels list: enforceAvailableModels, or an "exact" list that
// names at least one model.
func (s *Snapshot) DefaultModelListed() bool {
	return s.DefaultModelEnforced() || s.exactModelListed()
}

// exactModelListed reports an "exact" list that names at least one
// model.
func (s *Snapshot) exactModelListed() bool {
	if !s.exactModels() {
		return false
	}
	for _, a := range s.AvailableModels() {
		if a = normalEntry(a); a != "" && !releaseAliases[a] {
			return true
		}
	}
	return false
}

// DefaultModelBarred reports a default model no session may start on:
// deniedModels blocks it, or an "exact" list does not name it.
func (s *Snapshot) DefaultModelBarred(model string) bool {
	if s.ModelDenied(model) {
		return true
	}
	ok, _ := s.ModelAllowed(model, false)
	return !ok && s.exactModelListed()
}

// EntryAllows reports whether one availableModels entry covers model.
func (s *Snapshot) EntryAllows(entry, model string) bool {
	return matchesModel(entry, model, s.exactModels(), false)
}

// ModelAllowed reports whether a session may select model, with Claude
// Code's refusal when it may not (study §8.6): deniedModels (managed
// only) blocks it whatever availableModels says; availableModels unset
// allows everything, a list allows what it names (family aliases the
// whole family unless another entry names a version of it, a version
// prefix the ids that extend it, exactly with availableModelsMatch
// "exact"), an empty list only the default model. isDefault marks the
// default model, exempt from availableModels unless the default must be
// listed too (DefaultModelListed).
func (s *Snapshot) ModelAllowed(model string, isDefault bool) (bool, string) {
	if model == "" {
		return true, ""
	}
	if s.ModelDenied(model) {
		return false, ModelRestricted(model)
	}
	e := s.Entry(KeyAvailable)
	if e == nil || !e.Set || isDefault && !s.DefaultModelListed() {
		return true, ""
	}
	avail, exact := s.AvailableModels(), s.exactModels()
	for _, a := range avail {
		if f := entryFamily(normalEntry(a)); f != "" && narrowed(f, avail) {
			continue
		}
		if matchesModel(a, model, exact, false) {
			return true, ""
		}
	}
	return false, ModelRestricted(model)
}

// DefaultModelBlocked is Claude Code's refusal to start when the
// settings block the default model and every model it could give way to.
func (s *Snapshot) DefaultModelBlocked(def string) string {
	def = canonicalModel(def)
	if !s.ModelDenied(def) {
		return "sxh can't start: your organization allows only the models listed in \"availableModels\", and none of them can be used as the default model (" + def +
			" isn't listed). Ask your administrator to update \"availableModels\"."
	}
	return "sxh can't start: your organization's managed settings block the default model (" + def +
		") in \"deniedModels\", and none of the models they allow can be used as the default instead. Ask your administrator to update \"deniedModels\" or \"availableModels\"."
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
