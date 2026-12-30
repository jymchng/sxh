package builtin

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// Claude Code 2.1.358 (live, 2026-12-30): a path with a null byte is
// refused before anything looks at it; then comes the limit of a session
// that works in a worktree, before a file that is not there, was not
// read, or is no notebook.
func TestNullByteAndWriteLimit(t *testing.T) {
	_, reg := testWorkspace(t)
	SetWriteLimit(reg, func(_ context.Context, sid, path string) string { return sid + " may not write " + path })
	ctx := tools.WithCall(context.Background(), tools.CallContext{SessionID: "s"})
	for _, c := range []struct{ tool, param, more string }{
		{"Read", "file_path", ""},
		{"Write", "file_path", `,"content":"x"`},
		{"Edit", "file_path", `,"old_string":"a","new_string":"a"`},
		{"NotebookEdit", "notebook_path", `,"new_source":"b"`},
	} {
		v := regGet(reg, c.tool).(tools.Validator)
		check := func(path string) string {
			return v.Validate(ctx, json.RawMessage(`{"`+c.param+`":"`+path+`"`+c.more+`}`))
		}
		if got, want := check(`/w/a\u0000b`), c.tool+" "+c.param+` cannot contain null bytes (\0). Remove the null byte and try again.`; got != want {
			t.Errorf("%s: %q, want %q", c.tool, got, want)
		}
		want := "s may not write /w/none.txt"
		if c.tool == "Read" {
			want = ""
		}
		if got := check("/w/none.txt"); got != want {
			t.Errorf("%s: %q, want %q", c.tool, got, want)
		}
	}
}
