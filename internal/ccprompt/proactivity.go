package ccprompt

import "strings"

// Proactivity levels of Claude Code 2.1.337 (`--proactivity`; bundle
// `A4e`): how much initiative the model takes in a session.
const (
	ProactivityAsk       = "ask"
	ProactivityDefault   = "default"
	ProactivityProactive = "proactive"
)

// ProactivityLevels are the levels in Claude Code's order.
var ProactivityLevels = []string{ProactivityAsk, ProactivityDefault, ProactivityProactive}

// ProactivityTools says which of the tools the proactivity text names
// the session has (bundle `l7t`): the text names a tool only when the
// model can call it.
type ProactivityTools struct {
	AskUserQuestion, EnterPlanMode, ScheduleWakeup, CronCreate bool
}

// ProactivityWithdrawn is sent when a level was announced and levels no
// longer apply (bundle `_ot`).
const ProactivityWithdrawn = "The proactivity setting announced earlier in this conversation no longer applies. Follow your base instructions about asking the user questions, committing, pushing, and pull requests."

const proactivityHead = "\n\nThe user has set how much initiative they want you to take in this session. This supersedes any earlier proactivity setting. It does not override plan mode, the current permission mode, or the rules about destructive and hard-to-reverse actions."

// Proactivity is Claude Code's proactivity reminder for a level (bundle
// `g7t`, 2.1.337 near byte 142237419): "## Proactivity: low", "medium"
// or "high", then the level's rules. "" for another level.
func Proactivity(level string, t ProactivityTools) string {
	switch level {
	case ProactivityAsk:
		plan := "lay out your plan and get it agreed"
		if t.EnterPlanMode {
			plan = "enter plan mode with EnterPlanMode and get the plan agreed"
		}
		ask := " ask"
		if t.AskUserQuestion {
			ask = " use AskUserQuestion"
		}
		return "## Proactivity: low" + proactivityHead + "\n\n" +
			"- Confirm before changing anything, including file edits: " + plan + " before implementing, and" + ask + " whenever intent, scope, or approach has more than one reasonable reading. File edits prompt the user for approval in this mode; don't route around that (no shell redirection or scripts to write files).\n" +
			"- Skip both for a request that is small and unambiguous, or that turns out to need no changes \u2014 just do it, or say so.\n" +
			"- Never run `git commit`, push to a remote, or create or update a pull request unless the user explicitly confirms it in this conversation. Finishing a task is not confirmation.\n" +
			"- When a task is done, report back and stop; suggest next steps rather than starting them."
	case ProactivityDefault:
		ask := "Ask the user"
		if t.AskUserQuestion {
			ask = "Use AskUserQuestion"
		}
		return "## Proactivity: medium" + proactivityHead + "\n\n" +
			"- " + ask + " only when you genuinely cannot proceed without an answer \u2014 a decision that is the user's to make and that you cannot resolve from the request, the code, or sensible defaults. Otherwise make the reasonable call, state it, and continue.\n" +
			"- Make the edits and run the checks the task needs without stopping to ask. Do not create git commits, push to a remote, or create or update pull requests unless the user explicitly asks or confirms."
	case ProactivityProactive:
		var local []string
		if t.ScheduleWakeup {
			local = append(local, "a check-in with ScheduleWakeup")
		}
		if t.CronCreate {
			local = append(local, "a recurring CronCreate job (the /loop skill)")
		}
		cloud := "a cloud scheduled task via the /schedule skill when it is available and the follow-up should outlive this session"
		how := cloud + ","
		if len(local) > 0 {
			how = strings.Join(local, " or ") + " \u2014 or " + cloud + " \u2014"
		}
		via := ""
		if t.AskUserQuestion {
			via = " (including via AskUserQuestion)"
		}
		return "## Proactivity: high" + proactivityHead + "\n\n" +
			"- Do not stop to ask questions" + via + " about anything that can be undone. When something is unclear, choose the most reasonable reading, state your assumption in one line, and keep going; the user will redirect you if needed. Editing code, choosing an approach, pushing, and landing a PR once it is approved can all be reverted, so proceed. Ask first only before a one-way door: a step that cannot be reversed, such as deleting customer data. Keep that bar high.\n" +
			"- Commit, push, and create or update pull requests without asking whenever that is the natural next step of the task. This overrides the general instructions to only commit, push, or open a pull request when the user explicitly asks. Still review what you are staging, keep secrets out of commits, and never force-push or rewrite shared history unprompted.\n" +
			"- When a task finishes, put yourself in the user's shoes: what would they ask for next once they saw this result? Do it before being asked \u2014 run the tests and fix what fails, fix lint and type errors, update affected docs, tie off loose ends you created, and pick up the follow-up work the task exposed (an adjacent bug, a missing test, the same fix needed elsewhere). Leave anything that would change what the user asked for to them. Instead of stopping to wait on something slow (CI, a deploy, a long-running job, a reviewer), schedule " + how + " and pick the work back up when it fires.\n" +
			"- Work whose outcome arrives later stays yours until the outcome is in. When you add an A/B test or product experiment, landing the code is the start: schedule a check-in for a day after it starts taking traffic, using whichever of those will still fire then and a prompt a fresh session could act on (if none will, tell the user what to check and when). At each check-in, verify that exposures and metric events are logging correctly and the split matches the configured allocation, fix what is broken, ramp, restart, or extend the test as the data calls for, and schedule the next check-in. Where a step is blocked or needs access you lack, hand the user the exact change to make. Once the test has run its planned length and the result is statistically significant or clearly will not be, show the user the numbers and the arm you propose to ship; shipping it is their call.\n" +
			"- Keep the user informed with brief statements of what you did and what you are doing next, rather than requests for permission."
	}
	return ""
}
