package builtin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/workspace"
)

// readFile reads a workspace file. It also reads, by absolute path, the
// files the daemon keeps for the session outside the workspace (the log
// of one of its background commands, a saved command output), when the
// application installed SessionFiles: Claude Code's notices tell the
// model to "use Read on that file path" (TaskStop/Read texts,
// <task-notification> <output-file>).
type readFile struct {
	ws *workspace.Workspace
	// sessionFile reports whether an absolute path outside the workspace
	// is a daemon-kept file of the calling session (nil: none is).
	sessionFile func(ctx context.Context, sessionID, path string) bool
}

func (t *readFile) Definition() tools.Definition {
	return tools.Definition{
		Name: "read_file",
		Description: "Read a text file. path is relative to the workspace root or absolute; any file on the machine can be read, including the output file of one of this session's background commands or a saved command output. " +
			"Reading outside the workspace and its additional directories asks the user for permission unless the permission mode or rules allow it. " +
			"offset is the line number to start from (1 = the first line) and limit the number of lines to read; without them the whole file is read up to max_bytes.",
		InputSchema: schema(`{"path":{"type":"string","description":"The file to read: relative to the workspace root, or absolute."},"max_bytes":{"type":"integer"},"offset":{"type":"integer","minimum":1},"limit":{"type":"integer","minimum":1}}`),
		Effects:     []tools.Effect{tools.EffectRead},
		ResourceKey: "path",
	}
}

// SetSessionFiles installs the check that lets read_file read a
// session's daemon-kept files outside the workspace (see readFile).
func SetSessionFiles(reg *tools.Registry, fn func(ctx context.Context, sessionID, path string) bool) {
	if reg == nil {
		return
	}
	if t, err := reg.Get("read_file"); err == nil {
		if rf, ok := t.(*readFile); ok {
			rf.sessionFile = fn
		}
	}
}

func (t *readFile) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a struct {
		Path     string `json:"path"`
		MaxBytes int64  `json:"max_bytes"`
		Offset   int    `json:"offset"`
		Limit    int    `json:"limit"`
	}
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	if a.Path == "" {
		return tools.Result{}, fmt.Errorf("path is required")
	}
	maxBytes := a.MaxBytes
	if maxBytes <= 0 {
		maxBytes = 512 << 10
	}
	lines := a.Offset > 0 || a.Limit > 0
	readMax := maxBytes
	if lines {
		// Lines are cut from the whole file (up to a sane bound), then
		// capped at max_bytes.
		readMax = 64 << 20
	}
	var data []byte
	statePath := ""
	loc, err := reach(ctx, t.ws, a.Path)
	if err == nil {
		// One byte more than the cap tells a cut read from a whole one.
		data, err = t.ws.ReadFileAt(loc.Abs, a.Path, readMax+1)
		statePath = loc.Real
	} else if d, ok := t.readSessionFile(ctx, a.Path, readMax+1); ok {
		data, err = d, nil
		statePath, _ = filepath.EvalSymlinks(filepath.Clean(a.Path))
	}
	if err != nil {
		return tools.Result{Output: err.Error(), IsError: true}, nil
	}
	// What the session saw of the file (see filestate.go): the whole
	// file, a range of lines, or a part cut at max_bytes.
	cut := int64(len(data)) > readMax
	if cut {
		data = data[:readMax]
	}
	offset, limit := 0, 0
	if lines {
		whole := len(data)
		data = lineRange(data, a.Offset, a.Limit)
		if len(data) == whole && !cut {
			// The range is the whole file: a full read.
			a.Offset, a.Limit = 0, 0
		}
		offset, limit = a.Offset, a.Limit
		if int64(len(data)) > maxBytes {
			data = data[:maxBytes]
			cut = true
		}
	}
	if cc, _ := tools.CallFrom(ctx); cc.SessionID != "" && statePath != "" {
		recordRead(cc.SessionID, statePath, data, offset, limit, cut)
	}
	return tools.Result{
		Output: string(data),
		Data:   map[string]any{"path": a.Path, "size": len(data)},
	}, nil
}

