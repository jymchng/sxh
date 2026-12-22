package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// OWN-106 (Claude Code 2.1.354, captures cc-2.1.354/print/
// prompt-hook.txt): a prompt a hook blocked goes back into the composer,
// a stopped one stays above the hook's notice; neither reads as an
// interruption.
func TestPromptHookInTranscript(t *testing.T) {
	seq := int64(100)
	emitItem := func(f *fixture, id, typ string, content map[string]any) {
		seq++
		b, _ := json.Marshal(content)
		e := f.ev("message.created", map[string]any{"item_id": id, "turn_id": "t1", "type": typ})
		e.Item = &state.Item{ID: id, SessionID: "ses-1", TurnID: "t1", Seq: seq, Type: typ, Content: b}
		f.emit(e)
	}
	for _, kind := range []string{"blocked", "stopped"} {
		f := newFixture(t, daemonlink.RoleController)
		f.turnStarted("t1", "FIRST hello")
		if kind == "stopped" {
			emitItem(f, "u1", state.ItemUser, map[string]any{"text": "FIRST hello"})
			emitItem(f, "c1", "context", map[string]any{"text": "<system-reminder>\nhook output\n</system-reminder>", "source": "prompt_hook"})
		}
		emitItem(f, "s1", state.ItemSystem, map[string]any{"text": "Operation " + kind + " by hook: rr", "level": "glyph_notice", "kind": "prompt_hook"})
		f.emit(f.ev("turn.cancelled", map[string]any{"turn_id": "t1", "status": "CANCELLED", "prompt_hook": kind}))
		view := f.screen()
		if strings.Contains(view, "Interrupted") || strings.Contains(view, "system-reminder") || !strings.Contains(view, "Operation "+kind+" by hook: rr") {
			t.Errorf("%s:\n%s", kind, view)
		}
		if got := f.m.comp.Value() == "FIRST hello"; got != (kind == "blocked") {
			t.Errorf("%s: composer %q", kind, f.m.comp.Value())
		}
	}
}

// The turn of a new session's first prompt can be known only from its
// end, without its input: the text sent is put back.
func TestBlockedPromptOfUnknownTurn(t *testing.T) {
	for _, endFirst := range []bool{true, false} {
		f := newFixture(t, daemonlink.RoleController)
		end := func() {
			f.emit(f.ev("turn.cancelled", map[string]any{"turn_id": "t9", "status": "CANCELLED", "prompt_hook": "blocked"}))
		}
		if endFirst {
			end()
		}
		f.m.submitDone(rpcMsg{tag: "FIRST hello", value: state.Turn{ID: "t9"}})
		if !endFirst {
			end()
		}
		if got := f.m.comp.Value(); got != "FIRST hello" {
			t.Errorf("end first %v: composer %q", endFirst, got)
		}
	}
}

// CLAUDE_CODE_SKIP_PROMPT_HISTORY: Up recalls nothing and a row above
// the mode line says that the session is not saved.
func TestUnsavedSession(t *testing.T) {
	f := newFixture(t, daemonlink.RoleController)
	f.m.o.Unsaved = "Transcript saving is off"
	if v := f.screen(); !strings.Contains(v, "⚠ Transcript saving is off") {
		t.Errorf("no warning:\n%s", v)
	}
}

// D354-32: a transcript that cannot be written shows above the mode line
// until it can (Claude Code 2.1.354, captures cc-2.1.354/transcript-unsaved).
func TestTranscriptHealthRow(t *testing.T) {
	f := newFixture(t, daemonlink.RoleController)
	send := func(h map[string]any) string {
		f.m.Update(daemonlink.EventsMsg{SessionID: "ses-1", Events: []state.Event{f.eph("session.transcript_health", h)}})
		return strings.Join(strings.Fields(f.screen()), " ")
	}
	for _, tc := range []struct {
		h    map[string]any
		want string
	}{
		{map[string]any{"state": "blocked", "dir": "~/.sxh/projects/-w"}, "⚠ Can't save this conversation's transcript · check for a file or broken link blocking any part of ~/.sxh/projects/-w"},
		{map[string]any{"state": "failing", "reason": "permission denied", "code": "EACCES"}, "⚠ Transcript writes are failing (permission denied — EACCES) · recent messages may be missing from the transcript file"},
	} {
		if v := send(tc.h); !strings.Contains(v, tc.want) {
			t.Errorf("want %q in\n%s", tc.want, v)
		}
	}
	if v := send(map[string]any{"state": "ok"}); strings.Contains(v, "ranscript") {
		t.Errorf("the warning stays:\n%s", v)
	}
}
