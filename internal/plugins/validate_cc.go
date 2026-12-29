package plugins

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// The manifest checks of Claude Code 2.1.353's `plugin validate`, in
// its words (captures/cc-2.1.353/plugin-validate, plugin-validate-
// more): the schema errors in its order, the unknown fields (with
// "did you mean" and the manifests they are commonly seen in), the
// listed paths, and its JSON syntax messages.

// schemaOrder is the order Claude Code reports the manifest's schema
// errors in (its schema's field order, measured).
var schemaOrder = []string{
	"name", "version", "defaultEnabled", "dependencies", "hooks", "commands", "agents", "skills",
	"outputStyles", "themes", "workflows", "channels", "mcpServers", "lspServers", "monitors",
	"settings", "types", "userConfig", "$schema", "displayName", "description", "author",
	"homepage", "repository", "license", "keywords",
}

// schemaKind is how a manifest field is checked.
var schemaKind = map[string]string{
	"name": "string", "version": "string", "types": "string", "$schema": "string", "displayName": "string",
	"description": "string", "repository": "string", "license": "string", "homepage": "url",
	"defaultEnabled": "boolean", "dependencies": "array", "channels": "array", "keywords": "array",
	"settings": "record", "userConfig": "record", "author": "author",
	// A path, a list of paths (or, for some, an inline object).
	"hooks": "pathOrObject", "mcpServers": "pathOrObject", "lspServers": "pathOrObject",
	"commands": "pathOrObject", "agents": "mdPaths", "skills": "paths", "outputStyles": "paths",
	"themes": "paths", "workflows": "paths", "monitors": "pathOrArray",
}

// zodType is the type name Claude Code's schema errors give a value.
func zodType(raw json.RawMessage) string {
	var v any
	if len(raw) == 0 {
		return "undefined"
	}
	if json.Unmarshal(raw, &v) != nil {
		return "undefined"
	}
	switch v.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case bool:
		return "boolean"
	case float64:
		return "number"
	case []any:
		return "array"
	}
	return "object"
}

func expected(want string, raw json.RawMessage) string {
	return "Invalid input: expected " + want + ", received " + zodType(raw)
}

// schemaIssues are the manifest's schema errors, in Claude Code's
// order.
func schemaIssues(keys map[string]json.RawMessage) []Finding {
	var out []Finding
	add := func(path, msg string) { out = append(out, Finding{Path: path, Message: msg}) }
	for _, k := range schemaOrder {
		raw, has := keys[k]
		if !has && k != "name" {
			continue
		}
		typ := zodType(raw)
		switch schemaKind[k] {
		case "string":
			if typ != "string" {
				add(k, expected("string", raw))
				continue
			}
			if k == "name" {
				var name string
				_ = json.Unmarshal(raw, &name)
				if strings.ContainsAny(name, " \t\n") {
					add(k, `Plugin name cannot contain spaces. Use kebab-case (e.g., "my-plugin")`)
				}
			}
		case "url":
			var s string
			if json.Unmarshal(raw, &s) != nil {
				add(k, expected("string", raw))
			} else if u, err := url.Parse(s); err != nil || u.Scheme == "" || u.Host == "" && u.Opaque == "" {
				add(k, "Invalid URL")
			}
		case "boolean":
			if typ != "boolean" {
				add(k, expected("boolean", raw))
			}
		case "array":
			if typ != "array" {
				add(k, expected("array", raw))
			}
		case "record":
			if typ != "object" {
				add(k, expected("record", raw))
			}
		case "author":
			if typ != "object" {
				add(k, expected("object", raw))
				continue
			}
			var a map[string]json.RawMessage
			_ = json.Unmarshal(raw, &a)
			if zodType(a["name"]) != "string" {
				add("author.name", expected("string", a["name"]))
			}
			for _, sub := range []string{"email", "url"} {
				if v, ok := a[sub]; ok && zodType(v) != "string" {
					add("author."+sub, expected("string", v))
				}
			}
		case "pathOrObject":
			if typ != "string" && typ != "array" && typ != "object" {
				add(k, "Invalid input")
			} else if k == "mcpServers" && typ == "object" && !inlineServersValid(raw) {
				// Claude Code 2.1.358 (live): a server that breaks the
				// schema fails the member as a whole.
				add(k, "Invalid input")
			}
		case "pathOrArray":
			if typ != "string" && typ != "array" {
				add(k, "Invalid input")
			}
		case "paths", "mdPaths":
			switch typ {
			case "string":
				// Claude Code 2.1.358 (live): one agents path names a file.
				var s string
				_ = json.Unmarshal(raw, &s)
				if schemaKind[k] == "mdPaths" && !strings.HasSuffix(s, ".md") {
					add(k, `Invalid string: must end with ".md"`)
				}
			case "array":
				if schemaKind[k] != "mdPaths" {
					continue
				}
				var list []any
				_ = json.Unmarshal(raw, &list)
				for i, e := range list {
					if s, ok := e.(string); ok && !strings.HasSuffix(s, ".md") {
						add(fmt.Sprintf("%s.%d", k, i), `Invalid string: must end with ".md"`)
					}
				}
			default:
				add(k, "Invalid input")
			}
		}
	}
	return out
}

