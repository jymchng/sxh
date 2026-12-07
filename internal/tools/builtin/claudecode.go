package builtin

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"strings"
	"sync"
)

// claudecode_tools.json is the "tools" array of a request Claude Code
// 2.1.337 sent at the start of an interactive session with default
// settings (captured through a logging proxy; deferred tools carry
// defer_loading). sxh's tools take their names, descriptions and input
// schemas from it, so that a model sees what Claude Code shows it
// (owner decision 2026-12-07). Where sxh lacks a feature a text
// describes, the tool edits the text (ccText's replacements), and
// docs/cc-parity/tool-audit.md lists each edit.
//
//go:embed claudecode_tools.json
var claudeCodeToolsJSON []byte

type ccToolDef struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

var (
	ccOnce  sync.Once
	ccTools map[string]ccToolDef
)

func ccTool(name string) ccToolDef {
	ccOnce.Do(func() {
		var list []ccToolDef
		if err := json.Unmarshal(claudeCodeToolsJSON, &list); err != nil {
			panic("builtin: claudecode_tools.json: " + err.Error())
		}
		ccTools = make(map[string]ccToolDef, len(list))
		for _, t := range list {
			// Compact, so that schema edits name exact JSON text.
			var buf bytes.Buffer
			if err := json.Compact(&buf, t.InputSchema); err == nil {
				t.InputSchema = buf.Bytes()
			}
			ccTools[t.Name] = t
		}
	})
	t, ok := ccTools[name]
	if !ok {
		panic("builtin: no Claude Code tool " + name)
	}
	return t
}

// ClaudeCodeDescription returns Claude Code 2.1.337's description of a
// tool with each pair of replacements applied (old, new, old, new, ...).
// A replacement whose old text is missing panics: the captured text
// changed and the edit must be reviewed.
func ClaudeCodeDescription(name string, replacements ...string) string {
	return ccReplace(name, ccTool(name).Description, replacements)
}

// ClaudeCodeSchema returns Claude Code 2.1.337's input schema of a tool
// with each pair of replacements applied to its compact JSON text.
func ClaudeCodeSchema(name string, replacements ...string) json.RawMessage {
	s := ccReplace(name, string(ccTool(name).InputSchema), replacements)
	if !json.Valid([]byte(s)) {
		panic("builtin: Claude Code schema of " + name + " is not valid JSON after the edits")
	}
	return json.RawMessage(s)
}

func ccReplace(name, s string, r []string) string {
	if len(r)%2 != 0 {
		panic("builtin: odd replacement list for " + name)
	}
	for i := 0; i < len(r); i += 2 {
		if !strings.Contains(s, r[i]) {
			panic("builtin: Claude Code text of " + name + " has no " + r[i])
		}
		s = strings.Replace(s, r[i], r[i+1], 1)
	}
	return s
}
