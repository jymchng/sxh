package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/rewind"
)

func scriptCheckpoints(l *daemonlink.FakeLink) {
	l.Respond("session.checkpoints", map[string]any{"checkpoints": []map[string]any{
		{"turn_id": "t1", "input": "write a calculator", "input_preview": "write a calculator", "status": "COMPLETED", "has_prompt": true, "files_changed": []string{"calc.go", "calc_test.go"}},
		{"turn_id": "t2", "input": "run the tests", "input_preview": "run the tests", "status": "COMPLETED", "has_prompt": true,
			"unrestorable": []map[string]any{{"turn_id": "t2", "tool": "execute_shell", "summary": "go test ./..."}}},
		{"turn_id": "t3", "input": "fix the parser\nand the lexer", "input_preview": "fix the parser", "status": "COMPLETED", "has_prompt": true, "files_changed": []string{"parse.go"}},
	}})
	l.Respond("session.rewind", map[string]any{"rewind_id": "rwd-1", "mode": "both", "items_hidden": 7, "prompt": "fix the parser\nand the lexer",
		"files": []map[string]any{{"path": "parse.go", "action": "restored"}}, "not_restorable": []any{}})
	l.Respond("session.unrewind", map[string]any{"rewind_id": "rwd-1", "items_restored": 7})
}

func rewindFixture(t *testing.T) *fixture {
	return newTUI4Fixture(t, scriptCheckpoints, "session_rewind", "file_snapshots", "compaction")
}

func TestGoldenRewindPicker(t *testing.T) {
	goldens(t, "rewind-picker", rewindFixture, func(f *fixture) { f.command("/rewind") })
}

func TestGoldenRewindActions(t *testing.T) {
	goldens(t, "rewind-actions", rewindFixture, func(f *fixture) {
		f.command("/rewind")
		f.key("up")
		f.key("enter")
	})
}

func TestRewindRestoresAndPutsPromptBack(t *testing.T) {
	f := rewindFixture(t)
	f.command("/rewind")
	if f.topID() != rewind.ID {
		t.Fatalf("top %q", f.topID())
	}
	f.mustContain("Rewind", "write a calculator", "2 files changed", "run the tests", "1 side effect(s) can't be undone", "❯ fix the parser")
	f.key("enter")
	f.mustContain("Restore code and conversation", "Restore conversation", "Restore code", "Summarize from here", "Summarize up to here", "Never mind",
		"Files changed since: parse.go")
	f.key("enter") // restore code and conversation
	var p struct {
		SessionID string `json:"session_id"`
		ToTurnID  string `json:"to_turn_id"`
		Mode      string `json:"mode"`
		Position  string `json:"position"`
		Force     bool   `json:"force"`
	}
	lastParams(t, f.link, "session.rewind", &p)
	if p.ToTurnID != "t3" || p.Mode != "both" || p.Position != "before" || p.Force {
		t.Fatalf("params %+v", p)
	}
	if f.m.comp.Value() != "fix the parser\nand the lexer" {
		t.Fatalf("composer %q", f.m.comp.Value())
	}
	// Claude Code shows nothing after a clean rewind (TOOL-67).
	if f.topID() != "" {
		f.t.Fatalf("a clean rewind left %q open", f.topID())
	}
	f.lacks("Rewound to before")
	// /rewind undo reverts it.
	f.m.comp.SetValue("")
	f.command("/rewind undo")
	var u struct {
		RewindID string `json:"rewind_id"`
	}
	lastParams(t, f.link, "session.unrewind", &u)
	if u.RewindID != "rwd-1" {
		t.Fatalf("unrewind %+v", u)
	}
	f.mustContain("Rewind undone · 7 message(s) restored")
}

func TestRewindActionsSummarizeAndCancel(t *testing.T) {
	f := rewindFixture(t)
	f.link.Respond("session.compact", map[string]any{"id": "turn-c"})
	f.command("/checkpoint")
	f.key("up")
	f.key("enter")
	f.key("4") // summarize from here
	var p struct {
		FromTurnID string `json:"from_turn_id"`
	}
	lastParams(t, f.link, "session.compact", &p)
	if p.FromTurnID != "t2" {
		t.Fatalf("compact params %+v", p)
	}
	g := rewindFixture(t)
	g.command("/undo")
	g.key("enter")
	g.key("6")
	if g.topID() != "" || g.toastText() != "Rewind cancelled" || len(g.link.CallsTo("session.rewind")) != 0 {
		t.Fatalf("never mind: top %q toast %q", g.topID(), g.toastText())
	}
	h := rewindFixture(t)
	h.command("/rewind")
	h.key("esc")
	if h.toastText() != "Rewind cancelled" {
		t.Fatalf("esc toast %q", h.toastText())
	}
}

