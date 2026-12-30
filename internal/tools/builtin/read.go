package builtin

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/workspace"
)

// Read is Claude Code's Read (2.1.336; docs/cc-parity/read-glob-notebook.md):
// text with line numbers ("N\t<line>"), images as image blocks, PDFs as a
// document or as page pictures (pages), notebooks as cells with outputs.
// Its limits and texts are Claude Code's, word for word, with sxh's tool
// names.
const (
	// readMaxSizeBytes bounds a whole-file text read (Claude Code: 256 KiB).
	readMaxSizeBytes = 256 << 10
	// readMaxTokens bounds the text a read returns (Claude Code: 25000,
	// CLAUDE_CODE_FILE_READ_MAX_OUTPUT_TOKENS).
	readMaxTokens = 25000
	// readSelectedBytesPerToken bounds the bytes of a line range
	// (Claude Code: maxTokens*128).
	readSelectedBytesPerToken = 128
	// readLargeTokens is the room of a read with allow_large when the
	// call carries none (tools.ReadRoom: a call outside a model's
	// response, a model whose window is unknown). Claude Code lifts the
	// limits to the room its response has: 70% of the tokens left
	// before the conversation is compacted.
	readLargeTokens = 100000
	// readLargeBytesPerToken is the size limit of a whole-file read
	// with allow_large per token of room (Claude Code 2.1.358, live: a
	// room of 256818 tokens reads "maximum allowed size (2.2MB)", 98436
	// "864.8KB", 32894 "296.1KB").
	readLargeBytesPerToken = 9
	// readBinaryProbe is the head of a file searched for NUL bytes.
	readBinaryProbe = 8192
	// readDefaultLines is the "Reads up to N lines by default" of
	// Claude Code's description (its code reads the whole file within
	// the limits above).
	readDefaultLines = 2000
)

// readFile reads a file. It also reads, by absolute path, the files the
// daemon keeps for the session outside the workspace (the log of one of
// its background commands, a saved command output), when the application
// installed SessionFiles: Claude Code's notices tell the model to "use
// Read on that file path" (TaskStop/Read texts, <task-notification>
// <output-file>).
type readFile struct {
	ws *workspace.Workspace
	// sessionFile reports whether an absolute path outside the workspace
	// is a daemon-kept file of the calling session (nil: none is).
	sessionFile func(ctx context.Context, sessionID, path string) bool
}

func (t *readFile) Definition() tools.Definition {
	return tools.Definition{
		Name:        "Read",
		Description: ClaudeCodeDescription("Read"),
		InputSchema: ClaudeCodeSchema("Read"),
		Effects:     []tools.Effect{tools.EffectRead},
		// Claude Code 2.1.351 runs a response's reads at the same time
		// (parity harness parallel.stream-json: the second Read's result
		// came first).
		ConcurrencySafe: true,
		ResourceKey:     "file_path|path",
	}
}

// SetSessionFiles installs the check that lets Read read a
// session's daemon-kept files outside the workspace (see readFile).
func SetSessionFiles(reg *tools.Registry, fn func(ctx context.Context, sessionID, path string) bool) {
	if reg == nil {
		return
	}
	if t, err := reg.Get("Read"); err == nil {
		if rf, ok := t.(*readFile); ok {
			rf.sessionFile = fn
		}
	}
}

// readArgs is Read's input after Claude Code's coercions: numbers
// may come as strings or one-element arrays, a negative offset and a
// limit below 1 are dropped, length is taken as limit, an empty pages is
// no pages.
type readArgs struct {
	Path       string
	Offset     int // 0: not given
	Limit      int // 0: not given
	Pages      string
	AllowLarge bool
}

func parseReadArgs(input json.RawMessage) (readArgs, error) {
	var a readArgs
	var m map[string]json.RawMessage
	if err := json.Unmarshal(input, &m); err != nil {
		return a, err
	}
	str := func(k string) (string, bool) {
		raw, ok := m[k]
		if !ok || string(raw) == "null" {
			return "", false
		}
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return "", false
		}
		return s, true
	}
	num := func(k string) (int, bool) {
		raw, ok := m[k]
		if !ok || string(raw) == "null" {
			return 0, false
		}
		var arr []json.RawMessage
		if json.Unmarshal(raw, &arr) == nil && len(arr) == 1 {
			raw = arr[0]
		}
		var f float64
		if json.Unmarshal(raw, &f) == nil {
			return int(f), true
		}
		var s string
		if json.Unmarshal(raw, &s) == nil {
			if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
				return n, true
			}
		}
		return 0, false
	}
	a.Path, _ = str("file_path")
	if a.Path == "" {
		a.Path, _ = str("path") // sxh 0.1.34's name of file_path
	}
	if n, ok := num("offset"); ok && n > 0 {
		a.Offset = n
	}
	if n, ok := num("limit"); ok && n > 0 {
		a.Limit = n
	} else if !ok {
		if n, ok := num("length"); ok && n > 0 {
			a.Limit = n
		}
	}
	if s, ok := str("pages"); ok && strings.TrimSpace(s) != "" {
		a.Pages = s
	}
	if raw, ok := m["allow_large"]; ok {
		var b bool
		var s string
		if json.Unmarshal(raw, &b) == nil {
			a.AllowLarge = b
		} else if json.Unmarshal(raw, &s) == nil {
			a.AllowLarge = s == "true"
		}
	}
	return a, nil
}

