package server

// Features of the Claude Code settings keys implemented in the daemon
// (docs/protocol/shell.md, workspace.md, schedules.md):
//   - bash_edit_diff: Bash results carry bashEditDiff
//     (bashEditDiffEnabled);
//   - session_background: session config key "background" (the
//     worktree.bgIsolation guard);
//   - goal_tools: SetGoal, GetGoal and PauseGoal (modelProposedGoals),
//     offered only with the daemon's goals.model_tools (off by default).
func init() {
	RegisterFeatures("bash_edit_diff", "session_background", "session_bg_isolation", "goal_tools")
}
