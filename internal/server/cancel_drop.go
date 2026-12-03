package server

// FeatureCancelDropsPrompt advertises that a user turn cancelled before
// it produced anything is dropped from the conversation: the daemon
// hides its prompt with a durable session.rewound {reason:
// "cancelled_before_output"} right after turn.cancelled. See
// docs/protocol/turns.md "Cancel before output".
const FeatureCancelDropsPrompt = "cancel_drops_prompt"

func init() { RegisterFeatures(FeatureCancelDropsPrompt) }
