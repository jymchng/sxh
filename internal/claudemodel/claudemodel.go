// Package claudemodel names Claude models the way Claude Code compares
// them. It imports nothing of sxh, so both the daemon (providers) and
// the clients (ccprompt, the TUI) may use it.
package claudemodel

import (
	"regexp"
	"strings"
)

var (
	bedrockVersion = regexp.MustCompile(`-v\d+(?::\d+)?$`)
	dateTail       = regexp.MustCompile(`-\d{8}$`)
)

// Canonical is model's Claude id without a provider prefix, a Bedrock
// version, a date or the [1m] marker ("us.anthropic.claude-sonnet-4-20250514-v1:0"
// → "claude-sonnet-4-0").
func Canonical(model string) string {
	m := strings.ToLower(strings.TrimSpace(model))
	m = strings.ReplaceAll(m, "[1m]", "")
	if i := strings.Index(m, "claude-"); i > 0 {
		m = m[i:]
	}
	m = bedrockVersion.ReplaceAllString(m, "")
	m = dateTail.ReplaceAllString(m, "")
	switch m {
	case "claude-opus-4", "claude-sonnet-4":
		m += "-0"
	}
	return m
}

// WithoutDate is model without the date a dated id ends in
// ("claude-3-5-haiku-20241022" → "claude-3-5-haiku"); anything else is
// returned as it is.
func WithoutDate(model string) string { return dateTail.ReplaceAllString(model, "") }

// mediumDefaultEffort are the models Claude Code 2.1.339 sends "medium"
// when no effort is chosen (parity harness, 2026-12-09: claude-opus-5-5,
// claude-sonnet-5-5 and claude-haiku-5-5 get "medium", claude-sonnet-4-6
// "high"; 2026-12-10: claude-fable-5-2 "medium", claude-opus-5 and
// claude-opus-4-8 "high"; 2.1.351, 2026-12-20: claude-mythos-5-2 "medium",
// claude-fable-5, claude-fable-5-1, claude-mythos-5-1 and
// claude-sonnet-5 "high"; 2.1.354, 2026-12-22: claude-opus-5-6 and
// claude-sonnet-5-6 "medium"). Canonical names.
var mediumDefaultEffort = map[string]bool{
	"claude-opus-5-6": true, "claude-sonnet-5-6": true,
	"claude-opus-5-5": true, "claude-sonnet-5-5": true, "claude-haiku-5-5": true,
	"claude-fable-5-2": true, "claude-mythos-5-2": true,
}

// IgnoresSavedEffort reports a model that leaves out the effortLevel of
// the user settings: its own modelSettings.<model>.effortLevel, --effort,
// CLAUDE_CODE_EFFORT_LEVEL and an effortLevel of the project's or
// --settings' settings apply (Claude Code 2.1.353 and 2.1.354, probes of
// 2026-12-22: the models whose default is "medium"; claude-opus-5,
// claude-opus-4-8, claude-sonnet-4-6, claude-fable-5-1 and unknown models
// take it).
func IgnoresSavedEffort(model string) bool { return mediumDefaultEffort[Canonical(model)] }

// DefaultEffort is the effort Claude Code sends for model when none is
// chosen: "medium", "high", or "xhigh" (claude-opus-4-7).
func DefaultEffort(model string) string {
	if mediumDefaultEffort[Canonical(model)] {
		return "medium"
	}
	if Canonical(model) == "claude-opus-4-7" {
		return "xhigh" // Claude Code 2.1.354, live -p
	}
	return "high"
}

// SupportsEffort reports whether Claude Code sends an effort for a
// Claude model: not for the models before the 3.7 generation (2.1.358,
// live: the terminal shows no effort mark for claude-3-5-haiku-20241022,
// and "● high" for claude-opus-4-5).
func SupportsEffort(model string) bool {
	m := Canonical(model)
	for _, old := range []string{"claude-2", "claude-instant", "claude-3-opus", "claude-3-sonnet", "claude-3-haiku", "claude-3-5"} {
		if strings.HasPrefix(m, old) {
			return false
		}
	}
	return true
}

// RunsAsDefaultEffort is the default effort of the model that runs in
// place of a replaced one (LegacyRemap): the latest Opus's (2.1.358,
// live: "◐ medium" for --model claude-opus-4-1). "" for a model that is
// not replaced.
func RunsAsDefaultEffort(model string) string {
	to, ok := LegacyRemap(model)
	if !ok {
		return ""
	}
	if id := FamilyModel(to); id != "" {
		return DefaultEffort(id)
	}
	return ""
}