// Validate implements tools.Validator: Claude Code's Read checks the
// pages parameter and refuses a binary file by its extension before
// asking for permission.
func (t *readFile) Validate(ctx context.Context, input json.RawMessage) string {
	a, err := parseReadArgs(input)
	if err != nil || a.Path == "" {
		return ""
	}
	if msg := nulInPath("Read", "file_path", a.Path); msg != "" {
		return msg
	}
	if a.Pages != "" {
		if _, msg := parsePages(a.Pages); msg != "" {
			return msg
		}
	}
	abs := t.ws.Locate(a.Path).Abs
	ext := strings.ToLower(filepath.Ext(abs))
	if binaryExts[ext] && !imageExts[ext] && ext != ".pdf" {
		return fmt.Sprintf("This tool cannot read binary files. The file appears to be a binary %s file. Use a skill for this file type if one is available, or a shell command or script that can read the format.", ext)
	}
	// The device guard (device_guard.go): /dev/zero, /proc/N/environ.
	if msg := deviceRefusal(a.Path, abs, realOrSelf(abs)); msg != "" {
		return msg
	}
	return ""
}

func (t *readFile) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	a, err := parseReadArgs(input)
	if err != nil {
		return tools.Result{}, err
	}
	if a.Path == "" {
		// Claude Code 2.1.358 (live) resolves an empty file_path to the
		// working directory: "EISDIR: illegal operation on a directory,
		// read '<cwd>'".
		a.Path = t.ws.Locate(".").Abs
	}
	fail := func(msg string) (tools.Result, error) { return tools.Result{Output: msg, IsError: true}, nil }
	if msg := t.Validate(ctx, input); msg != "" {
		return fail(msg)
	}
	// The file to open: inside the working directories, one the gate
	// allowed, or a daemon-kept file of the session.
	var abs, statePath string
	if loc, err := reach(ctx, t.ws, a.Path); err == nil {
		abs, statePath = loc.Abs, loc.Real
	} else if t.isSessionFile(ctx, a.Path) {
		abs = filepath.Clean(a.Path)
		statePath, _ = filepath.EvalSymlinks(abs)
	} else {
		return fail(err.Error())
	}
	st, err := os.Stat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return fail(t.notFound(abs))
		}
		if msg, ok := nodeFileError(err, "stat", abs); ok {
			return fail(msg)
		}
		return fail(err.Error())
	}
	if st.IsDir() {
		shown := abs
		if strings.HasSuffix(a.Path, "/") && abs != "/" {
			// Node's text for a path given with a final slash (live
			// 2.1.358: read '<dir>//').
			shown += "//"
		}
		return fail(fmt.Sprintf("EISDIR: illegal operation on a directory, read '%s'", shown))
	}
	r := &reader{t: t, ctx: ctx, a: a, abs: abs, statePath: statePath, shown: t.ws.DisplayPath(abs)}
	res, err := r.read(st)
	r.undoIfStopped()
	if err == nil && !res.IsError {
		res.Real = statePath
	}
	return res, err
}

// read reads the file as its kind asks: a notebook, an image, a PDF or
// text.
func (r *reader) read(st os.FileInfo) (tools.Result, error) {
	ext := strings.ToLower(filepath.Ext(r.abs))
	switch {
	case ext == ".ipynb":
		return r.notebook()
	case imageExts[ext]:
		return r.image()
	case ext == ".pdf":
		return r.pdf()
	case ext == "":
		if head, err := readHead(r.abs, 16); err == nil && ImageMediaType(head) != "" && st.Mode().IsRegular() {
			return r.image()
		}
	}
	return r.text(st)
}

// notFound is Claude Code's text for a missing file, with its guess at
// the file meant.
func (t *readFile) notFound(abs string) string { return missingFile(t.ws.Root(), abs) }

// missingFile is the text of Read and Edit for a missing file.
func missingFile(cwd, abs string) string {
	msg := fmt.Sprintf("File does not exist. Note: your current working directory is %s.", cwd)
	if s := underCwd(cwd, abs); s != "" {
		msg += " Did you mean " + s + "?"
	} else if s := similarFile(abs); s != "" {
		msg += " Did you mean " + s + "?"
	}
	return msg
}

