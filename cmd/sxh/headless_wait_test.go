package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// HEAD-20: -p waits for the session's background agent, as Claude Code
// 2.1.339 does: the first result after the launch turn, then the
// notification turn with its own init and result (text: both texts,
// a blank line apart; json: the last result only).
func TestHeadlessWaitsForBackground(t *testing.T) {
	old := bgWaitGrace
	bgWaitGrace = 50 * time.Millisecond
	defer func() { bgWaitGrace = old }()
	turnOf := func(f *daemonlink.FakeLink, id, typ, status string) state.Event {
		e := f.Event(typ, map[string]any{"turn_id": id, "status": status})
		e.Turn = &state.Turn{ID: id, SessionID: "ses-1", Status: status}
		return e
	}
	text := func(f *daemonlink.FakeLink, turn, item, s string) state.Event {
		e := f.Event("message.created", map[string]any{"item_id": item, "turn_id": turn, "type": state.ItemAssistant})
		e.Item = &state.Item{ID: item, SessionID: "ses-1", TurnID: turn, Type: state.ItemAssistant, Content: []byte(`{"text":"` + s + `"}`), Seq: e.Sequence}
		return e
	}
	for _, format := range []string{"", formatJSON, formatStreamJSON} {
		f := daemonlink.NewFake()
		f.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}}
		var out, errw bytes.Buffer
		r := headlessRun{link: f, sid: "ses-1", out: &out, errw: &errw, format: format, cc: newCCOut("ses-1"), waitBackground: true}
		done := make(chan int, 1)
		go func() { done <- r.run(context.Background(), "start it", make(chan os.Signal)) }()
		for len(f.CallsTo("turn.submit")) == 0 || !f.Streaming() {
			time.Sleep(time.Millisecond)
		}
		f.Emit(turnOf(f, "turn-1", "turn.started", state.TurnRunning),
			f.Event("subagent.started", map[string]any{"child_session_id": "ses-c", "call_id": "c1", "turn_id": "turn-1", "description": "Look", "subagent_type": "general-purpose", "background": true}),
			text(f, "turn-1", "it-1", "Started."), turnOf(f, "turn-1", "turn.completed", state.TurnCompleted))
		time.Sleep(4 * bgWaitGrace) // the agent runs: the run waits
		select {
		case <-done:
			t.Fatalf("%q: the run ended while the agent ran: %s", format, out.String())
		default:
		}
		f.Emit(f.Event("subagent.completed", map[string]any{"child_session_id": "ses-c", "call_id": "c1", "status": "completed"}),
			turnOf(f, "turn-2", "turn.started", state.TurnRunning), text(f, "turn-2", "it-2", "Done."),
			turnOf(f, "turn-2", "turn.completed", state.TurnCompleted))
		var code int
		select {
		case code = <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("%q: the run did not end", format)
		}
		if code != exitOK {
			t.Errorf("%q: code %d", format, code)
		}
		switch format {
		case "":
			if out.String() != "Started.\n\nDone.\n" {
				t.Errorf("text: %q", out.String())
			}
		case formatJSON:
			var res map[string]any
			if err := json.Unmarshal(out.Bytes(), &res); err != nil || res["result"] != "Done." || res["result_index"] != 1.0 {
				t.Errorf("json: %v %s", err, out.String())
			}
		default:
			got := kinds(ndjson(t, out.String()))
			// Claude Code 2.1.351 holds the first turn's result while the
			// agent runs: both results come at the end (captures
			// cc-2.1.351/classa/held-result.jsonl).
			if strings.Count(got, "system/init") != 2 || strings.Count(got, "result/success") != 2 || !strings.HasSuffix(got, "assistant result/success result/success") {
				t.Errorf("stream-json: %s", got)
			}
		}
		if strings.Contains(errw.String(), "keeps running") {
			t.Errorf("%q: stderr %q", format, errw.String())
		}
	}
}