// inlineServersValid reports whether the servers of an inline
// "mcpServers" object have members of the schema's types (the command, the
// address, the arguments and the string maps).
func inlineServersValid(raw json.RawMessage) bool {
	var servers map[string]json.RawMessage
	if json.Unmarshal(raw, &servers) != nil {
		return false
	}
	for _, s := range servers {
		var m map[string]json.RawMessage
		if zodType(s) != "object" || json.Unmarshal(s, &m) != nil {
			return false
		}
		for _, k := range []string{"command", "url", "type"} {
			if v, ok := m[k]; ok && zodType(v) != "string" {
				return false
			}
		}
		if v, ok := m["args"]; ok {
			var list []string
			if json.Unmarshal(v, &list) != nil {
				return false
			}
		}
		for _, k := range []string{"env", "headers"} {
			if v, ok := m[k]; ok {
				var rec map[string]string
				if json.Unmarshal(v, &rec) != nil {
					return false
				}
			}
		}
	}
	return true
}

// ManifestLoadProblems reads a plugin.json as Claude Code 2.1.358 does
// when it installs the plugin (live): syntax is the JSON error of a file
// that is not JSON, issues the schema's errors ("<member>: <message>").
// A malformed "author" is not one: the plugin loads without it.
func ManifestLoadProblems(file string) (syntax string, issues []string) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return "", nil
	}
	keys := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &keys); err != nil {
		var top any
		if json.Unmarshal(raw, &top) != nil {
			return jsonSyntaxMessage(raw, err), nil
		}
		return "", []string{"manifest must be an object"}
	}
	for _, f := range schemaIssues(keys) {
		if f.Path == "author" || strings.HasPrefix(f.Path, "author.") {
			continue
		}
		issues = append(issues, f.Path+": "+f.Message)
	}
	return "", issues
}

// didYouMean are the fields Claude Code suggests for a misspelt one.
var didYouMean = []string{
	"name", "version", "description", "author", "homepage", "repository", "license", "keywords",
	"dependencies", "hooks", "commands", "agents", "skills", "outputStyles", "mcpServers",
	"lspServers", "monitors", "themes", "workflows", "channels", "settings", "userConfig",
	"displayName", "$schema", "experimental", "network", "engines", "types",
}

// seenIn names the kind of manifest an unknown field is commonly seen
// in (Claude Code 2.1.353, measured).
var seenIn = map[string]string{
	"main": "an npm package.json", "scripts": "an npm package.json", "contributors": "an npm package.json",
	"files": "an npm package.json", "bin": "an npm package.json", "type": "an npm package.json", "private": "an npm package.json",
	"contributes": "a VS Code/Cursor extension manifest", "activationEvents": "a VS Code/Cursor extension manifest",
	"publisher": "a VS Code/Cursor extension manifest", "categories": "a VS Code/Cursor extension manifest",
	"preview": "a VS Code/Cursor extension manifest",
	"prompts": "an MCP server manifest", "tools": "an MCP server manifest", "server": "an MCP server manifest",
	"resources":   "an MCP server manifest",
	"dxt_version": "an MCPB/DXT manifest", "compatibility": "an MCPB/DXT manifest",
	"privacy_policies": "manifests across many tools",
}

