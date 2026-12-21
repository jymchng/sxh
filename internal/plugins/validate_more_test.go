package plugins

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/sxh-io/sxh/internal/workflow"
)

// Claude Code 2.1.353's JSON syntax messages (its JavaScript engine's),
// measured on the binary (captures/cc-2.1.353/plugin-validate-more).
func TestJSONSyntaxMessageAsClaudeCode(t *testing.T) {
	for in, want := range map[string]string{
		`{"a":1`:        "Expected '}'",
		`{"a":1,}`:      "Property name must be a string literal",
		`{a:1}`:         "Expected '}'",
		`{"a" 1}`:       "Expected ':' before value in object property definition",
		`{"a":tru}`:     `Unexpected identifier "tru"`,
		`{"a":1}}`:      "Unable to parse JSON string",
		`{"a":1 "b":2}`: "Expected '}'",
		``:              "Unexpected EOF",
		`{"name": `:     "Unexpected EOF",
		`{"a":"x`:       "Unterminated string",
		`{"a":[1,}`:     "Unexpected token '}'",
		`x`:             `Unexpected identifier "x"`,
	} {
		var v any
		err := json.Unmarshal([]byte(in), &v)
		if got := jsonSyntaxMessage([]byte(in), err); got != "JSON Parse error: "+want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// "did you mean": without case, at most two edits and half the name's
// length away from a field Claude Code reads (measured on 2.1.353).
func TestSuggestFieldAsClaudeCode(t *testing.T) {
	for in, want := range map[string]string{
		"hosts": "hooks", "nme": "name", "nmae": "name", "nm": "", "nma": "", "mcp_servers": "mcpServers",
		"MCPSERVERS": "mcpServers", "output-styles": "outputStyles", "userconfig": "userConfig", "skilxyz": "",
		"icons": "", "lic": "", "authors": "author", "h-o-o-k-s": "", "$schemas": "$schema",
	} {
		if got := suggestField(in); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

// A plugin's workflows: listed folders give their .js scripts, a listed
// file loads only with a lowercase .js ending, the name is the meta
// block's, the first to give a name keeps it, a script without meta is
// left out. A .md file listed in commands is one command.
func TestLoadPluginWorkflowsAndSingleFileCommands(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "wk")
	writeFile353(t, filepath.Join(dir, ".claude-plugin", "plugin.json"),
		`{"name":"wk","workflows":["./w","./x/one.js","./x/up.JS"],"commands":["./c/solo.md","./c/no.txt"]}`)
	writeFile353(t, filepath.Join(dir, "w", "b.js"), "export const meta = { name: 'beta', description: 'B' }\nreturn 1\n")
	writeFile353(t, filepath.Join(dir, "w", "a.js"), "export const meta = { name: 'alpha', description: 'A' }\nreturn 1\n")
	writeFile353(t, filepath.Join(dir, "w", "dup.js"), "export const meta = { name: 'beta', description: 'second' }\nreturn 1\n")
	writeFile353(t, filepath.Join(dir, "w", "plain.js"), "return 1\n")
	writeFile353(t, filepath.Join(dir, "w", "m.mjs"), "export const meta = { name: 'mjs', description: 'M' }\nreturn 1\n")
	writeFile353(t, filepath.Join(dir, "x", "one.js"), "export const meta = { name: 'one', description: 'O' }\nreturn 1\n")
	writeFile353(t, filepath.Join(dir, "x", "up.JS"), "export const meta = { name: 'up', description: 'U' }\nreturn 1\n")
	writeFile353(t, filepath.Join(dir, "c", "solo.md"), "---\ndescription: Solo\n---\nSOLO\n")
	writeFile353(t, filepath.Join(dir, "c", "no.txt"), "x\n")
	writeFile353(t, filepath.Join(dir, "commands", "default.md"), "x\n")
	p, err := Load(dir, ScopeUser)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, w := range p.Workflows {
		names = append(names, w.Name+"="+w.Description)
	}
	if want := []string{"wk:alpha=A", "wk:beta=B", "wk:one=O"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("workflows %v, want %v", names, want)
	}
	var cmds []string
	for _, c := range p.Commands {
		cmds = append(cmds, c.Name)
	}
	if want := []string{"wk:solo"}; !reflect.DeepEqual(cmds, want) {
		t.Fatalf("commands %v, want %v", cmds, want)
	}
}

// MergeWorkflows: built-in, then plugin, then saved; a saved workflow
// with a plugin workflow's full name stands in its place.
func TestMergeWorkflowsOrder(t *testing.T) {
	named := []workflow.Named{
		{Source: "built-in", Name: "deep-research"},
		{Source: "userSettings", Name: "aa-user"},
		{Source: "projectSettings", Name: "probe:alpha"},
	}
	got := MergeWorkflows(named, []workflow.Named{{Source: SourcePluginWorkflow, Name: "probe:alpha"}, {Source: SourcePluginWorkflow, Name: "ab:single"}})
	var order []string
	for _, n := range got {
		order = append(order, n.Name+"/"+n.Source)
	}
	want := []string{"deep-research/built-in", "ab:single/plugin", "aa-user/userSettings", "probe:alpha/projectSettings"}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("order %v, want %v", order, want)
	}
	if got := MergeWorkflows(named, nil); len(got) != 3 {
		t.Fatalf("no plugin workflows: %v", got)
	}
}
