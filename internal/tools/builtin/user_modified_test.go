package builtin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// amendGate approves every call as who, with another input when set.
type amendGate struct {
	who   string
	input map[string]any
}

func (g *amendGate) Check(ctx context.Context, _ tools.CheckRequest) (bool, string, error) {
	if g.input != nil {
		raw, _ := json.Marshal(g.input)
		tools.SetUpdatedInput(ctx, raw)
	}
	return true, "decided by " + g.who, nil
}

// TestUserModifiedNotes (Claude Code 2.1.337's userModified, bundle
// mapToolResultToToolResultBlockParam of Edit and Write): when the
// person who approves a call changes what it does, the model is told,
// and the "file state is current" note is left out. An input that does
// the same (the whole file, as the editor's diff answers), or one a hook
// or a permission prompt tool gave, is not the user's change.
func TestUserModifiedNotes(t *testing.T) {
	ws, reg := testWorkspace(t)
	p := filepath.Join(ws.Root(), "a.txt")
	const session = "ses_modified"
	t.Cleanup(func() { ForgetFileReads(session) })
	run := func(g *amendGate, name string, in map[string]any) string {
		t.Helper()
		raw, _ := json.Marshal(in)
		res, err := tools.NewExecutor(reg, g, 0, nil, nil).ExecuteCall(context.Background(), tools.Call{SessionID: session, Name: name, Input: raw})
		if err != nil || res.IsError {
			t.Fatalf("%s: %+v, %v", name, res, err)
		}
		return res.Output
	}
	file := func() string { b, _ := os.ReadFile(p); return string(b) }

	out := run(&amendGate{who: "cli-1", input: map[string]any{"file_path": "a.txt", "content": "one\nTWO\n"}}, "Write", map[string]any{"file_path": "a.txt", "content": "one\ntwo\n"})
	if out != "File created successfully at: a.txt The user modified your proposed content before accepting it." || file() != "one\nTWO\n" {
		t.Fatalf("write created, modified: %q (file %q)", out, file())
	}
	out = run(&amendGate{who: "ide", input: map[string]any{"file_path": "a.txt", "content": "1\n2\n"}}, "Write", map[string]any{"file_path": "a.txt", "content": "x\n"})
	if out != "The file a.txt has been updated successfully. The user modified your proposed content before accepting it." {
		t.Fatalf("write updated, modified: %q", out)
	}
	// The same content: nothing to tell.
	out = run(&amendGate{who: "ide", input: map[string]any{"file_path": "a.txt", "content": "1\n2\n3\n"}}, "Write", map[string]any{"file_path": "a.txt", "content": "1\n2\n3\n"})
	if out != "The file a.txt has been updated successfully."+noteStateCurrent {
		t.Fatalf("write, same input: %q", out)
	}

	// Edit: the whole file replaced with what the edit would give is
	// the same edit.
	out = run(&amendGate{who: "ide", input: map[string]any{"file_path": "a.txt", "old_string": "1\n2\n3\n", "new_string": "1\ntwo\n3\n", "replace_all": false}},
		"Edit", map[string]any{"file_path": "a.txt", "old_string": "2", "new_string": "two"})
	if out != "The file a.txt has been updated successfully."+noteStateCurrent || file() != "1\ntwo\n3\n" {
		t.Fatalf("edit, equivalent input: %q (file %q)", out, file())
	}
	out = run(&amendGate{who: "ide", input: map[string]any{"file_path": "a.txt", "old_string": "1\ntwo\n3\n", "new_string": "1\nTWO!\n3\n", "replace_all": false}},
		"Edit", map[string]any{"file_path": "a.txt", "old_string": "two", "new_string": "deux"})
	if out != "The file a.txt has been updated successfully.  The user modified your proposed changes before accepting them. ." || file() != "1\nTWO!\n3\n" {
		t.Fatalf("edit, modified: %q (file %q)", out, file())
	}
	out = run(&amendGate{who: "cli-1", input: map[string]any{"file_path": "a.txt", "old_string": "1", "new_string": "9", "replace_all": true}},
		"Edit", map[string]any{"file_path": "a.txt", "old_string": "3", "new_string": "4", "replace_all": true})
	if out != "The file a.txt has been updated.  The user modified your proposed changes before accepting them. . All occurrences were successfully replaced." {
		t.Fatalf("edit replace_all, modified: %q", out)
	}
	// A hook's or a prompt tool's input is not the user's.
	for _, who := range []string{"hook:PermissionRequest", "tool:mcp__p__ask"} {
		out = run(&amendGate{who: who, input: map[string]any{"file_path": "a.txt", "content": who}}, "Write", map[string]any{"file_path": "a.txt", "content": "x"})
		if out != "The file a.txt has been updated successfully."+noteStateCurrent || file() != who {
			t.Fatalf("%s: %q (file %q)", who, out, file())
		}
	}
}
