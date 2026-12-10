// Package ccdefs holds the tool definitions Claude Code 2.1.337 sends a
// model, which sxh's tools take their names, descriptions and schemas
// from.
package ccdefs

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"sort"
	"strings"
	"sync"
)

// tools.json is the "tools" array of a request Claude Code
// 2.1.337 sent at the start of an interactive session with default
// settings (captured through a logging proxy; deferred tools carry
// defer_loading). sxh's tools take their names, descriptions and input
// schemas from it, so that a model sees what Claude Code shows it
// (owner decision 2026-12-07). Where sxh lacks a feature a text
// describes, the tool edits the text (ccText's replacements), and
// docs/cc-parity/tool-audit.md lists each edit. Texts the parity
// harness found changed in 2.1.339 are updated in place (Agent's model
// parameter).
//
//go:embed tools.json
var claudeCodeToolsJSON []byte

// cloudtools.json holds three Claude Code 2.1.337 tools the captured
// default set leaves out because they need a claude.ai account or a
// feature gate: PushNotification and DesignSync, captured from a request
// with their gates on (both deferred), and Artifact, generated from the
// 2.1.337 bundle's own definition (its zod schema converted as Claude
// Code converts it, and its prompt) for the actions a local page store
// supports. sxh backs them with self-hosted services
// (docs/differences-from-cc.md). Names leaves them out: they are not in
// the default set.
//
//go:embed cloudtools.json
var cloudToolsJSON []byte

type ccToolDef struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

var (
	ccOnce  sync.Once
	ccTools map[string]ccToolDef
	ccNames []string
)

func ccTool(name string) ccToolDef {
	ccOnce.Do(func() {
		var list, cloud []ccToolDef
		if err := json.Unmarshal(claudeCodeToolsJSON, &list); err != nil {
			panic("ccdefs: tools.json: " + err.Error())
		}
		if err := json.Unmarshal(cloudToolsJSON, &cloud); err != nil {
			panic("ccdefs: cloudtools.json: " + err.Error())
		}
		for _, t := range list {
			ccNames = append(ccNames, t.Name)
		}
		sort.Strings(ccNames)
		ccTools = make(map[string]ccToolDef, len(list)+len(cloud))
		for _, t := range append(list, cloud...) {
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
		panic("ccdefs: no Claude Code tool " + name)
	}
	return t
}

// Names lists the tools of the captured default set, sorted.
func Names() []string {
	ccTool("Bash") // load
	return append([]string(nil), ccNames...)
}

// Description returns Claude Code 2.1.337's description of a
// tool with each pair of replacements applied (old, new, old, new, ...).
// A replacement whose old text is missing panics: the captured text
// changed and the edit must be reviewed.
func Description(name string, replacements ...string) string {
	return Replace(name, ccTool(name).Description, replacements)
}

// Schema returns Claude Code 2.1.337's input schema of a tool
// with each pair of replacements applied to its compact JSON text.
func Schema(name string, replacements ...string) json.RawMessage {
	s := Replace(name, string(ccTool(name).InputSchema), replacements)
	if !json.Valid([]byte(s)) {
		panic("ccdefs: Claude Code schema of " + name + " is not valid JSON after the edits")
	}
	return json.RawMessage(s)
}

// Replace applies replacement pairs to a text of the named tool; a
// missing old text panics.
func Replace(name, s string, r []string) string {
	if len(r)%2 != 0 {
		panic("ccdefs: odd replacement list for " + name)
	}
	for i := 0; i < len(r); i += 2 {
		if !strings.Contains(s, r[i]) {
			panic("ccdefs: Claude Code text of " + name + " has no " + r[i])
		}
		s = strings.Replace(s, r[i], r[i+1], 1)
	}
	return s
}

// WithoutProperties removes properties (and their "required" entries)
// from a compact schema, keeping the order of everything else. A missing
// property panics, as a missing replacement does.
func WithoutProperties(name string, schema json.RawMessage, props ...string) json.RawMessage {
	s := string(schema)
	for _, p := range props {
		key := `"` + p + `":{`
		i := strings.Index(s, key)
		if i < 0 {
			panic("ccdefs: Claude Code schema of " + name + " has no property " + p)
		}
		depth, j, inStr := 0, i+len(key)-1, false
		for ; j < len(s); j++ {
			c := s[j]
			switch {
			case inStr && c == '\\':
				j++
			case c == '"':
				inStr = !inStr
			case !inStr && c == '{':
				depth++
			case !inStr && c == '}':
				depth--
			}
			if depth == 0 {
				break
			}
		}
		end := j + 1
		switch {
		case end < len(s) && s[end] == ',':
			end++
		case i > 0 && s[i-1] == ',':
			i--
		}
		s = s[:i] + s[end:]
		for _, q := range []string{`"` + p + `",`, `,"` + p + `"`, `"` + p + `"`} {
			if k := strings.Index(s, `"required":[`); k >= 0 {
				if e := strings.Index(s[k:], "]"); e >= 0 && strings.Contains(s[k:k+e], q) {
					s = s[:k] + strings.Replace(s[k:k+e], q, "", 1) + s[k+e:]
					break
				}
			}
		}
	}
	if !json.Valid([]byte(s)) {
		panic("ccdefs: Claude Code schema of " + name + " is not valid JSON after removing properties")
	}
	return json.RawMessage(s)
}
