package providers

import (
	"github.com/sxh-io/sxh/internal/claudemodel"
	"math"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/netx"
)

// Effort levels accepted by session.configure and turn.submit, weakest
// first. Adapters map them onto their native knob.
const (
	EffortLow    = "low"
	EffortMedium = "medium"
	EffortHigh   = "high"
	EffortXHigh  = "xhigh"
	EffortMax    = "max"
)

// EffortLevels lists the effort levels, weakest first.
func EffortLevels() []string {
	return []string{EffortLow, EffortMedium, EffortHigh, EffortXHigh, EffortMax}
}

// ValidEffort reports whether e is one of EffortLevels.
func ValidEffort(e string) bool {
	switch e {
	case EffortLow, EffortMedium, EffortHigh, EffortXHigh, EffortMax:
		return true
	}
	return false
}

// EffortRank is the position of e in EffortLevels, -1 when e is not a
// level.
func EffortRank(e string) int {
	for i, l := range EffortLevels() {
		if l == e {
			return i
		}
	}
	return -1
}

// DefaultEffort is the effort of a model whose session asks for none
// (Claude Code's "auto": the model's default_effort, "high" when its
// catalog names none). DefaultEffortFor is the per-model value.
const DefaultEffort = EffortHigh

// DefaultEffortFor is the effort a call to model id sends when the
// session asks for none (Claude Code's default_effort of the model:
// claudemodel.DefaultEffort).
func DefaultEffortFor(id string) string { return claudemodel.DefaultEffort(id) }

// noMaxEffort are the models without the "max" effort, noXHighEffort
// the further ones without "xhigh" (canonical names: canonicalClaude).
var (
	noMaxEffort = map[string]bool{
		"claude-opus-4-0": true, "claude-opus-4-1": true, "claude-opus-4-5": true,
		"claude-sonnet-4-0": true, "claude-sonnet-4-5": true, "claude-haiku-4-5": true,
	}
	noXHighEffort = map[string]bool{"claude-opus-4-6": true, "claude-sonnet-4-6": true}
)

// SupportsMaxEffort reports whether a model takes the "max" effort
// (Claude Code's WGe: every model but claude-3-*, opus 4.0, 4.1 and
// 4.5, sonnet 4.0 and 4.5, haiku 4.5).
func SupportsMaxEffort(id string) bool {
	m := canonicalClaude(id)
	return !strings.Contains(m, "claude-3-") && !noMaxEffort[m]
}

// PredatesAdaptive reports whether id is a Claude model older than Opus
// 4.6: one that takes no adaptive thinking and no inference_geo (the API
// refuses it there).
func PredatesAdaptive(id string) bool { return !SupportsMaxEffort(id) }

// SupportsXHighEffort reports whether a model takes the "xhigh" effort
// (Claude Code's iMt: the SupportsMaxEffort models without opus 4.6 and
// sonnet 4.6).
func SupportsXHighEffort(id string) bool {
	return SupportsMaxEffort(id) && !noXHighEffort[canonicalClaude(id)]
}

// DowngradeEffort is Claude Code's silent per-model downgrade (yzn): a
// level the model does not take becomes "high".
func DowngradeEffort(id, level string) string {
	switch {
	case level == EffortMax && !SupportsMaxEffort(id), level == EffortXHigh && !SupportsXHighEffort(id):
		return EffortHigh
	}
	return level
}

// Thinking modes of a model (ModelInfo.ThinkingMode, Request.Thinking).
const (
	// ThinkingNone: the model has no reasoning knob beyond effort.
	ThinkingNone = ""
	// ThinkingAdaptive: the model decides how much to reason; depth is
	// steered by effort (Anthropic thinking:{type:"adaptive"}).
	ThinkingAdaptive = "adaptive"
	// ThinkingBudget: reasoning takes an explicit token budget (Anthropic
	// thinking:{type:"enabled",budget_tokens}); derived from effort.
	ThinkingBudget = "budget"
	// ThinkingDisabled: the session turned thinking off
	// (alwaysThinkingEnabled: false); adapters request no reasoning.
	ThinkingDisabled = "disabled"
)

// Pricing is a model's price list in USD per million tokens.
type Pricing struct {
	InputPerMTok      float64
	OutputPerMTok     float64
	CacheReadPerMTok  float64
	CacheWritePerMTok float64
	// CacheWrite1hPerMTok prices cache writes with the one-hour lifetime
	// (0 = the five-minute price).
	CacheWrite1hPerMTok float64
	// Multiplier scales the cost (contracted rates); 0 means 1.
	Multiplier float64
	// LongPrompt, when set, prices a call whose prompt (input, cache
	// read and cache write tokens) is above LongPromptAbove tokens
	// (Claude Code's modelPricing longPrompt row).
	LongPromptAbove int64
	LongPrompt      *Pricing
}

