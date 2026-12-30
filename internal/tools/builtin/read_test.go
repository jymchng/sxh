package builtin

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tools"
)

func putFile(t *testing.T, root, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// TOOL-20: Read's text output and messages are Claude Code's Read
// (2.1.336, checked live): "N\t<line>", the final newline ending an
// empty last line, the empty-file and short-file reminders, a folder's
// EISDIR error, a missing file's error with the working directory.
func TestReadFileTextLikeClaudeCode(t *testing.T) {
	ws, reg := testWorkspace(t)
	root := ws.Root()
	putFile(t, root, "short.txt", []byte("a\nb\nc\n"))
	putFile(t, root, "empty.txt", nil)
	putFile(t, root, "tabs.txt", []byte("\tindented\nplain\r\nlast"))
	putFile(t, root, "three.txt", []byte(strings.Repeat("x\n", 3000)))
	putFile(t, root, "noext", []byte("\x00\x01\x02abc\xff"))
	putFile(t, root, "bom.txt", []byte("\ufeffhello\r\nworld\r\n"))
	putFile(t, root, "u32.txt", []byte("\xff\xfe\x00\x00h\x00\x00\x00"))
	// "hello world\nsecond line é\n" in UTF-16LE and UTF-16BE, no mark.
	putFile(t, root, "u16le.txt", []byte("h\x00e\x00l\x00l\x00o\x00 \x00w\x00o\x00r\x00l\x00d\x00\n\x00s\x00e\x00c\x00o\x00n\x00d\x00 \x00l\x00i\x00n\x00e\x00 \x00\xe9\x00\n\x00"))
	putFile(t, root, "u16be.txt", []byte("\x00h\x00i\x00\n"))
	putFile(t, root, "latin1.txt", []byte("caf\xe9\n"))
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		in, out string
		isErr   bool
	}{
		{`{"path":"short.txt"}`, "1\ta\n2\tb\n3\tc\n4\t", false},
		{`{"path":"empty.txt"}`, "<system-reminder>Warning: the file exists but the contents are empty.</system-reminder>", false},
		{`{"path":"short.txt","offset":10}`, "<system-reminder>Warning: the file exists but is shorter than the provided offset (10). The file has 4 lines.</system-reminder>", false},
		{`{"path":"short.txt","offset":4}`, "4\t", false},
		{`{"path":"short.txt","offset":"2","limit":[1]}`, "2\tb", false},
		{`{"path":"short.txt","offset":-3,"limit":0}`, "1\ta\n2\tb\n3\tc\n4\t", false},
		{`{"path":"tabs.txt"}`, "1\t\tindented\n2\tplain\n3\tlast", false},
		{`{"path":"bom.txt"}`, "1\thello\n2\tworld\n3\t", false},
		{`{"path":"three.txt","offset":2999}`, "2999\tx\n3000\tx\n3001\t", false},
		{`{"path":"sub"}`, fmt.Sprintf("EISDIR: illegal operation on a directory, read '%s'", filepath.Join(root, "sub")), true},
		{`{"path":"missing.txt"}`, fmt.Sprintf("File does not exist. Note: your current working directory is %s.", root), true},
		{`{"path":"short.md"}`, fmt.Sprintf("File does not exist. Note: your current working directory is %s. Did you mean %s/short.txt?", root, root), true},
		{`{"path":"bin.dat"}`, "This tool cannot read binary files. The file appears to be a binary .dat file. Use a skill for this file type if one is available, or a shell command or script that can read the format.", true},
		{`{"path":"noext"}`, "1\t \x01\x02abc\uFFFD\n\n[This file has NUL bytes in its first 8 KB: binary data, UTF-32, UTF-16 without a byte-order mark, or text with embedded NULs. Edit and Write will refuse it: to change it, use a shell command that keeps its encoding and other bytes, or ask the user whether to convert it to UTF-8 or repair it.]", false},
		// Claude Code 2.1.348 (D348-42; probe of 2.1.351): UTF-16LE
		// without a byte-order mark is decoded, with the NUL note;
		// UTF-16BE is not.
		{`{"path":"u16le.txt"}`, "1\thello world\n2\tsecond line é\n3\t\n\n[This file has NUL bytes in its first 8 KB: binary data, UTF-32, UTF-16 without a byte-order mark, or text with embedded NULs. Edit and Write will refuse it: to change it, use a shell command that keeps its encoding and other bytes, or ask the user whether to convert it to UTF-8 or repair it.]", false},
		{`{"path":"u16be.txt"}`, "1\t h i \n2\t\n\n[This file has NUL bytes in its first 8 KB: binary data, UTF-32, UTF-16 without a byte-order mark, or text with embedded NULs. Edit and Write will refuse it: to change it, use a shell command that keeps its encoding and other bytes, or ask the user whether to convert it to UTF-8 or repair it.]", false},
		{`{"path":"latin1.txt"}`, "1\tcaf\uFFFD\n2\t\n\n[This file is not valid UTF-8: it uses a legacy encoding such as Windows-1252, Shift-JIS or GBK, it is UTF-8 with damaged or cut-off characters, or it is binary. Its undecodable bytes show above as U+FFFD. Edit and Write will refuse it: to change it, use a shell command that keeps its encoding and other bytes, or ask the user whether to convert it to UTF-8 or repair it.]", false},
		// Claude Code 2.1.341: UTF-32LE is named, not read as UTF-16LE.
		{`{"path":"u32.txt"}`, "1\t\uFFFD\uFFFD  h   \n\n[This file is UTF-32 little-endian (it starts FF FE 00 00), which these tools cannot write. Edit and Write will refuse it: to change it, use a shell command that keeps its encoding and other bytes, or ask the user whether to convert it to UTF-8 or repair it.]", false},
	}
	for _, c := range cases {
		res := run(t, reg, "Read", c.in)
		if res.Output != c.out || res.IsError != c.isErr {
			t.Errorf("%s:\n got %q (err %v)\nwant %q (err %v)", c.in, res.Output, res.IsError, c.out, c.isErr)
		}
	}
	// read data for clients.
	res := run(t, reg, "Read", `{"path":"short.txt","offset":2,"limit":2}`)
	rd, _ := res.Data["read"].(map[string]any)
	if rd["type"] != "text" || rd["lines"] != 2 || rd["start_line"] != 2 || rd["total_lines"] != 4 {
		t.Fatalf("read data: %+v", res.Data)
	}
}

