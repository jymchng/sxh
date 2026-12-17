package linear

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/events"

	"github.com/sxh-io/sxh/internal/tui/state"
)

var t0 = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

func created(seq int64, it state.Item) state.Event {
	raw, _ := json.Marshal(map[string]any{"item_id": it.ID, "turn_id": it.TurnID, "type": it.Type})
	it.Seq = seq
	return state.Event{Envelope: events.Envelope{Type: "message.created", Sequence: seq, Payload: raw, OccurredAt: t0}, Item: &it}
}

func content(v any) json.RawMessage { b, _ := json.Marshal(v); return b }

func ev(seq int64, typ string, p any) state.Event {
	return state.Event{Envelope: events.Envelope{Type: typ, Sequence: seq, Payload: content(p), OccurredAt: t0.Add(time.Duration(seq) * time.Second)}}
}

func TestLinearTranscriptIsAppendOnly(t *testing.T) {
	s := state.New()
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "s"}})
	var out bytes.Buffer
	p := New(&out)
	start := t0
	st := ev(1, "turn.started", map[string]any{"turn_id": "t1"})
	st.Turn = &state.Turn{ID: "t1", Status: state.TurnRunning, StartedAt: &start}
	s.Apply(st)
	s.Apply(created(2, state.Item{ID: "i1", TurnID: "t1", Type: state.ItemUser, Content: content(map[string]any{"text": "list files"})}))
	s.Apply(created(3, state.Item{ID: "i2", TurnID: "t1", Type: state.ItemToolCall, Content: content(map[string]any{"call_id": "c1", "name": "Bash", "arguments": map[string]any{"command": "ls\x1b[31m"}})}))
	s.Apply(ev(4, "permission.requested", map[string]any{"approval_id": "a1", "turn_id": "t1", "tool": "Bash", "state": "PENDING"}))
	p.Sync(s)
	s.Apply(ev(5, "permission.approved", map[string]any{"approval_id": "a1", "state": "APPROVED"}))
	s.Apply(created(6, state.Item{ID: "i3", TurnID: "t1", Type: state.ItemToolResult, Content: content(map[string]any{"call_id": "c1", "output": map[string]any{"output": "a\nb\nc", "is_error": false}})}))
	s.Apply(created(7, state.Item{ID: "i4", TurnID: "t1", Type: state.ItemAssistant, Content: content(map[string]any{"text": "three files"})}))
	end := t0.Add(41 * time.Second)
	done := ev(8, "turn.completed", map[string]any{"turn_id": "t1", "status": "COMPLETED"})
	done.Turn = &state.Turn{ID: "t1", Status: state.TurnCompleted, StartedAt: &start, CompletedAt: &end}
	s.Apply(done)
	p.Sync(s)
	p.Sync(s) // nothing new: nothing printed twice
	want := strings.Join([]string{
		"you: list files",
		"tool: Bash(ls)",
		"Permission Required: Bash(ls)",
		"  1. Yes",
		"  2. No",
		"Type 1-2 and Enter (y or n also work). To add a note, type 1 or 2, then Tab.",
		"status: running",
		"result: a (+2 lines)",
		"claude: three files",
		"status: done in 41s\a",
		"",
	}, "\n")
	if out.String() != want {
		t.Fatalf("got:\n%q\nwant:\n%q", out.String(), want)
	}
	if strings.Contains(out.String(), "\x1b") {
		t.Fatal("escape sequence leaked into linear output")
	}
}

func TestLinearPrimeSkipsHistory(t *testing.T) {
	s := state.New()
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "s"}, Items: []state.Item{{ID: "old", Type: state.ItemUser, Content: content(map[string]any{"text": "old"})}}})
	var out bytes.Buffer
	p := New(&out)
	p.Prime(s)
	p.Sync(s)
	if out.Len() != 0 {
		t.Fatalf("primed history reprinted: %q", out.String())
	}
	if Reason("pipe") != "[Screen Reader Mode: on via pipe]" {
		t.Fatal("reason line")
	}
}