// forPrompt is the price list of a call with that prompt size.
func (p Pricing) forPrompt(input, cacheRead, cacheWrite int64) Pricing {
	if p.LongPrompt != nil && p.LongPromptAbove > 0 && input+cacheRead+cacheWrite > p.LongPromptAbove {
		return *p.LongPrompt
	}
	return p
}

// Factor is the multiplier in effect (1 when unset).
func (p Pricing) Factor() float64 {
	if p.Multiplier > 0 {
		return p.Multiplier
	}
	return 1
}

// Cost prices one usage report in micro-USD.
func (p Pricing) Cost(u Usage) int64 {
	return p.CostMicroUSD1h(u.InputTokens, u.OutputTokens, u.CacheReadTokens, u.CacheWriteTokens, u.CacheWrite1hTokens)
}

// Cache price factors of the Anthropic API, relative to the input price:
// a cache read costs a tenth, a five-minute cache write 1.25 times and a
// one-hour cache write twice the input price.
const (
	CacheReadFactor    = 0.1
	CacheWrite5mFactor = 1.25
	CacheWrite1hFactor = 2.0
)

// CostMicroUSD1h is CostMicroUSD with cacheWrite1h of the cacheWrite
// tokens priced at the one-hour rate.
func (p Pricing) CostMicroUSD1h(input, output, cacheRead, cacheWrite, cacheWrite1h int64) int64 {
	p = p.forPrompt(input, cacheRead, cacheWrite)
	if cacheWrite1h <= 0 || p.CacheWrite1hPerMTok <= 0 {
		return p.CostMicroUSD(input, output, cacheRead, cacheWrite)
	}
	if cacheWrite1h > cacheWrite {
		cacheWrite1h = cacheWrite
	}
	c := float64(input)*p.InputPerMTok +
		float64(output)*p.OutputPerMTok +
		float64(cacheRead)*p.CacheReadPerMTok +
		float64(cacheWrite-cacheWrite1h)*p.CacheWritePerMTok +
		float64(cacheWrite1h)*p.CacheWrite1hPerMTok
	return int64(math.Round(c * p.Factor()))
}

// CostMicroUSD prices token counts in micro-USD (1e-6 USD). A price of N
// USD per million tokens is exactly N micro-USD per token. The four
// counts are disjoint (see Usage).
func (p Pricing) CostMicroUSD(input, output, cacheRead, cacheWrite int64) int64 {
	p = p.forPrompt(input, cacheRead, cacheWrite)
	c := float64(input)*p.InputPerMTok +
		float64(output)*p.OutputPerMTok +
		float64(cacheRead)*p.CacheReadPerMTok +
		float64(cacheWrite)*p.CacheWritePerMTok
	return int64(math.Round(c * p.Factor()))
}

// Model sources (ModelInfo.Source).
const (
	SourceConfig    = "config"
	SourceDiscovery = "discovery"
	SourceDefault   = "default" // the provider's single configured model
)

// ModelInfo describes one model of one provider. Zero numeric fields
// mean "unknown" and are omitted from protocol results.
type ModelInfo struct {
	Provider      string
	ID            string
	Display       string
	ContextWindow int
	MaxOutput     int
	// SupportsEffort: the effort setting is forwarded for this model.
	SupportsEffort bool
	// SupportsThinking: the model can stream reasoning.
	SupportsThinking bool
	// ThinkingMode is how reasoning is requested (Thinking* constants).
	ThinkingMode string
	// RejectsDisabledThinking: the model cannot turn thinking off
	// (Claude Code's rejects_disabled_thinking capability): a request
	// to turn it off is not honoured, and the terminal says "Thinking
	// can't be turned off for <model>".
	RejectsDisabledThinking bool
	// EffortCostIndex: the relative cost of each effort level (config
	// effort_cost_index), nil when unknown.
	EffortCostIndex map[string]float64
	// Pricing is nil when no price list is configured (usage is then
	// recorded as unpriced; cost is never guessed).
	Pricing *Pricing
	Aliases []string
	Source  string
}

// Priced reports whether a price list is known.
func (m ModelInfo) Priced() bool { return m.Pricing != nil }

// EffortLevels lists the effort levels the model accepts (nil when the
// model takes no effort).
func (m ModelInfo) EffortLevels() []string {
	if !m.SupportsEffort {
		return nil
	}
	var out []string
	for _, l := range EffortLevels() {
		if DowngradeEffort(m.ID, l) == l {
			out = append(out, l)
		}
	}
	return out
}