// similarExt is the extension a similar file may have (Claude Code's
// findSimilarFile).
var similarExt = regexp.MustCompile(`^(\.[\p{L}\p{N}_+~#-]{1,32})?$`)

// similarFile names a file of the same folder with the same name and
// another extension, by its whole path (Claude Code 2.1.358, live).
func similarFile(abs string) string {
	dir, base := filepath.Split(abs)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		n := e.Name()
		ext := filepath.Ext(n)
		if strings.HasPrefix(n, stem) && similarExt.MatchString(ext) && strings.TrimSuffix(n, ext) == stem && filepath.Join(dir, n) != abs {
			return filepath.Join(dir, n)
		}
	}
	return ""
}

// underCwd is Claude Code's guess for a path that left out the working
// directory's last folder: a missing file under the parent of the
// working directory (not under it) that exists at the same place under
// the working directory.
func underCwd(cwd, abs string) string {
	parent := filepath.Dir(cwd)
	rel, err := filepath.Rel(parent, abs)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || abs == cwd || strings.HasPrefix(abs, cwd+string(filepath.Separator)) {
		return ""
	}
	cand := filepath.Join(cwd, rel)
	if _, err := os.Stat(cand); err == nil {
		return cand
	}
	return ""
}

// PathScope implements tools.PathScoper. A daemon-kept file of the
// calling session is Internal: readable without asking.
func (t *readFile) PathScope(ctx context.Context, input json.RawMessage) tools.Scope {
	sc := pathScope(t.ws, input, "file_path|path", false)
	if p := sc.Path; p != nil && p.Outside && t.isSessionFile(ctx, p.Abs) {
		p.Outside, p.Internal = false, true
	}
	return sc
}

// isSessionFile reports whether an absolute path (and its symlink-free
// form) is a daemon-kept regular file of the calling session.
func (t *readFile) isSessionFile(ctx context.Context, p string) bool {
	if t.sessionFile == nil || !filepath.IsAbs(p) {
		return false
	}
	cc, _ := tools.CallFrom(ctx)
	if cc.SessionID == "" {
		return false
	}
	clean := filepath.Clean(p)
	real, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return false
	}
	if st, err := os.Stat(real); err != nil || !st.Mode().IsRegular() {
		return false
	}
	return t.sessionFile(ctx, cc.SessionID, clean) && t.sessionFile(ctx, cc.SessionID, real)
}

// reader is one Read call.
type reader struct {
	t         *readFile
	ctx       context.Context
	a         readArgs
	abs       string // the path opened
	statePath string // the symlink-free path of the read state
	shown     string // the path as messages show it

	// What record replaced, so that a stopped call can put it back.
	recorded, hadPrev bool
	prev              fileRead
}

func (r *reader) fail(msg string) (tools.Result, error) {
	return tools.Result{Output: msg, IsError: true}, nil
}

// tooLarge refuses a file over the size limit, with its size for
// clients (read.file_bytes; Claude Code's tool_result_meta
// file_refusal {reason: too_large, bytes}: 2.1.358, live, oddread2).
func (r *reader) tooLarge(size int64, msg string) (tools.Result, error) {
	return tools.Result{Output: msg, IsError: true, Data: map[string]any{"read": map[string]any{"file_bytes": size}}}, nil
}

// record remembers what the session saw of the file (filestate.go).
// A call stopped while it reads records nothing: the model never sees
// the content, so the write guard must not count the file as read
// (Claude Code 2.1.348: "Fixed Claude being able to overwrite a notebook
// that it hadn't seen, or any file on older models, after you stopped it
// while it was reading that file").
func (r *reader) record(data []byte, offset, limit int, partial bool) {
	if r.ctx.Err() != nil {
		return
	}
	if cc, _ := tools.CallFrom(r.ctx); cc.SessionID != "" && r.statePath != "" {
		withSessionFiles(cc.SessionID, func(s *sessionFiles) {
			r.prev, r.hadPrev = s.reads[r.statePath]
		})
		r.recorded = true
		recordReadAs(cc.SessionID, r.statePath, data, offset, limit, partial, true)
		noteVia(cc.SessionID, r.statePath, r.abs)
	}
}

// undoIfStopped puts back the read state record replaced when the call
// was stopped before its result could reach the model.
func (r *reader) undoIfStopped() {
	if !r.recorded || r.ctx.Err() == nil {
		return
	}
	cc, _ := tools.CallFrom(r.ctx)
	withSessionFiles(cc.SessionID, func(s *sessionFiles) {
		if r.hadPrev {
			s.reads[r.statePath] = r.prev
		} else {
			s.unset(r.statePath)
		}
	})
}

