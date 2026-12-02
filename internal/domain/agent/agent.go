// Package agent holds shared agent-execution domain constants: the loop
// stage labels recorded in checkpoints and the streaming phase names used
// by ephemeral progress events. The agent loop itself lives in
// internal/runtime/agent; this package keeps those identifiers dependency
// free so storage and protocol code can reference them without pulling in
// the runtime.
package agent

// LoopStage labels the agent loop stage captured by a checkpoint.
type LoopStage string

const (
	StageContext    LoopStage = "context"    // conversation context assembled
	StageModel      LoopStage = "model"      // awaiting or consuming a model stream
	StageTools      LoopStage = "tools"      // tool calls resolved, results appended
	StageCheckpoint LoopStage = "checkpoint" // checkpoint persisted
	StageComplete   LoopStage = "complete"   // final answer produced
)

func (s LoopStage) String() string { return string(s) }

// Phase labels for ephemeral agent progress events.
const (
	PhaseThinking   = "thinking"
	PhaseStreaming  = "streaming"
	PhaseToolCall   = "tool_call"
	PhaseAwaitingOK = "awaiting_approval"
	PhaseFinalising = "finalising"
)
