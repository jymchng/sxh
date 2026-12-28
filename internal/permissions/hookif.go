package permissions

import (
	"encoding/json"
	"os"

	"github.com/sxh-io/sxh/internal/tools"
)

// HookIfMatches reports whether a hook's "if" rule (one permission rule
// string, such as "Bash(git *)") covers a tool call, as Claude Code
// 2.1.337 decides whether to run the hook: the rule's tool (or one of
// the tools its name stands for) must be the call's, and a rule with a
// specifier must match the call the way a permission rule does. A rule
// that cannot be parsed matches nothing.
func HookIfMatches(rule string, def tools.Definition, tool string, input json.RawMessage, workspace string) bool {
	home, _ := os.UserHomeDir()
	// Parsed as a deny rule: a command of several parts is covered when
	// one of its parts is (Claude Code 2.1.358, live, parity run
	// oddhooks/if-rule: `if: "Bash(echo two*)"` runs the hook for
	// `echo two; exit 3`), where an allow rule needs every part.
	rules, err := ParseRule(rule, Deny, RuleContext{WorkspaceRoot: workspace, Home: home})
	if err != nil {
		return false
	}
	q := Query{Tool: tool, Resource: tools.ResourceOf(def, input), WorkspaceRoot: workspace}
	for _, e := range def.Effects {
		q.Effects = append(q.Effects, string(e))
	}
	for _, r := range rules {
		if ruleMatches(r, q) {
			return true
		}
	}
	return false
}
