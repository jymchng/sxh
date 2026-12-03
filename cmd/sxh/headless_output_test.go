package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/pkg/client"
)

func runHeadlessFormat(t *testing.T, format string, script func(f *daemonlink.FakeLink)) (int, string) {
	t.Helper()
	f := daemonlink.NewFake()
	f.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-1", Name: "calc"}}
	usageCalls := 0
	cost := func(v int64) *int64 { return &v }
	f.CallFn = func(method string, params, result any) error {
		switch method {
		case "session.usage":
			usageCalls++
			u := client.SessionUsage{SessionID: "ses-1"}
			if usageCalls == 1 { // before the run: an earlier turn
				u.Totals = client.UsageTotals{Input: 100, Output: 10, Requests: 1, APIMS: 500, CostMicroUSD: cost(1000), Priced: true}
				u.ByModel = []client.ModelUsage{{Provider: "p", Model: "m1", UsageTotals: u.Totals}}
			} else {
				u.Totals = client.UsageTotals{Input: 400, Output: 60, CacheRead: 30, CacheWrite: 5, Requests: 3, APIMS: 1700, CostMicroUSD: cost(4000), Priced: true}
				u.ByModel = []client.ModelUsage{
					{Provider: "p", Model: "m1", UsageTotals: client.UsageTotals{Input: 300, Output: 40, CacheRead: 30, CacheWrite: 5, Requests: 2, APIMS: 1200, CostMicroUSD: cost(3000), Priced: true}},
					{Provider: "p", Model: "m2", UsageTotals: client.UsageTotals{Input: 100, Output: 20, Requests: 1, APIMS: 500, CostMicroUSD: cost(1000), Priced: true}},
				}
				u.ByTurn = []client.TurnUsage{
					{TurnID: "turn-0", SessionID: "ses-1", UsageTotals: client.UsageTotals{Input: 100, Output: 10, Requests: 1}},
					{TurnID: "turn-1", SessionID: "ses-1", UsageTotals: client.UsageTotals{Input: 250, Output: 40, CacheRead: 30, CacheWrite: 5, Requests: 2}},
					{TurnID: "turn-c", SessionID: "ses-child", UsageTotals: client.UsageTotals{Input: 50, Output: 10, Requests: 1}},
				}
			}
			b, _ := json.Marshal(u)
			return json.Unmarshal(b, result)
		case "model.list":
			b, _ := json.Marshal(client.ModelList{Models: []client.Model{{Provider: "p", Model: "m1", ContextWindow: 200000, MaxOutput: 64000}}})
			return json.Unmarshal(b, result)
		}
		return nil
	}
	var out, errw bytes.Buffer
	r := headlessRun{link: f, sid: "ses-1", out: &out, errw: &errw, format: format}
	done := make(chan int, 1)
	go func() { done <- r.run(context.Background(), "list files", make(chan os.Signal)) }()
	for len(f.CallsTo("turn.submit")) == 0 || !f.Streaming() {
		time.Sleep(time.Millisecond)
	}
	script(f)
	select {
	case code := <-done:
		return code, out.String()
	case <-time.After(5 * time.Second):
		t.Fatal("headless run did not finish")
		return 0, ""
	}
}

// HEAD-01: --output-format json prints one result object for this run:
// the answer, ids, turn count, durations, cost and usage as the
// difference across the run, per-model usage with context window and
// cost basis.
func TestHeadlessJSONResult(t *testing.T) {
	code, out := runHeadlessFormat(t, formatJSON, func(f *daemonlink.FakeLink) {
		f.Emit(turnEvent(f, "turn.started", state.TurnRunning), assistant(f, "two files"))
		f.Emit(turnEvent(f, "turn.completed", state.TurnCompleted))
	})
	if code != exitOK || strings.Count(out, "\n") != 1 {
		t.Fatalf("code %d out %q", code, out)
	}
	var res map[string]any
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": "two files",
		"session_id": "ses-1", "num_turns": 2.0, "duration_api_ms": 1200.0, "total_cost_usd": 0.003}
	for k, v := range want {
		if res[k] != v {
			t.Errorf("%s = %v, want %v", k, res[k], v)
		}
	}
	if _, ok := res["duration_ms"].(float64); !ok {
		t.Errorf("no duration_ms: %v", res)
	}
	u := res["usage"].(map[string]any)
	if u["input_tokens"] != 250.0 || u["output_tokens"] != 40.0 || u["cache_read_input_tokens"] != 30.0 || u["cache_creation_input_tokens"] != 5.0 {
		t.Errorf("usage = %v", u)
	}
	// Claude Code's key names: modelUsage with camelCase entries.
	if _, ok := res["model_usage"]; ok {
		t.Errorf("snake_case model_usage present: %v", res)
	}
	mu := res["modelUsage"].(map[string]any)
	m1, m2 := mu["m1"].(map[string]any), mu["m2"].(map[string]any)
	if m1["inputTokens"] != 200.0 || m1["outputTokens"] != 30.0 || m1["cacheReadInputTokens"] != 30.0 || m1["cacheCreationInputTokens"] != 5.0 ||
		m1["contextWindow"] != 200000.0 || m1["maxOutputTokens"] != 64000.0 || m1["webSearchRequests"] != 0.0 || m1["costUSD"] != 0.002 || m1["costBasis"] != "priced" {
		t.Errorf("m1 = %v", m1)
	}
	if m2["requests"] != 1.0 || m2["costUSD"] != 0.001 {
		t.Errorf("m2 = %v", m2)
	}
	if d, ok := res["permission_denials"].([]any); !ok || len(d) != 0 {
		t.Errorf("permission_denials = %v", res["permission_denials"])
	}
	if _, ok := res["stop_reason"]; !ok {
		t.Errorf("no stop_reason key: %v", res)
	}
	if u, _ := res["uuid"].(string); len(u) != 36 {
		t.Errorf("uuid = %q", u)
	}
	if _, ok := res["errors"]; ok {
		t.Errorf("errors on a success: %v", res)
	}
}

