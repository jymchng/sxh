package app

import (
	"encoding/json"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/rewind"
)

func scriptCheckpoints(l *daemonlink.FakeLink) {
	l.Respond("session.checkpoints", map[string]any{"checkpoints": []map[string]any{
		{"turn_id": "t1", "input": "write a calculator", "input_preview": "write a calculator", "status": "COMPLETED", "has_prompt": true, "files_changed": []string{"calc.go", "calc_test.go"}},
		{"turn_id": "t2", "input": "run the tests", "input_preview": "run the tests", "status": "COMPLETED", "has_prompt": true,
			"unrestorable": []map[string]any{{"turn_id": "t2", "tool": "Bash", "summary": "go test ./..."}}},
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
		f.key("up")
		f.key("enter")
	})
}

func TestRewindRestoresAndPutsPromptBack(t *testing.T) {
	f := rewindFixture(t)
	f.command("/rewind")
	f.key("up")
	if f.topID() != rewind.ID {
		t.Fatalf("top %q", f.topID())
	}
	f.mustContain("Rewind", "write a calculator", "2 files changed", "run the tests", "1 side effect(s) can't be undone", "❯ fix the parser", "    (current)", "↑/↓ to navigate · enter to continue · esc to cancel")
	f.key("enter")
	f.mustContain("Restore to the point before you sent this message:", "│ fix the parser",
		"1. Restore code and conversation", "2. Restore conversation", "3. Restore code",
		"4. Summarize from here\n", "5. Summarize up to here\n", "6. Never mind",
		"The conversation goes back to before this message.", "The code will be restored in parse.go.",
		"Restored files go back whole, losing later changes by anyone.", "enter to confirm · esc to go back")
	f.key("down")
	f.key("down")
	f.mustContain("The conversation will be unchanged.")
	f.key("up")
	f.key("up")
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

// D354-133, measured with Claude Code 2.1.354: a rewind to a prompt of
// this run sets its mode again; to one from before a resume only plan
// mode follows the prompt.
func TestRewindPermissionMode(t *testing.T) {
	for _, c := range []struct {
		name, prompt string
		ranHere      bool
		modes        []string // the session's modes, in order
		mode         string   // of the rewind; "" = conversation
		want         string   // "" = no change asked for
	}{
		{"of this run", "auto", true, []string{"default"}, "", "auto"},
		{"of this run, from plan", "default", true, []string{"auto", "plan"}, "", "default"},
		{"of this run, same mode", "auto", true, []string{"auto"}, "", ""},
		{"before a resume", "auto", false, []string{"default"}, "", ""},
		{"plan prompt before a resume", "plan", false, []string{"default"}, "", "plan"},
		{"before a resume, plan turned on here", "auto", false, []string{"acceptEdits", "plan"}, "", "acceptEdits"},
		{"before a resume, plan since then", "auto", false, []string{"plan"}, "", ""},
		{"code only", "plan", true, []string{"default"}, "code", ""},
		{"an older daemon", "", true, []string{"default"}, "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
				l.Respond("session.rewind", map[string]any{"rewind_id": "r"})
			}, "session_rewind", "session_configure", "permission_modes")
			for i, mode := range c.modes {
				if i == 0 && mode == ModePlan { // as attached to
					f.configChanged(ModeDefault)
					f.m.s.Info().Config["permission_mode"] = mode
					continue
				}
				f.configChanged(mode)
			}
			if c.ranHere {
				f.turnStarted("t1", "x")
			}
			mode := c.mode
			if mode == "" {
				mode = "conversation"
			}
			f.run(f.m.rewindNow(rewind.Checkpoint{TurnID: "t1", PermissionMode: c.prompt}, mode, map[string]any{}), 0)
			got := ""
			if calls := f.link.CallsTo("session.configure"); len(calls) > 0 {
				got, _ = calls[len(calls)-1].Args[1].(map[string]any)["permission_mode"].(string)
			}
			if got != c.want {
				t.Fatalf("mode asked for %q, want %q", got, c.want)
			}
		})
	}
}

