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

// validate runs a tool's check of its input before the permission
// question ("" when it has none or lets the call through).
func validate(t *testing.T, reg *tools.Registry, name, input string) string {
	t.Helper()
	v, ok := regGet(reg, name).(tools.Validator)
	if !ok {
		return ""
	}
	return v.Validate(context.Background(), json.RawMessage(input))
}

// OWN-122: Read on unusual paths, as Claude Code 2.1.358 answers (live,
// parity run oddread): device and process files are refused, a file
// without read permission and an empty path get Node's texts, a NUL
// byte reads as a space.
func TestReadUnusualPaths(t *testing.T) {
	ws, reg := testWorkspace(t)
	root := ws.Root()
	putFile(t, root, "nul.txt", []byte("a\x00b\nline\n"))
	locked := putFile(t, root, "locked.txt", []byte("secret\n"))
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"/dev/zero":         "Cannot read '/dev/zero': this path names a device or process file that this tool does not read.",
		"/proc/self/status": "Cannot read '/proc/self/status': this path names a device or process file that this tool does not read.",
		"/dev/null":         "",
		"/proc/cpuinfo":     "",
	} {
		in, _ := json.Marshal(map[string]string{"file_path": path})
		if got := validate(t, reg, "Read", string(in)); got != want {
			t.Errorf("Read %s refusal:\n got %q\nwant %q", path, got, want)
		}
	}
	if got := run(t, reg, "Read", `{"file_path":"nul.txt"}`).Output; !strings.HasPrefix(got, "1\ta b\n2\tline\n3\t\n\n[This file has NUL bytes") {
		t.Errorf("NUL bytes: %q", got)
	}
	cases := []struct{ in, out string }{
		{`{"file_path":""}`, "EISDIR: illegal operation on a directory, read '" + root + "'"},
		{`{"file_path":"sub/"}`, "EISDIR: illegal operation on a directory, read '" + root + "/sub//'"},
	}
	if os.Getuid() != 0 {
		cases = append(cases, struct{ in, out string }{`{"file_path":"locked.txt"}`, "EACCES: permission denied, open '" + locked + "'"})
	}
	for _, c := range cases {
		if res := run(t, reg, "Read", c.in); res.Output != c.out || !res.IsError {
			t.Errorf("%s:\n got %q (err %v)\nwant %q", c.in, res.Output, res.IsError, c.out)
		}
	}
}

// OWN-122: the device guard's verdicts (Claude Code's `Pf`).
func TestDeviceKind(t *testing.T) {
	for path, want := range map[string]string{
		"/dev/zero": "file", "/dev/tty": "file", "/dev/pts/3": "file", "/dev/fd/1": "file", "/proc/1/environ": "file",
		"/proc/1/root/dev/zero": "file", "/proc/1/task/2/mem": "file", "/proc/1/map_files/x": "file", "/proc/1/fd/7": "file",
		"/dev/fd/3/x": "links", "/proc/1/cwd/x": "links", "/dev/../etc/passwd": "", "/proc/1/../x": "links",
		"/dev/null": "", "/dev/shm/x": "", "/proc/cpuinfo": "", "/proc/self/fd/7": "", "/etc/passwd": "", "/home/x/dev/zero": "",
	} {
		if got := deviceKind(path); got != want {
			t.Errorf("deviceKind(%s) = %q, want %q", path, got, want)
		}
	}
}

