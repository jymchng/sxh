package builtin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// OWN-122, Claude Code 2.1.358 (live, parity scenarios oddedit step 36
// and oddedit2 steps 18, 69, 70): the read state is kept by the path
// the tool was given, so a file read through a link and edited by its
// own name is edited as a file never read; and an Edit that puts a
// "\r\n" into a file with "\n" line ends leaves the file not seen in
// full for the Edits after it.
func TestReadStateByGivenPathAndCRInLF(t *testing.T) {
	ws, reg := testWorkspace(t)
	root := ws.Root()
	ctx := tools.WithCall(context.Background(), tools.CallContext{SessionID: "ses_own122_state"})
	call := func(name string, in map[string]any) tools.Result {
		t.Helper()
		b, _ := json.Marshal(in)
		res, err := regGet(reg, name).Execute(ctx, b)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return res
	}
	putFile(t, root, "notes.txt", []byte("alpha line\nsecond line\nthird line\n"))
	if err := os.Symlink("notes.txt", filepath.Join(root, "link.txt")); err != nil {
		t.Fatal(err)
	}
	call("Read", map[string]any{"file_path": "link.txt"})
	res := call("Edit", map[string]any{"file_path": "notes.txt", "old_string": "third", "new_string": "3rd"})
	if res.IsError || strings.Contains(res.Output, noteStateCurrent) || !strings.Contains(res.Output, unseenEditHead) {
		t.Errorf("Edit by its own name after a Read through a link: %q", res.Output)
	}
	// Read by the same name: the Edit after it has the note.
	call("Read", map[string]any{"file_path": "notes.txt"})
	res = call("Edit", map[string]any{"file_path": filepath.Join(root, "notes.txt"), "old_string": "alpha", "new_string": "al\r\npha"})
	if res.IsError || !strings.HasSuffix(res.Output, noteStateCurrent) {
		t.Errorf("Edit that writes \\r\\n: %q", res.Output)
	}
	res = call("Edit", map[string]any{"file_path": "notes.txt", "old_string": "second line", "new_string": "2nd"})
	if res.IsError || strings.Contains(res.Output, noteStateCurrent) || !strings.Contains(res.Output, unseenEditHead) {
		t.Errorf("Edit after a \\r\\n went into an LF file: %q", res.Output)
	}
	// A CRLF file takes "\r\n" and stays seen.
	putFile(t, root, "crlf.txt", []byte("one\r\ntwo\r\n"))
	call("Read", map[string]any{"file_path": "crlf.txt"})
	call("Edit", map[string]any{"file_path": "crlf.txt", "old_string": "one", "new_string": "ONE\r\nmore"})
	res = call("Edit", map[string]any{"file_path": "crlf.txt", "old_string": "two", "new_string": "TWO"})
	if res.IsError || !strings.HasSuffix(res.Output, noteStateCurrent) {
		t.Errorf("Edit of a CRLF file after an Edit with \\r\\n: %q", res.Output)
	}
}

// OWN-122, Claude Code 2.1.358 (live, oddedit2 steps 20-27, oddedit
// step 51): the conversation keeps a Write's content and an Edit's
// new_string without the blanks that end their lines, except for
// Markdown; the other members and their order stay.
func TestRecordedInputDropsTrailingBlanks(t *testing.T) {
	for _, c := range []struct{ tool, in, want string }{
		{"Write", `{"file_path":"/w/a.txt","content":"x   \ny\t\n"}`, `{"file_path":"/w/a.txt","content":"x\ny\n"}`},
		{"Write", `{"content":"x   \n<b>","file_path":"/w/a.txt"}`, `{"content":"x\n<b>","file_path":"/w/a.txt"}`},
		{"Write", `{"file_path":"/w/a.md","content":"x   \ny\t\n"}`, `{"file_path":"/w/a.md","content":"x   \ny\t\n"}`},
		{"Edit", `{"file_path":"/w/a.txt","old_string":"y ","new_string":"z  \nw \t","replace_all":false}`, `{"file_path":"/w/a.txt","old_string":"y ","new_string":"z\nw","replace_all":false}`},
		{"Edit", `{"file_path":"/w/a.txt","old_string":"y","new_string":"z"}`, `{"file_path":"/w/a.txt","old_string":"y","new_string":"z"}`},
		{"Bash", `{"command":"echo   "}`, `{"command":"echo   "}`},
		{"Write", `[1]`, `[1]`},
	} {
		if got := string(tools.RecordedInput(c.tool, json.RawMessage(c.in))); got != c.want {
			t.Errorf("%s %s\n got %s\nwant %s", c.tool, c.in, got, c.want)
		}
	}
}

