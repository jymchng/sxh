package plugins

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/sxh-io/sxh/internal/hooks"
)

// The per-file checks of `plugin validate`, as Claude Code 2.1.353 words
// them (captures/cc-2.1.353/plugin-validate-more): each skill, agent
// and command file, hooks/hooks.json and .mcp.json that has a finding
// gets its own section, "Validating <type>: <file>".

// Finding is one error or warning of a checked file: the place in the
// file and the message.
type Finding struct {
	Path    string `json:"path"`
	Message string `json:"message"`
	// Code is null in every finding Claude Code 2.1.353 gives.
	Code *string `json:"code"`
}

func newFinding(path, message string) Finding { return Finding{Path: path, Message: message} }

// FileReport is what the checks found in one file of the plugin.
type FileReport struct {
	File string `json:"file"`
	// Type is skill, agent, command, hooks or mcp.
	Type     string    `json:"type"`
	Errors   []Finding `json:"errors"`
	Warnings []Finding `json:"warnings"`
	// Notes are remarks that change nothing (the files in bin/).
	Notes []string `json:"notes"`
	// Module is the hooks module's scan, for the hooks.json that names
	// one (validate_modules.go).
	Module *ModuleValidation `json:"-"`
}

const (
	noFrontmatter      = "No frontmatter block found. Add YAML frontmatter between --- delimiters at the top of the file to set description and other metadata."
	skillNoDescription = `No description in frontmatter, so Claude won't see this skill listed in local sessions. Add one, or set description: "" to keep it unlisted.`
	agentNoDescription = "No description in frontmatter. A description helps users and Claude understand when to use this agent."
	guardSuffix        = " — a PreToolUse/PermissionRequest hook that cannot be loaded may be what guards the permissions declared beside it, so nothing it sits in is applied until the entry is fixed or removed"
	serverDropped      = " The plugin loader drops this server at load."
)

// contentChecks checks the files of the plugin folder dir. Files with no
// finding are left out.
func contentChecks(dir string) []FileReport {
	out := []FileReport{}
	add := func(r FileReport) {
		if len(r.Errors)+len(r.Warnings) > 0 {
			if r.Errors == nil {
				r.Errors = []Finding{}
			}
			if r.Warnings == nil {
				r.Warnings = []Finding{}
			}
			if r.Notes == nil {
				r.Notes = []string{}
			}
			out = append(out, r)
		}
	}
	for _, name := range subNames(filepath.Join(dir, "skills"), true) {
		add(markdownCheck(filepath.Join(dir, "skills", name, "SKILL.md"), "skill"))
	}
	for _, name := range subNames(filepath.Join(dir, "agents"), false) {
		add(markdownCheck(filepath.Join(dir, "agents", name), "agent"))
	}
	for _, name := range subNames(filepath.Join(dir, "commands"), false) {
		add(markdownCheck(filepath.Join(dir, "commands", name), "command"))
	}
	add(hooksFileCheck(filepath.Join(dir, "hooks", "hooks.json")))
	add(mcpFileCheck(filepath.Join(dir, ".mcp.json")))
	return out
}

// subNames lists the sub-folders (dirs) or the .md files of dir in the
// order the folder lists them, as Claude Code reads them.
func subNames(dir string, dirs bool) []string {
	f, err := os.Open(dir)
	if err != nil {
		return nil
	}
	defer f.Close()
	entries, _ := f.ReadDir(-1)
	var names []string
	for _, e := range entries {
		isDir := e.IsDir()
		if e.Type()&os.ModeSymlink != 0 {
			if st, err := os.Stat(filepath.Join(dir, e.Name())); err == nil {
				isDir = st.IsDir()
			}
		}
		if dirs && isDir || !dirs && !isDir && strings.HasSuffix(e.Name(), ".md") {
			names = append(names, e.Name())
		}
	}
	return names
}