// crossToolSpelling maps another tool's spelling of a field to Claude
// Code's.
var crossToolSpelling = map[string]string{"user_config": "userConfig"}

// quietKeys are fields Claude Code knows and says nothing about here.
var quietKeys = map[string]bool{
	"bugs": true, "support": true, "screenshots": true, "docs": true, "documentationUrl": true,
	"supportUrl": true, "termsOfServiceUrl": true, "privacyPolicy": true, "optionalDependencies": true,
	"defaultEnabled": true,
}

// levenshtein is the edit distance of a and b.
func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur := make([]int, len(rb)+1)
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(rb)]
}

// suggestField is the known field an unknown one is likely a misspelling
// of: compared without case, at most 2 edits away and at most half the
// field's length (Claude Code 2.1.353: "nme" → name, "nm" and "nma" →
// none, "hosts" → hooks).
func suggestField(k string) string {
	low := strings.ToLower(k)
	limit := min(2, len([]rune(k))/2)
	best, bestD := "", limit+1
	for _, c := range didYouMean {
		if d := levenshtein(low, strings.ToLower(c)); d < bestD {
			best, bestD = c, d
		}
	}
	return best
}

// unknownFieldWarning is Claude Code's warning for a top-level field it
// does not read, or "" when it says nothing.
func unknownFieldWarning(k string) string {
	if to, ok := crossToolSpelling[k]; ok {
		return fmt.Sprintf("Field '%s' is the cross-tool spelling of Claude Code's '%s'. Rename it to '%s' for Claude Code to read it (the option shapes differ slightly — re-run validate after renaming to check). As-is, Claude Code ignores it at load time.", k, to, to)
	}
	if k == "capabilities" {
		return "'capabilities' is no longer read: what a hooks module hooks and calls on $ is read from its source and listed under its hooks.json below. Delete the field."
	}
	if where, ok := seenIn[k]; ok {
		return fmt.Sprintf("Unknown field '%s' (commonly seen in %s). Claude Code ignores unrecognized fields at load time, so it's safe to keep.", k, where)
	}
	if s := suggestField(k); s != "" {
		return fmt.Sprintf("Unknown field '%s' — did you mean '%s'? Claude Code ignores unrecognized fields at load time, so this field has no effect.", k, s)
	}
	return fmt.Sprintf("Unknown field '%s'. Claude Code ignores it at load time.", k)
}

// shapeWarnings are Claude Code's warnings for fields of a known name
// whose value it ignores.
func shapeWarnings(keys map[string]json.RawMessage, order []string) []Finding {
	var out []Finding
	for _, k := range order {
		raw := keys[k]
		typ := zodType(raw)
		switch k {
		case "experimental":
			if typ != "object" {
				out = append(out, Finding{Path: k, Message: "'experimental' must be an object containing component declarations; got " + typ + ". It will be ignored at load time."})
			}
		case "engines":
			if typ != "object" {
				out = append(out, Finding{Path: k, Message: `'engines' must be an object such as { "claude-code": ">=2.1.0" }; got ` + typ + ". It will be ignored at load time."})
			}
		case "network":
			var n struct {
				Hosts []string `json:"hosts"`
			}
			if typ != "object" || json.Unmarshal(raw, &n) != nil {
				out = append(out, Finding{Path: k, Message: `'network' must be an object with a list of hosts, such as { "hosts": ["api.example.com"] }. It will be ignored at load time.`})
			}
		case "optionalDependencies":
			var list []string
			if json.Unmarshal(raw, &list) != nil {
				out = append(out, Finding{Path: k, Message: "'optionalDependencies' must be a list of plugin names; got " + typ + ". It will be ignored at load time."})
			}
		}
	}
	return out
}

// pathField is a manifest member whose paths must exist.
type pathField struct {
	field string
	// indexed: a single string is labelled "<field>[0]" (hooks).
	indexed bool
	// ext: a listed file that does not end in it never loads.
	ext string
}

// pathFields are checked in Claude Code's order.
var pathFields = []pathField{
	{field: "commands", ext: ".md"}, {field: "hooks", indexed: true}, {field: "agents", indexed: true}, {field: "skills"},
	{field: "outputStyles", ext: ".md"}, {field: "themes"}, {field: "monitors"}, {field: "lspServers"},
	{field: "workflows", ext: ".js"}, {field: "types"}, {field: "mcpServers"},
}

