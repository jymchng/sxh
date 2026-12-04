package server

// FeatureQueueBatchStart advertises that queued user prompts still
// waiting when a turn starts join it as one turn ("delivered":
// "turn_start"). See docs/protocol/turns.md "Mid-turn delivery".
const FeatureQueueBatchStart = "queue_batch_start"

// FeatureGoalMidTurn advertises that a goal set while a turn runs has its
// first prompt taken by the running turn at its next tool round, and is
// checked when that turn stops.
const FeatureGoalMidTurn = "goal_mid_turn"

// FeatureSendNowCut advertises metadata.interrupted_by = "send_now" on a
// turn turn.send_now interrupted (and interrupted_by in turn.cancelled).
const FeatureSendNowCut = "send_now_cut"

func init() { RegisterFeatures(FeatureQueueBatchStart, FeatureGoalMidTurn, FeatureSendNowCut) }
