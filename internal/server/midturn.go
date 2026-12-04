package server

// FeatureQueueMidTurn advertises mid-turn delivery of queued prompts: a
// running turn takes the session's queued user prompts at its next
// tool-round boundary (turn.queued_delivered), and turn.submit accepts
// {delivery: "mid_turn" | "turn_end"}. See docs/protocol/turns.md
// "Mid-turn delivery".
const FeatureQueueMidTurn = "queue_mid_turn"

// FeatureNoticeMidTurn advertises that task notifications (process
// exits, monitor events, subagent completions) are taken by a running
// turn at its next tool round, queued ones start together as one turn,
// and their delivered items carry "source" (BG-29, docs/protocol/
// processes.md "Delivery to the agent").
const FeatureNoticeMidTurn = "notice_mid_turn"

func init() { RegisterFeatures(FeatureQueueMidTurn, FeatureNoticeMidTurn) }
