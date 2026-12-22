package claudemodel

import (
	"regexp"
	"strings"
)

// Which model a name gives when the settings restrict the models
// (availableModels, enforceAvailableModels, deniedModels), as Claude
// Code 2.1.354 chooses it (offline probes of 2026-12-22,
// docs/cc-parity/captures/cc-2.1.354/model-allowlist/NOTES.md). The
// callers bring the test of one id; the tables here say which ids are
// tried. A new model of a family goes at the head of its familyCatalog
// row (and into familyModels, familyPrevious); a new default model gets
// a row in replacedDefault.

// familyCatalog are the models of each family that are not retired,
// newest first, by the ids Claude Code sends. Sonnet 4.5 and Opus 4.1
// are left out as Claude Code leaves them out: a list that allows only
// one of them gives no model for the alias.
var familyCatalog = map[string][]string{
	"opus":   {"claude-opus-5-6", "claude-opus-5-5", "claude-opus-5", "claude-opus-4-8", "claude-opus-4-7", "claude-opus-4-6", "claude-opus-4-5-20251101"},
	"sonnet": {"claude-sonnet-5-6", "claude-sonnet-5-5", "claude-sonnet-5", "claude-sonnet-4-6"},
	"haiku":  {"claude-haiku-5-5", "claude-haiku-4-5-20251001"},
	"fable":  {"claude-fable-5-2", "claude-fable-5-1", "claude-fable-5"},
}

// replacedDefault names, for a default model, the model it replaced as
// default: an enforced list that allows only the older one keeps it
// (Claude Code 2.1.354, where claude-opus-5-6 replaced claude-opus-5-5).
var replacedDefault = map[string]string{
	"claude-opus-5-6": "claude-opus-5-5",
}

// EnforcedDefault is the default model under an enforced list none of
// whose entries gives a model (`["nonsense"]`): Claude Code 2.1.353 and
// 2.1.354 both send claude-opus-5-5.
const EnforcedDefault = "claude-opus-5-5"

// defaultFamilies is the order in which a blocked default model looks
// for another one.
var defaultFamilies = []string{"opus", "sonnet", "haiku"}

// ReplacedDefault is the model that the default model id replaced as
// default ("" when none is known).
func ReplacedDefault(id string) string {
	base, _ := StripLong(id)
	return replacedDefault[Canonical(base)]
}

// longVariant reports a model that has a 1M context window only with
// the [1m] tag.
func longVariant(id string) bool { return claudeModelDefault[Canonical(id)] }

// splitFamily is the family of a family alias and whether it has the
// [1m] tag; ok is false for any other name (best, opusplan, an id).
func splitFamily(name string) (family string, long, ok bool) {
	family, long = strings.CutSuffix(normalize(name), Long)
	return family, long, IsFamily(family)
}

// NewestAllowed is the newest model of a family alias (opus, opus[1m])
// that allowed accepts, "" when there is none or name is another kind
// of name. A [1m] alias keeps the tag on a model that needs it. It
// serves --model, /model, the model setting, ANTHROPIC_MODEL, subagents
// and fallback models.
func NewestAllowed(name string, allowed func(id string) bool) string {
	family, long, ok := splitFamily(name)
	if !ok {
		return ""
	}
	for _, id := range familyCatalog[family] {
		if allowed(id) {
			if long && longVariant(id) {
				return id + Long
			}
			return id
		}
	}
	return ""
}

// NewestAllowedLong is NewestAllowed for the `model:` of a skill or
// command: only a model that keeps the alias's context window is taken,
// so "sonnet" does not become claude-sonnet-4-6 (200k tokens) but
// "sonnet[1m]" does, as claude-sonnet-4-6[1m].
func NewestAllowedLong(name string, allowed func(id string) bool) string {
	_, long, ok := splitFamily(name)
	if !ok {
		return ""
	}
	return NewestAllowed(name, func(id string) bool {
		return (NativeLong(id) || long && longVariant(id)) && allowed(id)
	})
}

// UnblockedDefault is the model the default gives way to when the
// settings block it: the newest allowed Opus, else Sonnet, else Haiku
// ("" when none is). current is the model a family alias stands for
// (ANTHROPIC_DEFAULT_<FAMILY>_MODEL); it is tried before the family's
// own models.
func UnblockedDefault(current func(family string) string, allowed func(id string) bool) string {
	for _, f := range defaultFamilies {
		if id := current(f); id != "" && allowed(id) {
			return id
		}
		if id := NewestAllowed(f, allowed); id != "" {
			return id
		}
	}
	return ""
}

// shortModel matches an entry that names a Claude model without
// "claude-" ("sonnet-4-6").
var shortModel = regexp.MustCompile(`^[a-z]+-\d`)

// EntryModel is the model an availableModels entry gives the default
// model under enforceAvailableModels, "" when it gives none: a family
// alias its newest allowed model, best and opusplan the model they
// stand for, a Claude id itself ("sonnet-4-6" with "claude-" before
// it). Any other word gives none.
func EntryModel(entry string, allowed func(id string) bool) string {
	e := normalize(entry)
	base, long := strings.CutSuffix(e, Long)
	switch {
	case IsFamily(base):
		return NewestAllowed(e, allowed)
	case base == "default":
		return ""
	case IsAlias(base):
		id, _ := ResolveAlias(base, false, nil)
		if id == "" || !allowed(id) {
			return ""
		}
		return id
	case shortModel.MatchString(base) && !strings.HasPrefix(base, "claude-"):
		base = "claude-" + base
	case !strings.HasPrefix(base, "claude-") && !strings.Contains(base, "anthropic."):
		return ""
	}
	if !allowed(base) {
		return ""
	}
	if long && !NativeLong(base) {
		return base + Long
	}
	return base
}
