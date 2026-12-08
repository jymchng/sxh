package event

// Workflow events (docs/protocol/workflows.md).
const (
	WorkflowStarted  = "workflow.started"
	WorkflowProgress = "workflow.progress"
	WorkflowEnded    = "workflow.ended"
)

func init() { RegisterEphemeral(WorkflowProgress) }
