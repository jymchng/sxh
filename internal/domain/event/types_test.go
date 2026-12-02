package event

import "testing"

func TestEphemeralClassification(t *testing.T) {
	for _, e := range []string{AgentThinking, MessageDelta, ToolOutput, ProcessOutput, AgentProgress, WorkerHeartbeat} {
		if !IsEphemeral(e) {
			t.Fatalf("%s must be ephemeral", e)
		}
		if IsDurable(e) {
			t.Fatalf("%s must not be durable", e)
		}
	}
	for _, e := range []string{SessionCreated, SessionUpdated, SessionPaused, SessionResumed,
		SessionCompleted, SessionArchived, SessionFailed,
		TurnStarted, TurnCompleted, TurnFailed, TurnCancelled, TurnInterrupted,
		MessageCreated, MessageUpdated,
		ToolExecutionStarted, ToolExecutionCompleted, ToolExecutionFailed,
		PermissionRequested, PermissionApproved, PermissionDenied, PermissionExpired,
		WorkerStarted, WorkerStopped, WorkerFailed, WorkerRecovered,
		AgentStarted, AgentCompleted, AgentFailed,
		CheckpointTaken, ArtifactStored} {
		if IsEphemeral(e) {
			t.Fatalf("%s must be durable", e)
		}
		if !IsDurable(e) {
			t.Fatalf("%s must be durable", e)
		}
	}
	if IsDurable("") || IsEphemeral("") {
		t.Fatal("empty type must classify as neither")
	}
}
