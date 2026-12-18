package transcript

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// Tool calls at a permission prompt and refused there with Esc, as Claude
// Code 2.1.341 draws them (live, docs/cc-parity/captures/cc-2.1.341/
// tool-approval): the file tools name their file relative to the
// workspace from Claude Code's file_path argument; a waiting call is its
// header alone (no "Waiting for approval…" row); a Read refused with Esc
// still counts as read; an MCP call that did not run shows its tool and
// arguments.
func TestToolApprovalForms341(t *testing.T) {
	waiting := func(name string, args map[string]any) string {
		m := New()
		f := newFx(t).withModel(m)
		f.at = t0.Add(-time.Minute)
		f.startTurn("T1", "go")
		f.call("T1", "c1", name, args)
		f.permission("permission.requested", "a1", "T1", name, "c1", "")
		return screenText(m, f.s, 80, 12, opts())
	}
	ws := "/home/dev/src/calc/"
	for _, c := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"Write", map[string]any{"file_path": ws + "note.txt", "content": "hi\n"}, "Write(note.txt)\n\n"},
		{"Edit", map[string]any{"file_path": ws + "edit.txt", "old_string": "one", "new_string": "two"}, "Update(edit.txt)\n\n"},
		{"Write", map[string]any{"path": "old.txt", "content": "hi\n"}, "Write(old.txt)\n\n"}, // a call stored before 0.1.35
	} {
		scr := waiting(c.name, c.args)
		if !strings.Contains(scr, c.want) || strings.Contains(scr, "Waiting for approval") {
			t.Errorf("%s waiting:\n%s", c.name, scr)
		}
	}
	if scr := waiting("Read", map[string]any{"file_path": "/etc/hostname"}); !strings.Contains(scr, "Reading /etc/hostname\n  ⎿ \u00a0/etc/hostname") {
		t.Errorf("Read waiting:\n%s", scr)
	}

	refused := func(name string, args map[string]any) string {
		m := New()
		f := newFx(t).withModel(m)
		f.at = t0.Add(-time.Minute)
		f.startTurn("T1", "go")
		f.call("T1", "c1", name, args)
		f.permission("permission.requested", "a1", "T1", name, "c1", "")
		f.permission("permission.denied", "a1", "T1", name, "c1", "")
		f.result("T1", "c1", "permission denied", true)
		f.finish("T1", state.TurnCancelled, "cancelled")
		return screenText(m, f.s, 80, 12, opts())
	}
	if scr := refused("Read", map[string]any{"file_path": "/etc/hostname"}); !strings.Contains(scr, "  Read 1 file\n  ⎿ \u00a0Interrupted") || strings.Contains(scr, "Did not run") {
		t.Errorf("Read refused:\n%s", scr)
	}
	if scr := refused("mcp__demo__echo", map[string]any{"text": "hello"}); !strings.Contains(scr, "  Did not run 1 call\n  ⎿ \u00a0demo - echo (MCP)(text: \"hello\")\n  ⎿ \u00a0Interrupted") {
		t.Errorf("MCP refused:\n%s", scr)
	}
	if scr := refused("Write", map[string]any{"file_path": ws + "note.txt", "content": "hi\n"}); !strings.Contains(scr, "Write(note.txt)") || !strings.Contains(scr, "Rejected write to note.txt") {
		t.Errorf("Write refused:\n%s", scr)
	}
}

// A tool marked HiddenUntilDone (AskUserQuestion) has no row while its
// call waits or runs (Claude Code 2.1.341, live: the question pane opens
// under the prompt alone); the detailed view still lists it.
func TestHiddenUntilDone(t *testing.T) {
	RegisterTool("ask_test", ToolRenderer{Title: "Question", HiddenUntilDone: true})
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "ask me")
	f.call("T1", "c1", "ask_test", map[string]any{"q": "x"})
	f.toolStarted("T1", "c1", "ask_test")
	if scr := screenText(m, f.s, 80, 12, opts()); strings.Contains(scr, "Question") {
		t.Fatalf("shown while running:\n%s", scr)
	}
	d := opts()
	d.Detailed = true
	if scr := screenText(m, f.s, 80, 12, d); !strings.Contains(scr, "Question") {
		t.Fatalf("not in the detailed view:\n%s", scr)
	}
	f.result("T1", "c1", "answered", false)
	f.toolEnded("T1", "c1", "ask_test", false)
	if scr := screenText(m, f.s, 80, 12, opts()); !strings.Contains(scr, "Question") {
		t.Fatalf("not shown once done:\n%s", scr)
	}
}