// tokenCap is the token limit of a read without allow_large.
func (r *reader) tokenCap() int {
	// CLAUDE_CODE_FILE_READ_MAX_OUTPUT_TOKENS (SXH_FILE_READ_MAX_OUTPUT_TOKENS)
	// of the session's environment replaces the 25000 tokens.
	if v, ok := netx.LookupFor(r.ctx)("CLAUDE_CODE_FILE_READ_MAX_OUTPUT_TOKENS"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
			return n
		}
	}
	return readMaxTokens
}

// room is the room a read with allow_large has now, in tokens
// (tools.ReadRoom; readLargeTokens without one).
func (r *reader) room() int {
	if rr := tools.ReadRoomFrom(r.ctx); rr != nil {
		return rr.Tokens()
	}
	return readLargeTokens
}

// largeBytes is the size limit of a whole-file read with a room of
// tokens: never under the usual limit.
func largeBytes(room int) int64 {
	return max(readMaxSizeBytes, int64(room)*readLargeBytesPerToken)
}

// limits are the text limits of the call. large: allow_large lifts
// them, to the room the response has; it does not when that room is
// no more than the usual token limit (Claude Code 2.1.358, live: such
// a read comes as its usual first page, "cap 25000").
func (r *reader) limits() (maxBytes int64, maxTokens int, large bool) {
	maxTokens = r.tokenCap()
	if r.a.AllowLarge {
		if room := r.room(); room > maxTokens {
			return largeBytes(room), room, true
		}
	}
	return readMaxSizeBytes, maxTokens, false
}

// largeHint is the end of a too-large refusal (Claude Code's y7e): how
// allow_large would help. It would when the text fits the room the
// response has.
func (r *reader) largeHint(bytes int64, tokens int) string {
	room := r.room()
	fits := room > r.tokenCap() && (bytes == 0 || bytes <= largeBytes(room)) && (tokens == 0 || tokens <= room)
	if r.a.AllowLarge || !fits {
		return " Even with allow_large, this is more than fits in the context you have left this turn (other large reads in the same turn share that room)."
	}
	return " To read it anyway, up to what still fits in your context, call Read again with allow_large: true — only if you genuinely need all of it or the user asked for the whole file."
}

// estimateTokens is Claude Code's rough token count of text: its length
// in UTF-16 code units (JavaScript's length) over four, two for JSON,
// which tokenizes densely, rounded half up (Math.round; parity capture
// read-state, count_tokens refused: 159893 characters give 39973
// tokens, 100002 give 25001).
func estimateTokens(s, ext string) int {
	per := 4
	if ext == ".json" || ext == ".ipynb" {
		per = 2
	}
	return (utf16Len(s) + per/2) / per
}

// tokensOf is Claude Code's token count of what Read returns: the
// estimate, and when that is over a quarter of the cap, the provider's
// count (count_tokens) when it has one, else the estimate again
// (Claude Code falls back to it when the count fails; an
// OpenAI-compatible provider has nothing to count with).
func (r *reader) tokensOf(content, ext string, maxTokens int) int {
	return r.tokensAs(content, content, ext, maxTokens)
}

// tokensAs is tokensOf for a text that is counted in another form
// (counted: with its line numbers, for a read with allow_large): the
// estimate of the text itself decides whether it is counted at all
// (Claude Code 2.1.358, live, parity run oddread3: 5000 short lines
// read with allow_large are not sent to count_tokens, 20000 are).
func (r *reader) tokensAs(content, counted, ext string, maxTokens int) int {
	est := estimateTokens(content, ext)
	if float64(est) <= float64(maxTokens)/4 {
		return est
	}
	if count := tools.TokenCounterFrom(r.ctx); count != nil {
		if n, ok := count(r.ctx, counted); ok {
			return n
		}
	}
	return estimateTokens(counted, ext)
}

// textFile is what a text read saw.
type textFile struct {
	lines      []string // the lines read (no line ends)
	startLine  int      // 1-based number of lines[0]
	totalLines int      // lines in the file (a final newline ends an empty last line)
	notText    string   // why the file is not plain UTF-8 text ("" when it is)
}

// errRangeTooLarge reports a line range over the byte bound.
type errRangeTooLarge struct{ bytes, max int64 }

func (e errRangeTooLarge) Error() string {
	return fmt.Sprintf("The requested line range contains over %s of text, more than a read can return. Use a smaller limit — or, if a single line is this large, no limit will fit it: search for specific content instead.", humanBytes(e.max))
}

