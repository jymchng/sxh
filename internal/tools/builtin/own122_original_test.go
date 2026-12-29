package builtin

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// OWN-122: an Edit's and a Write's result carry the file's text before
// the change as Claude Code 2.1.358's originalFile has it: "\r\n" read
// as "\n", U+FEFF first for a file with a byte-order mark, "" for a
// file the Edit makes; and whether the new text ends with a newline.
func TestFileChangeCarriesTheOriginalText(t *testing.T) {
	ws, reg := testWorkspace(t)
	root := ws.Root()
	ctx := tools.WithCall(context.Background(), tools.CallContext{SessionID: "ses_own122_original"})
	change := func(name string, in map[string]any) map[string]any {
		t.Helper()
		b, _ := json.Marshal(in)
		res, err := regGet(reg, name).Execute(ctx, b)
		if err != nil || res.IsError {
			t.Fatalf("%s: %v %q", name, err, res.Output)
		}
		m, _ := res.Data["file_change"].(map[string]any)
		return m
	}
	putFile(t, root, "crlf.txt", []byte("one\r\ntwo\r\nthree\r\n"))
	putFile(t, root, "bom.txt", []byte("\xef\xbb\xbfbom line\nnext\n"))
	putFile(t, root, "nonl.txt", []byte("no newline"))
	putFile(t, root, "over.txt", []byte("a\r\nb\r\n"))
	putFile(t, root, "wide.txt", []byte("\xff\xfeh\x00i\x00\n\x00"))
	for _, c := range []struct {
		tool     string
		in       map[string]any
		original string
		newline  bool
	}{
		{"Edit", map[string]any{"file_path": "crlf.txt", "old_string": "two", "new_string": "TWO"}, "one\ntwo\nthree\n", true},
		{"Edit", map[string]any{"file_path": "bom.txt", "old_string": "bom line", "new_string": "BOM"}, "\ufeffbom line\nnext\n", true},
		{"Edit", map[string]any{"file_path": "nonl.txt", "old_string": "no newline", "new_string": "kept"}, "no newline", false},
		{"Edit", map[string]any{"file_path": "made.txt", "old_string": "", "new_string": "made\n"}, "", true},
		{"Write", map[string]any{"file_path": "over.txt", "content": "c\nd"}, "a\nb\n", false},
		{"Write", map[string]any{"file_path": "wide.txt", "content": "ho\n"}, "\ufeffhi\n", true},
	} {
		got := change(c.tool, c.in)
		if got["original"] != c.original || got["new_newline"] != c.newline {
			t.Errorf("%s %v: file_change %q, want original %q, new_newline %v", c.tool, c.in["file_path"], got, c.original, c.newline)
		}
	}
	// An empty file never read is filled as a file not seen.
	putFile(t, root, "empty.txt", nil)
	if got := change("Edit", map[string]any{"file_path": "empty.txt", "old_string": "", "new_string": "filled\n"}); got["unseen"] != true || got["nearby"] != "" || got["original"] != "" {
		t.Errorf("an empty file filled: %v", got)
	}
	if got := change("Write", map[string]any{"file_path": "fresh.txt", "content": "x\n"}); got != nil {
		t.Errorf("a Write that makes a file: %v", got)
	}
}