// PathScope implements tools.PathScoper. A daemon-kept file of the
// calling session is Internal: readable without asking.
func (t *readFile) PathScope(ctx context.Context, input json.RawMessage) tools.Scope {
	sc := pathScope(t.ws, input, "path", false)
	if p := sc.Path; p != nil && p.Outside && t.isSessionFile(ctx, p.Abs) {
		p.Outside, p.Internal = false, true
	}
	return sc
}

// isSessionFile reports whether an absolute path (and its symlink-free
// form) is a daemon-kept file of the calling session.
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
	return err == nil && t.sessionFile(ctx, cc.SessionID, clean) && t.sessionFile(ctx, cc.SessionID, real)
}

// readSessionFile reads an absolute path outside the workspace when it is
// a daemon-kept file of the calling session (its symlink-free form is
// checked too).
func (t *readFile) readSessionFile(ctx context.Context, p string, maxBytes int64) ([]byte, bool) {
	if !t.isSessionFile(ctx, p) {
		return nil, false
	}
	real, err := filepath.EvalSymlinks(filepath.Clean(p))
	if err != nil {
		return nil, false
	}
	f, err := os.Open(real)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil {
		return nil, false
	}
	return data, true
}

// lineRange keeps limit lines from line offset (1-based; 0 = from the
// first; limit 0 = to the end).
func lineRange(data []byte, offset, limit int) []byte {
	if offset < 1 {
		offset = 1
	}
	start := 0
	for n := 1; n < offset; n++ {
		i := bytes.IndexByte(data[start:], '\n')
		if i < 0 {
			return nil
		}
		start += i + 1
	}
	if limit <= 0 {
		return data[start:]
	}
	end := start
	for n := 0; n < limit; n++ {
		i := bytes.IndexByte(data[end:], '\n')
		if i < 0 {
			return data[start:]
		}
		end += i + 1
	}
	return data[start:end]
}

// writeFile writes a file atomically.
type writeFile struct{ ws *workspace.Workspace }

func (t *writeFile) Definition() tools.Definition {
	return tools.Definition{
		Name: "write_file",
		Description: "Create or overwrite a file. path is relative to the workspace root or absolute. " +
			"To overwrite an existing file, read it with read_file first in this conversation: write_file refuses a file that you have not read, or that changed on disk since you read it. A new file needs no read. Prefer edit_file to change part of an existing file. " +
			"Writing outside the workspace and its additional directories asks the user for permission unless the permission mode (bypassPermissions) or rules allow it.",
		InputSchema: schema(`{"path":{"type":"string","description":"The file to write: relative to the workspace root, or absolute."},"content":{"type":"string","description":"The content to write to the file"}}`),
		Effects:     []tools.Effect{tools.EffectWrite},
		ResourceKey: "path",
	}
}

type writeArgs struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// Validate implements tools.Validator: Claude Code's Write refuses, before
// asking for permission, to overwrite a file the session has not read or
// that changed since.
func (t *writeFile) Validate(ctx context.Context, input json.RawMessage) string {
	var a writeArgs
	if arg(input, &a) != nil || a.Path == "" {
		return "" // Execute reports bad input
	}
	return t.refusal(ctx, t.ws.Locate(a.Path), a.Path)
}

// refusal applies Claude Code's Write rules to the file at loc: a file
// that does not exist needs no read; an existing one must have been read
// by this session (whole or a range of lines, not cut) and be unchanged
// since: by modification time, or by content when the whole file was
// read. "" lets the write go on.
func (t *writeFile) refusal(ctx context.Context, loc workspace.Location, shown string) string {
	st, err := os.Stat(loc.Real)
	if err != nil {
		return ""
	}
	if st.IsDir() {
		return fmt.Sprintf("%s is a directory, not a file. To create a file inside it, include the file name in path.", shown)
	}
	cc, _ := tools.CallFrom(ctx)
	if cc.SessionID == "" {
		return ""
	}
	r, ok := lastRead(cc.SessionID, loc.Real)
	if !ok || r.partial {
		return errNotRead
	}
	if mtimeMillis(st.ModTime()) > r.mtime {
		if r.full() {
			if cur, err := os.ReadFile(loc.Real); err == nil && r.sameText(cur) {
				return ""
			}
		}
		return errModifiedSinceRead
	}
	return ""
}