// text reads a text file (Claude Code's text path of Read).
func (r *reader) text(st os.FileInfo) (tools.Result, error) {
	maxBytes, maxTokens, large := r.limits()
	tokenCap := r.tokenCap()
	start := 0
	if r.a.Offset > 0 {
		start = r.a.Offset - 1
	}
	whole := r.a.Limit == 0
	if whole && st.Mode().IsRegular() && st.Size() > maxBytes {
		return r.tooLarge(st.Size(), fmt.Sprintf("File content (%s) exceeds maximum allowed size (%s). Use offset and limit parameters to read specific portions of the file, or search for specific content instead of reading the whole file.%s",
			humanBytes(st.Size()), humanBytes(maxBytes), r.largeHint(st.Size(), 0)))
	}
	maxSelected := int64(tokenCap) * readSelectedBytesPerToken
	if maxSelected < maxBytes {
		maxSelected = maxBytes
	}
	f, err := os.Open(r.abs)
	if err != nil {
		if msg, ok := nodeFileError(err, "open", r.abs); ok {
			return r.fail(msg)
		}
		return r.fail(err.Error())
	}
	defer f.Close()
	var src io.Reader = f
	if whole {
		// A pipe or a device: no more than the size limit plus one.
		src = io.LimitReader(f, maxBytes+1)
	}
	tf, err := readLines(src, start, r.a.Limit, maxSelected)
	if err != nil {
		var big errRangeTooLarge
		if errors.As(err, &big) {
			return r.fail(big.Error() + r.largeHint(big.bytes, 0))
		}
		return r.fail(err.Error())
	}
	content := strings.Join(tf.lines, "\n")
	if whole && int64(len(content)) > maxBytes {
		return r.tooLarge(int64(len(content)), fmt.Sprintf("File content (%s) exceeds maximum allowed size (%s). Use offset and limit parameters to read specific portions of the file, or search for specific content instead of reading the whole file.%s",
			humanBytes(int64(len(content))), humanBytes(maxBytes), r.largeHint(int64(len(content)), 0)))
	}
	ext := strings.ToLower(filepath.Ext(r.abs))
	numLines := len(tf.lines)
	banner := ""
	limit := r.a.Limit
	partial := false
	// With allow_large the text is counted as it is returned, with its
	// line numbers, and charged to the room of the response (Claude
	// Code 2.1.358, live: count_tokens is sent the numbered text, and
	// two reads of one response share the room).
	counted, paged, fitLines := content, content, tf.lines
	if large && content != "" {
		counted = numberLines(content, tf.startLine)
		paged, fitLines = counted, strings.Split(counted, "\n")
	}
	tokens := r.tokensAs(content, counted, ext, tokenCap)
	over := tokens > maxTokens
	roomWas := maxTokens
	if large {
		if rr := tools.ReadRoomFrom(r.ctx); rr != nil {
			var ok bool
			roomWas, ok = rr.Take(tokens)
			over = !ok
		}
	}
	if over {
		if !(r.a.Offset <= 1 && r.a.Limit == 0) {
			maxTokens = roomWas
			if fit := linesWithin(fitLines, tokens, tokenCap); fit > 0 {
				return r.fail(fmt.Sprintf("File content (%d tokens) exceeds maximum allowed tokens (%d). That count is for the range asked for. With this offset, set limit to %d or less, or search for specific content.%s",
					tokens, maxTokens, fit, r.largeHint(0, tokens)))
			}
			return r.fail(fmt.Sprintf("File content (%d tokens) exceeds maximum allowed tokens (%d). Use offset and limit parameters to read specific portions of the file, or search for specific content instead of reading the whole file.%s",
				tokens, maxTokens, r.largeHint(0, tokens)))
		}
		// A whole-file read over the token cap shows its first page,
		// marked partial (Claude Code's PARTIAL view): the page of the
		// usual cap, also when the room of allow_large was the limit.
		capText := fmt.Sprintf("cap %d", tokenCap)
		if large {
			capText = fmt.Sprintf("allow_large had room for %d tokens this turn", roomWas)
		}
		content, numLines, banner = r.firstPage(tf, content, paged, tokens, tokenCap, capText)
		limit, partial = numLines, true
	}
	// What the session saw (filestate.go): the whole file, a range of
	// lines, or a page of it.
	offset := r.a.Offset
	if !partial && start == 0 && start+numLines >= tf.totalLines {
		offset, limit = 0, 0
	}
	r.record([]byte(content), offset, limit, partial)

	var out string
	switch {
	case content != "":
		out = numberLines(content, tf.startLine)
	case numLines >= 1 && tf.totalLines > 1:
		out = fmt.Sprintf("%d\t", tf.startLine)
	case numLines >= 1 || tf.totalLines == 0:
		out = "<system-reminder>Warning: the file exists but the contents are empty.</system-reminder>"
	default:
		out = fmt.Sprintf("<system-reminder>Warning: the file exists but is shorter than the provided offset (%d). The file has %d lines.</system-reminder>", tf.startLine, tf.totalLines)
	}
	if tf.notText != "" {
		out += "\n\n" + notTextNotice(tf.notText)
	}
	read := map[string]any{"type": "text", "lines": numLines, "start_line": tf.startLine, "total_lines": tf.totalLines}
	if tf.notText != "" {
		// Why the file is no plain UTF-8 text (Claude Code's
		// tool_use_result file.notText; feature tool_result_read_text).
		read["not_text"] = tf.notText
	}
	if strings.IndexByte(content, 0) >= 0 {
		// The text with its NUL bytes, which the model reads as spaces
		// (Claude Code's file.content keeps them: 2.1.358, live, parity
		// runs oddread and oddedit2).
		read["text"] = strings.ReplaceAll(content, "\r\n", "\n")
	}
	if partial {
		// A whole-file read cut to its first page by the token limit
		// (Claude Code's file.truncatedByTokenCap).
		read["partial"] = true
	}
	return tools.Result{
		Output: out,
		// Claude Code sends the PARTIAL view banner as a system message
		// after the result (parity capture read-state/partial-view).
		SystemNote: banner,
		Data:       map[string]any{"path": r.a.Path, "size": len(content), "read": read},
	}, nil
}

