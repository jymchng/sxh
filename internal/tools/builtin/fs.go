package builtin

import (
	"bytes"
	"context"
	"encoding/json"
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
	loc, err := reach(ctx, t.ws, a.Path)
	if err == nil {
		data, err = t.ws.ReadFileAt(loc.Abs, a.Path, readMax)
	} else if d, ok := t.readSessionFile(ctx, a.Path, readMax); ok {
		data, err = d, nil
	}
	if err != nil {
		return tools.Result{Output: err.Error(), IsError: true}, nil
	}
	if lines {
		data = lineRange(data, a.Offset, a.Limit)
		if int64(len(data)) > maxBytes {
			data = data[:maxBytes]
		}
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
			"Writing outside the workspace and its additional directories asks the user for permission unless the permission mode (bypassPermissions) or rules allow it.",
		InputSchema: schema(`{"path":{"type":"string","description":"The file to write: relative to the workspace root, or absolute."},"content":{"type":"string"}}`),
		Effects:     []tools.Effect{tools.EffectWrite},
		ResourceKey: "path",
	}
}

func (t *writeFile) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	if a.Path == "" {
		return tools.Result{}, fmt.Errorf("path is required")
	}
	loc, err := reach(ctx, t.ws, a.Path)
	if err == nil {
		err = t.ws.WriteFileAt(loc.Real, a.Path, []byte(a.Content))
	}
	if err != nil {
		return tools.Result{Output: err.Error(), IsError: true}, nil
	}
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
			"Editing outside the workspace and its additional directories asks the user for permission unless the permission mode (bypassPermissions) or rules allow it.",
		InputSchema: schema(`{"path":{"type":"string","description":"The file to edit: relative to the workspace root, or absolute."},"old_string":{"type":"string"},"new_string":{"type":"string"},"replace_all":{"type":"boolean"}}`),
		Effects:     []tools.Effect{tools.EffectWrite},
		ResourceKey: "path",
	}
}

func (t *editFile) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a struct {
		Path       string `json:"path"`
		OldString  string `json:"old_string"`
		NewString  string `json:"new_string"`
		ReplaceAll bool   `json:"replace_all"`
	}
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	if a.Path == "" || a.OldString == "" {
		return tools.Result{}, fmt.Errorf("path and old_string are required")
	}
	loc, err := reach(ctx, t.ws, a.Path)
	if err != nil {
		return tools.Result{Output: err.Error(), IsError: true}, nil
	}
	data, err := t.ws.ReadFileAt(loc.Abs, a.Path, 0)
	if err != nil {
		return tools.Result{Output: err.Error(), IsError: true}, nil
	}
	content := string(data)
	if !strings.Contains(content, a.OldString) {
		return tools.Result{Output: fmt.Sprintf("old_string not found in %s", a.Path), IsError: true}, nil
	}
	var updated string
	if a.ReplaceAll {
		updated = strings.ReplaceAll(content, a.OldString, a.NewString)
	} else {
		updated = strings.Replace(content, a.OldString, a.NewString, 1)
	}
	if err := t.ws.WriteFileAt(loc.Real, a.Path, []byte(updated)); err != nil {
		return tools.Result{Output: err.Error(), IsError: true}, nil
	}
	out := map[string]any{"path": a.Path}
	if hunks := editHunks(content, a.OldString, a.NewString, a.ReplaceAll); hunks != nil {
		n := 1
		if a.ReplaceAll {
			n = strings.Count(content, a.OldString)
		}
		out["edit"] = editData(a.Path, hunks, n)
	}
	return tools.Result{Output: fmt.Sprintf("edited %s", a.Path), Data: out}, nil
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

// searchText finds text (substring or regex) across workspace files.
type searchText struct{ ws *workspace.Workspace }

func (t *searchText) Definition() tools.Definition {
	return tools.Definition{
		Name: "search_text",
		Description: "Search file contents for a query (substring, or regex with regex=true) below path (a directory or one file, relative to the workspace root or absolute; default: the workspace root). " +
			"Searching outside the workspace and its additional directories asks the user for permission unless the permission mode or rules allow it.",
		InputSchema: schema(`{"query":{"type":"string"},"path":{"type":"string","description":"The directory or file to search: relative to the workspace root, or absolute. Omit it to search the workspace root."},"glob":{"type":"string"},"regex":{"type":"boolean"},"max_hits":{"type":"integer"}}`),
		Effects:     []tools.Effect{tools.EffectRead},
		ResourceKey: "query",
	}
}

func (t *searchText) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a struct {
		Query   string `json:"query"`
		Path    string `json:"path"`
		Glob    string `json:"glob"`
		Regex   bool   `json:"regex"`
		MaxHits int64  `json:"max_hits"`
	}
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	if a.Query == "" {
		return tools.Result{}, fmt.Errorf("query is required")
	}
	loc, err := reach(ctx, t.ws, a.Path)
	var hits []workspace.TextHit
	if err == nil {
		hits, err = t.ws.SearchTextIn(loc.Real, a.Query, a.Glob, a.Regex, a.MaxHits, 0)
	}
	if err != nil {
		return tools.Result{Output: err.Error(), IsError: true}, nil
	}
	var b strings.Builder
	for _, h := range hits {
		fmt.Fprintf(&b, "%s:%d: %s\n", h.Path, h.Line, strings.TrimSpace(h.Text))
	}
	return tools.Result{Output: b.String(), Data: map[string]any{"count": len(hits)}}, nil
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
