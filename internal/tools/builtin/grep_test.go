package builtin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// grepFixture writes a small tree for Grep and returns a caller.
func grepFixture(t *testing.T) (root string, call func(in map[string]any) (string, bool)) {
	t.Helper()
	ws, reg := testWorkspace(t)
	root = ws.Root()
	files := map[string]string{
		"a.go":            "package a\n\nfunc Alpha() {}\n// TODO one\nfunc Beta() {}\n",
		"b.py":            "def alpha():\n    pass\n# todo two\n",
		"sub/c.go":        "package sub\n\ntype T struct {\n\tname string\n}\n",
		"ignored/d.go":    "func Alpha() {}\n",
		".hidden/e.go":    "func Alpha() {}\n",
		".gitignore":      "ignored/\n",
		"bin.dat":         "Alpha\x00binary\n",
		"notes/long.txt":  strings.Repeat("x", 600) + " Alpha\n",
		".git/config.txt": "Alpha\n",
	}
	base := time.Now().Add(-time.Hour)
	i := 0
	for name, body := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		i++
		_ = os.Chtimes(p, base, base)
	}
	// b.py is the newest file, a.go the next.
	_ = os.Chtimes(filepath.Join(root, "a.go"), base.Add(time.Minute), base.Add(time.Minute))
	_ = os.Chtimes(filepath.Join(root, "b.py"), base.Add(2*time.Minute), base.Add(2*time.Minute))
	c := sessionCaller(t, reg, "ses_grep")
	return root, func(in map[string]any) (string, bool) {
		t.Helper()
		res := c("Grep", in)
		return res.Output, res.IsError
	}
}

// TOOL-02: Grep takes Claude Code Grep's input and gives its
// output: files_with_matches by default (newest first), content with
// line numbers and context, count with a total; ignore files, hidden
// files and VCS folders as ripgrep with Claude Code's flags.
func TestGrepOutputModes(t *testing.T) {
	_, call := grepFixture(t)

	out, isErr := call(map[string]any{"pattern": "(?i)alpha"})
	if isErr || out != "Found 4 files\nb.py\na.go\n.hidden/e.go\nnotes/long.txt" {
		t.Fatalf("files_with_matches:\n%s", out)
	}
	out, _ = call(map[string]any{"pattern": "nothing-here"})
	if out != "No files found" {
		t.Fatalf("no files: %q", out)
	}
	out, _ = call(map[string]any{"pattern": "func", "output_mode": "content", "glob": "*.go"})
	want := ".hidden/e.go:1:func Alpha() {}\na.go:3:func Alpha() {}\na.go:5:func Beta() {}"
	if out != want {
		t.Fatalf("content:\n%s\nwant:\n%s", out, want)
	}
	out, _ = call(map[string]any{"pattern": "func", "output_mode": "content", "path": "a.go", "-n": false})
	if out != "func Alpha() {}\nfunc Beta() {}" {
		t.Fatalf("one file, no -n:\n%s", out)
	}
	out, _ = call(map[string]any{"pattern": "TODO", "output_mode": "content", "-i": true, "-B": 1, "type": "go"})
	if out != "a.go-3-func Alpha() {}\na.go:4:// TODO one" {
		t.Fatalf("-i -B type:\n%s", out)
	}
	out, _ = call(map[string]any{"pattern": "Alpha|Beta", "output_mode": "content", "path": "a.go", "context": 0, "-A": 0})
	if out != "3:func Alpha() {}\n5:func Beta() {}" {
		t.Fatalf("context 0:\n%s", out)
	}
	out, _ = call(map[string]any{"pattern": "package", "output_mode": "content", "-C": 1, "glob": "*.go"})
	if out != "a.go:1:package a\na.go-2-\n--\nsub/c.go:1:package sub\nsub/c.go-2-" {
		t.Fatalf("-C groups:\n%s", out)
	}
	out, _ = call(map[string]any{"pattern": "func", "output_mode": "count", "glob": "*.go"})
	if out != ".hidden/e.go:1\na.go:2\n\nFound 3 total occurrences across 2 files." {
		t.Fatalf("count:\n%s", out)
	}
	out, _ = call(map[string]any{"pattern": "struct \\{[\\s\\S]*?name", "output_mode": "content", "multiline": true})
	if out != "sub/c.go:3:type T struct {\nsub/c.go:4:\tname string" {
		t.Fatalf("multiline:\n%s", out)
	}
	out, _ = call(map[string]any{"pattern": "A[a-z]+", "output_mode": "content", "-o": true, "path": "a.go"})
	if out != "3:Alpha" {
		t.Fatalf("-o:\n%s", out)
	}
	out, _ = call(map[string]any{"pattern": "Alpha", "output_mode": "content", "path": "notes"})
	if !strings.HasSuffix(out, ":1:[Omitted long matching line]") {
		t.Fatalf("long line:\n%s", out)
	}
	// A binary file given by name is reported as rg reports it.
	out, _ = call(map[string]any{"pattern": "Alpha", "output_mode": "content", "path": "bin.dat"})
	if !strings.HasPrefix(out, "binary file matches") {
		t.Fatalf("binary:\n%s", out)
	}
}