// TOOL-20: the size and token limits and their texts.
func TestReadFileLimits(t *testing.T) {
	ws, reg := testWorkspace(t)
	root := ws.Root()
	// 320000 bytes: over 256KB.
	var b strings.Builder
	for i := 0; i < 8000; i++ {
		fmt.Fprintf(&b, "%07d some filler text to make it big\n", i)
	}
	putFile(t, root, "big.txt", []byte(b.String()))
	res := run(t, reg, "Read", `{"path":"big.txt"}`)
	want := "File content (312.5KB) exceeds maximum allowed size (256KB). Use offset and limit parameters to read specific portions of the file, or search for specific content instead of reading the whole file. To read it anyway, up to what still fits in your context, call Read again with allow_large: true \u2014 only if you genuinely need all of it or the user asked for the whole file."
	if !res.IsError || res.Output != want {
		t.Fatalf("too large:\n got %q\nwant %q", res.Output, want)
	}
	// HEAD-44: the refusal carries the file's size, for print mode's
	// tool_result_meta.file_refusal.
	if rd, _ := res.Data["read"].(map[string]any); fmt.Sprint(rd["file_bytes"]) != "320000" {
		t.Fatalf("too large: data %v", res.Data)
	}
	// A NUL byte reads as a space; the data keeps the text as it is.
	putFile(t, root, "nul.txt", []byte("a\x00b\nline\n"))
	res = run(t, reg, "Read", `{"path":"nul.txt"}`)
	if rd, _ := res.Data["read"].(map[string]any); res.IsError || !strings.HasPrefix(res.Output, "1\ta b\n2\tline\n") || rd["text"] != "a\x00b\nline\n" || rd["not_text"] != "nul" {
		t.Fatalf("nul: %q, data %v", res.Output, res.Data)
	}
	// A range of it reads.
	res = run(t, reg, "Read", `{"path":"big.txt","offset":7999,"limit":5}`)
	if res.IsError || res.Output != "7999\t0007998 some filler text to make it big\n8000\t0007999 some filler text to make it big\n8001\t" {
		t.Fatalf("range: %q", res.Output)
	}
	// allow_large lifts the limits.
	res = run(t, reg, "Read", `{"path":"big.txt","allow_large":true}`)
	if res.IsError || !strings.HasPrefix(res.Output, "1\t0000000 some") || strings.Contains(res.Output, "PARTIAL") {
		t.Fatalf("allow_large: %.200q", res.Output)
	}
	// A whole read over the token cap shows its first page.
	putFile(t, root, "mid.txt", []byte(strings.Repeat("line of some text\n", 7000)))
	res = run(t, reg, "Read", `{"path":"mid.txt"}`)
	if res.IsError || strings.Contains(res.Output, "PARTIAL") ||
		!strings.HasPrefix(res.SystemNote, "[Truncated: PARTIAL view \u2014 "+filepath.Join(root, "mid.txt")+": showing lines 1-") ||
		!strings.Contains(res.SystemNote, "of 7001 total (31500 tokens, cap 25000). Call Read with offset=") {
		t.Fatalf("partial: %q\nnote: %q", res.Output[len(res.Output)-200:], res.SystemNote)
	}
	// A range over the token cap is refused.
	res = run(t, reg, "Read", `{"path":"mid.txt","offset":2,"limit":7000}`)
	if !res.IsError || !strings.HasPrefix(res.Output, "File content (31496 tokens) exceeds maximum allowed tokens (25000).") {
		t.Fatalf("range over cap: %q", res.Output)
	}
}

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = uint8(i), uint8(i>>8), 200, 255
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TOOL-21: an image is read as an image block; a large one is scaled to
// 2000x2000 with Claude Code's note; a fake one is refused.
func TestReadFileImage(t *testing.T) {
	ws, reg := testWorkspace(t)
	root := ws.Root()
	small := pngBytes(t, 4, 4)
	putFile(t, root, "red.png", small)
	putFile(t, root, "noext", small)
	putFile(t, root, "fake.png", []byte("<!DOCTYPE html><html>login</html>"))
	putFile(t, root, "empty.png", nil)
	putFile(t, root, "wide.png", pngBytes(t, 3000, 600))

	for _, p := range []string{"red.png", "noext"} {
		res := run(t, reg, "Read", `{"path":"`+p+`"}`)
		if res.IsError || len(res.Parts) != 1 || res.Parts[0].Type != tools.PartImage || res.Parts[0].MediaType != "image/png" ||
			res.Parts[0].Data != base64.StdEncoding.EncodeToString(small) || res.Output != "Read image (73 bytes)" && !strings.HasPrefix(res.Output, "Read image (") {
			t.Fatalf("%s: %+v", p, res)
		}
	}
	res := run(t, reg, "Read", `{"path":"wide.png"}`)
	if res.IsError || len(res.Parts) != 2 || res.Parts[0].MediaType != "image/jpeg" ||
		res.Parts[1].Text != "[Image: original 3000x600, displayed at 2000x400. Multiply coordinates by 1.50 to map to original image.]" {
		t.Fatalf("wide: %+v", res.Parts)
	}
	data, _ := base64.StdEncoding.DecodeString(res.Parts[0].Data)
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err != nil || cfg.Width != 2000 || cfg.Height != 400 {
		t.Fatalf("scaled: %+v %v", cfg, err)
	}
	res = run(t, reg, "Read", `{"path":"fake.png"}`)
	want := "File has an image extension but its content is not a valid PNG/JPEG/GIF/WebP. Detected: HTML document (starts with \"<!DOCTYPE html><html>log\"). This usually means a download saved an error/login page instead of the image. Use `file \"" + filepath.Join(root, "fake.png") + "\"` to confirm, or read it as text with Bash (e.g. `head -c 500`)."
	if !res.IsError || res.Output != want {
		t.Fatalf("fake:\n got %q\nwant %q", res.Output, want)
	}
	if res := run(t, reg, "Read", `{"path":"empty.png"}`); !res.IsError || res.Output != "Image file is empty: "+filepath.Join(root, "empty.png") {
		t.Fatalf("empty: %+v", res)
	}
}