// frontmatterOf returns the frontmatter block of a markdown file; ok is
// false when the file has none. A block that is not valid YAML reads as
// an empty one, as Claude Code takes it.
func frontmatterOf(b []byte) (fm map[string]any, ok bool) {
	s := strings.TrimPrefix(string(b), "\uFEFF")
	if !strings.HasPrefix(s, "---\n") && !strings.HasPrefix(s, "---\r\n") {
		return nil, false
	}
	rest := s[strings.Index(s, "\n")+1:]
	end := strings.Index("\n"+rest, "\n---")
	if end < 0 {
		return nil, false
	}
	fm = map[string]any{}
	_ = yaml.Unmarshal([]byte(rest[:end]), &fm)
	if fm == nil {
		fm = map[string]any{}
	}
	return fm, true
}

// jsType is JavaScript's name for a decoded value's type, as Claude
// Code's messages give it.
func jsType(v any) string {
	switch v.(type) {
	case nil:
		return "undefined"
	case string:
		return "string"
	case bool:
		return "boolean"
	case int, int64, uint64, float64, json.Number:
		return "number"
	case []any:
		return "array"
	}
	return "object"
}

func markdownCheck(file, typ string) FileReport {
	r := FileReport{File: file, Type: typ}
	b, err := os.ReadFile(file)
	if err != nil {
		return r // no such file: nothing to check
	}
	fm, ok := frontmatterOf(b)
	if !ok {
		r.Warnings = append(r.Warnings, newFinding("frontmatter", noFrontmatter))
		return r
	}
	if v, has := fm["allowed-tools"]; has && typ != "agent" && v != nil {
		valid := false
		switch t := v.(type) {
		case string:
			valid = true
		case []any:
			valid = true
			for _, x := range t {
				if _, isString := x.(string); !isString {
					valid = false
				}
			}
		}
		if !valid {
			r.Errors = append(r.Errors, newFinding("allowed-tools", "allowed-tools must be a string or array of strings, got "+jsType(v)+"."))
		}
	}
	if _, has := fm["description"]; !has {
		switch typ {
		case "skill":
			r.Warnings = append(r.Warnings, newFinding("description", skillNoDescription))
		case "agent":
			r.Warnings = append(r.Warnings, newFinding("description", agentNoDescription))
		}
	}
	return r
}

// readChecked reads a JSON file of the plugin: missing is ok=false with
// no finding; a file that cannot be read or parsed is a finding. suffix
// ends the syntax error's message.
func readChecked(file, suffix string) (raw map[string]json.RawMessage, finding *Finding, ok bool) {
	if _, err := os.Lstat(file); err != nil {
		return nil, nil, false
	}
	b, err := os.ReadFile(file)
	if err != nil {
		f := newFinding("file", "Failed to read file: "+err.Error())
		return nil, &f, false
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		f := newFinding("json", "Invalid JSON syntax: "+jsonSyntaxMessage(b, err)+". "+suffix)
		return nil, &f, false
	}
	return raw, nil, true
}

// hookEvent reports an event a hooks file may name.
func hookEvent(name string) bool { return slices.Contains(hooks.Events, name) }

// hookTypes are the kinds of hook an entry may be.
var hookTypes = map[string]bool{"command": true, "prompt": true, "agent": true, "http": true, "mcp_tool": true}

func article(typ string) string {
	if typ == "object" || typ == "array" {
		return "an " + typ
	}
	return "a " + typ
}

