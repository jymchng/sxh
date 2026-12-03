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
	// AgentBackground moves a running foreground child to the background.
	AgentBackground = "agent.background"
	// AgentForeground brings a running background child to the foreground.
	AgentForeground = "agent.foreground"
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
