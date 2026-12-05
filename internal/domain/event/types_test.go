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
		TurnStarted, TurnCompleted, TurnFailed, TurnCancelled, TurnInterrupted, TurnSuspended, TurnResumed,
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

func TestRegisterEphemeral(t *testing.T) {
	const custom = "test.phase0.custom_progress"
	if IsEphemeral(custom) || !IsDurable(custom) {
		t.Fatal("unregistered types default to durable")
	}
	RegisterEphemeral(custom, "")
	RegisterEphemeral(custom) // idempotent
	if !IsEphemeral(custom) || IsDurable(custom) {
		t.Fatal("registered type must be ephemeral")
	}
	found := false
	for _, n := range EphemeralTypes() {
		if n == custom {
			found = true
		}
		if n == "" {
			t.Fatal("empty names must not be registered")
		}
	}
	if !found {
		t.Fatal("EphemeralTypes must list registered names")
	}
	for _, e := range []string{TurnStatusChanged, TurnQueued, SessionConfigChanged, UsageRecorded, PermissionCancelled} {
		if !IsDurable(e) {
			t.Fatalf("%s must be durable", e)
		}
	}
}
