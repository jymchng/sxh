package server

// Feature reduced_mode: session config reduced_mode ("bare", "safe") and
// setting_sources deciding which skills, commands, agents and hooks
// load (docs/protocol.md "Reduced modes").
//
// Feature worktree_pull_request: session.create_worktree takes a
// worktree name "#<n>" or a pull request URL and starts the worktree
// pr-<n> at the pull request's head (docs/protocol/workspace.md).
func init() { RegisterFeatures("reduced_mode", "worktree_pull_request") }