// HEAD-06: the wait ends after CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS
// without activity; what still runs is named on stderr.
func TestHeadlessBackgroundWaitCeiling(t *testing.T) {
	t.Setenv("CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS", "150")
	f := daemonlink.NewFake()
	f.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}}
	var out, errw bytes.Buffer
	r := headlessRun{link: f, sid: "ses-1", out: &out, errw: &errw, waitBackground: true}
	done := make(chan int, 1)
	go func() { done <- r.run(context.Background(), "start it", make(chan os.Signal)) }()
	for len(f.CallsTo("turn.submit")) == 0 || !f.Streaming() {
		time.Sleep(time.Millisecond)
	}
	started := f.Event("turn.started", map[string]any{"turn_id": "turn-1"})
	started.Turn = &state.Turn{ID: "turn-1", SessionID: "ses-1", Status: state.TurnRunning}
	completed := f.Event("turn.completed", map[string]any{"turn_id": "turn-1"})
	completed.Turn = &state.Turn{ID: "turn-1", SessionID: "ses-1", Status: state.TurnCompleted}
	f.Emit(started, f.Event("subagent.started", map[string]any{"child_session_id": "ses-c", "call_id": "c1", "turn_id": "turn-1", "description": "Look", "background": true}), completed)
	select {
	case code := <-done:
		if code != exitOK || !strings.Contains(errw.String(), "keeps running in sxh-daemon") {
			t.Errorf("code %d stderr %q", code, errw.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the wait did not end at the ceiling")
	}
}

// HEAD-06 (knowledge 15:85): Claude Code's wait line names the work and
// is written again only when new work appears; its condition is stderr a
// terminal and not json/stream-json output with stdout a terminal.
func TestBackgroundWaitLine(t *testing.T) {
	for _, c := range []struct {
		format         string
		stderr, stdout bool
		want           bool
	}{
		{"", true, true, true}, {"", true, false, true}, {"", false, false, false},
		{formatJSON, true, true, false}, {formatJSON, true, false, true},
		{formatStreamJSON, true, true, false}, {formatStreamJSON, true, false, true}, {formatStreamJSON, false, false, false},
	} {
		if got := waitNoticeOnStderr(c.format, c.stderr, c.stdout); got != c.want {
			t.Errorf("waitNoticeOnStderr(%q, %v, %v) = %v", c.format, c.stderr, c.stdout, got)
		}
	}
	long := strings.Repeat("x", 70)
	got := bgWaitLine([]bgItem{{"p1", "shell", "npm  run\ndev"}, {"a1", "subagent", long}, {"m1", "monitor", ""}}, true)
	want := `Waiting for background work to finish (shell "npm run dev", subagent "` + strings.Repeat("x", 59) + `…", monitor, scheduled wakeup). Press Ctrl+C to exit now.`
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if got := bgWaitLine(nil, false); got != "Waiting for background work to finish. Press Ctrl+C to exit now." {
		t.Errorf("no work: %q", got)
	}

	old := bgWaitNoticeAfter
	bgWaitNoticeAfter = 0
	defer func() { bgWaitNoticeAfter = old }()
	f := daemonlink.NewFake()
	s := state.New()
	s.Apply(f.Event("process.started", map[string]any{"process_id": "prc_1", "command": "sleep 900", "started_by": "agent"}))
	var errw bytes.Buffer
	w := bgWait{errw: &errw, notice: true}
	w.start()
	defer w.ticker.Stop()
	if w.over(s, nil) || w.over(s, nil) {
		t.Fatal("over while a command runs")
	}
	if got, want := errw.String(), "\nWaiting for background work to finish (shell \"sleep 900\"). Press Ctrl+C to exit now.\n"; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	s.Apply(f.Event("subagent.started", map[string]any{"child_session_id": "ses-c", "call_id": "c1", "turn_id": "t1", "description": "Look", "background": true}))
	w.over(s, nil)
	if !strings.HasSuffix(errw.String(), "\nWaiting for background work to finish (shell \"sleep 900\", subagent \"Look\"). Press Ctrl+C to exit now.\n") || strings.Count(errw.String(), "Waiting") != 2 {
		t.Fatalf("new work: %q", errw.String())
	}
	quiet := bgWait{errw: &errw}
	quiet.start()
	errw.Reset()
	quiet.over(s, nil)
	if errw.Len() != 0 {
		t.Fatalf("no notice wanted: %q", errw.String())
	}
}

// D346-10: the idle ceiling does not end the wait for a background
// command that is still inside its own time limit (a `timeout` over the
// 10-minute ceiling); once the limit passed, the ceiling applies again.
func TestBackgroundWaitCeilingHonoursDeadline(t *testing.T) {
	t.Setenv("CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS", "1")
	f := daemonlink.NewFake()
	run := func(timeoutMS int, started time.Time) bool {
		s := state.New()
		args := map[string]any{"command": "make soak", "run_in_background": true}
		if timeoutMS > 0 {
			args["timeout"] = timeoutMS
		}
		call := f.Event("message.created", map[string]any{"item_id": "it-c1", "turn_id": "turn-1", "type": state.ItemToolCall})
		content, _ := json.Marshal(map[string]any{"call_id": "c1", "name": "Bash", "arguments": args})
		call.Item = &state.Item{ID: "it-c1", SessionID: "ses-1", TurnID: "turn-1", Type: state.ItemToolCall, Content: content, Seq: call.Sequence}
		s.Apply(call)
		s.Apply(f.Event("process.started", map[string]any{"process_id": "prc_1", "command": "make soak", "started_by": "agent", "call_id": "c1", "started_at": started}))
		if s.ToolCallItem("c1") == nil || s.Background().Process("prc_1") == nil || s.Background().Process("prc_1").CallID != "c1" {
			t.Fatal("the state lacks the call or the process")
		}
		w := bgWait{}
		w.start()
		defer w.ticker.Stop()
		time.Sleep(5 * time.Millisecond)
		return w.over(s, nil)
	}
	if run(900000, time.Now()) {
		t.Error("the ceiling cut a command inside its 15-minute limit")
	}
	if !run(0, time.Now()) {
		t.Error("the ceiling did not end the wait for a command without a limit")
	}
	if !run(900000, time.Now().Add(-16*time.Minute)) {
		t.Error("the ceiling did not end the wait for a command past its limit")
	}
}

// HEAD (knowledge 15:125): a call auto mode refused without a verdict is
// a permission_denials entry with auto_mode_unchecked; the result is
// marked an error with Claude Code's reason, stderr repeats it (not in
// stream-json) and the run exits 1.
func TestHeadlessAutoModeUnchecked(t *testing.T) {
	for _, c := range []struct{ format, model, kind, retry string }{
		{formatJSON, "claude-x", "no_verdict", "try again or "},
		{"", "", "no_check_in_session", ""},
		{formatStreamJSON, "claude-x", "no_verdict", "try again or "},
	} {
		f := daemonlink.NewFake()
		f.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}}
		var out, errw bytes.Buffer
		r := headlessRun{link: f, sid: "ses-1", out: &out, errw: &errw, format: c.format, cc: newCCOut("ses-1"), waitBackground: true}
		done := make(chan int, 1)
		go func() { done <- r.run(context.Background(), "do it", make(chan os.Signal)) }()
		for len(f.CallsTo("turn.submit")) == 0 || !f.Streaming() {
			time.Sleep(time.Millisecond)
		}
		started := f.Event("turn.started", map[string]any{"turn_id": "turn-1"})
		started.Turn = &state.Turn{ID: "turn-1", SessionID: "ses-1", Status: state.TurnRunning}
		call := f.Event("message.created", map[string]any{"item_id": "it-c1", "turn_id": "turn-1", "type": state.ItemToolCall})
		call.Item = &state.Item{ID: "it-c1", SessionID: "ses-1", TurnID: "turn-1", Type: state.ItemToolCall, Seq: call.Sequence,
			Content: []byte(`{"call_id":"c1","name":"Bash","arguments":{"command":"make deploy"}}`)}
		completed := f.Event("turn.completed", map[string]any{"turn_id": "turn-1"})
		completed.Turn = &state.Turn{ID: "turn-1", SessionID: "ses-1", Status: state.TurnCompleted}
		f.Emit(started, call, f.Event("permission.blocked", map[string]any{"turn_id": "turn-1", "call_id": "c1", "tool": "Bash", "source": "classifier",
			"reason": "no usable answer", "classifier": map[string]any{"unavailable": true, "model": c.model}}), completed)
		var code int
		select {
		case code = <-done:
		case <-time.After(10 * time.Second):
			t.Fatalf("%q: the run did not end", c.format)
		}
		want := "Auto mode could not check some actions sxh tried, so they did not run: Bash. To run them, " + c.retry + "use another permission mode. [auto_mode_unchecked]"
		if code != exitError {
			t.Errorf("%q: code %d", c.format, code)
		}
		if got := strings.Contains(errw.String(), "Error: "+want); got != (c.format != formatStreamJSON) {
			t.Errorf("%q: stderr %q", c.format, errw.String())
		}
		if c.format == "" {
			continue
		}
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		var res struct {
			IsError bool       `json:"is_error"`
			Subtype string     `json:"subtype"`
			Errors  []string   `json:"errors"`
			Denials []ccDenial `json:"permission_denials"`
		}
		if err := json.Unmarshal([]byte(lines[len(lines)-1]), &res); err != nil {
			t.Fatalf("%q: %v: %s", c.format, err, out.String())
		}
		if !res.IsError || res.Subtype != "success" || len(res.Errors) != 1 || res.Errors[0] != want ||
			len(res.Denials) != 1 || res.Denials[0].AutoModeUnchecked != c.kind || res.Denials[0].ToolName != "Bash" {
			t.Errorf("%q: result %+v", c.format, res)
		}
	}
}

