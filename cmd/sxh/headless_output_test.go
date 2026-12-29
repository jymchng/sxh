package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/pkg/client"
)

// verboseJSON makes the next runHeadlessFormat runs `--verbose`.
var verboseJSON bool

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
			b, _ := json.Marshal(client.ModelList{Models: []client.Model{{Provider: "p", Model: "m1", ContextWindow: 200000}}})
			return json.Unmarshal(b, result)
		}
		return nil
	}
	var out, errw bytes.Buffer
	r := headlessRun{link: f, sid: "ses-1", out: &out, errw: &errw, format: format, cc: newCCOut("ses-1"), verbose: verboseJSON}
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

// HEAD-01: --output-format json prints one result object for this run
// (num_turns as Claude Code counts: 1 plus one per tool result):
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
		"session_id": "ses-1", "num_turns": 1.0, "duration_api_ms": 1200.0, "total_cost_usd": 0.003}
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
	// Claude Code's key names: modelUsage with camelCase members.
	mu := res["modelUsage"].(map[string]any)
	m1, m2 := mu["m1"].(map[string]any), mu["m2"].(map[string]any)
	if m1["inputTokens"] != 200.0 || m1["contextWindow"] != 200000.0 || m1["costBasis"] != "list" || m1["costUSD"] != 0.002 {
		t.Errorf("m1 = %v", m1)
	}
	if m2["outputTokens"] != 20.0 || m2["costUSD"] != 0.001 {
		t.Errorf("m2 = %v", m2)
	}
	if d, ok := res["permission_denials"].([]any); !ok || len(d) != 0 {
		t.Errorf("permission_denials = %v", res["permission_denials"])
	}
	if res["terminal_reason"] != "completed" || res["uuid"] == nil {
		t.Errorf("terminal_reason %v uuid %v", res["terminal_reason"], res["uuid"])
	}
}

// HEAD-01, HEAD-04: stream-json is NDJSON in Claude Code's shape: init,
// the assistant message, the result; --include-sxh-events adds the
// daemon's events.
func TestHeadlessStreamJSON(t *testing.T) {
	code, out := runHeadlessFormat(t, formatStreamJSON, func(f *daemonlink.FakeLink) {
		f.Emit(turnEvent(f, "turn.started", state.TurnRunning), assistant(f, "two files"))
		f.Emit(turnEvent(f, "turn.completed", state.TurnCompleted))
	})
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if code != exitOK || len(lines) != 3 {
		t.Fatalf("code %d out %q", code, out)
	}
	var types []string
	for _, l := range lines {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("not JSON: %q", l)
		}
		typ := m["type"].(string)
		if st, _ := m["subtype"].(string); st != "" {
			typ += "/" + st
		}
		types = append(types, typ)
	}
	got := strings.Join(types, " ")
	if got != "system/init assistant result/success" {
		t.Fatalf("lines: %s", got)
	}
	var a struct {
		Message struct {
			Role    string `json:"role"`
			Content []struct {
				Type, Text string
			} `json:"content"`
		} `json:"message"`
		Parent    any    `json:"parent_tool_use_id"`
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &a); err != nil || a.Message.Role != "assistant" || len(a.Message.Content) != 1 ||
		a.Message.Content[0].Type != "text" || a.Message.Content[0].Text != "two files" || a.Parent != nil || a.SessionID != "ses-1" {
		t.Fatalf("assistant line %s (%v)", lines[1], err)
	}
}