// OWN-122, Claude Code 2.1.358 (live, oddsearch step 16): Grep's -i
// given as the string "true" is kept as that string.
func TestGrepCaseFlagStringIsKept(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{"-i":{"type":"boolean"},"-n":{"type":"boolean"},"pattern":{"type":"string"}},"required":["pattern"]}`)
	got := string(tools.ReplayedInput("Grep", schema, json.RawMessage(`{"-i":"true","pattern":"alpha"}`)))
	if got != `{"-i":"true","pattern":"alpha"}` {
		t.Errorf("kept as %s", got)
	}
}

// OWN-122: bytes that are not UTF-8 read as a JavaScript TextDecoder
// reads them (Claude Code 2.1.358, live, oddedit2 step 56: FE FF is two
// U+FFFD).
func TestLossyUTF8(t *testing.T) {
	for in, want := range map[string]string{
		"\xfe\xff\x00h":        "\ufffd\ufffd\x00h",
		"caf\xe9 au":           "caf\ufffd au",
		"a\xe2\x82z":           "a\ufffdz",           // a sequence cut short: one
		"a\xe2\x82":            "a\ufffd",            // at the end too
		"\xf0\x9f\x98":         "\ufffd",             // three of four bytes
		"\x80\x80":             "\ufffd\ufffd",       // continuation bytes alone
		"\xc0\xaf":             "\ufffd\ufffd",       // an overlong form
		"\xed\xa0\x80":         "\ufffd\ufffd\ufffd", // a surrogate in UTF-8
		"ok \u00e9 \U0001F600": "ok \u00e9 \U0001F600",
	} {
		if got := lossyUTF8(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

// OWN-122, Claude Code 2.1.358 (live, parity runs oddedit, oddedit2):
// an Edit of a file the session has not seen that only takes whole
// lines off the file's end lists no lines; the result's data says the
// file was unseen and which lines were listed, and a Write over a file
// says whether the file ended in a newline.
func TestUnseenEditDataAndEndOfFile(t *testing.T) {
	ws, reg := testWorkspace(t)
	root := ws.Root()
	ctx := tools.WithCall(context.Background(), tools.CallContext{SessionID: "ses_own122_unseen"})
	call := func(name string, in map[string]any) tools.Result {
		t.Helper()
		b, _ := json.Marshal(in)
		res, err := regGet(reg, name).Execute(ctx, b)
		if err != nil || res.IsError {
			t.Fatalf("%s: %v %q", name, err, res.Output)
		}
		return res
	}
	data := func(res tools.Result) map[string]any {
		return res.Data
	}
	putFile(t, root, "notes.txt", []byte("al\npha line\nsecond line\nthird line\n"))
	res := call("Edit", map[string]any{"file_path": "notes.txt", "old_string": "third line\n", "new_string": ""})
	change := func(res tools.Result) map[string]any {
		m, _ := res.Data["file_change"].(map[string]any)
		return m
	}
	if _, listed := change(res)["nearby"]; strings.Contains(res.Output, unseenEditHead) || change(res)["unseen"] != true || listed {
		t.Errorf("lines taken off the end: %q %v", res.Output, data(res))
	}
	res = call("Edit", map[string]any{"file_path": "notes.txt", "old_string": "second line", "new_string": ""})
	if near, _ := change(res)["nearby"].(string); !strings.HasSuffix(res.Output, near) || !strings.HasPrefix(near, unseenEditHead) || change(res)["unseen"] != true {
		t.Errorf("a part of a line taken out: %q %v", res.Output, data(res))
	}
	for _, c := range []struct {
		content, old, repl string
		want               bool
	}{
		{"a\nb\nc\n", "c\n", "", true},
		{"a\nb\nc\n", "b\nc\n", "", true},
		{"a\nb\nc\n", "a\nb\nc\n", "", false}, // nothing is left
		{"a\nb\nc\n", "b\n", "", false},       // not the end
		{"a\nbc\n", "c\n", "", false},         // not a whole line
		{"a\nb\nc\n", "c\n", "C\n", false},
	} {
		if got := unseenEditAtEnd(c.content, c.old, c.repl); got != c.want {
			t.Errorf("unseenEditAtEnd(%q, %q, %q) = %v", c.content, c.old, c.repl, got)
		}
	}
	// A Write over a file.
	putFile(t, root, "w.txt", []byte("secret\n"))
	call("Read", map[string]any{"file_path": "w.txt"})
	if d := data(call("Write", map[string]any{"file_path": "w.txt", "content": "x"})); change(tools.Result{Data: d})["old_newline"] != true || d["edit"] == nil {
		t.Errorf("Write over a file: %v", d)
	}
}

// OWN-122: the limit an over-large Read of a range is told to use, with
// the numbers Claude Code 2.1.358 gave (live, probe rb of round 5), and
// the sentence around it.
func TestOverLargeRangeNamesALimit(t *testing.T) {
	seq := func(from, to int, tail string) []string {
		var out []string
		for i := from; i <= to; i++ {
			out = append(out, strconv.Itoa(i)+tail)
		}
		return out
	}
	wide := make([]string, 300)
	for i := range wide {
		wide[i] = strings.Repeat("word ", 100)
	}
	for _, c := range []struct {
		name   string
		lines  []string
		tokens int
		want   int
	}{
		{"30000 numbers", seq(1, 30000, ""), 50743, 13639},
		{"from 10000, 20000 lines", seq(10000, 29999, ""), 36019, 11799},
		{"from 5000, 20000 lines", seq(5000, 24999, ""), 34769, 12547},
		{"from 1, 20000 lines", seq(1, 20000, ""), 33243, 13452},
		{"300 wide lines", wide, 38669, 164},
		{"200 wide lines", wide[:200], 26119, 162},
		{"9000 lines", seq(1, 9000, " abcdefghij klmnopqrst uvwxyz"), 79492, 2429},
		{"from 3000, 6000 lines", seq(3000, 8999, " abcdefghij klmnopqrst uvwxyz"), 53519, 2382},
	} {
		if got := linesWithin(c.lines, c.tokens, 25000); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
	ws, reg := testWorkspace(t)
	putFile(t, ws.Root(), "mid.txt", []byte(strings.Repeat("line of some text\n", 7000)))
	res := run(t, reg, "Read", `{"path":"mid.txt","offset":2,"limit":7000}`)
	if !res.IsError || !strings.HasPrefix(res.Output, "File content (31496 tokens) exceeds maximum allowed tokens (25000). That count is for the range asked for. With this offset, set limit to 4722 or less, or search for specific content.") {
		t.Errorf("range over the cap: %.220q", res.Output)
	}
}