func TestGrepPagination(t *testing.T) {
	_, call := grepFixture(t)
	out, _ := call(map[string]any{"pattern": "(?i)alpha", "head_limit": 1})
	if out != "Found 1 file limit: 1\nb.py" {
		t.Fatalf("head_limit:\n%s", out)
	}
	out, _ = call(map[string]any{"pattern": "(?i)alpha", "head_limit": 1, "offset": 1})
	if out != "Found 1 file limit: 1, offset: 1\na.go" {
		t.Fatalf("offset:\n%s", out)
	}
	out, _ = call(map[string]any{"pattern": "func", "output_mode": "content", "glob": "*.go", "head_limit": "2"})
	if out != ".hidden/e.go:1:func Alpha() {}\na.go:3:func Alpha() {}\n\n[Showing results with pagination = limit: 2]" {
		t.Fatalf("content limit:\n%s", out)
	}
	out, _ = call(map[string]any{"pattern": "(?i)alpha", "head_limit": 0})
	if !strings.HasPrefix(out, "Found 4 files\n") {
		t.Fatalf("unlimited:\n%s", out)
	}
	if out, isErr := call(map[string]any{"pattern": "x", "head_limit": -1}); !isErr || !strings.Contains(out, "Pass 0 for unlimited") {
		t.Fatalf("negative head_limit: %q", out)
	}
}

func TestGrepErrorsAndLegacyInput(t *testing.T) {
	root, call := grepFixture(t)
	if out, isErr := call(map[string]any{"pattern": "(", "output_mode": "content"}); !isErr || out != "Search failed — ripgrep rejected the pattern, glob, or file type without searching:\nrg: regex parse error:\n    (?:()\n    ^\nerror: unclosed group" {
		t.Fatalf("bad regex: %q", out)
	}
	if out, isErr := call(map[string]any{"pattern": "x", "type": "nosuchtype"}); !isErr || out != grepRejected+"rg: unrecognized file type: nosuchtype" {
		t.Fatalf("bad type: %q", out)
	}
	if out, isErr := call(map[string]any{"pattern": "x", "path": "missing"}); !isErr || out != "Path does not exist: missing. Note: your current working directory is "+root+"." {
		t.Fatalf("missing path: %q", out)
	}
	if out, isErr := call(map[string]any{"pattern": "x", "output_mode": "lines"}); !isErr || !strings.Contains(out, "output_mode") {
		t.Fatalf("bad mode: %q", out)
	}
	// Sessions before 0.1.7: query is a literal, its output is content.
	out, _ := call(map[string]any{"query": "Alpha()", "path": "a.go"})
	if out != "3:func Alpha() {}" {
		t.Fatalf("legacy query:\n%s", out)
	}
	out, _ = call(map[string]any{"query": "Al.ha", "regex": true, "path": "a.go", "max_hits": 1})
	if out != "3:func Alpha() {}" {
		t.Fatalf("legacy regex:\n%s", out)
	}
}

func TestSplitGlobs(t *testing.T) {
	got := strings.Join(splitGlobs("*.go *.{ts,tsx},*.py"), "|")
	if got != "*.go|*.{ts,tsx}|*.py" {
		t.Fatalf("splitGlobs = %s", got)
	}
}

