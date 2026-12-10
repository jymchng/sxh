package methods

// Subagent, agent-definition and hub methods (BE-E2). See
// docs/protocol/agents.md.
const (
	// SessionTree returns a session's tree of subagent children.
	SessionTree = "session.tree"
	// SessionOverview returns every session with hub data.
	SessionOverview = "session.overview"
	// AgentCancel stops a subagent child's active turn.
	AgentCancel = "agent.cancel"
	// AgentCancelAll stops every running subagent below a session and
	// tells the session's agent once (Claude Code's chat:killAgents).
	AgentCancelAll = "agent.cancel_all"
	// AgentBackground moves a running foreground child to the background.
	AgentBackground = "agent.background"
	// AgentForeground brings a running background child to the foreground.
	AgentForeground = "agent.foreground"
	// AgentWorktree reports the worktree of an isolated subagent and the
	// work it holds.
	AgentWorktree = "agent.worktree"
	// AgentFork starts a forked subagent of a session from a client
	// (Claude Code's spawnForkFromDirective: /btw's f).
	AgentFork = "agent.fork"
	// AgentDefinitionsList lists the agent definitions a session's task
	// tool can select.
	AgentDefinitionsList = "agent.definitions.list"
	// EventsSubscribeAll opens the global lifecycle feed.
	EventsSubscribeAll = "events.subscribe_all"
	// EventsUnsubscribeAll closes a global feed subscription.
	EventsUnsubscribeAll = "events.unsubscribe_all"
)

// Inter-session messaging methods (BE-E2). See docs/protocol/messaging.md.
const (
	// SessionSendMessage sends a message to a session.
	SessionSendMessage = "session.send_message"
	// SessionMessages lists a session's inbox or sent messages.
	SessionMessages = "session.messages"
	// SessionPeers lists the sessions a session can message.
	SessionPeers = "session.peers"
	// SessionCancelMessage withdraws a message that is still pending.
	SessionCancelMessage = "session.cancel_message"
)

// Remote agent methods (REMOTE-07..09). A daemon that runs an Agent call
// with isolation "remote" calls them on the remote daemon it is
// configured with. See docs/protocol/agents.md "Remote agents".
const (
	// AgentRemoteStart makes a remote agent's worktree from a pushed
	// branch and starts its session.
	AgentRemoteStart = "agent.remote_start"
	// AgentRemoteFinish commits what a remote agent left and pushes its
	// branch.
	AgentRemoteFinish = "agent.remote_finish"
)

// Agent teams (AGENT-16). See docs/protocol/agents.md "Agent teams".
const (
	// TeamGet returns the agent team of a session (lead or teammate).
	TeamGet = "team.get"
)
