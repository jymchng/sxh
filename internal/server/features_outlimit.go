package server

// FeatureOutputLimitRecovery: every model call states the model's output
// limit and a response cut at it is continued as Claude Code 2.1.337 does
// (agent.progress phase "output_limit_recovery"; a spent recovery ends
// the turn with a system item {kind: "api_error", error:
// "max_output_tokens"}; docs/protocol/agents.md "Output limit").
const FeatureOutputLimitRecovery = "output_limit_recovery"

func init() { RegisterFeatures(FeatureOutputLimitRecovery) }
