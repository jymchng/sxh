package main

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// TestLinearSlashCommands drives the slash commands of linear mode
// (OWN-048): the "/" list, a skill rendered and sent, /compact handed to
// the daemon, a dialog drawn flat and answered with typed keys, Claude
// Code's screen-reader answer for /tui, a refused command and an
// unknown one, none of them sent to the model as a prompt.
func TestLinearSlashCommands(t *testing.T) {
	fake := daemonlink.NewFake()
	fake.Caps = daemonlink.CapabilitiesFrom("0.0.0-fake", nil, []string{"durable_events", "approvals", "tools", "interactions",
		"commands", "compaction", "local_commands", "local_command_display"})
	fake.Snap = state.Snapshot{Session: state.SessionInfo{ID: "ses-1", Name: "cmds", Status: "ACTIVE"}}
	var submittedMu sync.Mutex
	var submittedList []string
	submitted := func() []string {
		submittedMu.Lock()
		defer submittedMu.Unlock()
		return append([]string(nil), submittedList...)
	}
	fake.SubmitFn = func(sid, input string, _ daemonlink.SubmitOptions) (state.Turn, error) {
		submittedMu.Lock()
		submittedList = append(submittedList, input)
		submittedMu.Unlock()
		return state.Turn{ID: "t1", SessionID: sid, Status: state.TurnPending, Input: input}, nil
	}
	fake.Respond("commands.list", map[string]any{"commands": []map[string]any{
		{"name": "greet", "description": "Say hello", "argument_hint": "<who>", "kind": "skill", "scope": "user"},
	}})
	fake.Respond("commands.render", map[string]any{"prompt": "Say hello to the team."})
	fake.Respond("session.compact", map[string]any{"id": "t-compact", "session_id": "ses-1", "status": "pending"})
	fake.Respond("session.record_local_command", map[string]any{"item_id": "lc1"})

	in, typing := io.Pipe()
	out := &syncBuf{}
	code := make(chan int, 1)
	go func() {
		code <- runLinear(context.Background(), fake, "ses-1", daemonlink.RoleApprover, term.Caps{Linear: true, LinearReason: "pipe"}, in, out)
	}()
	waitFor(t, "stream", fake.Streaming)
	say := func(s string) { _, _ = io.WriteString(typing, s+"\n") }
	see := func(s string) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for !strings.Contains(out.String(), s) {
			if time.Now().After(deadline) {
				t.Fatalf("missing %q in:\n%s", s, out.String())
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	say("/")
	see("Built-in commands:")
	see("  /compact <optional custom summarization instructions> - Free up context by summarizing the conversation so far")
	see("  /hub - Open the agent hub (all sessions) (not available in linear mode)")
	see("Skills and custom commands:\n  /greet <who> - Say hello (user)")
	say("/help greet")
	see("commands: /greet")

	// A skill: rendered by the daemon and sent as the turn.
	say("/greet team")
	waitFor(t, "skill turn", func() bool { return len(fake.CallsTo("turn.submit")) == 1 })
	if r := fake.CallsTo("commands.render")[0].Args[0].(map[string]any); r["name"] != "greet" || r["arguments"] != "team" {
		t.Fatalf("render params %v", r)
	}
	if submitted()[0] != "Say hello to the team." {
		t.Fatalf("submitted %q", submitted())
	}
	done := fake.Event("turn.completed", map[string]any{"turn_id": "t1", "status": state.TurnCompleted})
	done.Turn = &state.Turn{ID: "t1", Status: state.TurnCompleted}
	fake.Emit(done)
	see("status: done")

	// /compact goes to the daemon.
	say("/compact keep the plan")
	waitFor(t, "compact", func() bool { return len(fake.CallsTo("session.compact")) == 1 })
	if p := fake.CallsTo("session.compact")[0].Args[0].(map[string]any); p["instructions"] != "keep the plan" {
		t.Fatalf("compact params %v", p)
	}
	// When the compaction turn ends, the terminal UI's record is kept.
	cdone := fake.Event("turn.completed", map[string]any{"turn_id": "t-compact", "status": state.TurnCompleted})
	cdone.Turn = &state.Turn{ID: "t-compact", Status: state.TurnCompleted}
	fake.Emit(cdone)
	waitFor(t, "compact record", func() bool { return len(fake.CallsTo("session.record_local_command")) == 1 })
	if rec := fake.CallsTo("session.record_local_command")[0].Args[0].(map[string]any); rec["command"] != "compact" || rec["args"] != "keep the plan" || rec["stdout"] != "Compacted (ctrl+o to see full summary)" {
		t.Fatalf("compact record %v", rec)
	}

	// /tui: Claude Code's screen-reader answer, recorded.
	say("/tui fullscreen")
	waitFor(t, "record", func() bool { return len(fake.CallsTo("session.record_local_command")) == 2 })
	rec := fake.CallsTo("session.record_local_command")[1].Args[0].(map[string]any)
	if rec["command"] != "tui" || !strings.HasPrefix(rec["stdout"].(string), "Screen-reader mode always uses the classic renderer") || rec["display"] != "system" {
		t.Fatalf("record %v", rec)
	}
	raw, _ := json.Marshal(map[string]any{"command": "tui", "args": "fullscreen", "stdout": rec["stdout"]})
	e := fake.Event("message.created", map[string]any{"item_id": "lc1", "type": "local_command"})
	e.Item = &state.Item{ID: "lc1", SessionID: "ses-1", Type: "local_command", Seq: e.Sequence, Content: raw, CreatedAt: e.OccurredAt}
	fake.Emit(e)
	see("you: /tui fullscreen\noutput: Screen-reader mode always uses the classic renderer")

	// Refused and unknown commands never reach the model.
	say("/hub")
	see("notice: /hub isn't available in linear mode")
	say("/scroll-speed")
	see("notice: Unknown command: /scroll-speed")
	say("/frobnicate now")
	see("notice: Unknown command: /frobnicate")
	see("notice: Args from unknown skill: now")

	// A dialog: the theme picker drawn flat, then answered.
	say("/theme")
	see("dialog: /theme")
	see("Dark mode")
	see("Escape then Enter to go back or close.")
	say("\x1b")
	see("notice: dialog closed")

	// A path is a prompt.
	say("/tmp/notes.txt says what")
	waitFor(t, "path prompt", func() bool { return len(fake.CallsTo("turn.submit")) == 2 })
	if submitted()[1] != "/tmp/notes.txt says what" {
		t.Fatalf("submitted %q", submitted())
	}
	if len(submitted()) != 2 {
		t.Fatalf("a command reached the model: %q", submitted())
	}
	_ = typing.Close()
	fake.Emit(func() state.Event {
		e := fake.Event("turn.completed", map[string]any{"turn_id": "t1", "status": state.TurnCompleted})
		e.Turn = &state.Turn{ID: "t1", Status: state.TurnCompleted}
		return e
	}())
	select {
	case <-code:
	case <-time.After(20 * time.Second):
		t.Fatalf("linear mode did not exit:\n%s", out.String())
	}
	if strings.ContainsAny(out.String(), "\x1b\r") {
		t.Fatalf("escape sequence in linear output: %q", out.String())
	}
}