// firstPage cuts a whole-file read over the token cap to its first page
// and writes Claude Code's banner for it.
func (r *reader) firstPage(tf textFile, content, counted string, tokens, maxTokens int, capText string) (string, int, string) {
	// Claude Code measures in UTF-16 code units (JavaScript's length).
	// counted is the text the tokens were counted on (the numbered text
	// for a read with allow_large).
	charsPerToken := float64(utf16Len(counted)) / float64(max(1, tokens))
	if charsPerToken < 0.5 {
		charsPerToken = 0.5
	}
	est := func(s string) float64 { return float64(utf16Len(s)) / charsPerToken }
	lines := tf.lines
	n := int(float64(len(lines)) * float64(maxTokens) / float64(max(1, tokens)) * 0.85)
	n = max(1, min(len(lines), n))
	page := strings.Join(lines[:n], "\n")
	for i := 0; i < 6; i++ {
		if est(page) <= float64(maxTokens) || n <= 1 {
			break
		}
		n = max(1, int(float64(n)*0.7))
		page = strings.Join(lines[:n], "\n")
	}
	byChars := false
	if est(page) > float64(maxTokens) || strings.TrimSpace(page) == "" {
		cut := max(1, int(float64(maxTokens)*charsPerToken*0.85))
		for i := 0; i < 6; i++ {
			page = utf16Prefix(content, cut)
			if est(page) <= float64(maxTokens) {
				break
			}
			cut = max(1, int(float64(cut)*0.7))
		}
		for len(page) > 0 && !utf8.ValidString(page) {
			page = page[:len(page)-1]
		}
		byChars = true
		n = strings.Count(page, "\n") + 1
	}
	hint := r.largeHint(0, tokens)
	var banner string
	if !byChars && n < tf.totalLines {
		banner = fmt.Sprintf("[Truncated: PARTIAL view — %s: showing lines 1-%d of %d total (%d tokens, %s). Call Read with offset=%d limit=%d for the next page, or Grep to find a specific section.%s Do NOT answer from this page alone if the answer may be further in the file.]",
			r.abs, n, tf.totalLines, tokens, capText, n+1, n, hint)
	} else {
		banner = fmt.Sprintf("[Truncated: PARTIAL view — %s: showing the first %d of %d characters (%d tokens, %s); this file has very long lines and cannot be paginated by line. Use Grep to find a specific section, or Read with offset/limit to page through it.%s Do NOT answer from this excerpt alone if the answer may be elsewhere in the file.]",
			r.abs, utf16Len(page), utf16Len(content), tokens, capText, hint)
	}
	return page, n, banner
}

// numberLines prefixes each line with its number and a tab (Claude
// Code's cat -n format: "N\t<line>"); a carriage return ending a line is
// dropped.
func numberLines(content string, start int) string {
	var b strings.Builder
	b.Grow(len(content) + 8*(strings.Count(content, "\n")+1))
	n := start
	for {
		i := strings.IndexByte(content, '\n')
		line := content
		if i >= 0 {
			line = content[:i]
		}
		b.WriteString(strconv.Itoa(n))
		b.WriteByte('\t')
		line = strings.TrimSuffix(line, "\r")
		if strings.IndexByte(line, 0) >= 0 {
			// A NUL byte reaches the model as a space, as in a
			// command's output (live 2.1.358: "a\0b" reads "a b").
			line = strings.ReplaceAll(line, "\x00", " ")
		}
		b.WriteString(line)
		if i < 0 {
			break
		}
		b.WriteByte('\n')
		content = content[i+1:]
		n++
	}
	return b.String()
}