// PERF-BOOT-01 (owner decision D4; Claude Code 2.1.346 `claude -p hi`
// exits 0.02-0.10 s after the answer): a run that started no background
// work ends as soon as its result is out, without the grace wait. The
// grace is an hour here, so a run that waited would time out.
func TestHeadlessExitsAtOnceWithoutBackground(t *testing.T) {
	old := bgWaitGrace
	bgWaitGrace = time.Hour
	defer func() { bgWaitGrace = old }()
	for _, format := range []string{"", formatJSON, formatStreamJSON} {
		f := daemonlink.NewFake()
		f.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}}
		var out, errw bytes.Buffer
		r := headlessRun{link: f, sid: "ses-1", out: &out, errw: &errw, format: format, cc: newCCOut("ses-1"), waitBackground: true}
		done := make(chan int, 1)
		go func() { done <- r.run(context.Background(), "hi", make(chan os.Signal)) }()
		for len(f.CallsTo("turn.submit")) == 0 || !f.Streaming() {
			time.Sleep(time.Millisecond)
		}
		started := f.Event("turn.started", map[string]any{"turn_id": "turn-1"})
		started.Turn = &state.Turn{ID: "turn-1", SessionID: "ses-1", Status: state.TurnRunning}
		msg := f.Event("message.created", map[string]any{"item_id": "it-1", "turn_id": "turn-1", "type": state.ItemAssistant})
		msg.Item = &state.Item{ID: "it-1", SessionID: "ses-1", TurnID: "turn-1", Type: state.ItemAssistant, Content: []byte(`{"text":"Hello."}`), Seq: msg.Sequence}
		completed := f.Event("turn.completed", map[string]any{"turn_id": "turn-1"})
		completed.Turn = &state.Turn{ID: "turn-1", SessionID: "ses-1", Status: state.TurnCompleted}
		f.Emit(started, msg, completed)
		select {
		case code := <-done:
			if code != exitOK {
				t.Errorf("%q: code %d", format, code)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%q: the run waited although no background work was started", format)
		}
		if format == "" && out.String() != "Hello.\n" {
			t.Errorf("text: %q", out.String())
		}
		// PERF-BOOT-07: the init message (tools.list and eight more
		// requests) is built only when it is written.
		if n := len(f.CallsTo("tools.list")); (n > 0) != (format == formatStreamJSON) {
			t.Errorf("%q: %d tools.list calls", format, n)
		}
	}
}