// TOOL-22: the pages parameter is checked as Claude Code checks it.
func TestReadFilePages(t *testing.T) {
	_, reg := testWorkspace(t)
	for in, want := range map[string]string{
		"1,3":  `Invalid pages parameter: "1,3". Give one page ("3") or one range ("1-5"), not a list. To read several pages or ranges, read each one separately. Pages are 1-indexed.`,
		"0":    `Invalid pages parameter: "0". Give one page ("3") or one range ("1-5"), not a list. To read several pages or ranges, read each one separately. Pages are 1-indexed.`,
		"1-21": `Page range "1-21" exceeds maximum of 20 pages per request. Please use a smaller range.`,
		"3-":   `Page range "3-" exceeds maximum of 20 pages per request. Please use a smaller range.`,
	} {
		ex := tools.NewExecutor(reg, nil, 0, nil, nil)
		raw, _ := json.Marshal(map[string]string{"path": "doc.pdf", "pages": in})
		res, err := ex.ExecuteCall(t.Context(), tools.Call{SessionID: "ses_pages", Name: "Read", Input: raw})
		if err != nil || !res.IsError || res.Output != tools.ToolUseError(want) {
			t.Fatalf("%s: %+v %v", in, res, err)
		}
	}
	for _, ok := range []string{"3", "1-5", " 2 - 4 ", "1-20"} {
		if _, msg := parsePages(ok); msg != "" {
			t.Fatalf("%q: %s", ok, msg)
		}
	}
}

