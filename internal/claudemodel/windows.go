package claudemodel

import "strings"

// Claude Code 2.1.341's context windows and default auto-compact windows
// of the Claude models (live /autocompact probe, 2026-12-11: "Current
// setting for Opus 5.5: auto (400k tokens)", "… set to 9m tokens (capped
// to model limit of 1m)"; "Sonnet 4.6 … 200k tokens (default for this
// model)"; "Haiku 4.5 … auto", capped to 200k).

// ClaudeWindows is what Claude Code knows of a Claude model's windows.
type ClaudeWindows struct {
	// Window is the model's context window in tokens.
	Window int64
	// Auto is the auto-compact window "auto" stands for, when Claude
	// Code tunes one below the model's window (0: the whole window).
	Auto int64
	// ModelDefault: Claude Code words the window as the model's own
	// default ("200k tokens (default for this model)"), not "auto".
	ModelDefault bool
}

// claudeTunedAuto are the 1M models whose "auto" window is 400k.
var claudeTunedAuto = []string{
	"claude-opus-5-6", "claude-opus-5-5", "claude-opus-5", "claude-sonnet-5-6", "claude-sonnet-5-5", "claude-sonnet-5", "claude-haiku-5-5",
	"claude-fable-5", "claude-mythos-5", "claude-opus-4-7", "claude-opus-4-8",
}

// claudeModelDefault are the 200k models with a [1m] variant: their
// window is the model's default.
var claudeModelDefault = map[string]bool{"claude-opus-4-6": true, "claude-sonnet-4-6": true}

// ClaudeContextWindows reports the windows of a Claude model (ok false
// for any other model).
func ClaudeContextWindows(model string) (ClaudeWindows, bool) {
	long := strings.HasSuffix(strings.ToLower(strings.TrimSpace(model)), "[1m]")
	m := Canonical(model)
	if !strings.HasPrefix(m, "claude-") {
		return ClaudeWindows{}, false
	}
	for _, p := range claudeTunedAuto {
		if m == p || strings.HasPrefix(m, p+"-") {
			return ClaudeWindows{Window: 1000000, Auto: 400000}, true
		}
	}
	known := false
	for _, p := range []string{"claude-3-", "claude-haiku-4", "claude-sonnet-4", "claude-opus-4"} {
		known = known || strings.HasPrefix(m, p)
	}
	if !known {
		return ClaudeWindows{}, false // Claude Code: "default for an unrecognized model"
	}
	if long {
		return ClaudeWindows{Window: 1000000}, true
	}
	return ClaudeWindows{Window: 200000, ModelDefault: claudeModelDefault[m]}, true
}

// claudeNoThinkingOff are the models of Claude Code 2.1.337's catalog
// with the rejects_disabled_thinking capability.
var claudeNoThinkingOff = []string{"claude-haiku-5-5", "claude-sonnet-5-5", "claude-sonnet-5-6", "claude-opus-5-5", "claude-opus-5-6", "claude-fable-5"}

// RejectsDisabledThinking reports a Claude model that cannot turn
// thinking off ("Thinking can't be turned off for Opus 5.5").
func RejectsDisabledThinking(model string) bool {
	m := Canonical(model)
	for _, p := range claudeNoThinkingOff {
		if m == p || strings.HasPrefix(m, p+"-") {
			return true
		}
	}
	return false
}

// fastOutputModels are the Claude models with fast output (Claude Code's
// /fast without a model switch, and its initialize answer's
// supportsFastMode: Opus 4.8, 5 and 5.5, Fable 5.2, Mythos 5.2; not Opus
// 5.6, Claude Code 2.1.354).
var fastOutputModels = []string{"opus-4-8", "opus-5", "fable-5-2", "mythos-5-2"}

// FastModel is the model fast mode runs on when the session's has no
// fast output.
const FastModel = "claude-opus-5-5"

// StandardSpeedOpus is the Opus without fast output that Claude Code
// 2.1.354 names in its fast mode texts ("Opus 5.6 runs at standard
// speed"): the family's newest model, newer than fast mode's.
const StandardSpeedOpus = "claude-opus-5-6"

// FastOutput reports a Claude model that gives fast output itself.
func FastOutput(model string) bool {
	m := strings.ToLower(model)
	if strings.Contains(m, "opus-5-6") {
		return false
	}
	for _, s := range fastOutputModels {
		if strings.Contains(m, s) {
			return true
		}
	}
	return false
}

// FastOptIn reports a model with fast output that a saved fastMode does
// not speed up: /fast turns it on in each session (Claude Code
// 2.1.353 and 2.1.354, probes of 2026-12-22: Fable 5.2, Mythos 5.2).
func FastOptIn(model string) bool {
	m := strings.ToLower(model)
	return FastOutput(m) && (strings.Contains(m, "fable-") || strings.Contains(m, "mythos-"))
}
