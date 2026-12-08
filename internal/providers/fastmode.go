package providers

import "strings"

// Fast mode (Claude Code 2.1.337's /fast): faster output on the session's
// model when its provider offers it, otherwise a switch to a model that
// does. The mapping per provider type (docs/protocol/models.md, "Fast
// mode"):
//
//   - anthropic: the request carries "speed": "fast" and the
//     fast-mode-2026-02-01 beta (Claude Code's d8 and Jrt), on the models
//     Claude Code sends it for (Opus 4.8, the Opus 5 family, Fable 5.2,
//     Mythos 5.2); on another model /fast switches the session to
//     FastModeModel, Claude Code's "opus" (its latest Opus).
//   - openai (OpenAI-compatible): the same model with
//     "service_tier": "priority", OpenAI's faster processing tier.
//   - fake and any other type: the same model; Request.Speed is recorded.

// SpeedFast is Request.Speed for fast output.
const SpeedFast = "fast"

// BetaFastMode is the Anthropic beta of Request.Speed.
const BetaFastMode = "fast-mode-2026-02-01"

// FastModeModel is the model /fast switches an anthropic session to when
// its model has no fast output (Claude Code's "opus" alias).
const FastModeModel = "claude-opus-5-5"

// OpenAIFastTier is the OpenAI service tier of fast mode.
const OpenAIFastTier = "priority"

// FastModeSupported reports whether a model of a provider type gives
// fast output itself (no switch needed).
func FastModeSupported(providerType, model string) bool {
	if providerType != "anthropic" {
		return true
	}
	m := strings.ToLower(model)
	for _, s := range []string{"opus-4-8", "opus-5", "fable-5-2", "mythos-5-2"} {
		if strings.Contains(m, s) {
			return true
		}
	}
	return false
}