// readLines reads the lines [start, start+limit) of src (limit 0: to the
// end), counts them all, and checks the text: Claude Code's encoding
// detection (UTF-32LE refused, UTF-16LE behind its byte-order mark, else UTF-8, a UTF-8
// byte-order mark dropped) and its notes on text that is not plain
// UTF-8. maxSelected bounds the bytes of the lines kept.
func readLines(src io.Reader, start, limit int, maxSelected int64) (textFile, error) {
	br := bufio.NewReaderSize(src, 64<<10)
	head, _ := br.Peek(readBinaryProbe)
	tf := textFile{startLine: start + 1}
	// UTF-32LE starts with the UTF-16LE mark followed by two NULs
	// (Claude Code 2.1.341 checks it first and leaves it undecoded).
	utf32le := len(head) >= 4 && head[0] == 0xFF && head[1] == 0xFE && head[2] == 0 && head[3] == 0
	if len(head) >= 2 && head[0] == 0xFF && head[1] == 0xFE && !utf32le {
		data, err := io.ReadAll(br)
		if err != nil {
			return tf, err
		}
		if len(data)%2 != 0 {
			tf.notText = "utf16le_odd_length"
		}
		return selectLines(&tf, decodeUTF16LE(data[2:]), start, limit, maxSelected)
	}
	if !utf32le && looksUTF16LE(head) {
		// UTF-16LE without a byte-order mark: decoded, with the note on
		// NUL bytes (Claude Code 2.1.348, D348-42; probe of 2.1.351:
		// text whose characters are ASCII or Latin-1, every second byte
		// NUL; UTF-16BE and other UTF-16 stay undecoded).
		data, err := io.ReadAll(br)
		if err != nil {
			return tf, err
		}
		tf.notText = "nul"
		return selectLines(&tf, decodeUTF16LE(data), start, limit, maxSelected)
	}
	switch {
	case utf32le:
		tf.notText = "utf32le"
	case len(head) >= 2 && head[0] == 0xFE && head[1] == 0xFF:
		tf.notText = "utf16be"
	case bytes.IndexByte(head, 0) >= 0:
		tf.notText = "nul"
	}
	first := true
	var selected int64
	end := -1
	if limit > 0 {
		end = start + limit
	}
	n := 0
	for {
		line, err := br.ReadString('\n')
		if err != nil && err != io.EOF {
			return tf, err
		}
		last := err == io.EOF
		if first {
			line = strings.TrimPrefix(line, "\ufeff")
			first = false
		}
		text := strings.TrimSuffix(line, "\n")
		if tf.notText == "" && !utf8.ValidString(text) {
			tf.notText = "not_utf8"
		}
		if n >= start && (end < 0 || n < end) {
			text = strings.TrimSuffix(text, "\r")
			if !utf8.ValidString(text) {
				text = lossyUTF8(text)
			}
			add := int64(len(text))
			if len(tf.lines) > 0 {
				add++
			}
			if limit > 0 && selected+add > maxSelected {
				return tf, errRangeTooLarge{bytes: selected + add, max: maxSelected}
			}
			selected += add
			tf.lines = append(tf.lines, text)
		}
		n++
		if last {
			break
		}
	}
	tf.totalLines = n
	return tf, nil
}

// selectLines cuts the lines of decoded text as readLines does.
func selectLines(tf *textFile, s string, start, limit int, maxSelected int64) (textFile, error) {
	all := strings.Split(s, "\n")
	tf.totalLines = len(all)
	end := len(all)
	if limit > 0 && start+limit < end {
		end = start + limit
	}
	var selected int64
	for i := start; i < end; i++ {
		line := strings.TrimSuffix(all[i], "\r")
		selected += int64(len(line)) + 1
		if limit > 0 && selected > maxSelected {
			return *tf, errRangeTooLarge{bytes: selected, max: maxSelected}
		}
		tf.lines = append(tf.lines, line)
	}
	return *tf, nil
}

// looksUTF16LE reports text in UTF-16LE without a byte-order mark: an
// even number of bytes (in the head read) whose odd bytes are nearly
// all NUL and whose even bytes nearly never are.
func looksUTF16LE(head []byte) bool {
	pairs := len(head) / 2
	if pairs == 0 || (head[0] == 0xFF && len(head) > 1 && head[1] == 0xFE) {
		return false
	}
	odd, even := 0, 0
	for i := 0; i+1 < len(head); i += 2 {
		if head[i] == 0 {
			even++
		}
		if head[i+1] == 0 {
			odd++
		}
	}
	return odd*10 >= pairs*9 && even*10 <= pairs
}