// HEAD-01: stream-json is NDJSON: init, one line per event, the result.
func TestHeadlessStreamJSON(t *testing.T) {
	code, out := runHeadlessFormat(t, formatStreamJSON, func(f *daemonlink.FakeLink) {
		f.Emit(turnEvent(f, "turn.started", state.TurnRunning), assistant(f, "two files"))
		f.Emit(turnEvent(f, "turn.completed", state.TurnCompleted))
	})
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if code != exitOK || len(lines) < 5 {
		t.Fatalf("code %d out %q", code, out)
	}
	var types []string
	for _, l := range lines {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("not JSON: %q", l)
		}
		typ := m["type"].(string)
		if typ == "event" {
			typ += ":" + m["event"].(map[string]any)["type"].(string)
		}
		types = append(types, typ)
	}
	got := strings.Join(types, " ")
	if got != "system event:turn.started event:message.created event:turn.completed result" {
		t.Fatalf("lines: %s", got)
	}
}

// A failed or approval-blocked run is an error result; pending
// approvals are listed.
func TestHeadlessJSONErrors(t *testing.T) {
	code, out := runHeadlessFormat(t, formatJSON, func(f *daemonlink.FakeLink) {
		f.Emit(turnEvent(f, "turn.started", state.TurnRunning),
			f.Event("permission.requested", map[string]any{"approval_id": "ap-1", "turn_id": "turn-1", "tool": "execute_shell", "state": "PENDING"}))
	})
	if code != exitNeedsApprov || !strings.Contains(out, `"subtype":"error_approval_needed"`) || !strings.Contains(out, `"is_error":true`) || !strings.Contains(out, `"approval_id":"ap-1"`) {
		t.Fatalf("approval: code %d out %s", code, out)
	}
	code, out = runHeadlessFormat(t, formatJSON, func(f *daemonlink.FakeLink) {
		started := turnEvent(f, "turn.started", state.TurnRunning)
		failed := turnEvent(f, "turn.completed", state.TurnFailed)
		failed.Turn.Error = "provider unavailable"
		f.Emit(started, failed)
	})
	if code != exitTurnFailed || !strings.Contains(out, `"subtype":"error_during_execution"`) || !strings.Contains(out, `"errors":["provider unavailable"]`) || strings.Contains(out, `"result":`) {
		t.Fatalf("failed: code %d out %s", code, out)
	}
}

// HEAD-01 against sxh-daemon: the json result carries the real reply
// and session id (session.usage and model.list answer for real).
func TestHeadlessJSONAgainstDaemon(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	d.Fake().SetSteps(fake.TextStep{Chunks: []string{"hello from ", "the daemon"}})
	ctx := context.Background()
	link, err := daemonlink.Dial(ctx, daemonlink.Options{Socket: d.Socket, ClientID: "headless-json", Heartbeat: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = link.Close() })
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	info, err := link.CreateSession(ctx, "json", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	r := headlessRun{link: link, sid: info.ID, out: &out, errw: &bytes.Buffer{}, format: formatJSON}
	if code := r.run(ctx, "say hello", make(chan os.Signal)); code != exitOK {
		t.Fatalf("exit %d: %s", code, out.String())
	}
	var res headlessResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
	// The fake provider reports no usage, so the counts stay zero here.
	if res.Result == nil || *res.Result != "hello from the daemon" || res.SessionID != info.ID || res.IsError || res.Type != "result" || res.ModelUsage == nil {
		t.Fatalf("result %+v", res)
	}
}

// permission_denials lists the turn's calls whose approval was denied
// (tool_name, tool_use_id, tool_input), as in Claude Code.
func TestHeadlessJSONPermissionDenials(t *testing.T) {
	_, out := runHeadlessFormat(t, formatJSON, func(f *daemonlink.FakeLink) {
		started := turnEvent(f, "turn.started", state.TurnRunning) // events are created in sequence order
		call := f.Event("message.created", map[string]any{"item_id": "it-c", "turn_id": "turn-1", "type": state.ItemToolCall})
		call.Item = &state.Item{ID: "it-c", SessionID: "ses-1", TurnID: "turn-1", Type: state.ItemToolCall, Seq: call.Sequence,
			Content: json.RawMessage(`{"call_id":"c1","name":"execute_shell","arguments":{"command":"rm -rf build"}}`)}
		req := f.Event("permission.requested", map[string]any{"approval_id": "ap-1", "turn_id": "turn-1", "call_id": "c1", "tool": "execute_shell", "state": "PENDING"})
		f.Emit(started, call)
		// Requested and denied in one batch: the run never sees it pending.
		f.Emit(req, f.Event("permission.denied", map[string]any{"approval_id": "ap-1", "turn_id": "turn-1", "call_id": "c1", "tool": "execute_shell", "resolved_by": "web"}),
			assistant(f, "not run"))
		f.Emit(turnEvent(f, "turn.completed", state.TurnCompleted))
	})
	var res struct {
		PermissionDenials []struct {
			ToolName  string         `json:"tool_name"`
			ToolUseID string         `json:"tool_use_id"`
			ToolInput map[string]any `json:"tool_input"`
		} `json:"permission_denials"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if len(res.PermissionDenials) != 1 || res.PermissionDenials[0].ToolName != "execute_shell" || res.PermissionDenials[0].ToolUseID != "c1" ||
		res.PermissionDenials[0].ToolInput["command"] != "rm -rf build" {
		t.Fatalf("permission_denials %+v\n%s", res.PermissionDenials, out)
	}
}