// checkPaths reads the path members of the manifest. It returns Claude
// Code's errors for paths that are missing, its warnings for listed
// files that never load (commands, outputStyles, workflows, in that
// order), and the loader's own wording of the missing paths
// (Plugin.Problems), which the errors replace.
func checkPaths(dir string, keys map[string]json.RawMessage) (errs, warnings []Finding, replaced map[string]bool) {
	replaced = map[string]bool{}
	var exp map[string]json.RawMessage
	_ = json.Unmarshal(keys["experimental"], &exp)
	for _, f := range pathFields {
		raw, ok := keys[f.field]
		label := f.field
		if f.field == "themes" || f.field == "monitors" {
			if e, inExp := exp[f.field]; inExp {
				raw, ok, label = e, true, "experimental."+f.field
			}
		}
		if !ok {
			continue
		}
		var one string
		var many []any
		single := json.Unmarshal(raw, &one) == nil
		if single {
			many = []any{one}
		} else if json.Unmarshal(raw, &many) != nil {
			continue
		}
		for i, v := range many {
			rel, isString := v.(string)
			if !isString {
				continue
			}
			at := fmt.Sprintf("%s[%d]", label, i)
			if single && !f.indexed {
				at = label
			}
			abs, err := confine(dir, rel)
			if err != nil {
				continue // the loader names it
			}
			st, err := os.Stat(abs)
			if err != nil {
				msg := "Path not found: " + rel + ". The runtime loader will report this as a load failure."
				if f.field == "mcpServers" {
					msg = "Path not found: " + rel + ". The plugin loader skips a missing MCP servers file without reporting it, so none of its servers will load."
				}
				errs = append(errs, Finding{Path: at, Message: msg})
				replaced[fmt.Sprintf("%s: %s does not exist", f.field, rel)] = true
				replaced[fmt.Sprintf("%s: open %s: no such file or directory", f.field, abs)] = true
				continue
			}
			if f.ext != "" && !st.IsDir() && !strings.HasSuffix(rel, f.ext) {
				warnings = append(warnings, Finding{Path: at, Message: fmt.Sprintf("Entry is ignored; a file listed in %s must end in lowercase %s: %s", f.field, f.ext, rel)})
			}
		}
	}
	// The warnings come in the order commands, outputStyles, workflows,
	// which is pathFields' order already.
	return errs, warnings, replaced
}

// jsonSyntaxMessage words a JSON syntax error as Claude Code's
// JavaScript engine does ("JSON Parse error: …").
func jsonSyntaxMessage(b []byte, err error) string {
	trimmed := bytes.TrimSpace(b)
	var se *json.SyntaxError
	switch {
	case len(trimmed) == 0:
		return "JSON Parse error: Unexpected EOF"
	case errors.As(err, &se):
	default:
		if strings.Contains(err.Error(), "unexpected end of JSON input") {
			return "JSON Parse error: " + eofMessage(trimmed)
		}
		return "JSON Parse error: Unable to parse JSON string"
	}
	msg := se.Error()
	if msg == "unexpected end of JSON input" {
		return "JSON Parse error: " + eofMessage(trimmed)
	}
	off := int(se.Offset) - 1
	if off < 0 {
		off = 0
	}
	word := func() string {
		end := off
		for end < len(b) && (unicode.IsLetter(rune(b[end])) || unicode.IsDigit(rune(b[end])) || b[end] == '_') {
			end++
		}
		start := off
		for start > 0 && (unicode.IsLetter(rune(b[start-1])) || unicode.IsDigit(rune(b[start-1])) || b[start-1] == '_') {
			start--
		}
		return string(b[start:end])
	}
	char := ""
	if off < len(b) {
		char = string(b[off])
	}
	switch {
	case strings.HasSuffix(msg, "looking for beginning of object key string"):
		// After a comma a name must follow; after the opening brace the
		// object may also end (Claude Code 2.1.358, live, both).
		if prev := bytes.TrimRight(b[:off], " \t\r\n"); char == "}" || len(prev) > 0 && prev[len(prev)-1] == ',' {
			return "JSON Parse error: Property name must be a string literal"
		}
		return "JSON Parse error: Expected '}'"
	case strings.HasSuffix(msg, "after object key"):
		return "JSON Parse error: Expected ':' before value in object property definition"
	case strings.HasSuffix(msg, "after object key:value pair"):
		return "JSON Parse error: Expected '}'"
	case strings.HasSuffix(msg, "after array element"):
		return "JSON Parse error: Expected ']'"
	case strings.HasSuffix(msg, "after top-level value"):
		return "JSON Parse error: Unable to parse JSON string"
	case strings.HasSuffix(msg, "looking for beginning of value"), strings.Contains(msg, "in literal"):
		if w := word(); w != "" && unicode.IsLetter(rune(w[0])) {
			return fmt.Sprintf("JSON Parse error: Unexpected identifier %q", w)
		}
		return "JSON Parse error: Unexpected token '" + char + "'"
	case strings.Contains(msg, "in string"):
		return "JSON Parse error: Unterminated string"
	}
	return "JSON Parse error: Unable to parse JSON string"
}