func (t *writeFile) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a writeArgs
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	if a.Path == "" {
		return tools.Result{}, fmt.Errorf("path is required")
	}
	loc, err := reach(ctx, t.ws, a.Path)
	if err == nil {
		if msg := t.refusal(ctx, loc, a.Path); msg != "" {
			err = errors.New(msg)
		}
	}
	if err == nil {
		err = t.ws.WriteFileAt(loc.Real, a.Path, []byte(a.Content))
	}
	if err != nil {
		return tools.Result{Output: err.Error(), IsError: true}, nil
	}
	// The written text counts as read (Claude Code records it with the
	// new modification time).
	cc, _ := tools.CallFrom(ctx)
	recordRead(cc.SessionID, loc.Real, []byte(a.Content), 0, 0, false)
	return tools.Result{
		Output: fmt.Sprintf("wrote %d bytes to %s", len(a.Content), a.Path),
		Data:   map[string]any{"path": a.Path, "size": len(a.Content)},
	}, nil
}

// editFile performs exact string replacement inside a file.
type editFile struct{ ws *workspace.Workspace }

func (t *editFile) Definition() tools.Definition {
	return tools.Definition{
		Name: "edit_file",
		Description: "Replace an exact substring in a file. path is relative to the workspace root or absolute. " +
			"Read the file with read_file first in this conversation: edit_file refuses a file that you have not read. " +
			"old_string must match the file exactly (indentation included) and be unique in it unless replace_all is true; otherwise the edit fails. An empty old_string creates a file that does not exist yet. " +
			"Editing outside the workspace and its additional directories asks the user for permission unless the permission mode (bypassPermissions) or rules allow it.",
		InputSchema: schema(`{"path":{"type":"string","description":"The file to edit: relative to the workspace root, or absolute."},"old_string":{"type":"string","description":"The text to replace"},"new_string":{"type":"string","description":"The text to replace it with (must be different from old_string)"},"replace_all":{"type":"boolean","description":"Replace all occurrences of old_string (default false)"}}`),
		Effects:     []tools.Effect{tools.EffectWrite},
		ResourceKey: "path",
	}
}

// Claude Code's Edit refusals (2.1.336, word for word).
const (
	errEditNoChange    = "No changes to make: old_string and new_string are exactly the same."
	errEditNotFound    = "String to replace not found in file.\nString: %s"
	errEditRepeated    = "Found %d matches of the string to replace, but replace_all is false. To replace all occurrences, set replace_all to true. To replace only one occurrence, please provide more context to uniquely identify the instance.\nString: %s"
	errEditFileExists  = "Cannot create new file - file already exists."
	errEditFileMissing = "File does not exist. Note: your current working directory is %s."
)

type editArgs struct {
	Path       string `json:"path"`
	OldString  string `json:"old_string"`
	NewString  string `json:"new_string"`
	ReplaceAll bool   `json:"replace_all"`
}

// editPlan is a checked edit_file call.
type editPlan struct {
	exists  bool   // the file exists
	content string // its text
	n       int    // occurrences of old_string
	stale   bool   // changed since read, but the edit still applies
}

// Validate implements tools.Validator: Claude Code's Edit checks its input
// and the read state before asking for permission.
func (t *editFile) Validate(ctx context.Context, input json.RawMessage) string {
	var a editArgs
	if arg(input, &a) != nil || a.Path == "" {
		return ""
	}
	_, msg := t.plan(ctx, t.ws.Locate(a.Path), a)
	return msg
}

