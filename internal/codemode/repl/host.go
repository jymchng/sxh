package repl

import (
	"context"
	"encoding/json"
	"regexp"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/codemode"
)

// Host is what a realm's scripts reach the session through. The daemon
// implements it over the agent loop's tool path: every Call is made as
// if the model had made it, under its own name (permissions, hooks,
// rows).
type Host interface {
	// Call runs one inner tool call.
	Call(ctx context.Context, name string, input json.RawMessage) CallResult
	// ReadFile reads a file for edit(), write() and file() without a
	// row and without asking anybody: a read the permission rules would
	// ask about or deny is refused (codemode.ReadNeedsApproval). A file
	// read is recorded as read by the session, as a Read call does.
	ReadFile(ctx context.Context, path string) (content string, missing bool, err error)
	// Tools are the tools a script may call.
	Tools() []ToolInfo
}

// ToolInfo is one tool a script may call.
type ToolInfo struct {
	Name        string
	Description string
	InputSchema json.RawMessage
}

// CallResult is the outcome of an inner call.
type CallResult struct {
	Output  string
	Data    map[string]any
	IsError bool
	// Refused: the call did not run (a denial, a hook's block, a
	// refusal before it ran); it is listed in the refused calls.
	Refused bool
	// Stop: the user stopped the script at this call's prompt (No, Esc).
	Stop bool
	// Images and Documents the call returned.
	Images, Documents []codemode.Media
}

// pauseKey carries the function that stops a script's wall clock while
// a permission prompt waits for its answer.
type pauseKey struct{}

// PauseFrom returns the function an inner call runs while it waits at a
// permission prompt: it stops the script's wall clock and returns the
// function that starts it again (nil outside a script).
func PauseFrom(ctx context.Context) func() func() {
	f, _ := ctx.Value(pauseKey{}).(func() func())
	return f
}

var lineNoRE = regexp.MustCompile(`(?m)^ *\d+\t`)

// shape is what a script's tool global resolves to: Claude Code's
// structured result of the common tools, else the text (an MCP tool's
// JSON parsed).
func shape(name string, res CallResult) any {
	d := res.Data
	str := func(k string) string { s, _ := d[k].(string); return s }
	switch name {
	case "Bash":
		out := map[string]any{"stdout": bashStdout(res), "stderr": "", "interrupted": false}
		if c, ok := num(d["exit_code"]); ok {
			out["exitCode"] = c
		}
		if b, _ := d["backgrounded"].(bool); b {
			out["backgroundTaskId"] = str("process_id")
		}
		if s := str("return_code_interpretation"); s != "" {
			out["returnCodeInterpretation"] = s
		}
		return out
	case "Read":
		content := lineNoRE.ReplaceAllString(res.Output, "")
		path := str("path")
		n := strings.Count(content, "\n") + 1
		file := map[string]any{"filePath": path, "content": content, "numLines": n}
		if r, ok := d["read"].(map[string]any); ok {
			for _, k := range []string{"start_line", "total_lines"} {
				if v, ok := r[k]; ok {
					file[map[string]string{"start_line": "startLine", "total_lines": "totalLines"}[k]] = v
				}
			}
		}
		return map[string]any{"type": "text", "file": file}
	case "Glob":
		var names []string
		if strings.TrimSpace(res.Output) != "No files found" {
			for _, l := range strings.Split(res.Output, "\n") {
				if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "(Results are truncated") {
					names = append(names, l)
				}
			}
		}
		if names == nil {
			names = []string{}
		}
		t, _ := d["truncated"].(bool)
		return map[string]any{"filenames": names, "numFiles": len(names), "truncated": t}
	case "Grep":
		lines := strings.Split(strings.TrimRight(res.Output, "\n"), "\n")
		if len(lines) > 0 && strings.HasPrefix(lines[0], "Found ") {
			lines = lines[1:]
		}
		if strings.HasPrefix(res.Output, "No files found") || strings.HasPrefix(res.Output, "No matches found") {
			lines = []string{}
		}
		return map[string]any{"filenames": lines, "content": res.Output, "numFiles": len(lines)}
	}
	if strings.HasPrefix(name, "mcp__") {
		var v any
		if json.Unmarshal([]byte(res.Output), &v) == nil {
			return v
		}
		return res.Output
	}
	out := map[string]any{"output": res.Output}
	for _, k := range []string{"path", "file_path"} {
		if s := str(k); s != "" {
			out["filePath"] = s
		}
	}
	return out
}

