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
		Description: "Read a text file inside the workspace (or, by absolute path, the output file of one of this session's background commands or a saved command output). " +
			"offset is the line number to start from (1 = the first line) and limit the number of lines to read; without them the whole file is read up to max_bytes.",
		InputSchema: schema(`{"path":{"type":"string"},"max_bytes":{"type":"integer"},"offset":{"type":"integer","minimum":1},"limit":{"type":"integer","minimum":1}}`),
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
	data, err := t.ws.ReadFile(a.Path, readMax)
	if err != nil {
		if d, ok := t.readSessionFile(ctx, a.Path, readMax); ok {
			data, err = d, nil
		}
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

// readSessionFile reads an absolute path outside the workspace when it is
// a daemon-kept file of the calling session (its symlink-free form is
// checked too).
func (t *readFile) readSessionFile(ctx context.Context, p string, maxBytes int64) ([]byte, bool) {
	if t.sessionFile == nil || !filepath.IsAbs(p) {
		return nil, false
	}
	cc, _ := tools.CallFrom(ctx)
	if cc.SessionID == "" {
		return nil, false
	}
	clean := filepath.Clean(p)
	real, err := filepath.EvalSymlinks(clean)
	if err != nil || !t.sessionFile(ctx, cc.SessionID, clean) || !t.sessionFile(ctx, cc.SessionID, real) {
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

// writeFile writes a workspace file atomically.
type writeFile struct{ ws *workspace.Workspace }

func (t *writeFile) Definition() tools.Definition {
	return tools.Definition{
		Name:        "write_file",
		Description: "Create or overwrite a file inside the workspace.",
		InputSchema: schema(`{"path":{"type":"string"},"content":{"type":"string"}}`),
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
	if err := t.ws.WriteFile(a.Path, []byte(a.Content)); err != nil {
		return tools.Result{Output: err.Error(), IsError: true}, nil
	}
	return tools.Result{
		Output: fmt.Sprintf("wrote %d bytes to %s", len(a.Content), a.Path),
		Data:   map[string]any{"path": a.Path, "size": len(a.Content)},
	}, nil
}

// editFile performs exact string replacement inside a workspace file.
type editFile struct{ ws *workspace.Workspace }

func (t *editFile) Definition() tools.Definition {
	return tools.Definition{
		Name:        "edit_file",
		Description: "Replace an exact substring in a workspace file.",
		InputSchema: schema(`{"path":{"type":"string"},"old_string":{"type":"string"},"new_string":{"type":"string"},"replace_all":{"type":"boolean"}}`),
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
	data, err := t.ws.ReadFile(a.Path, 0)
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
	if err := t.ws.WriteFile(a.Path, []byte(updated)); err != nil {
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
		Name:        "list_directory",
		Description: "List entries of a workspace directory.",
		InputSchema: schema(`{"path":{"type":"string"}}`),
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
	entries, err := t.ws.ListDir(a.Path)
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
		Name:        "search_files",
		Description: "Find workspace files matching a glob pattern.",
		InputSchema: schema(`{"pattern":{"type":"string"}}`),
		Effects:     []tools.Effect{tools.EffectRead},
		ResourceKey: "pattern",
	}
}

func (t *searchFiles) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a struct {
		Pattern string `json:"pattern"`
	}
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	matches, err := t.ws.SearchFiles(a.Pattern)
	if err != nil {
		return tools.Result{Output: err.Error(), IsError: true}, nil
	}
	return tools.Result{Output: strings.Join(matches, "\n"), Data: map[string]any{"count": len(matches)}}, nil
}

// searchText finds text (substring or regex) across workspace files.
type searchText struct{ ws *workspace.Workspace }

func (t *searchText) Definition() tools.Definition {
	return tools.Definition{
		Name:        "search_text",
		Description: "Search file contents for a query (substring, or regex with regex=true).",
		InputSchema: schema(`{"query":{"type":"string"},"glob":{"type":"string"},"regex":{"type":"boolean"},"max_hits":{"type":"integer"}}`),
		Effects:     []tools.Effect{tools.EffectRead},
		ResourceKey: "query",
	}
}

func (t *searchText) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a struct {
		Query   string `json:"query"`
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
	hits, err := t.ws.SearchText(a.Query, a.Glob, a.Regex, a.MaxHits, 0)
	if err != nil {
		return tools.Result{Output: err.Error(), IsError: true}, nil
	}
	var b strings.Builder
	for _, h := range hits {
		fmt.Fprintf(&b, "%s:%d: %s\n", h.Path, h.Line, strings.TrimSpace(h.Text))
	}
	return tools.Result{Output: b.String(), Data: map[string]any{"count": len(hits)}}, nil
}
