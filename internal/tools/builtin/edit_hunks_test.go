package builtin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

func numbered(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		b.WriteString("line ")
		b.WriteString(string(rune('a' + i - 1)))
		b.WriteString("\n")
	}
	return b.String()
}

func TestEditHunksLineNumbersAndContext(t *testing.T) {
	content := numbered(12) // line a … line l
	// A mid-line match on line 6 with a replacement adding one line.
	hunks := editHunks(content, "ne f", "ne F\nextra", false)
	if len(hunks) != 1 {
		t.Fatalf("hunks = %v", hunks)
	}
	h := hunks[0]
	if h["old_start"] != 3 || h["new_start"] != 3 {
		t.Fatalf("starts = %v %v", h["old_start"], h["new_start"])
	}
	wantOld := []string{"line c", "line d", "line e", "line f", "line g", "line h", "line i"}
	wantNew := []string{"line c", "line d", "line e", "line F", "extra", "line g", "line h", "line i"}
	if !reflect.DeepEqual(h["old_lines"], wantOld) || !reflect.DeepEqual(h["new_lines"], wantNew) {
		t.Fatalf("lines = %v / %v", h["old_lines"], h["new_lines"])
	}
}

func TestEditHunksFileEdgesAndNoTrailingNewline(t *testing.T) {
	hunks := editHunks("one\ntwo", "two", "2", false)
	if len(hunks) != 1 || hunks[0]["old_start"] != 1 ||
		!reflect.DeepEqual(hunks[0]["old_lines"], []string{"one", "two"}) ||
		!reflect.DeepEqual(hunks[0]["new_lines"], []string{"one", "2"}) {
		t.Fatalf("hunks = %v", hunks)
	}
	// Deleting whole lines, old_string ending in a newline.
	hunks = editHunks("a\nb\nc\n", "b\n", "", false)
	if !reflect.DeepEqual(hunks[0]["old_lines"], []string{"a", "b", "c"}) || !reflect.DeepEqual(hunks[0]["new_lines"], []string{"a", "c"}) {
		t.Fatalf("delete = %v", hunks)
	}
	if editHunks("abc", "zzz", "y", false) != nil || editHunks("abc", "", "y", false) != nil {
		t.Fatal("no match must give no hunks")
	}
}

func TestEditHunksReplaceAllMergesAndShifts(t *testing.T) {
	var lines []string
	for i := 1; i <= 30; i++ {
		lines = append(lines, "x")
	}
	lines[1], lines[3], lines[24] = "hit", "hit", "hit" // lines 2, 4, 25
	content := strings.Join(lines, "\n") + "\n"
	hunks := editHunks(content, "hit", "a\nb", true)
	if len(hunks) != 2 {
		t.Fatalf("hunks = %v", hunks)
	}
	// Lines 2 and 4 share one hunk (1…7); line 25 has its own (22…28),
	// shifted by the two lines the first hunk added.
	if hunks[0]["old_start"] != 1 || len(hunks[0]["old_lines"].([]string)) != 7 || len(hunks[0]["new_lines"].([]string)) != 9 {
		t.Fatalf("first = %v", hunks[0])
	}
	if hunks[1]["old_start"] != 22 || hunks[1]["new_start"] != 24 || len(hunks[1]["old_lines"].([]string)) != 7 {
		t.Fatalf("second = %v", hunks[1])
	}
	// Only the first occurrence without replace_all.
	if h := editHunks(content, "hit", "z", false); len(h) != 1 || len(h[0]["old_lines"].([]string)) != 5 {
		t.Fatalf("single = %v", h)
	}
	// Oversized hunks are omitted.
	big := strings.Repeat("y", maxEditHunkBytes)
	if editHunks("k\n", "k", big, false) != nil {
		t.Fatal("oversized hunks must be omitted")
	}
}

