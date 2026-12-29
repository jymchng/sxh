package daemonlink

// Gates of the background work, subagent, hub and messaging surfaces
// (TUI-5). Feature strings and method names follow the backend contracts:
// BE-E1 (processes, monitors, schedules, goals; audit sketches D13, D21,
// the /goal evaluator) and BE-E2 (docs/protocol/agents.md and
// docs/protocol/messaging.md on the BE-E2 branch). Every gate also opens
// when its method is served, so a daemon that ships a method before
// advertising the feature string still enables the surface.
// GateAgentDefinitions (agent.definitions.list) is TUI-2's
// (gates_composer.go); /agents shares it.
const (
	GateMonitors         Gate = "monitors"          // feature monitors | method monitor.list
	GateProcessLogs      Gate = "process_logs"      // method process.logs (task detail output)
	GateToolBackground   Gate = "tool_background"   // method tool.background (Ctrl+B)
	GateAgentBackground  Gate = "agent_background"  // method agent.background (Ctrl+B on a foreground child)
	GateAgentForeground  Gate = "agent_foreground"  // method agent.foreground (f in the tasks dialog)
	GateGoals            Gate = "goals"             // feature goals | method session.goal.set
	GateBackgroundAgents Gate = "background_agents" // feature background_agents
	GateAgentCancel      Gate = "agent_cancel"      // method agent.cancel
	GateAgentWorktree    Gate = "agent_worktree"    // method agent.worktree (ask before stopping an agent with work in its worktree)
	GateSessionTree      Gate = "session_tree"      // feature session_tree | method session.tree
	GateOverview         Gate = "session_overview"  // feature session_overview | method session.overview
	GateGlobalEvents     Gate = "global_events"     // feature global_events | method events.subscribe_all
	GatePeers            Gate = "peers"             // method session.peers
	GateSessionMessages  Gate = "session_messages"  // method session.messages
	GateArchive          Gate = "session_archive"   // method session.archive
	GateDelete           Gate = "session_delete"    // method session.delete (the hub archives first)
	GateTerminate        Gate = "session_terminate" // feature session_terminate | method session.terminate
	// GateNameSource: session.overview entries carry name_source ("user"
	// once a rename set the name), so the hub's Ctrl+R prefills only a
	// name the user chose (HUB-22).
	GateNameSource Gate = "session_name_source" // feature session_name_source
	// GateShellAsync: session.shell {async} returns once the command has
	// started and session.overview reports the job (HUB-25).
	GateShellAsync Gate = "shell_async" // feature shell_async
	// GateShellTerminal: a shell job runs on a terminal that
	// session.shell_output reads and session.shell_input writes to, and
	// session.overview marks shell job sessions (HUB-30).
	GateShellTerminal Gate = "shell_terminal" // feature shell_terminal
	// GateOverviewIntent: session.overview entries carry the session's
	// first prompt (intent), the label of an unnamed row (HUB-29).
	GateOverviewIntent Gate = "overview_intent" // feature overview_intent
	// GateOverviewRemoved: session.update merge_metadata hub_removed_at
	// marks the attached session removed from an agents view, and
	// session.overview flags it removed (Ctrl+X twice on it, HUB-12).
	GateOverviewRemoved Gate = "overview_removed" // feature overview_removed
	// GateOverviewWorking: session.overview groups a session as Claude
	// Code's agents view does (status working, job_state, busy,
	// background_shells) and turn.cancel takes stop (Ctrl+X on a
	// working row: the session reads stopped).
	GateOverviewWorking Gate = "overview_working" // feature overview_working
	// GateOverviewBackgroundJob: session.overview marks the sessions
	// started as background jobs (background_job).
	GateOverviewBackgroundJob Gate = "overview_background_job" // feature overview_background_job
)

func init() {
	RegisterGate(GateProcesses, []string{"process.list"}, "background_processes", "procs")
	RegisterGate(GateMonitors, []string{"monitor.list"}, "monitor")
	RegisterGate(GateProcessLogs, []string{"process.logs"})
	RegisterGate(GateToolBackground, []string{"tool.background"}, "background_tools")
	RegisterGate(GateAgentBackground, []string{"agent.background"}, "agent_background")
	RegisterGate(GateAgentForeground, []string{"agent.foreground"}, "agent_foreground")
	RegisterGate(GateSchedules, []string{"schedule.create"}, "schedule", "loop")
	RegisterGate(GateGoals, []string{"session.goal.set"}, "goal")
	RegisterGate(GateSubAgents, []string{"agent.cancel"}, "session_tree")
	RegisterGate(GateBackgroundAgents, nil)
	RegisterGate(GateAgentCancel, []string{"agent.cancel"})
	RegisterGate(GateAgentWorktree, []string{"agent.worktree"}, "agent_worktree")
	RegisterGate(GateSessionTree, []string{"session.tree"}, "subagents")
	RegisterGate(GateOverview, []string{"session.overview"})
	RegisterGate(GateGlobalEvents, []string{"events.subscribe_all"})
	RegisterGate(GateMessaging, []string{"session.send_message"})
	RegisterGate(GatePeers, []string{"session.peers"}, "messaging")
	RegisterGate(GateSessionMessages, []string{"session.messages"}, "messaging")
	RegisterGate(GateArchive, []string{"session.archive"})
	RegisterGate(GateDelete, []string{"session.delete"})
	RegisterGate(GateTerminate, []string{"session.terminate"}, "session_terminate")
	RegisterGate(GateNameSource, nil)
	RegisterGate(GateShellAsync, nil)
	RegisterGate(GateShellTerminal, []string{"session.shell_output", "session.shell_input"})
	RegisterGate(GateOverviewIntent, nil)
	RegisterGate(GateOverviewRemoved, []string{"session.update"})
	RegisterGate(GateOverviewWorking, []string{"turn.cancel"})
	RegisterGate(GateOverviewBackgroundJob, nil)
}