func hooksFileCheck(file string) FileReport {
	r := FileReport{File: file, Type: "hooks"}
	raw, finding, ok := readChecked(file, "At runtime this breaks the entire plugin load.")
	if finding != nil {
		r.Errors = append(r.Errors, *finding)
	}
	if !ok {
		return r
	}
	_, hasHooks := raw["hooks"]
	mods, hasModules := raw["modules"]
	if !hasHooks && !hasModules {
		r.Errors = append(r.Errors, newFinding("root", "hooks.json must have `hooks` (the hook matchers) or `modules` (hooks modules), or both"))
		return r
	}
	if hasModules {
		var list []any
		var v any
		_ = json.Unmarshal(mods, &v)
		if json.Unmarshal(mods, &list) != nil || v == nil {
			r.Errors = append(r.Errors, newFinding("modules", "Invalid input: expected array, received "+jsType(v)))
		}
		if _, isList := v.([]any); !isList || len(list) > 1 {
			r.Errors = append(r.Errors, newFinding("modules", "hooks.json `modules` names one hooks module per plugin; a second entry is refused"))
		}
	}
	var events map[string]json.RawMessage
	if !hasHooks || json.Unmarshal(raw["hooks"], &events) != nil {
		return r
	}
	names := orderedKeys(raw["hooks"])
	for _, ev := range names {
		if !hookEvent(ev) {
			r.Warnings = append(r.Warnings, newFinding("hooks", "hooks."+ev+": unknown hook event; entry ignored at runtime"))
			continue
		}
		var matchers []map[string]json.RawMessage
		if json.Unmarshal(events[ev], &matchers) != nil {
			var v any
			_ = json.Unmarshal(events[ev], &v)
			r.Warnings = append(r.Warnings, newFinding("hooks", "hooks."+ev+": must be an array of matchers; received "+article(jsType(v))+"; entry ignored at runtime"))
			continue
		}
		suffix := ""
		if ev == "PreToolUse" || ev == "PermissionRequest" {
			suffix = guardSuffix
		}
		for i, m := range matchers {
			var entries []map[string]any
			if json.Unmarshal(m["hooks"], &entries) != nil {
				continue
			}
			for j, h := range entries {
				at := fmt.Sprintf("hooks.%s.%d.hooks.%d: ", ev, i, j)
				typ, _ := h["type"].(string)
				switch {
				case !hookTypes[typ]:
					r.Errors = append(r.Errors, newFinding("hooks", at+fmt.Sprintf("Unknown hook type %q", typ)+suffix))
				case typ == "command":
					if _, isString := h["command"].(string); !isString {
						r.Errors = append(r.Errors, newFinding("hooks", at+"Invalid command hook (command: Invalid input: expected string, received "+jsType(h["command"])+")"+suffix))
					}
				}
			}
		}
	}
	return r
}

// orderedKeys returns an object's member names in the file's order.
func orderedKeys(raw json.RawMessage) []string {
	_, order := manifestKeys(raw)
	return order
}

func mcpFileCheck(file string) FileReport {
	r := FileReport{File: file, Type: "mcp"}
	raw, finding, ok := readChecked(file, "Claude Code loads no servers from the file, and /plugin shows an error that names the file.")
	if finding != nil {
		r.Errors = append(r.Errors, *finding)
	}
	if !ok {
		return r
	}
	b, _ := os.ReadFile(file)
	servers, order := raw, orderedKeys(b)
	if inner, wrapped := raw["mcpServers"]; wrapped {
		servers = map[string]json.RawMessage{}
		_ = json.Unmarshal(inner, &servers)
		order = orderedKeys(inner)
	}
	for _, name := range order {
		var s map[string]any
		if json.Unmarshal(servers[name], &s) != nil {
			continue
		}
		at := "mcpServers." + name + "."
		typ, hasType := s["type"].(string)
		switch {
		case !hasType || typ == "stdio":
			if _, isString := s["command"].(string); !isString {
				r.Errors = append(r.Errors, newFinding(at+"command", "Invalid input: expected string, received "+jsType(s["command"])+"."+serverDropped))
			}
		case typ == "http" || typ == "sse" || typ == "ws":
			if _, isString := s["url"].(string); !isString {
				r.Errors = append(r.Errors, newFinding(at+"url", "Invalid input: expected string, received "+jsType(s["url"])+"."+serverDropped))
			}
		default:
			r.Errors = append(r.Errors, newFinding(at+"type", fmt.Sprintf(`unknown server type %q — expected "stdio" (or no type) for a local command, or "http", "sse", "ws" for a remote server.`, typ)+serverDropped))
		}
	}
	return r
}