// bashStdout is a Bash result's output as the command wrote it.
func bashStdout(res CallResult) string {
	if s, ok := res.Data["stdout"].(string); ok {
		return s
	}
	out := res.Output
	if res.IsError {
		if i := strings.IndexByte(out, '\n'); i >= 0 && strings.HasPrefix(out, "Exit code ") {
			out = out[i+1:]
		} else if strings.HasPrefix(out, "Exit code ") {
			out = ""
		}
	}
	return out
}

func num(v any) (int, bool) {
	switch x := v.(type) {
	case int:
		return x, true
	case int64:
		return int(x), true
	case float64:
		return int(x), true
	}
	return 0, false
}

// searchTools ranks the tools by the words of query in their names and
// descriptions (Claude Code's searchTools).
func searchTools(list []ToolInfo, query string, max int) []map[string]any {
	words := strings.Fields(strings.ToLower(query))
	type hit struct {
		t     ToolInfo
		score int
	}
	var hits []hit
	for _, t := range list {
		name := strings.ToLower(t.Name)
		desc := strings.ToLower(t.Description)
		score := 0
		for _, w := range words {
			if strings.Contains(name, w) {
				score += 3
			}
			if strings.Contains(desc, w) {
				score++
			}
		}
		if score > 0 {
			hits = append(hits, hit{t, score})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	if max <= 0 {
		max = 10
	}
	out := []map[string]any{}
	for i, h := range hits {
		if i >= max {
			break
		}
		about := h.t.Description
		if i := strings.Index(about, "\n"); i >= 0 {
			about = about[:i]
		}
		if len(about) > 300 {
			about = about[:300] + "…"
		}
		out = append(out, map[string]any{"name": h.t.Name, "about": about, "input": TSType(h.t.InputSchema)})
	}
	return out
}

// TSType writes a JSON schema as a TypeScript type, such as
// {query: string, limit?: number}.
func TSType(schema json.RawMessage) string {
	var s map[string]any
	if json.Unmarshal(schema, &s) != nil {
		return "unknown"
	}
	return tsOf(s, 0)
}

func tsOf(s map[string]any, depth int) string {
	if depth > 4 {
		return "unknown"
	}
	if e, ok := s["enum"].([]any); ok && len(e) > 0 {
		var parts []string
		for _, v := range e {
			b, _ := json.Marshal(v)
			parts = append(parts, string(b))
		}
		return strings.Join(parts, " | ")
	}
	switch t, _ := s["type"].(string); t {
	case "string":
		return "string"
	case "number", "integer":
		return "number"
	case "boolean":
		return "boolean"
	case "null":
		return "null"
	case "array":
		if it, ok := s["items"].(map[string]any); ok {
			inner := tsOf(it, depth+1)
			if strings.Contains(inner, "|") {
				inner = "(" + inner + ")"
			}
			return inner + "[]"
		}
		return "unknown[]"
	case "object", "":
		props, _ := s["properties"].(map[string]any)
		if len(props) == 0 {
			if t == "" {
				return "unknown"
			}
			return "Record<string, unknown>"
		}
		req := map[string]bool{}
		if r, ok := s["required"].([]any); ok {
			for _, x := range r {
				if n, ok := x.(string); ok {
					req[n] = true
				}
			}
		}
		keys := make([]string, 0, len(props))
		for k := range props {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			if req[keys[i]] != req[keys[j]] {
				return req[keys[i]]
			}
			return keys[i] < keys[j]
		})
		var parts []string
		for _, k := range keys {
			p, _ := props[k].(map[string]any)
			opt := "?"
			if req[k] {
				opt = ""
			}
			parts = append(parts, k+opt+": "+tsOf(p, depth+1))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return "unknown"
}
