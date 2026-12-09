package state

func init() {
	// A sandbox violation of the session: the app shows Claude Code's
	// "Sandbox blocked N operations" notice (app/sandbox_notice.go).
	Register("sandbox.violation", reduceNoop)
	// A subagent's model request is retried; a headless tree stopped
	// its background agents at the budget limit (print mode reports
	// both; the agent rows show the child's own state).
	Register("subagent.retry", reduceNoop)
	Register("agent.budget_halt", reduceNoop)
}
