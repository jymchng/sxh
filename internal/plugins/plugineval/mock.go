package plugineval

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"github.com/sxh-io/sxh/internal/plugins"
)

// Mock stand-ins for a plugin's MCP servers (docs plugin-evals,
// "Mocks"): one Markdown file per tool at <eval dir>/mocks/<server>/
// <tool>.md, or in a case's own mocks/ folder. With --mocks record (the
// default) a server with mocks is replaced by sxh's mock server, and a
// server without mocks is not started unless --allow-real-servers; with
// --mocks off every real server starts.

// MockConfig is what the mock server of one run serves.
type MockConfig struct {
	Server string `json:"server"`
	// Dirs are the mock folders, the case's first.
	Dirs []string `json:"dirs"`
	// FixtureRoots resolve {{file:...}}.
	FixtureRoots []string `json:"fixtureRoots"`
	// Log is the JSONL file of the calls (the mock_calls target).
	Log string `json:"log"`
	// RecordDir keeps the answers of agent mocks; ReplayDir has answers
	// adopted earlier.
	RecordDir string `json:"recordDir,omitempty"`
	ReplayDir string `json:"replayDir,omitempty"`
	// Exe and Model answer agent mocks.
	Exe   string `json:"exe,omitempty"`
	Model string `json:"model,omitempty"`
}

// mockTool is one mock file.
type mockTool struct {
	Name      string
	Type      string         `yaml:"type"`
	Expect    map[string]any `yaml:"expect"`
	Error     bool           `yaml:"error"`
	AbortWhen string         `yaml:"abort_when"`
	Desc      string         `yaml:"description"`
	Body      string
}

func readMock(path string) (mockTool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return mockTool{}, err
	}
	front, body := splitFrontmatter(b)
	var t mockTool
	if strings.TrimSpace(front) != "" {
		if err := yaml.Unmarshal([]byte(front), &t); err != nil {
			return t, fmt.Errorf("%s: %v", path, err)
		}
	}
	t.Name = strings.TrimSuffix(filepath.Base(path), ".md")
	t.Body = strings.TrimSpace(body)
	if t.Type == "" {
		t.Type = "fixed"
	}
	return t, nil
}

// mockTools lists the tools of a mock server (first folder wins).
func mockTools(dirs []string) map[string]string {
	out := map[string]string{}
	for i := len(dirs) - 1; i >= 0; i-- {
		files, _ := filepath.Glob(filepath.Join(dirs[i], "*.md"))
		for _, f := range files {
			if n := strings.TrimSuffix(filepath.Base(f), ".md"); !strings.HasPrefix(n, "_") {
				out[n] = f
			}
		}
	}
	return out
}

// HasMocks reports whether a server has mock files.
func HasMocks(dirs []string) bool { return len(mockTools(dirs)) > 0 }

// checkExpect applies an input guard: each field names a type
// (string, number, boolean, array, object) or lists the allowed values.
func checkExpect(expect map[string]any, input map[string]any) error {
	keys := make([]string, 0, len(expect))
	for k := range expect {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v, ok := input[k]
		if !ok {
			return fmt.Errorf("input %q is missing", k)
		}
		switch want := expect[k].(type) {
		case string:
			got := jsonType(v)
			if want != "any" && got != want {
				return fmt.Errorf("input %q is %s, want %s", k, got, want)
			}
		case []any:
			found := false
			for _, w := range want {
				if fmt.Sprint(w) == fmt.Sprint(v) {
					found = true
				}
			}
			if !found {
				return fmt.Errorf("input %q is %v, want one of %v", k, v, want)
			}
		}
	}
	return nil
}

func jsonType(v any) string {
	switch v.(type) {
	case string:
		return "string"
	case float64, int:
		return "number"
	case bool:
		return "boolean"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	case nil:
		return "null"
	}
	return "unknown"
}

var placeholderRE = regexp.MustCompile(`\{\{\s*(input\.[A-Za-z0-9_.]+|file:[^}]+?)\s*\}\}`)