func TestEditFilePreviewAndResultData(t *testing.T) {
	ws, reg := testWorkspace(t)
	if err := ws.WriteFile("p.txt", []byte("1\n2\n3\n4\n5\n6\n7\n8\n")); err != nil {
		t.Fatal(err)
	}
	tool, err := reg.Get("Edit")
	if err != nil {
		t.Fatal(err)
	}
	pv, ok := tool.(tools.Previewer)
	if !ok {
		t.Fatal("Edit must implement tools.Previewer")
	}
	in := json.RawMessage(`{"path":"p.txt","old_string":"5","new_string":"five"}`)
	preview := pv.Preview(context.Background(), in)
	edit, _ := preview["edit"].(map[string]any)
	if edit == nil || edit["path"] != "p.txt" || edit["replacements"] != 1 {
		t.Fatalf("preview = %v", preview)
	}
	if pv.Preview(context.Background(), json.RawMessage(`{"path":"p.txt","old_string":"absent","new_string":"x"}`)) != nil {
		t.Fatal("preview of an edit that does not apply must be nil")
	}
	// A file outside the working directories has its preview too, as
	// Claude Code shows the diff in that prompt (PERM-22).
	outside := filepath.Join(t.TempDir(), "o.txt")
	if err := os.WriteFile(outside, []byte("a\nb\nc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	oin, _ := json.Marshal(map[string]any{"path": outside, "old_string": "b", "new_string": "B"})
	if e, _ := pv.Preview(context.Background(), oin)["edit"].(map[string]any); e == nil || e["path"] != outside || e["replacements"] != 1 {
		t.Fatalf("outside preview = %v", pv.Preview(context.Background(), oin))
	}
	res, err := tool.Execute(context.Background(), in)
	if err != nil || res.IsError {
		t.Fatalf("edit: %+v %v", res, err)
	}
	if !reflect.DeepEqual(res.Data["edit"], preview["edit"]) {
		t.Fatalf("result edit %v differs from the preview %v", res.Data["edit"], preview["edit"])
	}
	hunks := res.Data["edit"].(map[string]any)["hunks"].([]map[string]any)
	if hunks[0]["old_start"] != 2 || !reflect.DeepEqual(hunks[0]["new_lines"], []string{"2", "3", "4", "five", "6", "7", "8"}) {
		t.Fatalf("hunks = %v", hunks)
	}
}

// A Write over an existing file carries the file's lines before and
// after as edit hunks, so that a client draws it as the edit it amounts
// to (Claude Code 2.1.358: "Added 2 lines, removed 1 line" and the
// diff). A new file and an unchanged one carry none.
func TestWriteOverExistingCarriesHunks(t *testing.T) {
	_, reg := testWorkspace(t)
	if res := run(t, reg, "Write", `{"path":"w.txt","content":"one\ntwo\nthree\n"}`); res.Data["edit"] != nil {
		t.Fatalf("a new file has hunks: %v", res.Data["edit"])
	}
	res := run(t, reg, "Write", `{"path":"w.txt","content":"one\n2\nthree\nfour\n"}`)
	edit, _ := res.Data["edit"].(map[string]any)
	hunks, _ := edit["hunks"].([]map[string]any)
	if len(hunks) != 1 || hunks[0]["old_start"] != 1 ||
		!reflect.DeepEqual(hunks[0]["old_lines"], []string{"one", "two", "three"}) ||
		!reflect.DeepEqual(hunks[0]["new_lines"], []string{"one", "2", "three", "four"}) {
		t.Fatalf("hunks = %v", res.Data["edit"])
	}
	if res := run(t, reg, "Write", `{"path":"w.txt","content":"one\n2\nthree\nfour\n"}`); res.Data["edit"] != nil {
		t.Fatalf("an unchanged file has hunks: %v", res.Data["edit"])
	}
}

// The preview of a Write over a file carries the same hunks, for the
// prompt's diff; a new file has no preview.
func TestWritePreviewOfExistingFile(t *testing.T) {
	_, reg := testWorkspace(t)
	run(t, reg, "Write", `{"path":"p.txt","content":"one\ntwo\n"}`)
	pv := regGet(reg, "Write").(tools.Previewer)
	got := pv.Preview(context.Background(), json.RawMessage(`{"path":"p.txt","content":"one\n2\n"}`))
	edit, _ := got["edit"].(map[string]any)
	hunks, _ := edit["hunks"].([]map[string]any)
	if len(hunks) != 1 || !reflect.DeepEqual(hunks[0]["old_lines"], []string{"one", "two"}) || !reflect.DeepEqual(hunks[0]["new_lines"], []string{"one", "2"}) {
		t.Fatalf("preview = %v", got)
	}
	if got := pv.Preview(context.Background(), json.RawMessage(`{"path":"new.txt","content":"x\n"}`)); got != nil {
		t.Fatalf("a new file has a preview: %v", got)
	}
}

// The hunks of a Write over a file with a byte-order mark, in the
// prompt and in the result, are those of its text: the mark is kept in
// the file and is no change.
func TestWriteHunksWithoutByteOrderMark(t *testing.T) {
	const in = `{"path":"m.txt","content":"one\n2\n"}`
	for name, raw := range map[string]string{
		"utf8":    "\xef\xbb\xbfone\ntwo\n",
		"utf16le": "\xff\xfeo\x00n\x00e\x00\n\x00t\x00w\x00o\x00\n\x00",
	} {
		t.Run(name, func(t *testing.T) {
			ws, reg := testWorkspace(t)
			if err := os.WriteFile(filepath.Join(ws.Root(), "m.txt"), []byte(raw), 0o600); err != nil {
				t.Fatal(err)
			}
			preview := regGet(reg, "Write").(tools.Previewer).Preview(context.Background(), json.RawMessage(in))
			res := run(t, reg, "Write", in)
			for where, data := range map[string]map[string]any{"preview": preview, "result": res.Data} {
				edit, _ := data["edit"].(map[string]any)
				hunks, _ := edit["hunks"].([]map[string]any)
				if len(hunks) != 1 || !reflect.DeepEqual(hunks[0]["old_lines"], []string{"one", "two"}) {
					t.Fatalf("%s = %v", where, data)
				}
			}
		})
	}
}
