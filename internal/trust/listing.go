package trust

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Kinds of project configuration that trusting a workspace loads.
const (
	KindInstructions = "instructions" // rule files read into the system prompt
	KindPermissions  = "permissions"  // project permission rules
	KindHooks        = "hooks"        // hooks can run commands without asking
	KindMCP          = "mcp"          // MCP server definitions (start processes)
	KindCommands     = "commands"     // custom slash commands
	KindSkills       = "skills"       // skills
	KindSettings     = "settings"     // project settings files
)

// Entry is one project configuration file found in a workspace.
type Entry struct {
	Kind string `json:"kind"`
	// Path is absolute.
	Path string `json:"path"`
	// Detail is a short human note ("2 allow rules", "3 servers"), when
	// the file could be summarised without interpreting it.
	Detail string `json:"detail,omitempty"`
}

// maxEntriesPerKind bounds directory listings (commands, skills, hooks).
const maxEntriesPerKind = 200

var (
	instructionFiles = []string{"AGENTS.md", "CLAUDE.md", "CLAUDE.local.md", filepath.Join(".sxh", "AGENTS.md")}
	configDirs       = []string{".sxh", ".claude"}
)

// Listing reports, read-only, what trusting the workspace at path would
// load: instruction files (from the workspace up to its git root), project
// permission rules, hooks, MCP server definitions, custom commands, skills
// and settings files. Files are detected, never executed or interpreted
// beyond counting their entries. The result is sorted by kind, then path.
func Listing(path string) []Entry {
	root, err := Canonical(path)
	if err != nil {
		return []Entry{}
	}
	var out []Entry
	add := func(kind, p, detail string) { out = append(out, Entry{Kind: kind, Path: p, Detail: detail}) }
	isFile := func(p string) bool {
		fi, err := os.Stat(p)
		return err == nil && fi.Mode().IsRegular()
	}

	// Instruction files: the workspace, then each ancestor up to and
	// including the git root.
	for dir := root; ; dir = filepath.Dir(dir) {
		for _, name := range instructionFiles {
			if p := filepath.Join(dir, name); isFile(p) {
				add(KindInstructions, p, "")
			}
		}
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			break
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}

	if p := filepath.Join(root, ".mcp.json"); isFile(p) {
		add(KindMCP, p, countDetail(p, "mcpServers", "server"))
	}
	for _, cd := range configDirs {
		if isHome(root) {
			break // the user's own settings (see Disclose)
		}
		base := filepath.Join(root, cd)
		if p := filepath.Join(base, "mcp.json"); isFile(p) {
			add(KindMCP, p, countDetail(p, "mcpServers", "server"))
		}
		if p := filepath.Join(base, "permissions.json"); isFile(p) {
			add(KindPermissions, p, countDetail(p, "rules", "rule"))
		}
		if p := filepath.Join(base, "hooks.json"); isFile(p) {
			add(KindHooks, p, countDetail(p, "hooks", "hook event"))
		}
		for _, name := range []string{"settings.json", "settings.local.json"} {
			p := filepath.Join(base, name)
			if !isFile(p) {
				continue
			}
			add(KindSettings, p, "")
			// Settings files may carry hooks and permission rules.
			if d := countDetail(p, "hooks", "hook event"); d != "" {
				add(KindHooks, p, d)
			}
			if d := permissionsDetail(p); d != "" {
				add(KindPermissions, p, d)
			}
		}
		for _, p := range walkFiles(filepath.Join(base, "hooks"), func(string) bool { return true }) {
			add(KindHooks, p, "")
		}
		for _, p := range walkFiles(filepath.Join(base, "commands"), func(n string) bool { return strings.HasSuffix(n, ".md") }) {
			add(KindCommands, p, "")
		}
		for _, p := range walkFiles(filepath.Join(base, "skills"), func(n string) bool { return n == "SKILL.md" }) {
			add(KindSkills, p, "")
		}
	}
	if out == nil {
		out = []Entry{}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].Path < out[j].Path
	})
	return out
}

// walkFiles lists the regular files under dir accepted by keep, bounded.
// Symbolic links are not followed.
func walkFiles(dir string, keep func(name string) bool) []string {
	var out []string
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return fs.SkipDir
		}
		if len(out) >= maxEntriesPerKind {
			return fs.SkipAll
		}
		if d.Type().IsRegular() && keep(d.Name()) {
			out = append(out, p)
		}
		return nil
	})
	return out
}

// readJSONObject reads a small JSON object file (at most 1 MiB).
func readJSONObject(p string) map[string]json.RawMessage {
	fi, err := os.Stat(p)
	if err != nil || fi.Size() > 1<<20 {
		return nil
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	return m
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// countDetail counts the entries of a top-level array or object field.
func countDetail(p, field, noun string) string {
	m := readJSONObject(p)
	raw, ok := m[field]
	if !ok {
		return ""
	}
	var arr []json.RawMessage
	if json.Unmarshal(raw, &arr) == nil {
		if len(arr) == 0 {
			return ""
		}
		return plural(len(arr), noun)
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) == nil && len(obj) > 0 {
		return plural(len(obj), noun)
	}
	return ""
}

// permissionsDetail summarises a settings file's permissions block
// ({"permissions": {"allow": [...], "ask": [...], "deny": [...]}}).
func permissionsDetail(p string) string {
	m := readJSONObject(p)
	raw, ok := m["permissions"]
	if !ok {
		return ""
	}
	var perms map[string]json.RawMessage
	if json.Unmarshal(raw, &perms) != nil {
		return ""
	}
	var parts []string
	for _, k := range []string{"allow", "ask", "deny"} {
		var arr []json.RawMessage
		if json.Unmarshal(perms[k], &arr) == nil && len(arr) > 0 {
			parts = append(parts, plural(len(arr), k+" rule"))
		}
	}
	return strings.Join(parts, ", ")
}
