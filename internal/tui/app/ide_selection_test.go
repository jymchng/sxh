package app

import (
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// 01:104: Claude Code's pill texts for the editor selection.
func TestIDEPill(t *testing.T) {
	for _, c := range []struct {
		sel  *daemonlink.IDESelection
		want string
	}{
		{nil, ""},
		{&daemonlink.IDESelection{FilePath: "/w/a.txt", Text: "x\ny\n", LineStart: 2, LineCount: 2}, "[⧉ 2 lines selected] "},
		{&daemonlink.IDESelection{FilePath: "/w/a.txt", Text: "x", LineStart: 2, LineCount: 1}, "[⧉ 1 line selected] "},
		{&daemonlink.IDESelection{FilePath: "/w/a.txt"}, "[⧉ In a.txt] "},
		{&daemonlink.IDESelection{FilePath: "/w/x]y.txt"}, "[⧉ In x)y.txt] "},
		{&daemonlink.IDESelection{FilePath: "/w/a-very-long-file-name-for-the-pill.txt"}, "[⧉ In a-very-long…or-the-pill.txt] "},
	} {
		if got := idePill(c.sel); got != c.want {
			t.Errorf("idePill(%+v) = %q, want %q", c.sel, got, c.want)
		}
	}
}

// D349-16, D349-17 (Claude Code 2.1.349): the editor's selection stays
// in the prompt when other MCP servers reload, and a prompt queued
// behind a running turn carries the selection shown when it was sent,
// not one the editor sends later.
func TestIDESelectionSurvivesReloadAndQueues(t *testing.T) {
	link := newScriptLink("turn_queue", "ide_selection")
	var sent []*daemonlink.IDESelection
	link.SubmitFn = func(sid, input string, o daemonlink.SubmitOptions) (state.Turn, error) {
		sent = append(sent, o.IDESelection)
		return state.Turn{ID: "t2", SessionID: sid, Status: state.TurnPending, Input: input}, nil
	}
	f := newFixtureWith(t, fixtureOpts{link: link})
	sel := func(path string) {
		f.emit(f.eph("ide.selection_changed", map[string]any{"file_path": path, "text": "x\ny\n", "line_start": 2, "line_count": 2}))
	}
	sel("/home/dev/src/calc/a.txt")
	f.emit(f.eph("mcp.status_changed", map[string]any{"server": "github", "status": "pending"}))
	if f.m.ideShown() == nil {
		t.Fatal("another server's reload took the selection away")
	}
	f.turnStarted("t1", "work")
	f.typeText("explain")
	f.key("enter")
	sel("/home/dev/src/calc/b.txt")
	if len(sent) != 1 || sent[0] == nil || sent[0].FilePath != "/home/dev/src/calc/a.txt" {
		t.Fatalf("queued prompt's selections: %+v", sent)
	}
}