// eofMessage is the message for a document that ends too early: in a
// string, in an object, or elsewhere.
func eofMessage(b []byte) string {
	inString, escaped := false, false
	var stack []byte
	for _, c := range b {
		switch {
		case inString && escaped:
			escaped = false
		case inString && c == '\\':
			escaped = true
		case inString && c == '"':
			inString = false
		case inString:
		case c == '"':
			inString = true
		case c == '{' || c == '[':
			stack = append(stack, c)
		case (c == '}' || c == ']') && len(stack) > 0:
			stack = stack[:len(stack)-1]
		}
	}
	last := byte(0)
	if len(b) > 0 {
		last = b[len(b)-1]
	}
	switch {
	case inString:
		return "Unterminated string"
	case last == ':' || last == ',' || last == '{' || last == '[':
		return "Unexpected EOF"
	case len(stack) > 0 && stack[len(stack)-1] == '{':
		return "Expected '}'"
	}
	return "Unexpected EOF"
}

// JSONFileProblem is the JSON error of a file that is there and is not
// JSON, as Claude Code words it ("JSON Parse error: …"); "" otherwise.
func JSONFileProblem(file string) string {
	raw, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return jsonSyntaxMessage(raw, err)
	}
	return ""
}

// ManifestVersion is the version a plugin.json gives ("" when it gives
// none or cannot be read).
func ManifestVersion(file string) string {
	raw, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	var m struct {
		Version string `json:"version"`
	}
	_ = json.Unmarshal(raw, &m)
	return m.Version
}

// ListIssue is an error or a note of `plugin list` about a plugin that
// loads in part: Type as `--json` names it, Path where it has one.
type ListIssue struct {
	Type, Message, Path string
}

// LoadIssues are what `plugin list` says of an installed plugin's
// folder (Claude Code 2.1.358, live, capture extensions-cli, pl5): a
// hooks file that is not JSON is an error and the plugin is "partly
// loaded"; a malformed "author" is a note.
func LoadIssues(dir string) (errs, notes []ListIssue) {
	hf := filepath.Join(dir, "hooks", "hooks.json")
	if msg := JSONFileProblem(hf); msg != "" {
		errs = append(errs, ListIssue{Type: "hook-load-failed", Path: hf,
			Message: "Hook load failed: " + strings.ReplaceAll(msg, "'", "\u2019")})
	}
	for _, rel := range []string{filepath.Join(".claude-plugin", "plugin.json"), "plugin.json"} {
		raw, err := os.ReadFile(filepath.Join(dir, rel))
		if err != nil {
			continue
		}
		keys := map[string]json.RawMessage{}
		if json.Unmarshal(raw, &keys) != nil {
			break
		}
		for _, f := range schemaIssues(keys) {
			if f.Path == "author" || strings.HasPrefix(f.Path, "author.") {
				notes = append(notes, ListIssue{Type: "manifest-field-ignored",
					Message: `"author" in plugin.json is malformed and ignored. Earlier versions of sxh refused this plugin`})
				break
			}
		}
		break
	}
	return errs, notes
}
