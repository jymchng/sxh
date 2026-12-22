package claudemodel

import "strings"

// Claude Code 2.1.351's model aliases on the Anthropic API (live probes
// of 2026-12-18 against the parity stub, docs/cc-parity/captures/
// cc-2.1.351/aliases/NOTES.md). Each family alias stands for the
// model ANTHROPIC_DEFAULT_<FAMILY>_MODEL names, else for the newest
// model of the family; the others are built on them:
//
//	sonnet, opus, haiku, fable  the family's model
//	best                        opus
//	<family>[1m]                the family's model with the 1M context
//	                            window ([1m] dropped for a model whose
//	                            window is 1M already)
//	default                     opus[1m]
//	opusplan                    opus[1m] in plan mode, sonnet otherwise
//	opusplan[1m]                opus[1m] in plan mode, sonnet[1m] otherwise
//	haiku                       sonnet in plan mode (haiku[1m] stays)
//
// The names are matched without regard to case ("Sonnet", "OPUS").

// Aliases are the aliases /model names, in Claude Code's order ("Usage:
// /model <name>. Available: sonnet, opus, …, default, or a full model
// ID."). haiku[1m] and opusplan[1m] are accepted too, unlisted.
var Aliases = []string{"sonnet", "opus", "haiku", "fable", "best", "sonnet[1m]", "opus[1m]", "fable[1m]", "opusplan", "default"}

// Families are the family aliases, in the order of the /model picker's
// rows (Opus, Fable, Sonnet, Haiku).
var Families = []string{"opus", "fable", "sonnet", "haiku"}

// familyModels is the model of each family alias when no
// ANTHROPIC_DEFAULT_<FAMILY>_MODEL names one (Claude Code 2.1.354's
// model catalog, aliases.<alias>.default).
var familyModels = map[string]string{
	"opus":   "claude-opus-5-6",
	"sonnet": "claude-sonnet-5-6",
	"haiku":  "claude-haiku-5-5",
	"fable":  "claude-fable-5-2",
}

// familyPrevious are the models a family alias steps down to, in order,
// when the endpoint refuses the family's newest model (Claude Code
// 2.1.354, probes of 2026-12-22 against the parity stub: claude-opus-5-6
// → claude-opus-5-5 → claude-opus-5, claude-sonnet-5-6 →
// claude-sonnet-5-5 → claude-sonnet-5, claude-fable-5-2 →
// claude-fable-5-1; haiku has none). The last one's refusal is the
// turn's error.
var familyPrevious = map[string][]string{
	"opus":   {"claude-opus-5-5", "claude-opus-5"},
	"sonnet": {"claude-sonnet-5-5", "claude-sonnet-5"},
	"fable":  {"claude-fable-5-1"},
}

// StepDown are the models the alias name steps down to, in order, when
// the endpoint refuses the model it stands for (ResolveAlias): the
// previous models of its family. ok is false for a name that is not an alias, for a
// family ANTHROPIC_DEFAULT_<FAMILY>_MODEL pins (the user chose that
// model: its refusal is shown) and for a family with no previous model.
// Claude Code 2.1.352: "Default, opus and sonnet failed every turn when
// an ANTHROPIC_BASE_URL gateway refuses the newest model; turns now
// move to the previous one"; an agent's `model: opus` the same way.
func StepDown(name string, plan bool, lookup func(string) (string, bool)) (from string, to []string, ok bool) {
	if !IsAlias(name) {
		return "", nil, false
	}
	family, _ := strings.CutSuffix(AliasFor(name, plan), Long)
	if lookup != nil {
		if v, set := lookup(FamilyEnv(family)); set && strings.TrimSpace(v) != "" {
			return "", nil, false
		}
	}
	to = familyPrevious[family]
	if len(to) == 0 {
		return "", nil, false
	}
	return familyModels[family], to, true
}

