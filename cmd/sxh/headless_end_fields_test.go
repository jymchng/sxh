package main

import (
	"encoding/json"
	"testing"
)

// The results of the tools that start background work, as Claude Code
// 2.1.358 writes them in stream-json (parity runs oddend/mon, montimed,
// wf and wfphase).
func TestBackgroundToolResults(t *testing.T) {
	mon := "Monitor started (task mon_1a, expires in 5s unless the source ends first; you get one notice at expiry). You will be notified on each event."
	if got := asJSON(t, ccMonitorResult(mon, json.RawMessage(`{"timeout_ms":5000}`))); got != `{"persistent":false,"taskId":"mon_1a","timeoutMs":5000}` {
		t.Errorf("monitor: %s", got)
	}
	if got := ccMonitorResult("Monitor mon_1a already ended (exited): x", nil); got != nil {
		t.Errorf("a monitor that has ended: %v", got)
	}
	wf := "Workflow launched in background. Task ID: w12345678\nSummary: probe wf\nTranscript dir: /h/subagents/workflows/wf_ab-1\n" +
		"Script file: /h/workflows/scripts/my-flow-wf_ab-1.js\n(Edit this file with Write/Edit)\nRun ID: wf_ab-1\nTo resume after editing the script"
	want := `{"runId":"wf_ab-1","scriptPath":"/h/workflows/scripts/my-flow-wf_ab-1.js","status":"async_launched","summary":"probe wf","taskId":"w12345678",` +
		`"taskType":"local_workflow","transcriptDir":"/h/subagents/workflows/wf_ab-1","workflowName":"my-flow"}`
	if got := asJSON(t, ccWorkflowResult(wf)); got != want {
		t.Errorf("workflow: %s", got)
	}
	if got := asJSON(t, ccToolUseResult("Skill", json.RawMessage(`{"skill":"hello"}`), "Launching skill: hello")); got != `{"commandName":"hello","success":true}` {
		t.Errorf("skill: %s", got)
	}
	if got := ccWorkflowResult("Workflow script has a syntax error and was not launched:\nx"); got != nil {
		t.Errorf("a script that did not start: %v", got)
	}
}

// decision_reason_type "workingDir" (2.1.358, live, probe oddcount/main):
// a file outside the folder, not one in it that is refused in the same
// words.
func TestOutsideReason(t *testing.T) {
	const why = "Path is outside allowed working directories"
	read := "sxh requested permissions to read from /tmp/x.txt, but you haven't granted it yet."
	in := "sxh requested permissions to write to /w/.sxh/skills/a.md, but you haven't granted it yet."
	for _, c := range []struct{ message, reason, want string }{
		{read, read, why},
		{"sxh requested permissions to write to /w2/x, but you haven't granted it yet.", "sxh requested permissions to write to /w2/x, but you haven't granted it yet.", why},
		{in, in, ""},
		{read, "matched config rule \"Read\"", ""},
		{"sxh requested permissions to use WebFetch, but you haven't granted it yet.", "sxh requested permissions to use WebFetch, but you haven't granted it yet.", ""},
	} {
		if got := ccOutsideReason(c.message, c.reason, "/w"); got != c.want {
			t.Errorf("%s (%s): %q", c.message, c.reason, got)
		}
	}
}

// The mode is not what let these calls of an acceptEdits run through
// (2.1.358, live, parity run oddprog).
func TestAcceptEditsNamesTheRule(t *testing.T) {
	for data, want := range map[string]string{
		`{"allowed_by":"rule","allowed_rule":"Skill"}`: "rule",
		`{"allowed_by":"read_only"}`:                   "subcommandResults",
		`{}`:                                           "mode",
	} {
		for _, mode := range []string{"acceptEdits", "dontAsk"} {
			if got := ccAcceptDecision(mode, json.RawMessage(data))["reason_type"]; got != want {
				t.Errorf("%s %s: %v, want %s", mode, data, got, want)
			}
		}
	}
}

// A run that called no tool that counts has no toolStats, and the parts
// of its result begin with an empty note (2.1.358, live, probe
// oddcount/no and tc).
func TestAgentResultWithoutTools(t *testing.T) {
	res := map[string]any{"status": "completed", "toolStats": map[string]any{"readCount": 0}}
	ccAgentTotals(res, json.RawMessage(`{"total_duration_ms":5,"tool_stats":{"readCount":0,"otherToolCount":0}}`))
	if _, ok := res["toolStats"]; ok {
		t.Errorf("toolStats: %v", res)
	}
	ccAgentTotals(res, json.RawMessage(`{"total_duration_ms":5,"tool_stats":{"readCount":0,"otherToolCount":1}}`))
	if s, _ := res["toolStats"].(map[string]any); s["otherToolCount"] != int64(1) {
		t.Errorf("toolStats: %v", res)
	}
}