func TestRewindCodeOptionsNeedSnapshots(t *testing.T) {
	f := newTUI4Fixture(t, scriptCheckpoints, "session_rewind")
	f.command("/rewind")
	f.key("enter")
	f.mustContain("Restore code and conversation · needs daemon file snapshots")
	f.key("enter") // the cursor starts on the first enabled option
	var p struct {
		Mode string `json:"mode"`
	}
	lastParams(t, f.link, "session.rewind", &p)
	if p.Mode != "conversation" {
		t.Fatalf("mode %q", p.Mode)
	}
}

func TestRewindConflictOffersForce(t *testing.T) {
	f := rewindFixture(t)
	calls := 0
	f.link.Handle("session.rewind", func(params any) (any, error) {
		calls++
		if calls == 1 {
			return nil, &daemonlink.RPCError{Code: daemonlink.CodeConflict, Message: "rewind_conflict",
				Data: json.RawMessage(`{"files":[{"path":"parse.go","action":"conflict","reason":"modified since the agent wrote it"}]}`)}
		}
		return map[string]any{"rewind_id": "rwd-2", "items_hidden": 3, "prompt": "fix the parser", "files": []map[string]any{{"path": "parse.go", "action": "restored"}}}, nil
	})
	f.command("/rewind")
	f.key("enter")
	f.key("enter")
	f.mustContain("Rewind conflict", "parse.go", "modified since the agent wrote it", "Overwrite my changes and rewind")
	f.key("enter")
	var p struct {
		Force bool `json:"force"`
	}
	lastParams(t, f.link, "session.rewind", &p)
	if !p.Force {
		t.Fatal("force not sent")
	}
	f.lacks("Rewound to before")
}

// A restore that skipped files or can't undo side effects says so, as
// Claude Code's "Restored the code, but skipped …" (TOOL-67).
func TestRewindReportsOnlyWhatItCouldNotDo(t *testing.T) {
	f := rewindFixture(t)
	f.link.Respond("session.rewind", map[string]any{"rewind_id": "rwd-3", "mode": "both", "items_hidden": 2, "prompt": "fix the parser",
		"files":          []map[string]any{{"path": "parse.go", "action": "restored"}, {"path": "lex.go", "action": "failed", "reason": "permission denied"}},
		"not_restorable": []any{}})
	f.command("/rewind")
	f.key("enter")
	f.key("enter")
	f.mustContain("Restored the code, but skipped 1 file:", "lex.go: failed (permission denied)")
	f.lacks("Rewound to before")
}

func TestGoldenRewindConflict(t *testing.T) {
	goldens(t, "rewind-conflict", rewindFixture, func(f *fixture) {
		f.link.Handle("session.rewind", func(any) (any, error) {
			return nil, &daemonlink.RPCError{Code: daemonlink.CodeConflict, Message: "rewind_conflict",
				Data: json.RawMessage(`{"files":[{"path":"parse.go","reason":"modified since"}]}`)}
		})
		f.command("/rewind")
		f.key("enter")
		f.key("enter")
	})
}

func TestEscEscOpensRewind(t *testing.T) {
	f := rewindFixture(t)
	f.key("esc")
	f.key("esc")
	if f.topID() != rewind.ID {
		t.Fatalf("Esc Esc: top %q", f.topID())
	}
	// Closed gate: Esc Esc does nothing.
	g := newTUI4Fixture(t, scriptCheckpoints)
	g.key("esc")
	g.key("esc")
	if g.topID() != "" || len(g.link.CallsTo("session.checkpoints")) != 0 {
		t.Fatalf("closed gate: top %q", g.topID())
	}
	g.command("/rewind")
	if !strings.Contains(g.toastText(), "rewind") {
		t.Fatalf("closed gate toast %q", g.toastText())
	}
}

func TestRewindBusyRefused(t *testing.T) {
	f := rewindFixture(t)
	f.link.Handle("session.rewind", func(any) (any, error) {
		return nil, &daemonlink.RPCError{Code: daemonlink.CodeConflict, Message: "session_busy"}
	})
	f.command("/rewind")
	f.key("enter")
	f.key("enter")
	if !strings.Contains(f.toastText(), "Can't rewind while a turn is running") {
		t.Fatalf("toast %q", f.toastText())
	}
}
