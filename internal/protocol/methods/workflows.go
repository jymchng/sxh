package methods

// Dynamic workflows (docs/protocol/workflows.md).
const (
	WorkflowList  = "workflow.list"
	WorkflowGet   = "workflow.get"
	WorkflowStop  = "workflow.stop"
	WorkflowNamed = "workflow.named"
	WorkflowSave  = "workflow.save"
	// Feature workflow_controls: the /workflows dialog's p, x and r.
	WorkflowPause      = "workflow.pause"
	WorkflowResume     = "workflow.resume"
	WorkflowAgentSkip  = "workflow.agent.skip"
	WorkflowAgentRetry = "workflow.agent.retry"
)
