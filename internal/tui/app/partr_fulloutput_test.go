package app

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// truncatedShellTurn emits a finished turn whose shell result carries the
// model-visible excerpt (lines 1–5) and an artifact with all 40 lines.
func truncatedShellTurn(f *fixture) {
	start := f.clock.Now()
	st := f.ev("turn.started", map[string]any{"turn_id": "turn-1"})
	st.Turn = &state.Turn{ID: "turn-1", SessionID: "ses-1", Input: "count", Status: state.TurnRunning, StartedAt: &start, CreatedAt: start}
	call := f.ev("message.created", map[string]any{"item_id": "c-1", "turn_id": "turn-1", "type": state.ItemToolCall})
	call.Item = item("c-1", "turn-1", state.ItemToolCall, 2, map[string]any{"call_id": "k1", "name": "execute_shell", "arguments": map[string]any{"command": "seq 1 40"}})
	res := f.ev("message.created", map[string]any{"item_id": "r-1", "turn_id": "turn-1", "type": state.ItemToolResult})
	res.Item = item("r-1", "turn-1", state.ItemToolResult, 3, map[string]any{
		"call_id": "k1", "output": "1\n2\n3\n4\n5\n[output truncated]", "is_error": false,
		"truncated": true, "full_size": 111, "artifact": map[string]any{"id": "art_1", "size": 111},
	})
	end := start.Add(3 * time.Second)
	done := f.ev("turn.completed", map[string]any{"turn_id": "turn-1", "status": state.TurnCompleted})
	done.Turn = &state.Turn{ID: "turn-1", Status: state.TurnCompleted, StartedAt: &start, CompletedAt: &end}
	f.emit(st, call, res, done)
}

func seqText(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "%d\n", i)
	}
	return b.String()
}

// REND-07: the collapsed view never fetches; transcript mode pages the
// artifact in (base64 pages split anywhere are joined before decoding)
// and shows the whole output in place of the excerpt.
func TestFullOutputFetchedOnExpand(t *testing.T) {
	link := newScriptLink("artifacts_read")
	full := []byte(seqText(40))
	link.on("artifact.get", func(p map[string]any) (any, error) {
		off := int(p["offset"].(float64))
		end := min(off+37, len(full)) // pages cut mid-line
		return map[string]any{"length": end - off, "encoding": "base64", "data": base64.StdEncoding.EncodeToString(full[off:end]), "eof": end == len(full)}, nil
	})
	f := newFixtureWith(t, fixtureOpts{link: link})
	truncatedShellTurn(f)
	f.screen()
	f.send(fullOutputCheckMsg{})
	if n := len(link.callsTo("artifact.get")); n != 0 {
		t.Fatalf("a collapsed call fetched its output (%d calls)", n)
	}
	f.key("ctrl+o")
	f.screen()
	f.send(fullOutputCheckMsg{})
	if n := len(link.callsTo("artifact.get")); n != 3 {
		t.Fatalf("want 3 pages, got %d", n)
	}
	scr := f.screen()
	if !strings.Contains(scr, "     40") || strings.Contains(scr, "[output truncated]") {
		t.Fatalf("transcript mode shows the full output:\n%s", scr)
	}
	// Fetched once.
	f.send(fullOutputCheckMsg{})
	if n := len(link.callsTo("artifact.get")); n != 3 {
		t.Fatalf("refetched: %d calls", n)
	}
}

// A click expands one block; its output is fetched. A failure is shown,
// not retried, and the excerpt stays.
func TestFullOutputClickAndFailure(t *testing.T) {
	link := newScriptLink("artifacts_read")
	link.on("artifact.get", func(map[string]any) (any, error) { return nil, errors.New("unknown artifact") })
	f := newFixtureWith(t, fixtureOpts{link: link})
	f.m.o.Term.Mouse, f.m.o.Term.MouseClicks = true, true
	truncatedShellTurn(f)
	// The shell command folds into a group (REND-24); a click on the
	// group expands it and its call's output is fetched.
	click(f, 4, rowOf(f, "Ran 1 shell command"))
	f.screen()
	f.send(fullOutputCheckMsg{})
	scr := f.screen()
	if len(link.callsTo("artifact.get")) != 1 || !strings.Contains(scr, "Full output unavailable: unknown artifact") || !strings.Contains(scr, "     5") {
		t.Fatalf("failed fetch:\n%s", scr)
	}
	f.send(fullOutputCheckMsg{})
	if len(link.callsTo("artifact.get")) != 1 {
		t.Fatal("a failed fetch is not retried on every frame")
	}
}

// No fetch without the artifacts_read feature.
func TestFullOutputNeedsFeature(t *testing.T) {
	link := newScriptLink()
	link.on("artifact.get", func(map[string]any) (any, error) { return nil, errors.New("unexpected") })
	f := newFixtureWith(t, fixtureOpts{link: link})
	truncatedShellTurn(f)
	f.key("ctrl+o")
	f.screen()
	f.send(fullOutputCheckMsg{})
	if len(link.callsTo("artifact.get")) != 0 {
		t.Fatal("fetched without artifacts_read")
	}
}
