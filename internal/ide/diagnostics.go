package ide

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Editor diagnostics (Claude Code 2.1.337's tracker, bundle class nBn
// near byte 143783738, and its `diagnostics` attachment):
//
//   - before Edit or Write changes a file, the editor is asked for that
//     file's problems (tool getDiagnostics {uri: "file://<path>"}, 500 ms):
//     the baseline. Three baselines in a row that time out turn the
//     baselines off for the connection. The JetBrains plugin (server
//     name "Claude Code JetBrains Plugin") is never asked;
//   - before the next model call the editor is asked for every file's
//     problems (getDiagnostics {}, 2 s). For each file with a baseline,
//     the problems that were not in the baseline are new; the baseline
//     becomes what the editor answered. A `_claude_fs_right:` entry (the
//     right side of an open diff) replaces its `file://` one when it
//     changed since it was last seen;
//   - the new problems are told to the model as
//     `<new-diagnostics>The following new diagnostic issues were
//     detected:\n\n<file>:\n  ✘ [Line 3:1] message [code] (source)…
//     </new-diagnostics>`, the list cut at 4000 characters;
//   - a new prompt forgets the baselines.

// Tools of the editor's MCP server that sxh calls itself.
const (
	ToolGetDiagnostics   = "getDiagnostics"
	ToolExecuteCode      = "executeCode"
	ToolOpenDiff         = "openDiff"
	ToolCloseTab         = "close_tab"
	ToolCloseAllDiffTabs = "closeAllDiffTabs"
)

// ModelTools are the editor's tools the model is offered (Claude Code's
// list: every other mcp__ide__ tool is kept for the client itself).
var ModelTools = []string{ToolExecuteCode, ToolGetDiagnostics}

// ModelTool reports whether the model is offered the editor's tool.
func ModelTool(name string) bool {
	for _, n := range ModelTools {
		if n == name {
			return true
		}
	}
	return false
}

// Timeouts and limits of the diagnostics (Claude Code's eXr, tXr, rkt,
// N2o).
const (
	BaselineTimeout     = 500 * time.Millisecond
	FetchTimeout        = 2 * time.Second
	MaxBaselineTimeouts = 3
	DiagnosticsMaxChars = 4000
)

// JetBrainsServerName is the server name of the JetBrains plugin, which
// is not asked for baselines.
const JetBrainsServerName = "Claude Code JetBrains Plugin"

// Content is one content block of an editor tool's answer.
type Content struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// Caller calls a tool of the connected editor and returns its content
// blocks.
type Caller func(ctx context.Context, tool string, args map[string]any) ([]Content, error)

// Position is a 0-based place in a file.
type Position struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

// Range is a diagnostic's place.
type Range struct {
	Start Position `json:"start"`
	End   Position `json:"end"`
}

// Diagnostic is one problem, as the model and the terminal are told.
type Diagnostic struct {
	Message string `json:"message"`
	// Severity is Error, Warning, Info or Hint ("" for another value).
	Severity string `json:"severity,omitempty"`
	Range    Range  `json:"range"`
	Code     string `json:"code,omitempty"`
	Source   string `json:"source,omitempty"`
}

// DiagFile is a file's problems.
type DiagFile struct {
	URI         string       `json:"uri"`
	Diagnostics []Diagnostic `json:"diagnostics"`
}

// rawDiag is a diagnostic as the editor sent it.
type rawDiag map[string]json.RawMessage

type rawFile struct {
	URI         string
	Diagnostics []rawDiag
}

var uriPrefixes = []string{"file://", "_claude_fs_right:", "_claude_fs_left:"}

var driveAfterSlash = regexp.MustCompile(`^[\\/][A-Za-z]:[\\/]`)
var drivePath = regexp.MustCompile(`^[A-Za-z]:[\\/]`)

// FileURI is the uri sxh asks a file's diagnostics with.
func FileURI(path string) string {
	if drivePath.MatchString(path) {
		return "file:///" + strings.ReplaceAll(path, `\`, "/")
	}
	return "file://" + path
}

// NormalizePath is the path of a diagnostics uri (file://,
// _claude_fs_right:, _claude_fs_left: or a bare path).
func NormalizePath(uri string) string {
	for _, p := range uriPrefixes {
		if strings.HasPrefix(uri, p) {
			rest := uri[len(p):]
			if driveAfterSlash.MatchString(rest) {
				rest = rest[1:]
			}
			return filepath.Clean(rest)
		}
	}
	return filepath.Clean(uri)
}

// errMalformed: the editor's answer is not a list of files.
var errMalformed = errors.New("IDE diagnostics reply is not a list of files")

// parseFiles reads the first text block of an answer: a JSON list of
// {uri, diagnostics}. Entries that are not a file are nil.
func parseFiles(content []Content) ([]*rawFile, error) {
	text, found := "", false
	for _, c := range content {
		if c.Type == "text" {
			text, found = c.Text, true
			break
		}
	}
	if !found {
		return nil, nil
	}
	var list []json.RawMessage
	if err := json.Unmarshal([]byte(text), &list); err != nil {
		return nil, errMalformed
	}
	out := make([]*rawFile, len(list))
	for i, raw := range list {
		var f struct {
			URI         *string           `json:"uri"`
			Diagnostics []json.RawMessage `json:"diagnostics"`
		}
		var probe map[string]json.RawMessage
		if json.Unmarshal(raw, &probe) != nil || probe == nil || json.Unmarshal(raw, &f) != nil || f.URI == nil ||
			!strings.HasPrefix(strings.TrimSpace(string(probe["diagnostics"])), "[") {
			continue
		}
		rf := &rawFile{URI: *f.URI}
		ok := true
		for _, d := range f.Diagnostics {
			var rd rawDiag
			if json.Unmarshal(d, &rd) != nil || rd == nil {
				ok = false
				break
			}
			rf.Diagnostics = append(rf.Diagnostics, rd)
		}
		if ok {
			out[i] = rf
		}
	}
	return out, nil
}

// key identifies a diagnostic (Claude Code's CBe: message, severity,
// source, code and the range).
func (d rawDiag) key() string {
	var r struct {
		Start, End struct{ Line, Character json.RawMessage }
	}
	_ = json.Unmarshal(d["range"], &r)
	parts := []json.RawMessage{d["message"], d["severity"], d["source"], d["code"], r.Start.Line, r.Start.Character, r.End.Line, r.End.Character}
	var b strings.Builder
	for _, p := range parts {
		b.Write(p)
		b.WriteByte(0)
	}
	return b.String()
}

var severities = map[string]string{"error": "Error", "warning": "Warning", "info": "Info", "information": "Info", "hint": "Hint"}

// clean is the diagnostic as it is told (Claude Code's XVr): one
// without a message or a start is dropped.
func (d rawDiag) clean() (Diagnostic, bool) {
	var out Diagnostic
	if json.Unmarshal(d["message"], &out.Message) != nil || len(d["message"]) == 0 || d["message"][0] != '"' {
		return out, false
	}
	var r struct {
		Start, End *struct{ Line, Character *float64 }
	}
	if json.Unmarshal(d["range"], &r) != nil || r.Start == nil || r.Start.Line == nil || r.Start.Character == nil {
		return out, false
	}
	out.Range.Start = Position{int(*r.Start.Line), int(*r.Start.Character)}
	out.Range.End = out.Range.Start
	if r.End != nil && r.End.Line != nil && r.End.Character != nil {
		out.Range.End = Position{int(*r.End.Line), int(*r.End.Character)}
	}
	var s string
	if json.Unmarshal(d["severity"], &s) == nil {
		out.Severity = severities[strings.ToLower(s)]
	}
	if len(d["code"]) > 0 && d["code"][0] == '"' {
		_ = json.Unmarshal(d["code"], &out.Code)
	}
	if len(d["source"]) > 0 && d["source"][0] == '"' {
		_ = json.Unmarshal(d["source"], &out.Source)
	}
	return out, true
}

func sameSet(a, b []rawDiag) bool {
	if len(a) != len(b) {
		return false
	}
	as, bs := map[string]bool{}, map[string]bool{}
	for _, d := range a {
		as[d.key()] = true
	}
	for _, d := range b {
		bs[d.key()] = true
	}
	if len(as) != len(bs) {
		return false
	}
	for k := range as {
		if !bs[k] {
			return false
		}
	}
	return true
}

// Tracker finds the problems an edit added, for one session.
type Tracker struct {
	mu       sync.Mutex
	baseline map[string][]rawDiag
	right    map[string][]rawDiag
	timeouts int
	fetching bool
}

// NewTracker creates an empty tracker.
func NewTracker() *Tracker {
	return &Tracker{baseline: map[string][]rawDiag{}, right: map[string][]rawDiag{}}
}

// Reset forgets the baselines (a new prompt).
func (t *Tracker) Reset() {
	t.mu.Lock()
	t.baseline, t.right = map[string][]rawDiag{}, map[string][]rawDiag{}
	t.mu.Unlock()
}

// Reconnected forgets everything, the timeouts included (another editor
// connection).
func (t *Tracker) Reconnected() {
	t.mu.Lock()
	t.baseline, t.right, t.timeouts = map[string][]rawDiag{}, map[string][]rawDiag{}, 0
	t.mu.Unlock()
}

// Disabled reports whether the baselines were turned off by timeouts.
func (t *Tracker) Disabled() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.timeouts >= MaxBaselineTimeouts
}

// BeforeEdit records the problems of path before it is edited. It never
// takes longer than BaselineTimeout.
func (t *Tracker) BeforeEdit(ctx context.Context, call Caller, path string) {
	t.mu.Lock()
	off, was := t.timeouts >= MaxBaselineTimeouts, t.timeouts
	t.mu.Unlock()
	if off || call == nil {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, BaselineTimeout)
	defer cancel()
	content, err := call(cctx, ToolGetDiagnostics, map[string]any{"uri": FileURI(path)})
	if err != nil {
		if cctx.Err() == context.DeadlineExceeded && ctx.Err() == nil {
			t.mu.Lock()
			if t.timeouts == was {
				t.timeouts++
			}
			t.mu.Unlock()
		}
		return
	}
	files, err := parseFiles(content)
	if err != nil {
		return
	}
	var diags []rawDiag
	if len(files) > 0 {
		f := files[0]
		if f == nil || NormalizePath(f.URI) != NormalizePath(path) {
			return // a malformed file, or the problems of another file
		}
		diags = f.Diagnostics
	}
	t.mu.Lock()
	t.baseline[NormalizePath(path)] = diags
	t.timeouts = 0
	t.mu.Unlock()
}

// New asks the editor for every file's problems and returns those that
// are new since the baselines (nil: none, or the editor did not answer
// within FetchTimeout).
func (t *Tracker) New(ctx context.Context, call Caller) []DiagFile {
	t.mu.Lock()
	if len(t.baseline) == 0 || t.fetching || call == nil {
		t.mu.Unlock()
		return nil
	}
	t.fetching = true
	t.mu.Unlock()
	cctx, cancel := context.WithTimeout(ctx, FetchTimeout)
	content, err := call(cctx, ToolGetDiagnostics, map[string]any{})
	cancel()
	t.mu.Lock()
	defer t.mu.Unlock()
	t.fetching = false
	if err != nil {
		return nil
	}
	files, err := parseFiles(content)
	if err != nil {
		return nil
	}
	type entry struct {
		file *rawFile
		path string
	}
	var plain []entry
	rights := map[string]*rawFile{}
	for _, f := range files {
		if f == nil {
			continue
		}
		isFile := strings.HasPrefix(f.URI, "file://")
		if !isFile && !strings.HasPrefix(f.URI, "_claude_fs_right:") {
			continue
		}
		p := NormalizePath(f.URI)
		if _, ok := t.baseline[p]; !ok {
			continue
		}
		if isFile {
			plain = append(plain, entry{f, p})
		} else {
			rights[p] = f
		}
	}
	var out []DiagFile
	for _, e := range plain {
		base, use := t.baseline[e.path], e.file
		if r := rights[e.path]; r != nil {
			prev, seen := t.right[e.path]
			if !seen || !sameSet(prev, r.Diagnostics) {
				use = r
			}
			t.right[e.path] = r.Diagnostics
		}
		known := map[string]bool{}
		for _, d := range base {
			known[d.key()] = true
		}
		var fresh []Diagnostic
		for _, d := range use.Diagnostics {
			if known[d.key()] {
				continue
			}
			if c, ok := d.clean(); ok {
				fresh = append(fresh, c)
			}
		}
		if len(fresh) > 0 {
			out = append(out, DiagFile{URI: e.file.URI, Diagnostics: fresh})
		}
		t.baseline[e.path] = use.Diagnostics
	}
	return out
}

// Severity symbols (Claude Code's figures: cross, warning, info, star,
// bullet).
func severitySymbol(s string) string {
	switch s {
	case "Error":
		return "✘"
	case "Warning":
		return "⚠"
	case "Info":
		return "ℹ"
	case "Hint":
		return "★"
	}
	return "●"
}

// Line is a diagnostic's line, as the model and the detailed transcript
// show it: "  ✘ [Line 3:1] message [code] (source)".
func (d Diagnostic) Line() string {
	s := "  " + severitySymbol(d.Severity) + " [Line " + strconv.Itoa(d.Range.Start.Line+1) + ":" + strconv.Itoa(d.Range.Start.Character+1) + "] " + d.Message
	if d.Code != "" {
		s += " [" + d.Code + "]"
	}
	if d.Source != "" {
		s += " (" + d.Source + ")"
	}
	return s
}

// framing matches the tags that frame the note, which a file's text
// (a diagnostic's message, a file name) must not be able to write.
var framing = regexp.MustCompile(`(?i)<(\s*/?\s*(?:new[_-]diagnostics|system[_-]reminder)\b)`)

// Neutralize makes the framing tags in text from a file inert.
func Neutralize(s string) string { return framing.ReplaceAllString(s, "&lt;$1") }

// NewDiagnosticsNote is Claude Code's text for new problems. The list
// comes from files: its framing tags are made inert and it is cut at
// DiagnosticsMaxChars. "" when there is nothing to tell.
func NewDiagnosticsNote(files []DiagFile) string {
	var parts []string
	for _, f := range files {
		if len(f.Diagnostics) == 0 {
			continue
		}
		name := f.URI
		if i := strings.LastIndex(f.URI, "/"); i >= 0 && i < len(f.URI)-1 {
			name = f.URI[i+1:]
		}
		lines := make([]string, len(f.Diagnostics))
		for i, d := range f.Diagnostics {
			lines[i] = d.Line()
		}
		parts = append(parts, name+":\n"+strings.Join(lines, "\n"))
	}
	if len(parts) == 0 {
		return ""
	}
	body := Neutralize(strings.Join(parts, "\n\n"))
	if r := []rune(body); len(r) > DiagnosticsMaxChars {
		body = string(r[:DiagnosticsMaxChars-12]) + "…[truncated]"
	}
	return "<new-diagnostics>The following new diagnostic issues were detected:\n\n" + body + "</new-diagnostics>"
}
