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