// A failed or approval-blocked run is an error result; pending
// approvals are listed.
func TestHeadlessJSONErrors(t *testing.T) {
	code, out := runHeadlessFormat(t, formatJSON, func(f *daemonlink.FakeLink) {
		f.Emit(turnEvent(f, "turn.started", state.TurnRunning),
			f.Event("permission.requested", map[string]any{"approval_id": "ap-1", "turn_id": "turn-1", "tool": "Bash", "state": "PENDING"}))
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
	if code != 1 || !strings.Contains(out, `"subtype":"error_during_execution"`) || !strings.Contains(out, `"errors":["provider unavailable"]`) || !strings.Contains(out, `"terminal_reason":"model_error"`) {
		t.Fatalf("failed: code %d out %s", code, out)
	}
	// A provider failure reads as Claude Code 2.1.339 writes it: subtype
	// success, is_error, terminal_reason api_error, the API error text
	// as the result, api_error and the HTTP status.
	code, out = runHeadlessFormat(t, formatJSON, func(f *daemonlink.FakeLink) {
		started := turnEvent(f, "turn.started", state.TurnRunning)
		failed := turnEvent(f, "turn.completed", state.TurnFailed)
		failed.Turn.Error = "anthropic: 529 overloaded (req_1)"
		failed.Turn.ErrorMessage = "API Error: Repeated 529 Overloaded errors"
		failed.Turn.Metadata = map[string]string{"error_api": "overloaded", "error_status": "529"}
		f.Emit(started, failed)
	})
	for _, want := range []string{`"subtype":"success"`, `"is_error":true`, `"terminal_reason":"api_error"`, `"api_error_status":529`,
		`"api_error":"overloaded"`, `"result":"API Error: Repeated 529 Overloaded errors"`, `"safety_stops":0`, `"result_index":0`, `"stop_reason":"stop_sequence"`} {
		if !strings.Contains(out, want) {
			t.Errorf("api error result lacks %s: %s", want, out)
		}
	}
	// Claude Code's json result has no written_at, no
	// model_usage_since_last_result, and no timing after an API error.
	for _, absent := range []string{`"written_at"`, `"model_usage_since_last_result"`, `"ttft_ms"`} {
		if strings.Contains(out, absent) {
			t.Errorf("api error result has %s: %s", absent, out)
		}
	}
	if code != 1 || strings.Contains(out, "req_1") {
		t.Errorf("api error: code %d out %s", code, out)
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
	var res ccResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
	// The fake provider reports no usage, so the counts stay zero here.
	if res.Result == nil || *res.Result != "hello from the daemon" || res.SessionID != info.ID || res.IsError || res.Type != "result" || res.ModelUsage == nil {
		t.Fatalf("result %+v", res)
	}
}

// A prompt to a conversation the model ended with EndConversation: the
// result Claude Code 2.1.358 writes (live, captures/cc-2.1.358/flags/
// end-conversation.txt): subtype success, is_error, terminal_reason and
// api_error conversation_ended, the notice as the result, exit code 1.
func TestHeadlessConversationEnded(t *testing.T) {
	const notice = "Claude ended this conversation. Start a new session (or /clear) to continue."
	code, out := runHeadlessFormat(t, formatJSON, func(f *daemonlink.FakeLink) {
		started := turnEvent(f, "turn.started", state.TurnRunning)
		failed := turnEvent(f, "turn.completed", state.TurnFailed)
		failed.Turn.Error = notice
		failed.Turn.ErrorMessage = notice
		failed.Turn.Metadata = map[string]string{"error_api": "conversation_ended", "error_class": "invalid_request"}
		f.Emit(started, failed)
	})
	for _, want := range []string{`"subtype":"success"`, `"is_error":true`, `"terminal_reason":"conversation_ended"`, `"api_error_status":null`,
		`"api_error":"conversation_ended"`, `"result":"` + notice + `"`, `"stop_reason":"stop_sequence"`} {
		if !strings.Contains(out, want) {
			t.Errorf("result lacks %s: %s", want, out)
		}
	}
	for _, absent := range []string{`"errors"`, `"ttft_ms"`, `"time_to_request_ms"`} {
		if strings.Contains(out, absent) {
			t.Errorf("result has %s: %s", absent, out)
		}
	}
	if code != 1 {
		t.Errorf("exit code %d, want 1", code)
	}
	// The stream's assistant message: error invalid_request, api_error
	// conversation_ended.
	m := headlessRun{sid: "ses-1"}.apiErrorMessage(&state.Turn{ID: "t1", Metadata: map[string]string{"error_api": "conversation_ended", "error_class": "invalid_request"}}, notice, nil, "")
	if m["error"] != "invalid_request" || m["api_error"] != "conversation_ended" || m["api_error_params"] != nil {
		t.Errorf("assistant message: error %v api_error %v params %v", m["error"], m["api_error"], m["api_error_params"])
	}
}

// A turn whose replies were empty prints a line end alone, as Claude
// Code 2.1.358 does (live: auto-empty-main after-tool, stdout "\n").
func TestHeadlessTextOfAnEmptyAnswer(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	// Empty, asked again for a visible answer, empty again.
	d.Fake().SetSteps(fake.TextStep{Chunks: []string{""}}, fake.TextStep{Chunks: []string{""}})
	ctx := context.Background()
	link, err := daemonlink.Dial(ctx, daemonlink.Options{Socket: d.Socket, ClientID: "headless-empty", Heartbeat: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = link.Close() })
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	info, err := link.CreateSession(ctx, "empty", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	r := headlessRun{link: link, sid: info.ID, out: &out, errw: &bytes.Buffer{}}
	if code := r.run(ctx, "say nothing", make(chan os.Signal)); code != exitOK {
		t.Fatalf("exit %d: %s", code, out.String())
	}
	if out.String() != "\n" {
		t.Fatalf("printed %q, want a line end", out.String())
	}
}

// OWN-122: a print run whose prompt sxh-daemon did not take because
// the connection was lost never exits 0, in any output format, and
// says so on stderr.
func TestLostConnectionAtSubmitNeverExitsZero(t *testing.T) {
	for _, format := range []string{"", formatJSON, formatStreamJSON} {
		f := daemonlink.NewFake()
		f.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-1", Name: "calc"}}
		f.SubmitFn = func(string, string, daemonlink.SubmitOptions) (state.Turn, error) {
			return state.Turn{}, daemonlink.ErrDisconnected
		}
		var out, errw bytes.Buffer
		r := headlessRun{link: f, sid: "ses-1", out: &out, errw: &errw, format: format, cc: newCCOut("ses-1")}
		done := make(chan int, 1)
		go func() { done <- r.run(context.Background(), "hi", make(chan os.Signal)) }()
		select {
		case code := <-done:
			if code == exitOK || !strings.Contains(errw.String(), "sxh: submit: sxh-daemon connection lost") {
				t.Errorf("format %q: status %d, stderr %q", format, code, errw.String())
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("format %q: the run did not end", format)
		}
	}
}

// OWN-122 (a-stream-result-oddcli2): modelUsage's canonicalModel is the
// model without its 1M tag and, for an id Claude Code knows, without its
// date (2.1.358, parity run oddcli2/model-retired).
func TestCanonicalUsageModel(t *testing.T) {
	for in, want := range map[string]string{
		"claude-3-5-haiku-20241022": "claude-3-5-haiku",
		"claude-opus-5-6":           "claude-opus-5-6",
		"claude-opus-4-6[1m]":       "claude-opus-4-6",
		"gpt-4":                     "gpt-4",
		"my-model-20250101":         "my-model-20250101",
	} {
		if got := canonicalUsageModel(in); got != want {
			t.Errorf("canonicalUsageModel(%q) = %q, want %q", in, got, want)
		}
	}
}

// OWN-122 (a-stream-result-oddhooks): the result of a turn a Stop hook
// (or a goal) continued counts the requests of every daemon turn of it,
// as Claude Code 2.1.358's one turn does (parity runs
// oddhooks/stop-block and stop-forever); another session's and another
// turn's requests are left out.
func TestTurnsUsageAddsUpAContinuedTurn(t *testing.T) {
	row := func(sid, turn string, in, out int64) client.TurnUsage {
		u := client.TurnUsage{SessionID: sid, TurnID: turn}
		u.Input, u.Output, u.Requests = in, out, 1
		return u
	}
	by := []client.TurnUsage{row("s", "t0", 7, 7), row("s", "t1", 500, 50), row("s", "t2", 100, 10), row("child", "t2", 9, 9)}
	n, u := turnsUsage(by, "s", []string{"t1", "t2"})
	if n != 2 || u.InputTokens != 600 || u.OutputTokens != 60 {
		t.Fatalf("continued turn: %d requests, %d/%d tokens, want 2 and 600/60", n, u.InputTokens, u.OutputTokens)
	}
	if n, u := turnsUsage(by, "s", []string{"t2"}); n != 1 || u.InputTokens != 100 {
		t.Fatalf("a turn alone: %d %d", n, u.InputTokens)
	}
}

// OWN-122 (a-stream-result-oddhooks): the result of a run that ends on
// a call a PreToolUse hook deferred has no timing fields (Claude Code
// 2.1.358, parity run oddhooks/pre-defer); a plain success has them.
func TestDeferredResultHasNoTiming(t *testing.T) {
	for _, deferred := range []bool{false, true} {
		r := headlessRun{link: daemonlink.NewFake(), out: io.Discard, errw: io.Discard, sid: "s", format: formatStreamJSON, cc: newCCOut("s")}
		r.cc.newTurn(nil)
		r.cc.firstRequest, r.cc.firstContent = r.cc.turnStart.Add(time.Millisecond), r.cc.turnStart.Add(2*time.Millisecond)
		if deferred {
			r.cc.hookDeferred = map[string]any{"id": "c1", "name": "Bash", "input": map[string]any{}}
		}
		res := r.result(context.Background(), state.New(), "t1", "success", time.Now(), nil)
		timed := res.TTFTMS != nil || res.TTFTStreamMS != nil || res.TimeToRequestMS != nil || res.FirstContentFrameMS != nil
		if timed == deferred {
			t.Errorf("deferred %v: timing fields present = %v (%+v)", deferred, timed, res)
		}
		if deferred && (res.Terminal != "tool_deferred" || res.Deferred == nil) {
			t.Errorf("deferred result: %+v", res)
		}
	}
}

// OWN-122: `-p --init` against sxh-daemon. Claude Code 2.1.358 writes a
// Setup hook's hook_started and hook_response before the init and
// nothing of the hook on stderr, whether it says something or fails
// (live, parity runs oddhooks/setup-sys and setup-fail).
func TestHeadlessSetupHookLinesBeforeInit(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Hooks.Setup = config.HookList{{Command: `echo '{"systemMessage": "setup sys"}'; echo oops >&2`}}
	}})
	d.Fake().SetSteps(fake.TextStep{Chunks: []string{"done"}})
	ctx := context.Background()
	link, err := daemonlink.Dial(ctx, daemonlink.Options{Socket: d.Socket, ClientID: "headless-setup", Heartbeat: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = link.Close() })
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	info, err := link.CreateSession(ctx, "setup", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	caps, err := link.Capabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	o := &options{print: true}
	o.init = true
	var errw bytes.Buffer
	if code := runSetupHooks(ctx, link, caps, info.ID, o, &errw); code != 0 {
		t.Fatalf("Setup hooks: exit %d: %s", code, errw.String())
	}
	if errw.Len() != 0 {
		t.Errorf("stderr of a print run's Setup hook: %q, want nothing", errw.String())
	}
	if o.setupFrom == nil {
		t.Fatal("no Setup hook ran: the run has no events to read their lines from")
	}
	var out bytes.Buffer
	r := headlessRun{link: link, caps: caps, sid: info.ID, out: &out, errw: &errw, format: formatStreamJSON, verbose: true, cc: newCCOut(info.ID), setupFrom: o.setupFrom, setupTrigger: o.setupTrigger}
	if code := r.run(ctx, "go", make(chan os.Signal)); code != exitOK {
		t.Fatalf("exit %d: %s", code, out.String())
	}
	var seq []string
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("%v: %s", err, l)
		}
		st, _ := m["subtype"].(string)
		seq = append(seq, m["type"].(string)+"/"+st)
		if st == "hook_started" && m["hook_name"] != "Setup:init" {
			t.Errorf("hook_started: %v", m)
		}
		if st == "informational" {
			t.Errorf("what a Setup hook says is not written: %v", m)
		}
	}
	if got := strings.Join(seq, " "); !strings.HasPrefix(got, "system/hook_started system/hook_response system/init ") || strings.Count(got, "hook_started") != 1 {
		t.Errorf("lines: %s", got)
	}
	if *o.setupFrom != -1 {
		t.Error("the Setup hooks' lines are written once: a later turn of the run does not read them again")
	}
}

// OWN-122: a Setup hook that ends with exit code 2 does not stop a
// print run. Claude Code 2.1.358 `-p --init` answers the prompt (exit
// code 0, nothing on stderr); the hook's hook_response has exit_code 2
// and outcome "error" (live, parity run oddhooks/setup-block). Without
// -p sxh still refuses to start.
func TestPrintSetupHookExit2DoesNotStopTheRun(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Hooks.Setup = config.HookList{{Command: `echo stop >&2; exit 2`}}
	}})
	ctx := context.Background()
	link, err := daemonlink.Dial(ctx, daemonlink.Options{Socket: d.Socket, ClientID: "headless-setup2", Heartbeat: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = link.Close() })
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	info, err := link.CreateSession(ctx, "setup2", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	caps, err := link.Capabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var errw bytes.Buffer
	o := &options{print: true, init: true}
	if code := runSetupHooks(ctx, link, caps, info.ID, o, &errw); code != 0 || errw.Len() != 0 {
		t.Errorf("print run: exit %d, stderr %q; want 0 and nothing", code, errw.String())
	}
	if o.setupFrom == nil || o.setupTrigger != "init" {
		t.Errorf("the hook's lines are not kept for the stream: %v %q", o.setupFrom, o.setupTrigger)
	}
	errw.Reset()
	if code := runSetupHooks(ctx, link, caps, info.ID, &options{init: true}, &errw); code != exitError || !strings.Contains(errw.String(), "Setup hook blocked:") {
		t.Errorf("without -p: exit %d, stderr %q; want the refusal", code, errw.String())
	}
}