// GuessCapabilities fills SupportsEffort, SupportsThinking and
// ThinkingMode for a model whose configuration does not state them, from
// the provider type and the model id. It is a conservative heuristic;
// configuration always wins.
func GuessCapabilities(providerType, id string) (effort, thinking bool, mode string) {
	l := strings.ToLower(id)
	if i := strings.LastIndex(l, "/"); i >= 0 { // gateway prefixes: openai/gpt-5
		l = l[i+1:]
	}
	switch providerType {
	case "anthropic":
		if i := strings.Index(l, "claude"); i > 0 {
			l = l[i:] // a cloud spelling: us.anthropic.claude-…
		}
		if !strings.HasPrefix(l, "claude") {
			// A model Claude Code does not know (a gateway's name, an
			// ANTHROPIC_DEFAULT_OPUS_MODEL=x-opus pin): Claude Code
			// 2.1.351 calls it as its newest models, with an effort and
			// adaptive thinking (probe 2026-12-18).
			return true, true, ThinkingAdaptive
		}
		// The id without its date; claude-opus-4 and claude-sonnet-4,
		// bare or dated, are the 4.0 models (Claude Code 2.1.358, live,
		// parity run oddcli2/model-opus4: --model claude-opus-4 gets a
		// thinking budget and no effort).
		l = CanonicalClaude(l)
		// Models before the 3.7 generation have no reasoning at all.
		for _, old := range []string{"claude-2", "claude-instant", "claude-3-opus", "claude-3-sonnet", "claude-3-haiku", "claude-3-5"} {
			if strings.HasPrefix(l, old) {
				return false, false, ThinkingNone
			}
		}
		// Generations that take an explicit thinking budget and no
		// effort parameter.
		for _, legacy := range []string{
			"claude-3-7", "claude-opus-4-0", "claude-opus-4-1", "claude-opus-4-2", "claude-opus-4-5",
			"claude-sonnet-4-0", "claude-sonnet-4-2", "claude-sonnet-4-5", "claude-haiku-4-5",
		} {
			if strings.HasPrefix(l, legacy) {
				return true, true, ThinkingBudget
			}
		}
		return true, true, ThinkingAdaptive
	case "openai":
		for _, p := range []string{"o1", "o3", "o4", "gpt-5", "gpt-6", "gpt-7"} {
			if strings.HasPrefix(l, p) {
				return true, true, ThinkingNone
			}
		}
	}
	return false, false, ThinkingNone
}

// Capability declarations of pinned models: ANTHROPIC_DEFAULT_<FAMILY>_MODEL
// (and ANTHROPIC_CUSTOM_MODEL_OPTION) name a model, and the variable of
// the same name with _SUPPORTED_CAPABILITIES lists what it supports,
// comma-separated: effort, xhigh_effort, max_effort, thinking,
// adaptive_thinking, interleaved_thinking. Best guess
// (docs/differences-from-cc.md): the bundle holds only the names.
var capabilityPins = []string{
	"ANTHROPIC_DEFAULT_OPUS_MODEL", "ANTHROPIC_DEFAULT_SONNET_MODEL", "ANTHROPIC_DEFAULT_HAIKU_MODEL",
	"ANTHROPIC_DEFAULT_FABLE_MODEL", "ANTHROPIC_CUSTOM_MODEL_OPTION",
}

// DeclaredCapabilities returns the capabilities declared for model id by
// a pin whose _SUPPORTED_CAPABILITIES is set (lookup nil: the process
// environment, SXH_ aliases included). ok is false when no pin names the
// model with a declaration; the heuristic then applies.
func DeclaredCapabilities(lookup netx.Lookup, id string) (effort, thinking bool, mode string, ok bool) {
	lookup = netx.Aliased(lookup)
	for _, pin := range capabilityPins {
		model, _ := lookup(pin)
		if strings.TrimSpace(model) == "" || strings.TrimSpace(model) != id {
			continue
		}
		list, set := lookup(pin + "_SUPPORTED_CAPABILITIES")
		if !set {
			continue
		}
		caps := map[string]bool{}
		for _, c := range strings.Split(list, ",") {
			caps[strings.ToLower(strings.TrimSpace(c))] = true
		}
		effort = caps["effort"] || caps["xhigh_effort"] || caps["max_effort"]
		switch {
		case caps["adaptive_thinking"]:
			thinking, mode = true, ThinkingAdaptive
		case caps["thinking"] || caps["interleaved_thinking"]:
			thinking, mode = true, ThinkingBudget
		default:
			mode = ThinkingNone
		}
		return effort, thinking, mode, true
	}
	return false, false, ThinkingNone, false
}

// SortModels orders models by provider then id.
func SortModels(ms []ModelInfo) {
	sort.SliceStable(ms, func(i, j int) bool {
		if ms[i].Provider != ms[j].Provider {
			return ms[i].Provider < ms[j].Provider
		}
		return ms[i].ID < ms[j].ID
	})
}
