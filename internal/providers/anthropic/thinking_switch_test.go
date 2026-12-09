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
	// The effort still goes with thinking off.
	if oc, _ := body["output_config"].(map[string]any); oc["effort"] != "high" {
		t.Fatalf("disabled: output_config %v", body["output_config"])
	}
	req := effortReq("", providers.ThinkingAdaptive)
	req.ThinkingAlways = true
	body = nil
	runStream(t, serveSSE(t, stopFixture("end_turn"), &body), req)
	if th, _ := body["thinking"].(map[string]any); th["type"] != "adaptive" {
		t.Fatalf("always: %v", body)
	}
	// No effort ("auto"): the model's default, as Claude Code sends it.
	if oc, _ := body["output_config"].(map[string]any); oc["effort"] != "high" {
		t.Fatalf("auto effort: %v", body)
	}
	display := func(r providers.Request) any {
		t.Helper()
		var body map[string]any
		runStream(t, serveSSE(t, stopFixture("end_turn"), &body), r)
		th, _ := body["thinking"].(map[string]any)
		return th["display"]
	}
	// Claude Code's display (ltl, CTo): headless "omitted"; interactive
	// "updates", or "summarized" with showThinkingSummaries; an explicit
	// --thinking-display summarized stays, an explicit omitted becomes
	// "updates".
	if d := display(req); d != "omitted" {
		t.Fatalf("headless: %v", d)
	}
	inter := req
	inter.Interactive = true
	if d := display(inter); d != "updates" {
		t.Fatalf("interactive: %v", d)
	}
	sum := inter
	sum.ThinkingSummaries = true
	if d := display(sum); d != "summarized" {
		t.Fatalf("showThinkingSummaries: %v", d)
	}
	flag := req
	flag.ThinkingDisplay = "summarized"
	if d := display(flag); d != "summarized" {
		t.Fatalf("--thinking-display summarized: %v", d)
	}
	flag.ThinkingDisplay = providers.ThinkingOmitted
	if d := display(flag); d != "updates" {
		t.Fatalf("--thinking-display omitted: %v", d)
	}
	body = nil
	runStream(t, serveSSE(t, stopFixture("end_turn"), &body), effortReq("", providers.ThinkingAdaptive))
	if _, has := body["thinking"]; has {
		t.Fatalf("without ThinkingAlways: %v", body["thinking"])
	}
}
