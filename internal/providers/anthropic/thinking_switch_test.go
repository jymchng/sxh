package anthropic

import (
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// alwaysThinkingEnabled (CONF-71): off sends no thinking even with an
// effort; on (ThinkingAlways) thinks adaptively without one.
func TestAnthropicThinkingSwitch(t *testing.T) {
	var body map[string]any
	runStream(t, serveSSE(t, stopFixture("end_turn"), &body), effortReq("high", providers.ThinkingDisabled))
	if _, has := body["thinking"]; has {
		t.Fatalf("disabled: %v", body["thinking"])
	}
	req := effortReq("", providers.ThinkingAdaptive)
	req.ThinkingAlways = true
	body = nil
	runStream(t, serveSSE(t, stopFixture("end_turn"), &body), req)
	if th, _ := body["thinking"].(map[string]any); th["type"] != "adaptive" {
		t.Fatalf("always: %v", body)
	}
	if _, has := body["output_config"]; has {
		t.Fatalf("no effort, no output_config: %v", body)
	}
	if th, _ := body["thinking"].(map[string]any); th["display"] != "summarized" {
		t.Fatalf("display: %v", th)
	}
	// showThinkingSummaries false (CONF-179): display "omitted".
	req.ThinkingDisplay = providers.ThinkingOmitted
	body = nil
	runStream(t, serveSSE(t, stopFixture("end_turn"), &body), req)
	if th, _ := body["thinking"].(map[string]any); th["display"] != "omitted" {
		t.Fatalf("omitted: %v", th)
	}
	body = nil
	runStream(t, serveSSE(t, stopFixture("end_turn"), &body), effortReq("", providers.ThinkingAdaptive))
	if _, has := body["thinking"]; has {
		t.Fatalf("without ThinkingAlways: %v", body["thinking"])
	}
}