// minimalPDF is a valid one-page PDF.
func minimalPDF(pages int) []byte {
	var b bytes.Buffer
	var offs []int
	obj := func(s string) {
		offs = append(offs, b.Len())
		b.WriteString(s)
	}
	b.WriteString("%PDF-1.4\n")
	kids := ""
	for i := 0; i < pages; i++ {
		kids += fmt.Sprintf("%d 0 R ", 3+i)
	}
	obj("1 0 obj << /Type /Catalog /Pages 2 0 R >> endobj\n")
	obj(fmt.Sprintf("2 0 obj << /Type /Pages /Kids [%s] /Count %d >> endobj\n", kids, pages))
	for i := 0; i < pages; i++ {
		obj(fmt.Sprintf("%d 0 obj << /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >> endobj\n", 3+i))
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer << /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offs)+1, xref)
	return b.Bytes()
}

// TOOL-22: a PDF of up to 10 pages is a document block; a longer one
// comes as pictures: its first ten pages, or the pages asked for.
func TestReadFilePDF(t *testing.T) {
	ws, reg := testWorkspace(t)
	root := ws.Root()
	small := minimalPDF(1)
	putFile(t, root, "one.pdf", small)
	putFile(t, root, "bad.pdf", []byte("not a pdf"))
	res := run(t, reg, "Read", `{"path":"one.pdf"}`)
	text := fmt.Sprintf("PDF file read: %s (%s)", filepath.Join(root, "one.pdf"), humanBytes(int64(len(small))))
	if res.IsError || res.Output != text || len(res.Parts) != 2 || res.Parts[1].Type != tools.PartDocument || res.Parts[1].MediaType != "application/pdf" {
		t.Fatalf("one: %+v", res)
	}
	if res := run(t, reg, "Read", `{"path":"bad.pdf"}`); !res.IsError || res.Output != "File is not a valid PDF (missing %PDF- header): "+filepath.Join(root, "bad.pdf") {
		t.Fatalf("bad: %+v", res)
	}
	if _, err := os.Stat("/usr/bin/pdfinfo"); err != nil {
		t.Skip("poppler-utils not installed")
	}
	putFile(t, root, "long.pdf", minimalPDF(12))
	res = run(t, reg, "Read", `{"path":"long.pdf"}`)
	// Claude Code 2.1.347 (D347-51): its first ten pages, as pictures.
	want := fmt.Sprintf(`PDF pages extracted: 10 page(s) from %s (%s). This PDF has 12 pages. These are pages 1-10. Use the pages parameter to read other pages (e.g., pages: "11-12").`,
		filepath.Join(root, "long.pdf"), humanBytes(int64(len(minimalPDF(12)))))
	if res.IsError || res.Output != want || len(res.Parts) != 11 || res.Parts[10].Type != tools.PartImage {
		t.Fatalf("long: %q (%d parts)", res.Output, len(res.Parts))
	}
	res = run(t, reg, "Read", `{"path":"long.pdf","pages":"2-3"}`)
	if res.IsError || len(res.Parts) != 3 || res.Parts[1].Type != tools.PartImage || res.Parts[1].MediaType != "image/jpeg" ||
		!strings.HasPrefix(res.Output, "PDF pages extracted: 2 page(s) from ") {
		t.Fatalf("pages: %+v", res.Output)
	}
	res = run(t, reg, "Read", `{"path":"long.pdf","pages":"14"}`)
	if !res.IsError || res.Output != `Requested page 14 is outside the document (PDF has 12 pages). Use a range within 1-12, maximum 20 pages per request (e.g. pages: "1-12").` {
		t.Fatalf("out of range: %+v", res.Output)
	}
}

