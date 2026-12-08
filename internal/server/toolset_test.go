package server

import (
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tools/ccdefs"
)

// TOOL-88: the model-facing tool set is Claude Code 2.1.337's default
// interactive set, with its names, schemas and descriptions. The tools
// Claude Code offers that sxh has not are listed here with the reason
// (docs/cc-parity/tool-audit.md §3); Glob and Grep are opt-in as in
// Claude Code.
func TestToolsListIsClaudeCodes(t *testing.T) {
	d := newTestDaemon(t)
	var res struct {
		Tools []struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			InputSchema json.RawMessage `json:"input_schema"`
		} `json:"tools"`
	}
	if err := rpc(t, d, "tools.list", map[string]any{}, &res); err != nil {
		t.Fatal(err)
	}
	notInSxh := map[string]string{
		"Glob":           "opt-in (tools.opt_in), as Claude Code's searchToolsOptIn",
		"Grep":           "opt-in (tools.opt_in), as Claude Code's searchToolsOptIn",
		"ToolSearch":     "offered when tools are deferred (a session request), not in tools.list",
		"ReportFindings": "owner decision: not implemented",
		"Workflow":       "owner decision: not implemented",
		// Claude Code's todo tools, offered by its gates (cwe/SQ: tools.opt_in,
		// an older Claude model, a background session,
		// CLAUDE_CODE_ENABLE_TODO_TOOLS) to a session, never in the default
		// set (internal/application/tasklist.go).
		"TaskCreate": "gated per session", "TaskGet": "gated per session",
		"TaskList": "gated per session", "TaskUpdate": "gated per session",
		"TodoWrite": "gated per session (CLAUDE_CODE_ENABLE_TASKS=false)",
	}
	// Claude Code tools gated off in the captured default set (setting
	// modelProposedGoals): sxh lists them
	// (internal/tools/builtin/goal_tools.go).
	gated := map[string]bool{"SetGoal": true, "GetGoal": true, "PauseGoal": true}
	var got []string
	type schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	for _, tl := range res.Tools {
		if gated[tl.Name] {
			continue
		}
		got = append(got, tl.Name)
		if !slices.Contains(ccdefs.Names(), tl.Name) {
			t.Errorf("%s is not a Claude Code tool", tl.Name)
			continue
		}
		var cc, sx schema
		_ = json.Unmarshal(ccdefs.Schema(tl.Name), &cc)
		if err := json.Unmarshal(tl.InputSchema, &sx); err != nil {
			t.Errorf("%s schema: %v", tl.Name, err)
		}
		for p := range sx.Properties {
			if _, ok := cc.Properties[p]; !ok {
				t.Errorf("%s: parameter %s is not Claude Code's", tl.Name, p)
			}
		}
		sort.Strings(cc.Required)
		sort.Strings(sx.Required)
		if !slices.Equal(cc.Required, sx.Required) {
			t.Errorf("%s: required %v, Claude Code %v", tl.Name, sx.Required, cc.Required)
		}
		first := func(s string) string { l, _, _ := strings.Cut(s, "\n"); return l[:min(len(l), 24)] }
		if first(tl.Description) != first(ccdefs.Description(tl.Name)) {
			t.Errorf("%s: description starts %q, Claude Code %q", tl.Name, first(tl.Description), first(ccdefs.Description(tl.Name)))
		}
	}
	var want []string
	for _, n := range ccdefs.Names() {
		if _, skip := notInSxh[n]; !skip {
			want = append(want, n)
		}
	}
	sort.Strings(got)
	if !slices.Equal(got, want) {
		t.Fatalf("tools.list = %v\nwant %v", got, want)
	}
}
