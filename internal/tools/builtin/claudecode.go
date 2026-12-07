package builtin

import (
	"encoding/json"

	"github.com/sxh-io/sxh/internal/tools/ccdefs"
)

// ClaudeCodeDescription is ccdefs.Description: Claude Code 2.1.337's
// description of a tool with replacement pairs applied.
func ClaudeCodeDescription(name string, replacements ...string) string {
	return ccdefs.Description(name, replacements...)
}

// ClaudeCodeSchema is ccdefs.Schema: Claude Code 2.1.337's input schema
// of a tool with replacement pairs applied to its compact JSON.
func ClaudeCodeSchema(name string, replacements ...string) json.RawMessage {
	return ccdefs.Schema(name, replacements...)
}

func ccReplace(name, s string, r []string) string { return ccdefs.Replace(name, s, r) }