// D346-14 (Claude Code 2.1.346): Grep finds a match at the end of a
// line in a file with CRLF line ends, in a line search and in a
// multiline search, and never shows the carriage return.
func TestGrepEndOfLineInCRLFFile(t *testing.T) {
	root, call := grepFixture(t)
	if err := os.WriteFile(filepath.Join(root, "crlf.txt"), []byte("first foo\r\nsecond bar\r\nlast foo\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, isErr := call(map[string]any{"pattern": "foo$", "path": "crlf.txt", "output_mode": "content"})
	if isErr || out != "1:first foo\n3:last foo" {
		t.Fatalf("line search:\n%q", out)
	}
	out, isErr = call(map[string]any{"pattern": "o$", "path": "crlf.txt", "output_mode": "content", "-o": true})
	if isErr || out != "1:o\n3:o" {
		t.Fatalf("only matching:\n%q", out)
	}
	out, isErr = call(map[string]any{"pattern": "foo$\\s+second", "path": "crlf.txt", "output_mode": "content", "multiline": true})
	if isErr || out != "1:first foo\n2:second bar" {
		t.Fatalf("multiline:\n%q", out)
	}
	if got := crlfEndOfLine("(?m)a$|b"); !strings.Contains(got, `\r?`) {
		t.Fatalf("crlfEndOfLine = %q", got)
	}
}

// S346-02 (Claude Code 2.1.346, live): a pattern with a backreference
// or a look-around, and a pattern that asks for a NUL byte, are refused
// with Claude Code's texts; a NUL inside a larger class is searched.
func TestGrepPatternsClaudeCodeRefuses(t *testing.T) {
	_, call := grepFixture(t)
	head := "Search failed — ripgrep rejected the pattern, glob, or file type without searching:\n"
	pcre := "\n\nPCRE2 cannot be turned on here: write the pattern without backreferences and look-around."
	for pattern, want := range map[string]string{
		`(a)\1`:   head + "rg: regex parse error:\n    (?:(a)\\1)\n          ^^\nerror: backreferences are not supported" + pcre,
		`a\0b`:    head + "rg: regex parse error:\n    (?:a\\0b)\n        ^^\nerror: backreferences are not supported" + pcre,
		`(?<=a)b`: head + "rg: regex parse error:\n    (?:(?<=a)b)\n       ^^^^\nerror: look-around, including look-ahead and look-behind, is not supported" + pcre,
		`a(?!c)`:  head + "rg: regex parse error:\n    (?:a(?!c))\n        ^^^\nerror: look-around, including look-ahead and look-behind, is not supported" + pcre,
		`a\x00b`:  head + "rg: pattern contains \"\\0\" but it is impossible to match\n\nGrep takes no pattern that asks for a NUL byte.",
		"a\x00b":  "Grep pattern cannot contain null bytes (\\0). Remove the null byte and try again.",
	} {
		if out, isErr := call(map[string]any{"pattern": pattern}); !isErr || out != want {
			t.Errorf("pattern %q:\n%q\nwant\n%q", pattern, out, want)
		}
	}
	if out, isErr := call(map[string]any{"pattern": `[^\x00]lpha`, "output_mode": "content"}); isErr || !strings.Contains(out, "lpha") {
		t.Fatalf("a NUL in a class: %q", out)
	}
	if out, isErr := call(map[string]any{"pattern": `[\\(]?<=x`}); isErr {
		t.Fatalf("an escaped paren is no look-around: %q", out)
	}
}

// Every pattern, glob and mode of a run of Claude Code 2.1.354 gives the
// same text here (OWN-112; captures/cc-2.1.354/told/zgg, zgh, zgi).
func TestSearchAnswersAsClaudeCode354(t *testing.T) {
	ws, reg := testWorkspace(t)
	root := ws.Root()
	for i, f := range [][2]string{
		{"sub/c.txt", "x foo\nbar\n"}, {"b.txt", "foo\nbaz\n"}, {"a.txt", "foo\nbar\nfoo foo\n"},
		{"sp ace.txt", "foo\n"}, {"x.js", "let foo = 1\n"}, {"y.ts", "foo\nbar\nfoo\nbar\n"},
	} {
		p := filepath.Join(root, f[0])
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(f[1]), 0o644); err != nil {
			t.Fatal(err)
		}
		at := time.Date(2020+i, 1, 1, 0, 0, 0, 0, time.UTC)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile("testdata/rg-2.1.354.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Tool   string
		Input  map[string]any
		Output string
		Error  bool
	}
	if err := json.Unmarshal(raw, &cases); err != nil || len(cases) < 175 {
		t.Fatalf("%d cases, %v", len(cases), err)
	}
	call := sessionCaller(t, reg, "ses_rg")
	sorted := func(s string) string {
		lines := strings.Split(s, "\n")
		slices.Sort(lines)
		return strings.Join(lines, "\n")
	}
	for _, c := range cases {
		// The runs' files had other times: the order of files is tested in
		// TestGrepOutputModes.
		if res := call(c.Tool, c.Input); sorted(res.Output) != sorted(c.Output) || res.IsError != c.Error {
			t.Errorf("%s %v (error %v):\n%s\nwant (error %v):\n%s", c.Tool, c.Input, res.IsError, res.Output, c.Error, c.Output)
		}
	}
}

// A glob names letters beyond ASCII, and a stray "}" is passed over.
func TestGlobLetters(t *testing.T) {
	for glob, name := range map[string]string{"é*.txt": "été.txt", `\é?.go`: "éa.go", "*.{txt,js}}": "a.js"} {
		r, ok := parseGitignoreLine(glob)
		if !ok || !r.re.MatchString(name) {
			t.Errorf("%s does not match %s", glob, name)
		}
	}
}