const testNotebook = `{
 "cells": [
  {"cell_type": "markdown", "id": "m1", "metadata": {}, "source": ["# Title\n", "text"]},
  {"cell_type": "code", "id": "c1", "execution_count": 1, "metadata": {},
   "outputs": [
    {"output_type": "stream", "name": "stdout", "text": ["hello\n"]},
    {"output_type": "execute_result", "data": {"text/plain": ["42"]}, "metadata": {}, "execution_count": 1}
   ],
   "source": "print('hello')\n42"}
 ],
 "metadata": {"language_info": {"name": "python"}},
 "nbformat": 4,
 "nbformat_minor": 5
}
`

// TOOL-23: a notebook is read as Claude Code renders its cells.
func TestReadFileNotebook(t *testing.T) {
	ws, reg := testWorkspace(t)
	putFile(t, ws.Root(), "nb.ipynb", []byte(testNotebook))
	res := run(t, reg, "Read", `{"path":"nb.ipynb","offset":5}`)
	want := "<cell id=\"m1\"><cell_type>markdown</cell_type># Title\ntext</cell id=\"m1\">\n<cell id=\"c1\">print('hello')\n42</cell id=\"c1\">\n\nhello\n\n\n42"
	if res.IsError || res.Output != want || len(res.Parts) != 0 {
		t.Fatalf("notebook:\n got %q\nwant %q", res.Output, want)
	}
	// An image output is an image block.
	img := base64.StdEncoding.EncodeToString(pngBytes(t, 2, 2))
	nb := strings.Replace(testNotebook, `"data": {"text/plain": ["42"]}`, `"data": {"text/plain": ["42"], "image/png": "`+img+`"}`, 1)
	putFile(t, ws.Root(), "img.ipynb", []byte(nb))
	res = run(t, reg, "Read", `{"path":"img.ipynb"}`)
	if res.IsError || len(res.Parts) != 2 || res.Parts[1].Type != tools.PartImage || res.Parts[1].Data != img {
		t.Fatalf("image output: %+v", res.Parts)
	}
	putFile(t, ws.Root(), "bad.ipynb", []byte(`{"cells": [{"source": 3}]}`))
	if res := run(t, reg, "Read", `{"path":"bad.ipynb"}`); !res.IsError || res.Output != errNotebookShape {
		t.Fatalf("bad: %+v", res)
	}
}