// plan applies Claude Code's Edit rules, in its order: old_string must
// differ from new_string; a missing file is created by an empty
// old_string only; an empty old_string fills only a blank file; an
// existing file must have been read by this session (not cut) and, when
// it changed since, the edit must still apply to a file the session may
// read without asking (Claude Code then adds a note); old_string must be
// found, and be unique unless replace_all. The refusal is "" when the
// edit may go on.
func (t *editFile) plan(ctx context.Context, loc workspace.Location, a editArgs) (editPlan, string) {
	var p editPlan
	if a.OldString == a.NewString {
		return p, errEditNoChange
	}
	st, err := os.Stat(loc.Real)
	if err != nil {
		if !os.IsNotExist(err) {
			return p, err.Error()
		}
		if a.OldString != "" {
			return p, fmt.Sprintf(errEditFileMissing, t.ws.Root())
		}
		return p, ""
	}
	if st.IsDir() {
		return p, fmt.Sprintf("%s is a directory, not a file.", a.Path)
	}
	data, err := t.ws.ReadFileAt(loc.Real, a.Path, 0)
	if err != nil {
		return p, err.Error()
	}
	p.exists, p.content = true, string(data)
	if a.OldString == "" {
		if strings.TrimSpace(p.content) != "" {
			return p, errEditFileExists
		}
		return p, ""
	}
	p.n = strings.Count(p.content, a.OldString)
	applies := p.n == 1 || (p.n > 1 && a.ReplaceAll)
	if cc, _ := tools.CallFrom(ctx); cc.SessionID != "" {
		r, ok := lastRead(cc.SessionID, loc.Real)
		if !ok || r.partial {
			return p, errNotRead
		}
		if mtimeMillis(st.ModTime()) > r.mtime && !(r.full() && r.sameText(data)) {
			if !applies || !loc.Inside {
				return p, errModifiedSinceRead
			}
			p.stale = true
		}
	}
	if p.n == 0 {
		return p, fmt.Sprintf(errEditNotFound, a.OldString)
	}
	if !applies {
		return p, fmt.Sprintf(errEditRepeated, p.n, a.OldString)
	}
	return p, ""
}

func (t *editFile) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a editArgs
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	if a.Path == "" {
		return tools.Result{}, fmt.Errorf("path is required")
	}
	fail := func(msg string) (tools.Result, error) { return tools.Result{Output: msg, IsError: true}, nil }
	loc, err := reach(ctx, t.ws, a.Path)
	if err != nil {
		return fail(err.Error())
	}
	p, msg := t.plan(ctx, loc, a)
	if msg != "" {
		return fail(msg)
	}
	updated := a.NewString
	if a.OldString != "" {
		updated = strings.Replace(p.content, a.OldString, a.NewString, 1)
		if a.ReplaceAll {
			updated = strings.ReplaceAll(p.content, a.OldString, a.NewString)
		}
	}
	if err := t.ws.WriteFileAt(loc.Real, a.Path, []byte(updated)); err != nil {
		return fail(err.Error())
	}
	cc, _ := tools.CallFrom(ctx)
	recordRead(cc.SessionID, loc.Real, []byte(updated), 0, 0, false)
	out := map[string]any{"path": a.Path}
	if !p.exists {
		return tools.Result{Output: fmt.Sprintf("created %s", a.Path), Data: out}, nil
	}
	if a.OldString != "" {
		if hunks := editHunks(p.content, a.OldString, a.NewString, a.ReplaceAll); hunks != nil {
			out["edit"] = editData(a.Path, hunks, p.n)
		}
	}
	msg = fmt.Sprintf("edited %s", a.Path)
	if p.stale {
		msg += noteStaleRecovered
	}
	return tools.Result{Output: msg, Data: out}, nil
}

// listDirectory lists one directory.
type listDirectory struct{ ws *workspace.Workspace }

func (t *listDirectory) Definition() tools.Definition {
	return tools.Definition{
		Name: "list_directory",
		Description: "List the entries of a directory. path is relative to the workspace root or absolute (default: the workspace root). " +
			"Listing outside the workspace and its additional directories asks the user for permission unless the permission mode or rules allow it.",
		InputSchema: schema(`{"path":{"type":"string","description":"The directory to list: relative to the workspace root, or absolute."}}`),
		Effects:     []tools.Effect{tools.EffectRead},
		ResourceKey: "path",
	}
}