func TestRewindActionsSummarizeAndCancel(t *testing.T) {
	f := rewindFixture(t)
	f.link.Respond("session.compact", map[string]any{"id": "turn-c"})
	f.command("/checkpoint")
	f.key("up")
	f.key("up")
	f.key("enter")
	f.key("4") // summarize from here, with context
	f.mustContain("Messages after this point will be summarized.")
	f.typeText("keep the API")
	f.mustContain("Summarize from here: keep the API")
	f.key("enter")
	var p struct {
		FromTurnID   string `json:"from_turn_id"`
		Instructions string `json:"instructions"`
	}
	lastParams(t, f.link, "session.compact", &p)
	if p.FromTurnID != "t2" || p.Instructions != "keep the API" {
		t.Fatalf("compact params %+v", p)
	}
	// Never mind and Esc record nothing (Claude Code); Esc on the actions
	// goes back to the list.
	g := rewindFixture(t)
	g.command("/undo")
	g.key("up")
	g.key("enter")
	g.key("esc")
	if g.topID() != rewind.ID {
		t.Fatalf("esc on actions: top %q", g.topID())
	}
	g.mustContain("❯ fix the parser") // the prompt it was left for
	g.key("enter")
	g.key("6")
	if g.topID() != "" || g.toastText() != "" || len(g.link.CallsTo("session.rewind")) != 0 {
		t.Fatalf("never mind: top %q toast %q", g.topID(), g.toastText())
	}
	k := rewindFixture(t)
	k.command("/rewind")
	k.mustContain("❯ (current)")
	k.key("enter") // Enter there goes nowhere
	if k.topID() != "" || len(k.link.CallsTo("session.rewind")) != 0 {
		t.Fatalf("(current): top %q", k.topID())
	}
	h := rewindFixture(t)
	h.command("/rewind")
	h.key("esc")
	if h.topID() != "" || h.toastText() != "" {
		t.Fatalf("esc: top %q toast %q", h.topID(), h.toastText())
	}
}

func TestRewindCodeOptionsNeedSnapshots(t *testing.T) {
	f := newTUI4Fixture(t, scriptCheckpoints, "session_rewind")
	f.command("/rewind")
	f.key("up")
	f.key("enter")
	// No code restore: only "Restore conversation" (Claude Code).
	f.mustContain("Restore the conversation to the point before you sent this message:", "1. Restore conversation", "The code will be unchanged.")
	f.lacks("Restore code and conversation")
	f.key("enter")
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
	f.key("up")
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
	f.key("up")
	f.key("enter")
	f.key("enter")
	f.mustContain("Restored the code, but skipped 1 file: permission denied. Skipped files", "were left untouched.", "lex.go")
	f.lacks("Rewound to before")
}

func TestGoldenRewindConflict(t *testing.T) {
	goldens(t, "rewind-conflict", rewindFixture, func(f *fixture) {
		f.link.Handle("session.rewind", func(any) (any, error) {
			return nil, &daemonlink.RPCError{Code: daemonlink.CodeConflict, Message: "rewind_conflict",
				Data: json.RawMessage(`{"files":[{"path":"parse.go","reason":"modified since"}]}`)}
		})
		f.command("/rewind")
		f.key("up")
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

// A running turn is interrupted, and the rewind runs once it ended
// (Claude Code's onPreRestore); a refusal shows Claude Code's text.
func TestRewindInterruptsARunningTurn(t *testing.T) {
	f := rewindFixture(t)
	f.turnStarted("t9", "long job")
	f.send(later(func(m *Model) tea.Cmd { return m.openRewind() })) // the composer queues while busy
	f.key("up")
	f.key("enter")
	f.key("2") // restore conversation
	if len(f.link.CallsTo("turn.cancel")) != 1 || len(f.link.CallsTo("session.rewind")) != 0 {
		t.Fatalf("cancel %d rewind %d", len(f.link.CallsTo("turn.cancel")), len(f.link.CallsTo("session.rewind")))
	}
	f.emit(f.ev("turn.cancelled", map[string]any{"turn_id": "t9", "status": "CANCELLED"}))
	if len(f.link.CallsTo("session.rewind")) != 1 {
		t.Fatalf("rewind after the turn: %v", methodNames(f.link))
	}

	g := rewindFixture(t)
	g.link.Handle("session.rewind", func(any) (any, error) {
		return nil, &daemonlink.RPCError{Code: daemonlink.CodeConflict, Message: "session_busy"}
	})
	g.command("/rewind")
	g.key("up")
	g.key("enter")
	g.key("2")
	g.mustContain("Failed to restore the conversation:", "session_busy")
}

// TestRewindRestoreCounts (knowledge 14 "/rewind (Esc Esc) lists one row
// per prompt"): with session.checkpoints' restore counts the rows read
// as Claude Code's (`N files changed +A -R`, `<file> +A`, `, can't
// restore N more`, `Code changes unknown`, `No code changes`) and the
// confirmation `The code will be restored +A -R in <files>.`
func TestRewindRestoreCounts(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		row := func(id, input string, restore map[string]any) map[string]any {
			return map[string]any{"turn_id": id, "input": input, "input_preview": input, "status": "COMPLETED", "has_prompt": true, "restore": restore}
		}
		l.Respond("session.checkpoints", map[string]any{"checkpoints": []map[string]any{
			row("t1", "write a calculator", map[string]any{"files": []string{"calc.go", "calc_test.go", "parse.go"}, "added": 40, "removed": 3, "unrestorable": 2}),
			row("t2", "run the tests", map[string]any{"files": []string{"parse.go"}, "added": 13}),
			row("t3", "fix the parser", map[string]any{"files": []string{}, "unknown": true}),
			row("t4", "say hi", map[string]any{"files": []string{}}),
		}})
	}, "session_rewind", "file_snapshots", "compaction")
	f.send(tea.WindowSizeMsg{Width: 100, Height: 40})
	f.command("/rewind")
	f.key("up")
	f.mustContain("3 files changed +40 -3, can't restore 2 more", "parse.go +13", "Code changes unknown", "No code changes")
	f.key("up")
	f.key("up")
	f.key("up")
	f.key("enter") // write a calculator
	f.mustContain("The code will be restored +40 -3 in calc.go and 2 other files.")
}

// Claude Code 2.1.351 (live, captures cc-2.1.351/tui/rewind-backup-failed-menu):
// a file whose backup failed when it was changed is named under the
// options, and the list says "Code changes unknown".
func TestRewindNoBackupWarning(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("session.checkpoints", map[string]any{"checkpoints": []map[string]any{{
			"turn_id": "t1", "input": "please edit", "input_preview": "please edit", "has_prompt": true, "status": "COMPLETED",
			"files_changed": []string{"a.txt"}, "unrestorable": []string{"a.txt"},
			"restore": map[string]any{"files": []string{}, "unrestorable": 1},
		}}})
	}, "session_rewind", "file_snapshots", "compaction")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.command("/rewind")
	f.key("up")
	f.mustContain("please edit", "Code changes unknown")
	f.mustNotContain("side effect")
	f.key("enter")
	f.mustContain("The code will be unchanged.", "⚠ a.txt won't be changed: no backup from then.")
	f.mustNotContain("commands ran")
}

