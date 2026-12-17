package state

import (
	"regexp"
	"strings"
)

// goalSetOutput is the /goal output in a goal's first turn (Claude Code
// 2.1.351: the command, "<local-command-stdout>Goal set: <condition>
// </local-command-stdout>", the Stop hook's note).
var goalSetOutput = regexp.MustCompile(`(?s)<local-command-stdout>Goal set: (.*?)</local-command-stdout>`)

// legacyGoalStart begins the first turn of a goal set before sxh sent
// Claude Code's texts (sessions written before 2026-12-17).
const legacyGoalStart = "Work toward this goal and stop when it is met:"

// GoalStartCondition is the condition of a goal's first prompt: the
// /goal output of the turn that starts it, the "Goal set: <condition>" a
// running turn took, or the older "Work toward this goal …" prompt.
func GoalStartCondition(text string) string {
	if m := goalSetOutput.FindStringSubmatch(text); m != nil {
		return strings.TrimSpace(m[1])
	}
	text = strings.TrimSpace(text)
	if c, ok := strings.CutPrefix(text, "Goal set: "); ok {
		return strings.TrimSpace(c)
	}
	first := strings.SplitN(text, "\n", 2)[0]
	first = strings.TrimSpace(strings.TrimPrefix(first, legacyGoalStart))
	if i := strings.Index(first, ". Evaluator:"); i >= 0 {
		first = first[:i]
	}
	return strings.TrimSuffix(first, " …")
}