// PERF-BOOT-01: a run that started background work keeps today's wait,
// the grace after the last task included, even when the work already
// ended with the turn (its notification turn may still come).
func TestHeadlessGraceAfterBackgroundCommand(t *testing.T) {
	old := bgWaitGrace
	bgWaitGrace = 200 * time.Millisecond
	defer func() { bgWaitGrace = old }()
	f := daemonlink.NewFake()
	f.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-1"}}
	var out, errw bytes.Buffer
	r := headlessRun{link: f, sid: "ses-1", out: &out, errw: &errw, cc: newCCOut("ses-1"), waitBackground: true}
	done := make(chan int, 1)
	go func() { done <- r.run(context.Background(), "start it", make(chan os.Signal)) }()
	for len(f.CallsTo("turn.submit")) == 0 || !f.Streaming() {
		time.Sleep(time.Millisecond)
	}
	started := f.Event("turn.started", map[string]any{"turn_id": "turn-1"})
	started.Turn = &state.Turn{ID: "turn-1", SessionID: "ses-1", Status: state.TurnRunning}
	completed := f.Event("turn.completed", map[string]any{"turn_id": "turn-1"})
	completed.Turn = &state.Turn{ID: "turn-1", SessionID: "ses-1", Status: state.TurnCompleted}
	f.Emit(started,
		f.Event("process.started", map[string]any{"process_id": "prc_1", "command": "make", "started_by": "agent"}),
		f.Event("process.exited", map[string]any{"process_id": "prc_1", "exit_code": 0, "status": "exited"}))
	t0 := time.Now()
	f.Emit(completed)
	select {
	case code := <-done:
		if code != exitOK {
			t.Errorf("code %d", code)
		}
		if waited := time.Since(t0); waited < bgWaitGrace {
			t.Errorf("the run ended %s after its result, before the grace (%s)", waited, bgWaitGrace)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the run did not end")
	}
}

// PERF-BOOT-01: which events start background work.
func TestStartsBackground(t *testing.T) {
	s := state.New()
	f := daemonlink.NewFake()
	apply := func(typ string, p map[string]any) state.Event {
		e := f.Event(typ, p)
		s.Apply(e)
		return e
	}
	fg := apply("subagent.started", map[string]any{"child_session_id": "ses-fg", "call_id": "c1", "description": "Look"})
	bg := apply("subagent.started", map[string]any{"child_session_id": "ses-bg", "call_id": "c2", "description": "Look", "background": true})
	if startsBackground(s, fg) || !startsBackground(s, bg) {
		t.Errorf("subagent.started: foreground %v background %v", startsBackground(s, fg), startsBackground(s, bg))
	}
	for _, typ := range []string{"process.started", "monitor.started", "workflow.started", "mcp.task_started", "schedule.created", "subagent.backgrounded"} {
		if !startsBackground(s, f.Event(typ, map[string]any{})) {
			t.Errorf("%s does not start background work", typ)
		}
	}
	for _, typ := range []string{"turn.started", "message.created", "process.output", "subagent.completed"} {
		if startsBackground(s, f.Event(typ, map[string]any{})) {
			t.Errorf("%s starts background work", typ)
		}
	}
}
