package builtin

// worktreesDir is the managed area for linked worktrees (EnterWorktree,
// Agent isolation), inside the workspace root so path containment keeps
// holding. sxh has no git tools: as in Claude Code, the model runs git
// through Bash, whose description carries the git and PR guidance.
const worktreesDir = ".sxh-worktrees"
