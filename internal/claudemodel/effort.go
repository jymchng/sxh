package claudemodel

import "strings"

// noMaxEffort are the models without the "max" effort, noXHighEffort
// the further ones without "xhigh" (canonical names: Canonical).
var (
	noMaxEffort = map[string]bool{
		"claude-opus-4-0": true, "claude-opus-4-1": true, "claude-opus-4-5": true,
		"claude-sonnet-4-0": true, "claude-sonnet-4-5": true, "claude-haiku-4-5": true,
	}
	noXHighEffort = map[string]bool{"claude-opus-4-6": true, "claude-sonnet-4-6": true}
)

// SupportsMaxEffort reports whether a model takes the "max" effort
// (Claude Code's WGe: every model but claude-3-*, opus 4.0, 4.1 and
// 4.5, sonnet 4.0 and 4.5, haiku 4.5). The same models take adaptive
// thinking.
func SupportsMaxEffort(id string) bool {
	m := Canonical(id)
	return !strings.Contains(m, "claude-3-") && !noMaxEffort[m]
}

// SupportsXHighEffort reports whether a model takes the "xhigh" effort
// (Claude Code's iMt: the SupportsMaxEffort models without opus 4.6 and
// sonnet 4.6).
func SupportsXHighEffort(id string) bool {
	return SupportsMaxEffort(id) && !noXHighEffort[Canonical(id)]
}