// OWN-122: Edit and Write on a folder or a file without permissions,
// Bash with an empty command or a negative timeout (live 2.1.358, parity
// runs oddedit and oddbash).
func TestEditWriteBashUnusualInput(t *testing.T) {
	ws, reg := testWorkspace(t)
	root := ws.Root()
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	locked := putFile(t, root, "locked.txt", []byte("secret\n"))
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	if got, want := validate(t, reg, "Write", `{"file_path":"sub","content":"x"}`), "sub is a directory, not a file. To create a file inside it, include the file name in file_path."; got != want {
		t.Errorf("Write to a folder: %q", got)
	}
	if got, want := validate(t, reg, "Edit", `{"file_path":"sub","old_string":"a","new_string":"b"}`), "Error calling tool (Edit): EISDIR: illegal operation on a directory, read"; got != want {
		t.Errorf("Edit of a folder: %q", got)
	}
	if os.Getuid() != 0 {
		if got, want := validate(t, reg, "Edit", `{"file_path":"locked.txt","old_string":"a","new_string":"b"}`), "Error calling tool (Edit): EACCES: permission denied, open '"+locked+"'"; got != want {
			t.Errorf("Edit of an unreadable file: %q", got)
		}
		if res := run(t, reg, "Write", `{"file_path":"locked.txt","content":"x"}`); !res.IsError || res.Output != "EACCES: permission denied, open '"+locked+"'" {
			t.Errorf("Write to an unwritable file: %q (err %v)", res.Output, res.IsError)
		}
	}
	long := strings.Repeat("x", 300) + ".txt"
	if got, want := validate(t, reg, "Write", `{"file_path":"`+long+`","content":"x"}`), "Error calling tool (Write): ENAMETOOLONG: name too long, stat '"+filepath.Join(root, long)+"'"; got != want {
		t.Errorf("Write to a name too long: %q", got)
	}
	for _, in := range []string{`{"command":""}`, `{"command":"   "}`} {
		if res := run(t, reg, "Bash", in); res.IsError || res.Output != "(Bash completed with no output)" {
			t.Errorf("Bash %s: %q (err %v)", in, res.Output, res.IsError)
		}
	}
	if res := run(t, reg, "Bash", `{"command":"echo hi","timeout":-5}`); res.IsError || strings.TrimSpace(res.Output) != "hi" {
		t.Errorf("Bash with a negative timeout: %q (err %v)", res.Output, res.IsError)
	}
}

// OWN-122: Grep and Glob on unusual patterns (live 2.1.358, parity run
// oddsearch).
func TestSearchUnusualPatterns(t *testing.T) {
	ws, reg := testWorkspace(t)
	root := ws.Root()
	putFile(t, root, "a.go", []byte("alpha\n"))
	putFile(t, root, "b.txt", []byte("alpha\n"))
	putFile(t, root, "u16.txt", []byte("\xff\xfeh\x00i\x00\n\x00"))
	putFile(t, root, "u16be.txt", []byte("\xfe\xff\x00h\x00o\x00\n"))
	lines := func(s string) int { return len(strings.Split(strings.TrimSpace(s), "\n")) }
	// An empty pattern lists every file.
	if res := run(t, reg, "Grep", `{"pattern":""}`); res.IsError || !strings.HasPrefix(res.Output, "Found 4 files") {
		t.Errorf("Grep with an empty pattern: %q", res.Output)
	}
	if res := run(t, reg, "Glob", `{"pattern":""}`); res.IsError || lines(res.Output) != 4 {
		t.Errorf("Glob with an empty pattern: %q", res.Output)
	}
	// UTF-16 behind its byte-order mark is searched as text.
	if res := run(t, reg, "Grep", `{"pattern":"h","output_mode":"content","path":"u16.txt"}`); res.Output != "1:hi" {
		t.Errorf("Grep in UTF-16LE: %q", res.Output)
	}
	if res := run(t, reg, "Grep", `{"pattern":"h","output_mode":"content","path":"u16be.txt"}`); res.Output != "1:ho" {
		t.Errorf("Grep in UTF-16BE: %q", res.Output)
	}
	// A pattern that only excludes.
	if res := run(t, reg, "Glob", `{"pattern":"!*.txt"}`); res.Output != "a.go" {
		t.Errorf("Glob !*.txt: %q", res.Output)
	}
	// Refusals made before the permission question.
	for in, want := range map[string]string{
		`{"pattern":"../*"}`:   "A relative pattern with a \"..\" folder matches nothing. Give the folder to search as `path`.",
		`{"pattern":"a/../*"}`: "A relative pattern with a \"..\" folder matches nothing. Give the folder to search as `path`.",
		`{"pattern":"*.go"}`:   "",
	} {
		if got := validate(t, reg, "Glob", in); got != want {
			t.Errorf("Glob %s: %q", in, got)
		}
	}
	for in, want := range map[string]string{
		`{"pattern":"a","head_limit":-1}`:    "head_limit must be a whole number of 0 or more, got -1. Pass 0 for unlimited.",
		`{"pattern":"a","offset":-2}`:        "offset must be a whole number of 0 or more, got -2.",
		`{"pattern":"a","path":"/dev/zero"}`: "Cannot read '/dev/zero': this path names a device or process file that this tool does not read.",
		`{"pattern":"a"}`:                    "",
	} {
		if got := validate(t, reg, "Grep", in); got != want {
			t.Errorf("Grep %s: %q", in, got)
		}
	}
}