// TOOL-24: Glob is Claude Code's Glob: rg --glob semantics,
// hidden and ignored files listed, oldest first, "No files found", the
// folder checks.
func TestSearchFilesLikeGlob(t *testing.T) {
	ws, reg := testWorkspace(t)
	root := ws.Root()
	base := time.Now().Add(-time.Hour)
	for i, n := range []string{"sub/a.go", "sub/deep/b.go", "c.go", ".hidden/d.go", "x.txt"} {
		p := putFile(t, root, n, []byte("x"))
		mt := base.Add(time.Duration(i) * time.Minute)
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	putFile(t, root, ".gitignore", []byte("c.go\n"))
	if err := os.Chtimes(filepath.Join(root, ".gitignore"), base.Add(time.Hour), base.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		in, out string
		isErr   bool
	}{
		{`{"pattern":"*.go"}`, "sub/a.go\nsub/deep/b.go\nc.go\n.hidden/d.go", false},
		{`{"pattern":"sub/*.go"}`, "sub/a.go", false},
		{`{"pattern":"**/*","path":"sub"}`, "sub/a.go\nsub/deep/b.go", false},
		{`{"pattern":"` + root + `/sub/**/*.go"}`, "sub/a.go\nsub/deep/b.go", false},
		{`{"pattern":"*.nothing"}`, "No files found", false},
		{`{"pattern":"*.go","path":"nope"}`, "Directory does not exist: nope. Note: your current working directory is " + root + ".", true},
		{`{"pattern":"*.go","path":"x.txt"}`, "Path is not a directory: x.txt", true},
	}
	for _, c := range cases {
		res := run(t, reg, "Glob", c.in)
		if res.Output != c.out || res.IsError != c.isErr {
			t.Errorf("%s:\n got %q\nwant %q", c.in, res.Output, c.out)
		}
	}
	// Up to 500 paths (Claude Code 2.1.347 without a flag service).
	for i := 0; i < 505; i++ {
		putFile(t, root, fmt.Sprintf("many/f%03d.md", i), nil)
	}
	res := run(t, reg, "Glob", `{"pattern":"many/*.md"}`)
	lines := strings.Split(res.Output, "\n")
	if len(lines) != 501 || lines[500] != "(Showing 500 of 505 matching files; 5 more are not listed. Narrow the pattern or path to see the rest.)" {
		t.Fatalf("truncated: %d %q", len(lines), lines[len(lines)-1])
	}
}

// TOOL-20 (Claude Code 2.1.341, live 2026-12-11, parity capture
// read-state/partial-view): Read sizes a text over a quarter of the cap
// by its estimate with the provider's count (count_tokens), falls back
// to the estimate when the count fails, cuts its first page at
// lines × cap / tokens × 0.85, and sends the banner, with the absolute
// path, as a system note after the result.
func TestReadCountsTokens(t *testing.T) {
	ws, reg := testWorkspace(t)
	root := ws.Root()
	var body strings.Builder
	for i := 1; i <= 7000; i++ {
		fmt.Fprintf(&body, "line %d of some text\n", i)
	}
	p := putFile(t, root, "h7000.txt", []byte(body.String()))
	var counted []int
	counter := func(n int, ok bool) tools.TokenCounter {
		return func(_ context.Context, text string) (int, bool) {
			counted = append(counted, len(text))
			return n, ok
		}
	}
	read := func(count tools.TokenCounter, input string) tools.Result {
		t.Helper()
		res, err := regGet(reg, "Read").Execute(tools.WithTokenCounter(context.Background(), count), json.RawMessage(input))
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	// The count decides: 42743 tokens cut at line 3480, as Claude Code.
	res := read(counter(42743, true), `{"path":"h7000.txt"}`)
	want := "[Truncated: PARTIAL view \u2014 " + p + ": showing lines 1-3480 of 7001 total (42743 tokens, cap 25000). Call Read with offset=3481 limit=3480 for the next page, or Grep to find a specific section. To read it anyway, up to what still fits in your context, call Read again with allow_large: true \u2014 only if you genuinely need all of it or the user asked for the whole file. Do NOT answer from this page alone if the answer may be further in the file.]"
	if res.IsError || res.SystemNote != want || !strings.HasSuffix(res.Output, "\n3480\tline 3480 of some text") {
		t.Fatalf("counted:\n got %q\nwant %q\n%q", res.SystemNote, want, res.Output[len(res.Output)-60:])
	}
	if len(counted) != 1 || counted[0] != body.Len() {
		t.Fatalf("count calls: %v", counted)
	}
	// A failed count falls back to the estimate (Math.round of 159893/4).
	res = read(counter(0, false), `{"path":"h7000.txt"}`)
	if !strings.Contains(res.SystemNote, ": showing lines 1-3721 of 7001 total (39973 tokens, cap 25000). Call Read with offset=3722 limit=3721") {
		t.Fatalf("fallback: %q", res.SystemNote)
	}
	// A count under the cap reads the whole file.
	res = read(counter(24000, true), `{"path":"h7000.txt"}`)
	if res.IsError || res.SystemNote != "" || !strings.HasSuffix(res.Output, "\n7001\t") {
		t.Fatalf("under the cap: %q %q", res.SystemNote, res.Output[len(res.Output)-40:])
	}
	// A range is counted too: over the cap it is refused with the count.
	res = read(counter(42737, true), `{"path":"h7000.txt","offset":2,"limit":6999}`)
	if !res.IsError || !strings.HasPrefix(res.Output, "File content (42737 tokens) exceeds maximum allowed tokens (25000).") {
		t.Fatalf("range: %q", res.Output)
	}
	if last := counted[len(counted)-1]; last != body.Len()-21 {
		t.Fatalf("range counted %d bytes", last)
	}
	// An estimate up to a quarter of the cap is not counted (Claude Code:
	// 24800 bytes are not, 25200 are).
	counted = nil
	putFile(t, root, "q1.txt", []byte(strings.Repeat("x", 24999)+"\n"))
	putFile(t, root, "q2.txt", []byte(strings.Repeat("x", 25003)+"\n"))
	read(counter(100, true), `{"path":"q1.txt"}`)
	if len(counted) != 0 {
		t.Fatalf("a quarter of the cap was counted: %v", counted)
	}
	read(counter(100, true), `{"path":"q2.txt"}`)
	if len(counted) != 1 {
		t.Fatalf("over a quarter of the cap was not counted: %v", counted)
	}
	// One long line is cut by characters (UTF-16 code units).
	putFile(t, root, "long.txt", []byte(strings.Repeat("word ", 24000)))
	res = read(counter(31020, true), `{"path":"long.txt"}`)
	if !strings.HasPrefix(res.SystemNote, "[Truncated: PARTIAL view \u2014 "+filepath.Join(root, "long.txt")+": showing the first 82205 of 120000 characters (31020 tokens, cap 25000); this file has very long lines") ||
		len(res.Output) != len("1\t")+82205 {
		t.Fatalf("long line: %q (%d)", res.SystemNote, len(res.Output))
	}
}

// TOOL-20: Claude Code's estimate is the UTF-16 length over four (two
// for JSON), rounded half up.
func TestEstimateTokens(t *testing.T) {
	for _, c := range []struct {
		s, ext string
		want   int
	}{
		{strings.Repeat("a", 159893), ".txt", 39973},
		{strings.Repeat("a", 100002), ".txt", 25001},
		{strings.Repeat("a", 100001), ".txt", 25000},
		{strings.Repeat("a", 82890), ".json", 41445},
		{strings.Repeat("a", 3), ".json", 2},
		{strings.Repeat("\u00e9", 4), ".txt", 1},
		{strings.Repeat("\U0001F600", 2), ".txt", 1},
	} {
		if got := estimateTokens(c.s, c.ext); got != c.want {
			t.Errorf("estimateTokens(%d bytes %s) = %d, want %d", len(c.s), c.ext, got, c.want)
		}
	}
}

// TOOL-20: a notebook is sized and counted as Claude Code's cells JSON
// (key order cellType, source, execution_count, cell_id, language,
// outputs with output_type; no HTML escaping), the count_tokens body of
// parity capture read-state.
func TestNotebookCellsJSON(t *testing.T) {
	ws, reg := testWorkspace(t)
	nb := `{"cells":[{"cell_type":"code","execution_count":3,"id":"c0","metadata":{},"outputs":[{"output_type":"stream","name":"stdout","text":["a<b"]},{"output_type":"execute_result","execution_count":3,"data":{"text/plain":["'r'"]},"metadata":{}}],"source":["print(1)"]},` +
		`{"cell_type":"code","execution_count":null,"id":"c1","metadata":{},"outputs":[],"source":["x"]},{"cell_type":"markdown","id":"m0","metadata":{},"source":["# h"]}],"metadata":{"language_info":{"name":"python"}},"nbformat":4,"nbformat_minor":5}`
	putFile(t, ws.Root(), "n.ipynb", []byte(nb))
	var got string
	count := func(_ context.Context, text string) (int, bool) { got = text; return 1, true }
	// Lower the cap so the small notebook is counted.
	t.Setenv("CLAUDE_CODE_FILE_READ_MAX_OUTPUT_TOKENS", "100")
	if _, err := regGet(reg, "Read").Execute(tools.WithTokenCounter(context.Background(), count), json.RawMessage(`{"path":"n.ipynb"}`)); err != nil {
		t.Fatal(err)
	}
	want := `[{"cellType":"code","source":"print(1)","execution_count":3,"cell_id":"c0","language":"python","outputs":[{"output_type":"stream","text":"a<b"},{"output_type":"execute_result","text":"'r'"}]},` +
		`{"cellType":"code","source":"x","cell_id":"c1","language":"python"},{"cellType":"markdown","source":"# h","cell_id":"m0"}]`
	if got != want {
		t.Fatalf("cells JSON:\n got %s\nwant %s", got, want)
	}
}

// D346-15 (Claude Code 2.1.346, capture cc-2.1.346/notebook): a notebook
// too large to read whole is read in part: offset is the first cell,
// counted from 1, limit how many cells.
func TestReadPartOfALargeNotebook(t *testing.T) {
	ws, reg := testWorkspace(t)
	var cells []string
	for i := 0; i < 600; i++ {
		cells = append(cells, fmt.Sprintf(`{"cell_type":"code","source":["x%d = %d\n","print(\"%s\")"],"outputs":[],"execution_count":null,"metadata":{}}`, i, i, strings.Repeat("v", 900)))
	}
	putFile(t, ws.Root(), "big.ipynb", []byte(`{"cells":[`+strings.Join(cells, ",")+`],"metadata":{"language_info":{"name":"python"}},"nbformat":4,"nbformat_minor":5}`))
	const jq = "Use Bash with jq to read specific portions:\n  cat <notebook_path> | jq '.cells[:20]' # First 20 cells\n"
	whole := "It has 600 cells. To read some of them, set offset to the first cell you want, counting from 1, and limit to how many cells. " + jq
	for _, in := range []string{`{"path":"big.ipynb"}`, `{"path":"big.ipynb","offset":599}`, `{"path":"big.ipynb","offset":700,"limit":2}`} {
		res := run(t, reg, "Read", in)
		if !res.IsError || !strings.HasPrefix(res.Output, "Notebook content (") || !strings.Contains(res.Output, ") exceeds maximum allowed size (256KB). "+whole) {
			t.Fatalf("%s:\n%.400s", in, res.Output)
		}
	}
	res := run(t, reg, "Read", `{"path":"big.ipynb","offset":3,"limit":4}`)
	if res.IsError || !strings.HasPrefix(res.Output, `<cell id="cell-2">x2 = 2`) || strings.Contains(res.Output, `id="cell-6"`) ||
		!strings.HasSuffix(res.Output, "</cell id=\"cell-5\">\n\nThese are cells 3 to 6 of 600.") {
		t.Fatalf("offset 3 limit 4:\n%.200s\n…\n%s", res.Output, res.Output[max(0, len(res.Output)-120):])
	}
	// offset defaults to 1 (0 acts as 1); the range ends with the notebook.
	for in, want := range map[string]string{
		`{"path":"big.ipynb","limit":2}`:              "\nThese are cells 1 to 2 of 600.",
		`{"path":"big.ipynb","offset":600,"limit":5}`: "\nThese are cells 600 to 600 of 600.",
	} {
		if res := run(t, reg, "Read", in); res.IsError || !strings.HasSuffix(res.Output, want) {
			t.Fatalf("%s:\n%s", in, res.Output[max(0, len(res.Output)-160):])
		}
	}
	res = run(t, reg, "Read", `{"path":"big.ipynb","offset":1,"limit":500}`)
	if !res.IsError || !strings.Contains(res.Output, ") exceeds maximum allowed size (256KB). Those cells are too large together. Ask for fewer. "+jq) {
		t.Fatalf("too many cells:\n%.400s", res.Output)
	}
	// A notebook that fits ignores offset and limit.
	putFile(t, ws.Root(), "nb.ipynb", []byte(testNotebook))
	if res := run(t, reg, "Read", `{"path":"nb.ipynb","offset":2,"limit":1}`); res.IsError || strings.Contains(res.Output, "These are cells") || !strings.Contains(res.Output, `<cell id="m1">`) {
		t.Fatalf("small notebook:\n%s", res.Output)
	}
}
