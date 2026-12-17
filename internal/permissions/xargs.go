package permissions

import "strings"

// Claude Code 2.1.347 (breaking, D347-57): a Bash allow rule such as
// Bash(rm *) or Bash(sed *) no longer covers the program when xargs runs
// it (`find . -name '*.tmp' | xargs rm`): the command asks, or is refused
// in -p (stripRuleWrappers). 2.1.348 (D348-57): in -p and dontAsk the
// refusal tells Claude that a rule allows the program, so it runs the
// program directly instead of giving up.

// XargsNotCoveredPrefix starts the refusal of a program that a rule
// allows but xargs runs.
const XargsNotCoveredPrefix = "Permission rules already allow "

// XargsNotCovered is Claude Code 2.1.348's text for the model when a
// permission rule allows program but not through xargs.
func XargsNotCovered(program string) string {
	return XargsNotCoveredPrefix + program + ", but not through xargs. Run " + program +
		" itself instead, with each file's path written out (no wildcards, braces or $(...))."
}

// xargsAllowedProgram returns the program a shell command runs through
// xargs that an allow rule naming a command allows when run directly
// ("" when there is none). A bare Bash allow rule covers xargs too.
func xargsAllowedProgram(q Query, rs RuleSet) string {
	if !isShellTool(q.Effects) {
		return ""
	}
	p := parseShell(strings.TrimSpace(q.Resource))
	for _, seg := range p.Segments {
		prog := xargsProgram(seg)
		if len(prog) == 0 {
			continue
		}
		direct := q
		direct.Resource = strings.Join(prog, " ")
		for _, r := range rs.All() {
			if r.Effect != Allow || r.ResourcePattern == "" || r.ResourcePattern == "*" {
				continue
			}
			if ruleMatches(r, direct) {
				return prog[0]
			}
		}
	}
	return ""
}