// decodeUTF16LE decodes little-endian UTF-16 (an odd last byte dropped).
func decodeUTF16LE(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
	}
	return string(utf16.Decode(u))
}

// notTexts are Claude Code's descriptions of text that is not plain
// UTF-8.
var notTexts = map[string]string{
	"not_utf8":           "is not valid UTF-8: it uses a legacy encoding such as Windows-1252, Shift-JIS or GBK, it is UTF-8 with damaged or cut-off characters, or it is binary",
	"nul":                "has NUL bytes in its first 8 KB: binary data, UTF-32, UTF-16 without a byte-order mark, or text with embedded NULs",
	"utf32le":            "is UTF-32 little-endian (it starts FF FE 00 00), which these tools cannot write",
	"utf16be":            "is UTF-16 big-endian (it starts FE FF), which these tools cannot write",
	"utf16le_odd_length": "starts with the UTF-16LE byte-order mark (FF FE) but has an odd number of bytes",
}

// notTextNotice is the note Read adds after such a file's text.
func notTextNotice(kind string) string {
	if kind == "utf16le_odd_length" {
		return fmt.Sprintf("[This file %s. Its last byte is not shown above. Edit will refuse it until its length is fixed; Write can replace it.]", notTexts[kind])
	}
	extra := ""
	if kind == "not_utf8" {
		extra = " Its undecodable bytes show above as U+FFFD."
	}
	// Claude Code 2.1.351's wording (probe 2026-12-17).
	return fmt.Sprintf("[This file %s.%s Edit and Write will refuse it: to change it, use a shell command that keeps its encoding and other bytes, or ask the user whether to convert it to UTF-8 or repair it.]", notTexts[kind], extra)
}

// readHead reads the first n bytes of a file.
func readHead(p string, n int) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, n)
	k, err := io.ReadFull(f, buf)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return nil, err
	}
	return buf[:k], nil
}

// humanBytes formats a size as Claude Code does (bn): "312.5KB", "256KB".
func humanBytes(n int64) string {
	units := []string{"bytes", "KB", "MB", "GB"}
	if n < 1024 {
		return fmt.Sprintf("%d bytes", n)
	}
	v := float64(n)
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	s := strconv.FormatFloat(v, 'f', 1, 64)
	s = strings.TrimSuffix(s, ".0")
	return s + units[i]
}

// binaryExts are the extensions Claude Code's Read refuses as binary
// (images and PDFs are read as such).
var binaryExts = func() map[string]bool {
	m := map[string]bool{}
	for _, e := range strings.Fields(`.png .jpg .jpeg .gif .bmp .ico .webp .tiff .tif .heic .heif .avif .psd .ai .eps
		.mp4 .mov .avi .mkv .webm .wmv .flv .m4v .mpeg .mpg .mp3 .wav .ogg .flac .aac .m4a .wma .aiff .opus
		.zip .tar .gz .bz2 .7z .rar .xz .z .tgz .iso .zst .lz4 .whl .exe .dll .so .dylib .bin .o .a .obj .lib
		.app .msi .deb .rpm .dmg .apk .pdf .doc .docx .docm .dotx .dotm .xls .xlsx .xlsm .xlsb .xltx .xltm
		.ppt .pptx .pptm .ppsx .ppsm .potx .potm .odt .ods .odp .numbers .epub .ttf .otf .woff .woff2 .eot
		.pyc .pyo .class .jar .war .ear .node .wasm .rlib .sqlite .sqlite3 .db .mdb .idx .parquet .feather
		.npy .npz .pickle .sketch .fig .xd .blend .3ds .max .swf .fla .lockb .dat .data`) {
		m[e] = true
	}
	return m
}()

// imageExts are the extensions read as images.
var imageExts = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true}

// linesWithin is the limit an over-large Read of a range is told to
// use: the number of lines, from the range's first, that fit in 85% of
// the share of the range's characters that maxTokens is of its tokens
// (Claude Code 2.1.358, live, probe rb of round 5: 13 ranges of three
// files, among them 30000 numbers of 50743 tokens: 13639; 300 lines of
// 500 characters of 38669 tokens: 164). A line counts with its
// newline. Seen with ASCII text only; counted here in UTF-16 units.
func linesWithin(lines []string, tokens, maxTokens int) int {
	if tokens <= 0 {
		return 0
	}
	size := func(l string) int { return len(utf16.Encode([]rune(l))) + 1 }
	total := 0
	for _, l := range lines {
		total += size(l)
	}
	budget := float64(total) * float64(maxTokens) / float64(tokens) * 0.85
	n, used := 0, 0
	for _, l := range lines {
		if used += size(l); float64(used) > budget {
			break
		}
		n++
	}
	return n
}