// OWN-122: a notebook that is not JSON is reported with the JavaScript
// engine's words (live 2.1.358, parity run oddtools).
func TestNotebookJSONErrorText(t *testing.T) {
	ws, reg := testWorkspace(t)
	putFile(t, ws.Root(), "bad.ipynb", []byte("{not json"))
	putFile(t, ws.Root(), "empty.ipynb", nil)
	lead := "Notebook file is not valid JSON (it may be truncated, corrupted, or still being written): "
	for name, want := range map[string]string{"bad.ipynb": "JSON Parse error: Expected '}'", "empty.ipynb": "JSON Parse error: Unexpected EOF"} {
		if res := run(t, reg, "Read", `{"file_path":"`+name+`"}`); !res.IsError || res.Output != lead+want {
			t.Errorf("%s: %q", name, res.Output)
		}
	}
}

// OWN-122: line endings, encodings and trailing blanks of Edit and
// Write (live 2.1.358, parity runs oddedit and oddedit2).
func TestEditWriteKeepTheFilesBytes(t *testing.T) {
	ws, reg := testWorkspace(t)
	root := ws.Root()
	file := func(name string) string {
		b, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	edit := func(name, old, repl string) tools.Result {
		in, _ := json.Marshal(map[string]string{"file_path": name, "old_string": old, "new_string": repl})
		if msg := validate(t, reg, "Edit", string(in)); msg != "" {
			return tools.Result{Output: msg, IsError: true}
		}
		return run(t, reg, "Edit", string(in))
	}
	write := func(name, content string) tools.Result {
		in, _ := json.Marshal(map[string]string{"file_path": name, "content": content})
		return run(t, reg, "Write", string(in))
	}
	// CRLF: matched with "\n", written with the file's endings.
	putFile(t, root, "crlf.txt", []byte("one\r\ntwo\r\nthree\r\n"))
	if res := edit("crlf.txt", "one\r\ntwo", "x"); !res.IsError || !strings.HasPrefix(res.Output, "String to replace not found in file.") {
		t.Errorf("old_string with \\r\\n: %q", res.Output)
	}
	if res := edit("crlf.txt", "one\ntwo", "ONE\nTWO\nextra"); res.IsError {
		t.Fatalf("edit: %q", res.Output)
	}
	if got, want := file("crlf.txt"), "ONE\r\nTWO\r\nextra\r\nthree\r\n"; got != want {
		t.Errorf("CRLF file: %q, want %q", got, want)
	}
	// The lines an edit does not touch keep their endings.
	putFile(t, root, "mixed.txt", []byte("tab\r\nmixed\nend\r\n"))
	edit("mixed.txt", "tab", "T\nA")
	if got, want := file("mixed.txt"), "T\r\nA\r\nmixed\nend\r\n"; got != want {
		t.Errorf("mixed file: %q, want %q", got, want)
	}
	putFile(t, root, "lfmix.txt", []byte("a\nb\nc\r\nd\n"))
	edit("lfmix.txt", "c\nd", "C\nD")
	if got, want := file("lfmix.txt"), "a\nb\nC\nD\n"; got != want {
		t.Errorf("LF file with one CRLF: %q, want %q", got, want)
	}
	// Removing text that ends a line removes the line.
	putFile(t, root, "lines.txt", []byte("alpha\nsecond\nthird\n"))
	edit("lines.txt", "second", "")
	if got, want := file("lines.txt"), "alpha\nthird\n"; got != want {
		t.Errorf("removed line: %q, want %q", got, want)
	}
	// Trailing blanks go, except in Markdown.
	write("ws.txt", "x   \ny\t\n")
	write("ws.md", "x   \ny\t\n")
	if file("ws.txt") != "x\ny\n" || file("ws.md") != "x   \ny\t\n" {
		t.Errorf("trailing blanks: %q, %q", file("ws.txt"), file("ws.md"))
	}
	edit("ws.txt", "y", "z  \nw \t")
	if got := file("ws.txt"); got != "x\nz\nw\n" {
		t.Errorf("trailing blanks of new_string: %q", got)
	}
	// Encodings.
	putFile(t, root, "latin1.txt", []byte("caf\xe9\nsecond\n"))
	putFile(t, root, "nul.txt", []byte("a\x00b\nline\n"))
	putFile(t, root, "u16.txt", []byte("\xff\xfeh\x00i\x00\n\x00"))
	putFile(t, root, "bom.txt", []byte("\xef\xbb\xbfbom line\n"))
	notUTF8 := "File is not valid UTF-8: it uses a legacy encoding such as Windows-1252, Shift-JIS or GBK, it is UTF-8 with damaged or cut-off characters, or it is binary. These tools write UTF-8 (or UTF-16LE behind its byte-order mark) and never convert a file's encoding on their own, so nothing was written. If the file is text, make the change with a shell command that reads and writes it in its own encoding (iconv, or PowerShell Get-Content/Set-Content -Encoding; for damaged UTF-8, a command that works on bytes, such as LC_ALL=C sed) and keeps its other bytes, or ask the user whether to convert it to UTF-8 or repair it first. To replace the whole file with new UTF-8 text anyway, delete it first, then Write it."
	if res := edit("latin1.txt", "second", "x"); !res.IsError || res.Output != notUTF8 {
		t.Errorf("Edit of a Latin-1 file: %q", res.Output)
	}
	if res := write("latin1.txt", "over\n"); !res.IsError || res.Output != notUTF8 {
		t.Errorf("Write over a Latin-1 file: %q", res.Output)
	}
	if res := edit("nul.txt", "line", "LINE"); !res.IsError || !strings.HasPrefix(res.Output, "File has NUL bytes in its first 8 KB") || !strings.Contains(res.Output, "Set-Content -Encoding) and keeps its other bytes") {
		t.Errorf("Edit of a file with NUL bytes: %q", res.Output)
	}
	if file("latin1.txt") != "caf\xe9\nsecond\n" || file("nul.txt") != "a\x00b\nline\n" {
		t.Error("a refused file was changed")
	}
	edit("u16.txt", "hi", "ho")
	if got, want := file("u16.txt"), "\xff\xfeh\x00o\x00\n\x00"; got != want {
		t.Errorf("Edit of UTF-16LE: %q", got)
	}
	write("u16.txt", "h\u00e9\n")
	if got, want := file("u16.txt"), "\xff\xfeh\x00\xe9\x00\n\x00"; got != want {
		t.Errorf("Write over UTF-16LE: %q", got)
	}
	write("bom.txt", "replaced\n")
	if got, want := file("bom.txt"), "\xef\xbb\xbfreplaced\n"; got != want {
		t.Errorf("Write over a file with a byte-order mark: %q", got)
	}
	// A file of a folder that takes no new file is written in place.
	if os.Getuid() != 0 {
		putFile(t, root, "rodir/f.txt", []byte("x\n"))
		if err := os.Chmod(filepath.Join(root, "rodir"), 0o555); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(filepath.Join(root, "rodir"), 0o755)
		if res := write("rodir/f.txt", "z\n"); res.IsError || file("rodir/f.txt") != "z\n" {
			t.Errorf("Write in a read-only folder: %q", res.Output)
		}
		if res := write("rodir/new.txt", "z\n"); !res.IsError || !strings.HasPrefix(res.Output, "EACCES: permission denied, open '"+root+"/rodir/new.txt.tmp.") {
			t.Errorf("new file in a read-only folder: %q", res.Output)
		}
	}
}

// OWN-122: an edit that empties an unread file has no "you may not have
// seen" note (live 2.1.358, parity run oddedit2 step 72).
func TestUnseenEditNoteOfAnEmptiedFile(t *testing.T) {
	if got := unseenEditNote("one\ntwo\n", "one\ntwo\n", "", false); got != "" {
		t.Errorf("note: %q", got)
	}
	if got := unseenEditNote("one\ntwo\n", "one", "1", false); got == "" {
		t.Error("no note for an edit that leaves text")
	}
}
