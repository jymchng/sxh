package daemonlink

// GateSendNow is turn.send_now (feature turn_send_now): Ctrl+X Ctrl+S
// sends the queued prompts to the running turn now, moving running shells
// and foreground subagents to the background (Claude Code's
// sendQueuedNow), else interrupting the turn.
const GateSendNow Gate = "turn_send_now"

func init() { RegisterGate(GateSendNow, []string{"turn.send_now"}) }

// GateSendNowHeld is turn.send_now {held: true} and the mid-turn delivery
// of command turns submitted with delivery "mid_turn" (feature
// send_now_held): Ctrl+X Ctrl+S with slash commands, as Claude Code
// 2.1.341 (the turn is pushed to its end for a queued command; a custom
// command or skill is delivered into the running turn).
const GateSendNowHeld Gate = "send_now_held"