// substitute fills {{input.<field>}} and {{file:<path>}}.
func substitute(body string, input map[string]any, roots []string) string {
	return placeholderRE.ReplaceAllStringFunc(body, func(m string) string {
		key := strings.TrimSpace(m[2 : len(m)-2])
		if f, ok := strings.CutPrefix(key, "file:"); ok {
			for _, r := range roots {
				if abs, err := inside(r, strings.TrimSpace(f)); err == nil {
					if b, err := os.ReadFile(abs); err == nil {
						return string(b)
					}
				}
			}
			return m
		}
		var v any = input
		for _, part := range strings.Split(strings.TrimPrefix(key, "input."), ".") {
			obj, ok := v.(map[string]any)
			if !ok {
				return ""
			}
			v = obj[part]
		}
		switch x := v.(type) {
		case string:
			return x
		case nil:
			return ""
		default:
			b, _ := json.Marshal(x)
			return string(b)
		}
	})
}

// MockCall is one line of a mock server's log.
type MockCall struct {
	Server string         `json:"server"`
	Tool   string         `json:"tool"`
	Input  map[string]any `json:"input"`
	Output string         `json:"output,omitempty"`
	Error  bool           `json:"error,omitempty"`
	// Abort: the input guard failed, which ends the run with score 0.
	Abort  bool   `json:"abort,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// ServeMock runs the MCP stdio server of one mock configuration.
func ServeMock(ctx context.Context, cfg MockConfig, in io.Reader, out io.Writer) error {
	tools := mockTools(cfg.Dirs)
	var mu sync.Mutex
	logCall := func(c MockCall) {
		mu.Lock()
		defer mu.Unlock()
		if cfg.Log == "" {
			return
		}
		f, err := os.OpenFile(cfg.Log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return
		}
		defer f.Close()
		b, _ := json.Marshal(c)
		_, _ = f.Write(append(b, '\n'))
	}
	enc := json.NewEncoder(out)
	reply := func(id json.RawMessage, result any, rpcErr map[string]any) {
		msg := map[string]any{"jsonrpc": "2.0", "id": id}
		if rpcErr != nil {
			msg["error"] = rpcErr
		} else {
			msg["result"] = result
		}
		_ = enc.Encode(msg)
	}
	counts := map[string]int{}
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for sc.Scan() {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(sc.Bytes(), &req) != nil {
			continue
		}
		if len(req.ID) == 0 {
			continue // a notification
		}
		switch req.Method {
		case "initialize":
			var p struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
			_ = json.Unmarshal(req.Params, &p)
			if p.ProtocolVersion == "" {
				p.ProtocolVersion = "2025-06-18"
			}
			res := map[string]any{"protocolVersion": p.ProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{}},
				"serverInfo": map[string]any{"name": cfg.Server + " (eval mock)", "version": "1.0.0"}}
			for _, d := range cfg.Dirs {
				if b, err := os.ReadFile(filepath.Join(d, "_server.md")); err == nil {
					_, body := splitFrontmatter(b)
					res["instructions"] = strings.TrimSpace(body)
					break
				}
			}
			reply(req.ID, res, nil)
		case "ping":
			reply(req.ID, map[string]any{}, nil)
		case "tools/list":
			reply(req.ID, map[string]any{"tools": listTools(cfg.Dirs, tools)}, nil)
		case "tools/call":
			var p struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			}
			_ = json.Unmarshal(req.Params, &p)
			if p.Arguments == nil {
				p.Arguments = map[string]any{}
			}
			path, ok := tools[p.Name]
			if !ok {
				reply(req.ID, nil, map[string]any{"code": -32602, "message": "Unknown tool: " + p.Name})
				continue
			}
			t, err := readMock(path)
			if err != nil {
				reply(req.ID, nil, map[string]any{"code": -32603, "message": err.Error()})
				continue
			}
			call := MockCall{Server: cfg.Server, Tool: p.Name, Input: p.Arguments}
			if err := checkExpect(t.Expect, p.Arguments); err != nil {
				call.Abort, call.Error, call.Reason = true, true, "input guard: "+err.Error()
				logCall(call)
				reply(req.ID, toolResult("Mock input guard failed: "+err.Error(), true), nil)
				continue
			}
			text := substitute(t.Body, p.Arguments, cfg.FixtureRoots)
			if t.Type == "agent" {
				counts[p.Name]++
				text, call.Abort, call.Reason = cfg.agentAnswer(ctx, t, p.Arguments, counts[p.Name])
			}
			call.Output, call.Error = text, t.Error
			logCall(call)
			reply(req.ID, toolResult(text, t.Error || call.Abort), nil)
		default:
			reply(req.ID, nil, map[string]any{"code": -32601, "message": "Method not found: " + req.Method})
		}
	}
	return sc.Err()
}

func toolResult(text string, isErr bool) map[string]any {
	return map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": isErr}
}

// listTools is tools/list: _tools.json when a folder has one, else one
// tool per mock file with an open input schema.
func listTools(dirs []string, tools map[string]string) []map[string]any {
	for _, d := range dirs {
		if b, err := os.ReadFile(filepath.Join(d, "_tools.json")); err == nil {
			var list []map[string]any
			if json.Unmarshal(b, &list) == nil {
				return list
			}
		}
	}
	names := make([]string, 0, len(tools))
	for n := range tools {
		names = append(names, n)
	}
	sort.Strings(names)
	out := []map[string]any{}
	for _, n := range names {
		t, _ := readMock(tools[n])
		schema := map[string]any{"type": "object"}
		if len(t.Expect) > 0 {
			props := map[string]any{}
			for k, v := range t.Expect {
				switch want := v.(type) {
				case string:
					if want != "any" {
						props[k] = map[string]any{"type": want}
					} else {
						props[k] = map[string]any{}
					}
				case []any:
					props[k] = map[string]any{"enum": want}
				}
			}
			schema["properties"] = props
		}
		out = append(out, map[string]any{"name": n, "description": t.Desc, "inputSchema": schema})
	}
	return out
}

// agentAnswer answers an agent mock: an answer adopted earlier (the
// replay folder) when there is one, else the model, told the tool's
// description (the mock's body) and the call's input. abort_when is
// given to the model, which answers ABORT when it holds.
func (cfg MockConfig) agentAnswer(ctx context.Context, t mockTool, input map[string]any, n int) (string, bool, string) {
	if cfg.ReplayDir != "" {
		if b, err := os.ReadFile(filepath.Join(cfg.ReplayDir, cfg.Server, t.Name+".md")); err == nil {
			return strings.TrimSpace(string(b)), false, ""
		}
	}
	in, _ := json.Marshal(input)
	prompt := fmt.Sprintf("You stand in for the MCP tool %q of the server %q in a test. What the tool does and how it answers:\n\n%s\n\nThe tool was called with this input:\n%s\n\nReply with the tool's output only.", t.Name, cfg.Server, t.Body, in)
	if t.AbortWhen != "" {
		prompt += fmt.Sprintf("\n\nIf this holds, reply with the single word ABORT instead: %s", t.AbortWhen)
	}
	ans, _, err := runJudge(ctx, cfg.Exe, cfg.Model, prompt)
	if err != nil {
		return "mock agent error: " + err.Error(), false, ""
	}
	ans = strings.TrimSpace(ans)
	if t.AbortWhen != "" && strings.EqualFold(strings.Trim(ans, ".* "), "ABORT") {
		return "The run was stopped by the mock (abort_when).", true, "abort_when: " + t.AbortWhen
	}
	if cfg.RecordDir != "" {
		dir := filepath.Join(cfg.RecordDir, cfg.Server)
		if os.MkdirAll(dir, 0o755) == nil {
			_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("%s-%d.md", t.Name, n)), []byte(ans+"\n"), 0o644)
		}
	}
	return ans, false, ""
}

// rawServers are the MCP servers a plugin declares, by name: plugin.json
// mcpServers (a file, an inline object or an array of those) and, in
// addition, .mcp.json (plugin.json wins a name both declare), as the
// plugin loader reads them. bundles are its MCPB (.mcpb, .dxt)
// references, whose servers cannot be listed without unpacking them.
func rawServers(dir string, manifest map[string]json.RawMessage) (servers map[string]json.RawMessage, bundles []string) {
	servers = map[string]json.RawMessage{}
	read := map[string]bool{}
	add := func(b []byte) {
		var obj map[string]json.RawMessage
		if json.Unmarshal(b, &obj) != nil {
			return
		}
		if inner, ok := obj["mcpServers"]; ok {
			var m map[string]json.RawMessage
			if json.Unmarshal(inner, &m) == nil {
				obj = m
			}
		}
		for k, v := range obj {
			if _, ok := servers[k]; !ok {
				servers[k] = v
			}
		}
	}
	file := func(path string) {
		abs, err := inside(dir, path)
		if err != nil || read[abs] {
			return
		}
		read[abs] = true
		if b, err := os.ReadFile(abs); err == nil {
			add(b)
		}
	}
	entry := func(raw json.RawMessage) {
		var path string
		switch {
		case json.Unmarshal(raw, &path) == nil && plugins.IsMCPBRef(path):
			bundles = append(bundles, path)
		case json.Unmarshal(raw, &path) == nil:
			file(path)
		case len(raw) > 0 && raw[0] == '{':
			add(raw)
		}
	}
	raw := manifest["mcpServers"]
	var list []json.RawMessage
	switch {
	case len(raw) == 0 || string(raw) == "null":
	case raw[0] == '[' && json.Unmarshal(raw, &list) == nil:
		for _, e := range list {
			entry(e)
		}
	default:
		entry(raw)
	}
	file(".mcp.json")
	return servers, bundles
}

// manifestPath is a plugin's plugin.json.
func manifestPath(dir string) string {
	for _, p := range []string{filepath.Join(dir, ".claude-plugin", "plugin.json"), filepath.Join(dir, "plugin.json")} {
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

// preparePlugin copies the plugin under test to dst and points its MCP
// servers at the mocks of the run: a server with mock files runs the
// mock server, one without is left out (kept with allowReal). It returns
// the servers that were mocked and those left out.
func preparePlugin(src, dst string, mockDirs func(server string) []string, cfgFor func(server string) (string, error), exe string, allowReal bool) (mocked, dropped []string, err error) {
	if err := copyDir(src, dst); err != nil {
		return nil, nil, err
	}
	mp := manifestPath(dst)
	if mp == "" {
		return nil, nil, nil
	}
	b, err := os.ReadFile(mp)
	if err != nil {
		return nil, nil, err
	}
	var man map[string]json.RawMessage
	if err := json.Unmarshal(b, &man); err != nil {
		return nil, nil, fmt.Errorf("plugin eval: cannot read the plugin manifest (%v)", err)
	}
	servers, bundles := rawServers(dst, man)
	if len(bundles) > 0 && !allowReal {
		name := ""
		_ = json.Unmarshal(man["name"], &name)
		return nil, nil, fmt.Errorf("mocks: plugin %s declares MCP servers through an MCPB bundle (%s); mocks can only shadow servers declared inline or in .mcp.json, and record mode cannot withhold a server it cannot enumerate — pass --allow-real-servers to run this plugin's real servers", name, strings.Join(bundles, ", "))
	}
	if len(servers) == 0 {
		return nil, nil, nil
	}
	out := map[string]json.RawMessage{}
	names := make([]string, 0, len(servers))
	for n := range servers {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if HasMocks(mockDirs(n)) {
			cfg, err := cfgFor(n)
			if err != nil {
				return nil, nil, err
			}
			out[n], _ = json.Marshal(map[string]any{"command": exe, "args": []string{"plugin", "eval", "--mock-server", cfg}})
			mocked = append(mocked, n)
			continue
		}
		if allowReal {
			out[n] = servers[n]
			continue
		}
		dropped = append(dropped, n)
	}
	man["mcpServers"], _ = json.Marshal(out)
	if len(bundles) > 0 {
		// --allow-real-servers: the bundles run as they are.
		list := []any{}
		for _, b := range bundles {
			list = append(list, b)
		}
		man["mcpServers"], _ = json.Marshal(append(list, out))
	}
	// The servers of .mcp.json are in plugin.json now; the loader must
	// not read the real ones again.
	if abs, err := inside(dst, ".mcp.json"); err == nil {
		if err := os.Remove(abs); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, nil, err
		}
	}
	nb, _ := json.MarshalIndent(man, "", "  ")
	return mocked, dropped, os.WriteFile(mp, nb, 0o644)
}

// copyDir copies a folder, leaving out .git and the eval results; a
// symbolic link is copied as a link only when it stays inside.
func copyDir(src, dst string) error {
	root, err := filepath.EvalSymlinks(src)
	if err != nil {
		return err
	}
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		target := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			if rel != "." && (d.Name() == ".git" || d.Name() == "results" && filepath.Base(filepath.Dir(p)) == "evals") {
				return filepath.SkipDir
			}
			return os.MkdirAll(target, 0o755)
		case d.Type()&fs.ModeSymlink != 0:
			real, err := filepath.EvalSymlinks(p)
			if err != nil || (real != root && !strings.HasPrefix(real, root+string(filepath.Separator))) {
				return nil
			}
			link, err := os.Readlink(p)
			if err != nil || filepath.IsAbs(link) {
				return nil
			}
			return os.Symlink(link, target)
		case d.Type().IsRegular():
			info, err := d.Info()
			if err != nil {
				return err
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			return os.WriteFile(target, b, info.Mode().Perm()|0o600)
		}
		return nil
	})
}
