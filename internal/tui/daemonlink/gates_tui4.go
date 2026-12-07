package daemonlink

// Gates of the TUI-4 surfaces (sessions, models, context, usage, history
// operations, workspace and extension views). Each gate opens on its own
// name as a feature string, on any alias below, or when the daemon serves
// one of the methods. Feature strings follow the backend branches:
// BE-B (history), BE-C (models, usage), BE-D1 (workspace, memory), BE-D2
// (extensions).
const (
	GateEffort       Gate = "effort"           // session.configure{effort} (BE-C)
	GateTurnEffort   Gate = "turn_effort"      // turn.submit{effort} per-turn override (ultrathink)
	GateCheckpoints  Gate = "checkpoints_list" // session.checkpoints (rewind picker rows)
	GateSideQuery    Gate = "side_query"       // session.side_query (/btw)
	GateChanges      Gate = "session_changes"  // session.changes (per-turn diff sources)
	GateRename       Gate = "session_rename"   // session.update{name}
	GateSessionList  Gate = "session_list"     // session.list (resume picker)
	GateGitStatus    Gate = "git_status"       // workspace.git_status
	GateInitPrompt   Gate = "init_prompt"      // instructions.init_prompt (/init)
	GateRemember     Gate = "memory_remember"  // memory.remember (/remember)
	GateOutputStyles Gate = "output_styles"    // output_style.list (/output-style)
	GateRoots        Gate = "workspace_roots"  // session.add_dir (/add-dir)
	GateSkills       Gate = "skills"           // skills.list (/skills)
	GatePlugins      Gate = "plugins"          // plugin.list (/plugin)
	GateReload       Gate = "extensions_reload"
	GateRuntimeUsage Gate = "runtime_usage" // runtime.usage (daemon-wide totals)
	// GateFileSnapshots: code rewinds (session.rewind mode code|both).
	GateFileSnapshots Gate = "file_snapshots"
	GateUnrewind      Gate = "unrewind" // session.unrewind (/rewind undo)
	// GateWorktreeSessions: session.create_worktree (-w, BE-D1).
	GateWorktreeSessions Gate = "worktree_sessions"
	// GateSettings: the layered settings files (settings.get; the
	// `settings` feature, docs/protocol/settings.md).
	GateSettings Gate = "settings"
	// GateModelRefresh: model.list {refresh} fetches the providers'
	// model lists again (feature model_refresh, docs/protocol/models.md).
	GateModelRefresh Gate = "model_refresh"
	// GateModelRef: session.configure {model} takes provider/model
	// references (feature model_ref).
	GateModelRef Gate = "model_ref"
)

func init() {
	RegisterGate(GateModelSwitch, []string{"model.list"}, "models", "model_list")
	RegisterGate(GateEffort, nil, "model_effort", "effort_levels")
	// sxh-daemon's `effort` feature covers turn.submit{effort} too
	// (docs/protocol/models.md), so ultrathink opens on it.
	RegisterGate(GateTurnEffort, nil, "submit_effort", "effort")
	// sxh-daemon advertises live tool.output events as `tool_output_stream`.
	RegisterGate(GateToolOutput, nil, "tool_output_stream")
	RegisterGate(GateUsage, []string{"session.usage"}, "usage_cost", "cost")
	RegisterGate(GateCompaction, []string{"session.compact"}, "compact")
	RegisterGate(GateContext, []string{"session.context"}, "context_accounting")
	RegisterGate(GateRewind, []string{"session.rewind"}, "rewind_files", "session_rewind")
	RegisterGate(GateCheckpoints, []string{"session.checkpoints"}, "session_rewind")
	RegisterGate(GateFileSnapshots, nil)
	RegisterGate(GateUnrewind, []string{"session.unrewind"}, "session_rewind")
	RegisterGate(GateFork, []string{"session.fork"}, "session_fork")
	RegisterGate(GateExport, []string{"session.export"}, "session_export")
	RegisterGate(GateSideQuery, []string{"session.side_query"}, "btw")
	RegisterGate(GateChanges, []string{"session.changes"}, "file_changes")
	RegisterGate(GateRename, []string{"session.update"})
	RegisterGate(GateSessionList, []string{"session.list"})
	RegisterGate(GateGitStatus, []string{"workspace.git_status"}, "workspace_git")
	RegisterGate(GateInitPrompt, []string{"instructions.init_prompt"})
	RegisterGate(GateRemember, []string{"memory.remember"})
	RegisterGate(GateOutputStyles, []string{"output_style.list"})
	RegisterGate(GateRoots, []string{"session.add_dir", "workspace.roots"})
	RegisterGate(GateSkills, []string{"skills.list"})
	RegisterGate(GatePlugins, []string{"plugin.list"})
	RegisterGate(GateReload, []string{"extensions.reload"})
	RegisterGate(GateRuntimeUsage, []string{"runtime.usage"})
	RegisterGate(GateWorktreeSessions, []string{"session.create_worktree"})
	RegisterGate(GateSettings, []string{"settings.get"})
	RegisterGate(GateModelRefresh, nil)
	RegisterGate(GateModelRef, nil)
}
