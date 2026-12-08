package codereview

import "strings"

// /simplify (Claude Code 2.1.337 bundled skill Nn, templates _a and xa):
// a cleanup review of the changed code that applies its fixes. It runs
// inline, in the conversation.

// Simplify texts of the skill.
const (
	SimplifyDescription     = "Review the changed code for reuse, simplification, efficiency, and altitude cleanups, then apply the fixes. Quality only — it does not hunt for bugs; use /code-review for that."
	SimplifyArgumentHint    = "[<target>]"
	SimplifyMenuDescription = "Clean up the changed code without changing behavior"
)

var simplifyAgents = "`/simplify → 4 cleanup agents in parallel → apply the fixes`\n\nYou are improving the quality of the changed code, not hunting for bugs. Review\nit for reuse, simplification, efficiency, and altitude issues, then fix what you\nfind. Do not look for correctness bugs — that is what `/code-review` is for.\n\n" + tF +
	"\n## Phase 1 — Review (4 cleanup agents in parallel)\n\nLaunch **4 independent review agents** via the " + agentTool + " tool, all in a\nsingle message so they run concurrently. Pass each agent the diff and one of\nthe four angles below. Each returns its findings with `file`, `line`, a\none-line `summary`, and the concrete cost (what is duplicated, wasted, or\nharder to maintain).\n\n### Reuse\n\n" +
	tLE + "\n" + tQ + "\n" + tV + "\n" + tZ +
	"\n## Phase 2 — Apply the fixes\n\nWait for all four agents to complete, dedup findings that point at the same\nline or mechanism, and fix each remaining one directly. Skip any finding whose\nfix would change intended behavior, require changes well outside the reviewed\ndiff, or that you judge to be a false positive — note the skip rather than\narguing with it. Finish with a brief summary of what was fixed and what was\nskipped (or confirm the code was already clean).\n"

var simplifyInline = "`/simplify → " + agentTool + " tool unavailable → single-pass inline cleanup → apply the fixes`\n\nYou are improving the quality of the changed code, not hunting for bugs. Review\nit for reuse, simplification, efficiency, and altitude issues, then fix what you\nfind. Do not look for correctness bugs — that is what `/code-review` is for.\n\nThe " + agentTool + " tool isn't available in this context, so the usual\n4-agent fan-out can't run. Work through all four angles below yourself, in\nthis same context, in one pass — do not skip an angle for lack of fan-out.\n\n" + tF +
	"\n## Phase 1 — Review (4 cleanup angles, single pass)\n\nReview the diff against each angle below in turn. For each, note findings with\n`file`, `line`, a one-line `summary`, and the concrete cost (what is\nduplicated, wasted, or harder to maintain).\n\n### Reuse\n\n" +
	tLE + "\n" + tQ + "\n" + tV + "\n" + tZ +
	"\n## Phase 2 — Apply the fixes\n\nDedup findings that point at the same line or mechanism, and fix each\nremaining one directly. Skip any finding whose fix would change intended\nbehavior, require changes well outside the reviewed diff, or that you judge to\nbe a false positive — note the skip rather than arguing with it. Finish with a\nbrief summary of what was fixed and what was skipped (or confirm the code was\nalready clean). State clearly in your summary that this was a single-pass\nreview done without the " + agentTool + " tool, not the full 4-agent\nfan-out, so whoever reads it isn't misled about what actually ran.\n"

// SimplifyPrompt is the /simplify prompt; agent tells whether the Agent
// tool is available.
func SimplifyPrompt(arguments string, agent bool) string {
	s := ""
	if n := strings.TrimSpace(arguments); n != "" {
		s = "Review target: `" + n + "`\n\n"
	}
	if agent {
		return s + simplifyAgents
	}
	return s + simplifyInline
}
