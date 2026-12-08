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
	// PhaseOutputLimit: a response stopped at the output limit is being
	// continued ({attempt, limit}).
	PhaseOutputLimit = "output_limit_recovery"
)
