package builtin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// OWN-139 (Claude Code 2.1.358, live, 2026-12-30): an empty file that was
// written or read before keeps its "file state is current" note through an
// Edit, a Write over an empty file creates it, and Edit names a similar
// file as Read does.
func TestEmptyFilesAndSimilarNames(t *testing.T) {
	ws, reg := testWorkspace(t)
	root := ws.Root()
	const current = "(file state is current in your context \u2014 no need to Read it back)"
	step := func(tool, in, want string) {
		t.Helper()
		ctx := tools.WithCall(context.Background(), tools.CallContext{SessionID: "ses_own139"})
		res, err := regGet(reg, tool).Execute(ctx, json.RawMessage(in))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(res.Output, want) {
			t.Errorf("%s %s: %q, want %q in it", tool, in, res.Output, want)
		}
	}
	step("Write", `{"file_path":"e.txt","content":""}`, "File created successfully")
	step("Edit", `{"file_path":"e.txt","old_string":"","new_string":"new\n"}`, current)
	step("Edit", `{"file_path":"e.txt","old_string":"new","new_string":"old"}`, current)
	for _, n := range []string{"read.txt", "over.txt"} {
		if err := os.WriteFile(filepath.Join(root, n), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		step("Read", `{"file_path":"`+n+`"}`, "contents are empty")
	}
	step("Edit", `{"file_path":"read.txt","old_string":"","new_string":"q\n"}`, current)
	step("Write", `{"file_path":"over.txt","content":"a\n"}`, "File created successfully")
	step("Edit", `{"file_path":"e.md","old_string":"a","new_string":"b"}`, "Did you mean "+filepath.Join(root, "e.txt")+"?")
}
