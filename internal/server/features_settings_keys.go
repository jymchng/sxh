package server

// Features of the Claude Code settings keys implemented in the daemon
// (docs/protocol/shell.md, workspace.md, schedules.md):
//   - bash_edit_diff: execute_shell results carry bashEditDiff
//     (bashEditDiffEnabled);
//   - session_background: session config key "background" (the
//     worktree.bgIsolation guard);
//   - goal_tools: SetGoal, GetGoal and PauseGoal (modelProposedGoals).
func init() { RegisterFeatures("bash_edit_diff", "session_background", "goal_tools") }