// Claude Code 2.1.358's /rewind also lists the local commands kept as
// user messages (/export, /effort, /clear; not the system records of
// /rename or /color), each with `No code changes` or the next prompt's
// figures, and after a /clear of this run, first,
// `/resume <id> (previous session)` with nothing under it (live,
// 2026-12-28). Going back to before a command cuts at its record and
// puts the command in the prompt.
func TestRewindListsLocalCommands(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("session.checkpoints", map[string]any{"checkpoints": []map[string]any{
			{"turn_id": "t1", "input": "hello one", "status": "COMPLETED", "has_prompt": true, "first_seq": 5, "last_seq": 9},
			{"turn_id": "t2", "input": "hello two", "status": "COMPLETED", "has_prompt": true, "first_seq": 30, "last_seq": 34},
		}})
		l.Respond("session.rewind", map[string]any{"rewind_id": "rwd-2", "mode": "conversation", "items_hidden": 3, "prompt": ""})
	}, "session_rewind", "file_snapshots", "compaction", "rewind_to_item", "rewind_to_command")
	f.emit(localCommandEvent(f, "it-exp", "export", "x.txt", "Conversation exported to x.txt", ""))
	f.emit(localCommandEvent(f, "it-ren", "rename", "foo", "Session renamed to: foo", "system"))
	feature[rewindPrevious](f.m, "rewind.previous").of = map[string]string{f.m.s.ID(): "ses-before"}
	f.command("/rewind")
	scr := f.screen()
	want := []string{"    /resume ses-before (previous session)\n\n\n", "    hello one\n    No code changes\n", "    /export x.txt\n    No code changes\n", "    hello two\n", "  ❯ (current)"}
	at := 0
	for _, w := range want {
		i := strings.Index(scr[at:], w)
		if i < 0 {
			t.Fatalf("%q is missing or out of order:\n%s", w, scr)
		}
		at += i
	}
	if strings.Contains(scr, "    /rename") {
		t.Fatalf("a system record is listed:\n%s", scr)
	}
	f.key("up")
	f.key("up")
	f.mustContain("❯ /export x.txt")
	f.key("enter")
	f.mustContain("Restore to the point before you sent this message:", "│ /export x.txt", "The conversation goes back to before this message.")
	f.key("enter")
	var p map[string]any
	lastParams(t, f.link, "session.rewind", &p)
	if p["to_item_id"] != "it-exp" || p["to_turn_id"] != nil || p["position"] != "before" {
		t.Fatalf("params %+v", p)
	}
	if f.m.comp.Value() != "/export x.txt" {
		t.Fatalf("composer %q", f.m.comp.Value())
	}
}
