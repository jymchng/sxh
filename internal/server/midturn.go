package server

// FeatureQueueMidTurn advertises mid-turn delivery of queued prompts: a
// running turn takes the session's queued user prompts at its next
// tool-round boundary (turn.queued_delivered), and turn.submit accepts
// {delivery: "mid_turn" | "turn_end"}. See docs/protocol/turns.md
// "Mid-turn delivery".
const FeatureQueueMidTurn = "queue_mid_turn"

func init() { RegisterFeatures(FeatureQueueMidTurn) }