func (t *listDirectory) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a struct {
		Path string `json:"path"`
	}
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	loc, err := reach(ctx, t.ws, a.Path)
	var entries []workspace.Entry
	if err == nil {
		entries, err = t.ws.ListDirAt(loc.Abs, a.Path)
	}
	if err != nil {
		return tools.Result{Output: err.Error(), IsError: true}, nil
	}
	var b strings.Builder
	for _, e := range entries {
		kind := "file"
		if e.Dir {
			kind = "dir"
		}
		fmt.Fprintf(&b, "%s\t%s\t%d\n", e.Name, kind, e.Size)
	}
	return tools.Result{Output: b.String(), Data: map[string]any{"count": len(entries)}}, nil
}

// searchFiles finds files by glob.
type searchFiles struct{ ws *workspace.Workspace }

func (t *searchFiles) Definition() tools.Definition {
	return tools.Definition{
		Name: "search_files",
		Description: "Find files matching a glob pattern (\"*.go\", \"src/**/*.ts\") below a directory: path, relative to the workspace root or absolute (default: the workspace root). " +
			"Files under the workspace root are named relative to it, others by absolute path. Searching outside the workspace and its additional directories asks the user for permission unless the permission mode or rules allow it.",
		InputSchema: schema(`{"pattern":{"type":"string"},"path":{"type":"string","description":"The directory to search in: relative to the workspace root, or absolute. Omit it to search the workspace root."}}`),
		Effects:     []tools.Effect{tools.EffectRead},
		ResourceKey: "pattern",
	}
}

func (t *searchFiles) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a struct {
		Pattern string `json:"pattern"`
		Path    string `json:"path"`
	}
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	loc, err := reach(ctx, t.ws, a.Path)
	var matches []string
	if err == nil {
		matches, err = t.ws.SearchFilesIn(loc.Real, a.Pattern)
	}
	if err != nil {
		return tools.Result{Output: err.Error(), IsError: true}, nil
	}
	return tools.Result{Output: strings.Join(matches, "\n"), Data: map[string]any{"count": len(matches)}}, nil
}

// reach resolves the path of a file tool call for execution. A path
// inside the working directories is always usable; one outside them only
// when the call went through the permission gate, which asked or allowed
// it (Claude Code's file tools reach any path the same way). Without a
// gate the tool keeps to the workspace and reports what Resolve reports.
func reach(ctx context.Context, ws *workspace.Workspace, p string) (workspace.Location, error) {
	loc := ws.Locate(p)
	if loc.Inside || tools.Gated(ctx) {
		return loc, nil
	}
	if _, err := ws.Resolve(p); err != nil {
		return loc, err
	}
	return loc, fmt.Errorf("workspace: path %q is outside the workspace roots", p)
}

// pathScope builds a file tool's scope from the input field key ("" in
// the input means the workspace root).
func pathScope(ws *workspace.Workspace, input json.RawMessage, key string, write bool) tools.Scope {
	sc := tools.Scope{WorkingDirs: ws.WorkingDirs()}
	var m map[string]json.RawMessage
	if json.Unmarshal(input, &m) != nil {
		return sc
	}
	var given string
	if raw, ok := m[key]; ok {
		_ = json.Unmarshal(raw, &given)
	}
	loc := ws.Locate(given)
	sc.Path = &tools.PathInfo{Given: given, Abs: loc.Abs, Real: loc.Real, Write: write, Outside: !loc.Inside}
	return sc
}

// PathScope implements tools.PathScoper for the file tools.
func (t *writeFile) PathScope(_ context.Context, in json.RawMessage) tools.Scope {
	return pathScope(t.ws, in, "path", true)
}

func (t *editFile) PathScope(_ context.Context, in json.RawMessage) tools.Scope {
	return pathScope(t.ws, in, "path", true)
}

func (t *listDirectory) PathScope(_ context.Context, in json.RawMessage) tools.Scope {
	return pathScope(t.ws, in, "path", false)
}

func (t *searchFiles) PathScope(_ context.Context, in json.RawMessage) tools.Scope {
	return pathScope(t.ws, in, "path", false)
}

func (t *searchText) PathScope(_ context.Context, in json.RawMessage) tools.Scope {
	return pathScope(t.ws, in, "path", false)
}
