package openai

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers"
)

// Live tests against a real OpenAI-compatible endpoint. Opt-in:
//
//	SXH_LIVE_OPENAI=1 go test -run TestLive ./internal/providers/openai/
//
// SXH_LIVE_BASE_URL (default http://localhost:4000/v1), SXH_LIVE_MODEL
// (default gpt-6-luna) and SXH_LIVE_API_KEY (default "dummy") select
// the endpoint.

func liveEnv(t *testing.T) (base, model, key string) {
	t.Helper()
	if os.Getenv("SXH_LIVE_OPENAI") != "1" {
		t.Skip("set SXH_LIVE_OPENAI=1 to run live provider tests")
	}
	get := func(k, def string) string {
		if v := os.Getenv(k); v != "" {
			return v
		}
		return def
	}
	return get("SXH_LIVE_BASE_URL", "http://localhost:4000/v1"), get("SXH_LIVE_MODEL", "gpt-6-luna"), get("SXH_LIVE_API_KEY", "dummy")
}

type liveResult struct {
	deltas, reasoning int
	starts            []providers.StreamEvent
	msg               *providers.Message
	usage             *providers.Usage
}

func liveRun(t *testing.T, a *Adapter, req providers.Request) (liveResult, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	st, err := a.CreateResponse(ctx, req)
	if err != nil {
		return liveResult{}, err
	}
	defer st.Close()
	var r liveResult
	for {
		ev, err := st.Next(ctx)
		if errors.Is(err, providers.ErrStreamClosed) {
			return r, nil
		}
		if err != nil {
			return r, err
		}
		switch ev.Kind {
		case providers.EventDelta:
			r.deltas++
		case providers.EventReasoningDelta:
			r.reasoning++
		case providers.EventToolUseStart:
			if r.msg != nil {
				t.Fatal("tool start after completion")
			}
			r.starts = append(r.starts, ev)
		case providers.EventMessageComplete:
			r.msg, r.usage = ev.Message, ev.Usage
		}
	}
}

func userMsg(text string) providers.Message {
	return providers.Message{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: text}}}
}

func TestLiveOpenAIStreamingToolCallsAndUsage(t *testing.T) {
	base, model, key := liveEnv(t)
	a := New(Options{BaseURL: base, Model: model, APIKey: key, Timeout: 3 * time.Minute})

	// 1. Plain streaming text with usage.
	r, err := liveRun(t, a, providers.Request{
		System:   "Answer in one short sentence.",
		Messages: []providers.Message{userMsg("Say hello and name one primary colour.")},
	})
	if err != nil {
		t.Fatalf("text call: %v", err)
	}
	if r.msg == nil || strings.TrimSpace(r.msg.Text()) == "" || r.deltas == 0 {
		t.Fatalf("text call: deltas=%d msg=%+v", r.deltas, r.msg)
	}
	if r.usage == nil || r.usage.InputTokens <= 0 || r.usage.OutputTokens <= 0 {
		t.Fatalf("text call usage = %+v", r.usage)
	}
	if r.msg.StopReason != providers.StopEndTurn {
		t.Fatalf("stop reason = %q", r.msg.StopReason)
	}
	t.Logf("text: %d deltas, %d reasoning deltas, usage %+v, stop %s: %q", r.deltas, r.reasoning, *r.usage, r.msg.StopReason, r.msg.Text())

	// 2. A tool call: start event before completion, parseable args.
	tool := providers.ToolDef{
		Name:        "get_weather",
		Description: "Returns the current weather for a city.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}`),
	}
	req := providers.Request{
		System:   "Use the get_weather tool to answer weather questions. Do not answer from memory.",
		Messages: []providers.Message{userMsg("What is the weather in Paris right now?")},
		Tools:    []providers.ToolDef{tool},
	}
	r, err = liveRun(t, a, req)
	if err != nil {
		t.Fatalf("tool call: %v", err)
	}
	uses := r.msg.ToolUses()
	if len(uses) == 0 || uses[0].Name != "get_weather" {
		t.Fatalf("expected a get_weather call, got %+v", r.msg)
	}
	var args struct {
		City string `json:"city"`
	}
	if err := json.Unmarshal(uses[0].Input, &args); err != nil || !strings.Contains(strings.ToLower(args.City), "paris") {
		t.Fatalf("tool args %s (%v)", uses[0].Input, err)
	}
	if len(r.starts) != len(uses) || r.starts[0].CallID != uses[0].CallID || r.starts[0].ToolName != "get_weather" {
		t.Fatalf("tool start events %+v for uses %+v", r.starts, uses)
	}
	if r.msg.StopReason != providers.StopToolUse || r.usage == nil || r.usage.InputTokens <= 0 {
		t.Fatalf("tool call stop=%q usage=%+v", r.msg.StopReason, r.usage)
	}
	t.Logf("tool: %s(%s), usage %+v", uses[0].Name, uses[0].Input, *r.usage)

	// 3. The tool result round trip ends with text.
	req.Messages = append(req.Messages,
		providers.Message{Role: providers.RoleAssistant, Blocks: r.msg.Blocks},
		providers.Message{Role: providers.RoleTool, Blocks: []providers.ContentBlock{
			providers.ToolResultBlock{CallID: uses[0].CallID, Content: `{"city":"Paris","condition":"sunny","temp_c":21}`},
		}},
	)
	r, err = liveRun(t, a, req)
	if err != nil {
		t.Fatalf("tool result call: %v", err)
	}
	if text := r.msg.Text(); !strings.Contains(text, "21") && !strings.Contains(strings.ToLower(text), "sunny") {
		t.Fatalf("final answer ignores the tool result: %q", text)
	}
	t.Logf("final: %q usage %+v", r.msg.Text(), *r.usage)
}

func TestLiveOpenAIEffortLevels(t *testing.T) {
	base, model, key := liveEnv(t)
	a := New(Options{BaseURL: base, Model: model, APIKey: key, Timeout: 3 * time.Minute})
	for _, effort := range providers.EffortLevels() {
		r, err := liveRun(t, a, providers.Request{
			Messages: []providers.Message{userMsg("What is 17 * 23? Reply with the number only.")},
			Effort:   effort,
		})
		if err != nil {
			t.Errorf("effort %s (reasoning_effort=%q): %v", effort, a.reasoningEffort(effort), err)
			continue
		}
		if !strings.Contains(r.msg.Text(), "391") {
			t.Errorf("effort %s: answer %q", effort, r.msg.Text())
		}
		t.Logf("effort %s -> reasoning_effort=%q: %d reasoning deltas, usage %+v", effort, a.reasoningEffort(effort), r.reasoning, *r.usage)
	}
}

func TestLiveModelDiscovery(t *testing.T) {
	base, model, key := liveEnv(t)
	d := &providers.Discoverer{URL: strings.TrimSuffix(base, "/") + "/models", Header: map[string][]string{"Authorization": {"Bearer " + key}}}
	ms, ok, err := d.Models(context.Background())
	if !ok {
		t.Fatalf("discovery failed: %v", err)
	}
	for _, m := range ms {
		if m.ID == model {
			if m.ContextWindow <= 0 || m.MaxOutput <= 0 {
				t.Fatalf("%s has no limits: %+v", model, m)
			}
			t.Logf("discovered %+v", m)
			return
		}
	}
	t.Fatalf("model %s not listed in %+v", model, ms)
}