// A11Y-03: OSC 133 marks frame each turn when the output is a terminal
// (C at the start of its output, D;<code> at its end, then A and B: ready
// for the next prompt), next to the bell of a finished turn. A pipe or a
// buffer gets none.
func TestLinearTurnMarks(t *testing.T) {
	run := func(marks bool, status string, syncRunning ...bool) string {
		s := state.New()
		s.Load(state.Snapshot{Session: state.SessionInfo{ID: "s"}})
		var out bytes.Buffer
		p := New(&out)
		if p.Marks {
			t.Fatal("marks on for a buffer")
		}
		p.Marks = marks
		start := t0
		st := ev(1, "turn.started", map[string]any{"turn_id": "t1"})
		st.Turn = &state.Turn{ID: "t1", Status: state.TurnRunning, StartedAt: &start}
		s.Apply(st)
		if len(syncRunning) == 0 {
			p.Sync(s)
		}
		end := t0.Add(3 * time.Second)
		done := ev(2, "turn.completed", map[string]any{"turn_id": "t1", "status": status})
		done.Turn = &state.Turn{ID: "t1", Status: status, StartedAt: &start, CompletedAt: &end, Error: "boom"}
		s.Apply(done)
		p.Sync(s)
		return out.String()
	}
	if got, want := run(true, state.TurnCompleted), "\x1b]133;C\astatus: running\nstatus: done in 3s\a\n\x1b]133;D;0\a\x1b]133;A\a\x1b]133;B\a"; got != want {
		t.Fatalf("completed:\n%q\nwant\n%q", got, want)
	}
	if got := run(true, state.TurnFailed); !strings.HasSuffix(got, "status: failed: boom\n\x1b]133;D;1\a\x1b]133;A\a\x1b]133;B\a") {
		t.Fatalf("failed: %q", got)
	}
	// A turn that ran and ended between two syncs still gets C before D.
	if got, want := run(true, state.TurnCompleted, false), "\x1b]133;C\astatus: done in 3s\a\n\x1b]133;D;0\a\x1b]133;A\a\x1b]133;B\a"; got != want {
		t.Fatalf("missed running:\n%q\nwant\n%q", got, want)
	}
	if got := run(false, state.TurnCompleted); strings.Contains(got, "\x1b]133") || got != "status: running\nstatus: done in 3s\a\n" {
		t.Fatalf("no marks: %q", got)
	}
}

// PRD-05 §6: a resume prints the history from the session's last
// compaction, as Claude Code's classic renderer (2.1.337 sE, `ho`).
func TestLinearResumeStartsAtTheLastCompaction(t *testing.T) {
	s := state.New()
	user := func(id, turn, text string, seq int64) state.Item {
		return state.Item{ID: id, TurnID: turn, Seq: seq, Type: state.ItemUser, Content: content(map[string]any{"text": text})}
	}
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "s"},
		Turns: []state.Turn{{ID: "T1", Status: state.TurnCompleted}, {ID: "T2", Status: state.TurnCompleted}},
		Items: []state.Item{
			user("a", "T1", "before the compaction", 1),
			{ID: "c", Seq: 2, Type: "compaction", Content: content(map[string]any{"summary": "sum", "automatic": true})},
			user("b", "T2", "after the compaction", 3),
		}})
	var out bytes.Buffer
	p := New(&out)
	p.PrimeResume(s)
	p.Sync(s)
	if strings.Contains(out.String(), "before the compaction") || !strings.Contains(out.String(), "after the compaction") {
		t.Fatalf("resume printed:\n%s", out.String())
	}
	// Without a compaction everything loaded prints.
	s2 := state.New()
	s2.Load(state.Snapshot{Session: state.SessionInfo{ID: "s"}, Items: []state.Item{user("a", "", "only", 1)}})
	out.Reset()
	p = New(&out)
	p.PrimeResume(s2)
	p.Sync(s2)
	if !strings.Contains(out.String(), "only") {
		t.Fatalf("resume without a compaction printed:\n%s", out.String())
	}
}

// COMP-10, A11Y-03: as Claude Code 2.1.351's screen-reader mode (live
// 2026-12-17), each image of a prompt is read on its own line under it.
func TestLinearPromptImages(t *testing.T) {
	s := state.New()
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "s"}})
	var out bytes.Buffer
	p := New(&out)
	s.Apply(created(1, state.Item{ID: "i1", TurnID: "t1", Type: state.ItemUser, Content: content(map[string]any{
		"text": "[Image #1] what is this [Image #2]", "images": []map[string]string{{"media_type": "image/png", "data": "x"}, {"media_type": "image/png", "data": "y"}},
	})}))
	p.Sync(s)
	if want := "you: [Image #1] what is this [Image #2]\n[Image #1]\n[Image #2]\n"; out.String() != want {
		t.Fatalf("got:\n%q\nwant:\n%q", out.String(), want)
	}
}

// PERM-05: Claude Code 2.1.351's screen-reader mode reads the note given
// with a "Yes" as the user's words; other model context stays silent.
func TestLinearApprovalNoteLine(t *testing.T) {
	s := state.New()
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "s"}})
	var out bytes.Buffer
	p := New(&out)
	s.Apply(created(1, state.Item{ID: "i1", TurnID: "t1", Type: "context", Content: content(map[string]any{"text": "and be careful", "source": "approval_note"})}))
	s.Apply(created(2, state.Item{ID: "i2", TurnID: "t1", Type: "context", Content: content(map[string]any{"text": "[Request interrupted by user]\n", "source": "interrupt"})}))
	p.Sync(s)
	if want := "you: and be careful\n"; out.String() != want {
		t.Fatalf("got %q, want %q", out.String(), want)
	}
}
