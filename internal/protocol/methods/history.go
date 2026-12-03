package methods

// Turn control and streaming methods (BE-B, docs/protocol/turns.md).
const (
	TurnSteer      = "turn.steer"
	TurnSendNow    = "turn.send_now"
	ToolOutputTail = "tool.output_tail"
	ArtifactGet    = "artifact.get"
)

// History methods (BE-B, docs/protocol/history.md).
const (
	SessionCompact         = "session.compact"
	SessionContext         = "session.context"
	SessionFork            = "session.fork"
	SessionRewind          = "session.rewind"
	SessionUnrewind        = "session.unrewind"
	SessionCheckpoints     = "session.checkpoints"
	SessionChanges         = "session.changes"
	SessionExport          = "session.export"
	SessionSideQuery       = "session.side_query"
	SessionSideQueryCancel = "session.side_query.cancel"
	SessionSnapshot        = "session.snapshot"
)