// FamilyModel is the built-in model of a family alias ("" for another
// name).
func FamilyModel(family string) string { return familyModels[strings.ToLower(family)] }

// FamilyEnv is the variable that pins a family's model
// (ANTHROPIC_DEFAULT_SONNET_MODEL).
func FamilyEnv(family string) string {
	return "ANTHROPIC_DEFAULT_" + strings.ToUpper(family) + "_MODEL"
}

// Long is the 1M context tag of a model name.
const Long = "[1m]"

// normalize lowers name and trims it.
func normalize(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

// IsAlias reports whether name is one of Claude Code's model aliases.
func IsAlias(name string) bool {
	switch n := normalize(name); n {
	case "haiku[1m]", "opusplan[1m]":
		return true
	default:
		for _, a := range Aliases {
			if a == n {
				return true
			}
		}
	}
	return false
}

// IsFamily reports whether name is a family alias (sonnet, opus, haiku,
// fable).
func IsFamily(name string) bool {
	_, ok := familyModels[normalize(name)]
	return ok
}

// ModeDependent reports an alias whose model changes in plan mode
// (opusplan, opusplan[1m], haiku).
func ModeDependent(name string) bool {
	switch normalize(name) {
	case "opusplan", "opusplan[1m]", "haiku":
		return true
	}
	return false
}

// IsOpusPlan reports opusplan and opusplan[1m].
func IsOpusPlan(name string) bool {
	n := normalize(name)
	return n == "opusplan" || n == "opusplan[1m]"
}

// AliasFor is the alias a mode-dependent alias stands for now (plan:
// the session is in plan mode); any other alias is returned as it is,
// lower-cased.
func AliasFor(name string, plan bool) string {
	switch n := normalize(name); n {
	case "opusplan":
		if plan {
			return "opus[1m]"
		}
		return "sonnet"
	case "opusplan[1m]":
		if plan {
			return "opus[1m]"
		}
		return "sonnet[1m]"
	case "haiku":
		if plan {
			return "sonnet"
		}
		return n
	case "best":
		return "opus"
	case "default":
		return "opus[1m]"
	default:
		return n
	}
}

// ResolveAlias is the model id Claude Code sends for an alias (ok false
// for a name that is not one). lookup reads the environment
// (ANTHROPIC_DEFAULT_<FAMILY>_MODEL; nil: none). An id with the [1m]
// tag asks for the 1M context window (StripLong).
func ResolveAlias(name string, plan bool, lookup func(string) (string, bool)) (string, bool) {
	if !IsAlias(name) {
		return "", false
	}
	a := AliasFor(name, plan)
	family, long := strings.CutSuffix(a, Long)
	id := familyModels[family]
	if lookup != nil {
		if v, ok := lookup(FamilyEnv(family)); ok && strings.TrimSpace(v) != "" {
			id = strings.TrimSpace(v)
		}
	}
	if long && !NativeLong(id) {
		id += Long
	}
	return id, true
}

// NativeLong reports a Claude model whose context window is 1M without
// the [1m] tag: Claude Code drops the tag and sends no context-1m beta
// for it (probe: sonnet[1m] sends claude-sonnet-5-6 without the beta,
// claude-opus-4-6[1m] sends claude-opus-4-6 with it).
func NativeLong(model string) bool {
	m := Canonical(model)
	for _, p := range claudeTunedAuto {
		if m == p || strings.HasPrefix(m, p+"-") {
			return true
		}
	}
	return false
}

// StripLong takes the [1m] tag off a model id: the id the API is called
// with, and whether the call asks for the 1M context window (Claude
// Code's context-1m-2025-08-07 beta). A model whose window is 1M
// already asks for nothing.
func StripLong(model string) (id string, long bool) {
	base := strings.TrimSpace(model)
	if len(base) < len(Long) || !strings.EqualFold(base[len(base)-len(Long):], Long) {
		return model, false
	}
	base = base[:len(base)-len(Long)]
	return base, !NativeLong(base)
}
