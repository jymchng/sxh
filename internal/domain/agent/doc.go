// Package agent holds shared agent-execution domain constants: the loop
// stage labels recorded in checkpoints and the streaming phase names used
// by ephemeral progress events. The agent loop itself lives in
// internal/runtime/agent; this package keeps those identifiers dependency
// free so storage and protocol code can reference them without pulling in
// the runtime.
//
// # Loop stages
//
// [LoopStage] values ([StageContext], [StageModel], [StageTools],
// [StageCheckpoint], [StageComplete]) label where the agent loop was when
// a checkpoint was written to the checkpoints table. They are plain
// strings, stored and compared verbatim; there is no transition table, and
// the order in which the loop visits them is decided by the loop, not by
// this package. At the time of writing the loop records [StageModel],
// [StageTools] and [StageComplete]; the other labels are reserved.
//
// # Phases
//
// The Phase* string constants ([PhaseThinking], [PhaseStreaming],
// [PhaseToolCall], [PhaseAwaitingOK], [PhaseFinalising]) name the phase
// carried by ephemeral agent progress events (see
// [github.com/sxh-io/sxh/internal/domain/event]). Ephemeral events are
// never persisted, so phases are not authoritative state.
//
// The package contains only constants and has no state, so it is trivially
// safe for concurrent use.
package agent
