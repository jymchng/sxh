package app

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// PERM-29 / PERM-37: the notice of blocked calls approved in /permissions
// as Claude Code 2.1.341 (live, captures/cc-2.1.341/retry-notice). Mid-turn
// the "At your next prompt" row stays where the dialog closed: the
// running turn's later rows come under it, and nothing (the turn's end,
// /model, the held grant landing, the next prompt) clears it or changes
// its words. The grant held for the next prompt draws nothing.
func TestRetryNoticeStaysWhereDialogClosed(t *testing.T) {
	f := newTUI4Fixture(t, nil)
	start := f.clock.Now()
	ev := f.ev("turn.started", map[string]any{"turn_id": "turn-1"})
	ev.Turn = &state.Turn{ID: "turn-1", SessionID: "ses-1", Input: "SLOW two please", Status: state.TurnRunning, StartedAt: &start, CreatedAt: start}
	user := f.ev("message.created", map[string]any{"item_id": "it-1", "turn_id": "turn-1", "type": state.ItemUser})
	user.Item = item("it-1", "turn-1", state.ItemUser, 1, map[string]any{"text": "SLOW two please"})
	f.emit(ev, user)

	calls := []string{"touch /tmp/retryn-b", "mkdir -p /tmp/retryn-a"}
	const next = "∷ At your next prompt, sxh will be told it may retry touch /tmp/retryn-b,"
	// The reply of permission.blocked.retry can come before the item:
	// nothing is drawn for it under the live text meanwhile (the tmux
	// e2e caught such a row under "Retry-slow-working.").
	f.emit(f.eph("message.delta", map[string]any{"turn_id": "turn-1", "delta": "Streaming-now.\n"}))
	f.send(blockedRetryMsg{})
	if scr := f.screen(); strings.Contains(scr, "may retry") {
		t.Fatalf("a row before the notice item landed:\n%s", scr)
	}
	notice := f.ev("message.created", map[string]any{"item_id": "it-n", "turn_id": "", "type": ItemLocalCommand})
	notice.Item = item("it-n", "", ItemLocalCommand, 2, map[string]any{
		"command": "permissions", "display": "displayOnly", "stdout": "At your next prompt, …",
		"retry": map[string]any{"calls": calls, "at_next_prompt": true},
	})
	f.emit(notice)
	f.mustContain(next)
	// The turn's live text comes under the notice, as in Claude Code.
	f.emit(f.eph("message.delta", map[string]any{"turn_id": "turn-1", "delta": "Streaming-now.\n"}))
	if scr := f.screen(); strings.Index(scr, next) < 0 || strings.Index(scr, "Streaming-now.") < strings.Index(scr, next) {
		t.Fatalf("the live text must come under the notice:\n%s", scr)
	}

	// The turn goes on: its answer comes under the notice.
	answer := f.ev("message.created", map[string]any{"item_id": "it-3", "turn_id": "turn-1", "type": state.ItemAssistant})
	answer.Item = item("it-3", "turn-1", state.ItemAssistant, 3, map[string]any{"text": "SLOWDONE"})
	end := start.Add(time.Minute)
	done := f.ev("turn.completed", map[string]any{"turn_id": "turn-1", "status": state.TurnCompleted})
	done.Turn = &state.Turn{ID: "turn-1", SessionID: "ses-1", Input: "SLOW two please", Status: state.TurnCompleted, StartedAt: &start, CompletedAt: &end, CreatedAt: start}
	// The held grant lands at the turn's end: no row.
	held := f.ev("message.created", map[string]any{"item_id": "it-g", "turn_id": "", "type": ItemLocalCommand})
	held.Item = item("it-g", "", ItemLocalCommand, 4, map[string]any{
		"command": "permissions", "display": "system", "stdout": "",
		"retry": map[string]any{"calls": calls, "text": "Permission granted for these exact commands only…", "at_next_prompt": true, "hidden": true},
	})
	model := f.ev("message.created", map[string]any{"item_id": "it-m", "turn_id": "", "type": ItemLocalCommand})
	model.Item = item("it-m", "", ItemLocalCommand, 5, map[string]any{"command": "model", "stdout": "Kept model as Opus 4.6"})
	f.emit(answer, done, held, model)

	scr := f.screen()
	prompt, row, ans, kept := strings.Index(scr, "❯ SLOW two please"), strings.Index(scr, next), strings.Index(scr, "SLOWDONE"), strings.Index(scr, "❯ /model")
	if prompt < 0 || row < prompt || ans < row || kept < ans {
		t.Fatalf("rows: prompt %d, notice %d, answer %d, /model %d:\n%s", prompt, row, ans, kept, scr)
	}
	if strings.Count(scr, "may retry") != 1 || strings.Contains(scr, "Permission granted") || strings.Contains(scr, "❯ /permissions") {
		t.Fatalf("mid-turn: one notice, no grant text, no /permissions record:\n%s", scr)
	}
}

// Idle, Claude Code 2.1.341 draws "∷ Told … may retry …" and then the
// /permissions record ("❯ /permissions", no output row); a retry's turn
// draws nothing more for its grant.
func TestRetryNoticeIdleRecord(t *testing.T) {
	f := newTUI4Fixture(t, nil)
	calls := []string{"touch /tmp/retryn-b", "mkdir -p /tmp/retryn-a"}
	notice := f.ev("message.created", map[string]any{"item_id": "it-n", "turn_id": "", "type": ItemLocalCommand})
	notice.Item = item("it-n", "", ItemLocalCommand, 1, map[string]any{
		"command": "permissions", "display": "displayOnly", "stdout": "Told sxh …",
		"retry": map[string]any{"calls": calls},
	})
	rec := f.ev("message.created", map[string]any{"item_id": "it-r", "turn_id": "", "type": ItemLocalCommand})
	rec.Item = item("it-r", "", ItemLocalCommand, 2, map[string]any{
		"command": "permissions", "stdout": "", "retry": map[string]any{"calls": calls, "record": true},
	})
	start := f.clock.Now()
	ev := f.ev("turn.started", map[string]any{"turn_id": "turn-r"})
	ev.Turn = &state.Turn{ID: "turn-r", SessionID: "ses-1", Input: "Permission granted…", Status: state.TurnRunning, StartedAt: &start, CreatedAt: start}
	user := f.ev("message.created", map[string]any{"item_id": "it-u", "turn_id": "turn-r", "type": state.ItemUser})
	user.Item = item("it-u", "turn-r", state.ItemUser, 3, map[string]any{
		"text": "Permission granted for these exact commands only…", "source": "system", "trigger": "permission_retry",
		"retry": map[string]any{"calls": calls, "drawn": true},
	})
	f.emit(notice, rec, ev, user)
	scr := f.screen()
	told, cmd := strings.Index(scr, "∷ Told sxh it may retry touch /tmp/retryn-b, mkdir -p /tmp/retryn-a. Auto mode"), strings.Index(scr, "❯ /permissions")
	if told < 0 || cmd < told {
		t.Fatalf("notice %d, record %d:\n%s", told, cmd, scr)
	}
	if strings.Count(scr, "may retry") != 1 || strings.Contains(scr, "Permission granted") || strings.Contains(scr, "(no content)") {
		t.Fatalf("idle retry rows:\n%s", scr)
	}
}
