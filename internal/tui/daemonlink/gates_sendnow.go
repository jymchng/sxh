package daemonlink

// GateSendNow is turn.send_now (feature turn_send_now): Ctrl+X Ctrl+S
// sends the queued prompts to the running turn now, moving running shells
// and foreground subagents to the background (Claude Code's
// sendQueuedNow), else interrupting the turn.
const GateSendNow Gate = "turn_send_now"

func init() { RegisterGate(GateSendNow, []string{"turn.send_now"}) }
