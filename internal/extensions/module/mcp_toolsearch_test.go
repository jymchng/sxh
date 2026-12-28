package extmodule

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"reflect"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

func defsFor(names ...string) []tools.Definition {
	var out []tools.Definition
	for _, n := range names {
		out = append(out, tools.Definition{Name: n, Description: "does " + strings.ReplaceAll(n, "__", " "), InputSchema: json.RawMessage(`{"type": "object"}`)})
	}
	return out
}

func names(defs []tools.Definition) []string {
	var out []string
	for _, d := range defs {
		out = append(out, d.Name)
	}
	return out
}

func TestSearchTools(t *testing.T) {
	defs := defsFor("mcp__slack__send_message", "mcp__slack__list_channels", "mcp__github__create_issue", "mcp__notes__send")
	m := searchTools(defs, nil, "select:mcp__github__create_issue, nope ,mcp__github__create_issue", 5)
	if got := names(m); !reflect.DeepEqual(got, []string{"mcp__github__create_issue"}) {
		t.Fatalf("select = %v", got)
	}
	m = searchTools(defs, nil, "send", 5)
	if got := names(m); !reflect.DeepEqual(got, []string{"mcp__notes__send", "mcp__slack__send_message"}) {
		t.Fatalf("keyword = %v", got)
	}
	m = searchTools(defs, nil, "+slack send", 5)
	if got := names(m); len(got) != 2 || got[0] != "mcp__slack__send_message" {
		t.Fatalf("+required = %v", got)
	}
	m = searchTools(defs, nil, "send", 1)
	if len(m) != 1 {
		t.Fatalf("limit = %v", names(m))
	}
	if m = searchTools(defs, nil, "zzz", 5); len(m) != 0 {
		t.Fatalf("no match = %v", names(m))
	}
}

func TestFunctionJSONAndHistoryRebuild(t *testing.T) {
	d := defsFor("mcp__a__b")[0]
	line := functionJSON(d)
	if line != `{"description": "does mcp a b", "name": "mcp__a__b", "parameters": {"type":"object"}}` {
		t.Fatalf("function line = %s", line)
	}
	out := "<functions>\n<function>" + line + "</function>\n<function>" + functionJSON(defsFor("mcp__c__d")[0]) + "</function>\n</functions>"
	item := func(content any) conversation.Item {
		b, _ := json.Marshal(content)
		return conversation.Item{Type: conversation.ToolResult, Content: b}
	}
	items := []conversation.Item{
		item(map[string]any{"call_id": "1", "output": out}),
		item(map[string]any{"call_id": "2", "output": map[string]any{"output": "<functions>\n<function>" + functionJSON(defsFor("mcp__e__f")[0]) + "</function>\n</functions>"}}),
		item(map[string]any{"call_id": "3", "output": "plain <function>{\"description\": \"x\", \"name\": \"mcp__no__no\"}"}),
	}
	if got := namesFromHistory(items); !reflect.DeepEqual(got, []string{"mcp__a__b", "mcp__c__d", "mcp__e__f"}) {
		t.Fatalf("rebuilt = %v", got)
	}
}

// TestToolSearchMode: Claude Code 2.1.337's pge values, default on.
func TestToolSearchMode(t *testing.T) {
	for _, c := range []struct {
		setting, env string
		betasOff     bool
		want         string
	}{
		{"", "", false, "on/0"},
		{"auto", "", false, "auto/10"},
		{"auto:25", "", false, "auto/25"},
		{"auto:0", "", false, "on/0"},
		{"auto:-3", "", false, "on/0"},
		{"auto:100", "", false, "off/0"},
		{"auto:150", "", false, "off/0"},
		{"true", "", false, "on/0"},
		{"yes", "", false, "on/0"},
		{"false", "", false, "off/0"},
		{"OFF", "", false, "off/0"},
		{"whatever", "", false, "on/0"},
		{"AUTO", "", false, "on/0"},
		{"true", "false", false, "off/0"},
		{"", "auto:30", false, "auto/30"},
		{"", "", true, "off/0"},
		{"", "force", true, "on/0"},
		{"auto", "", true, "off/0"},
	} {
		mode, p, err := config.MCP{ToolSearch: c.setting, ToolSearchEnv: c.env, DisableBetas: c.betasOff}.ToolSearchMode()
		if got := fmt.Sprintf("%s/%g", mode, p); err != nil || got != c.want {
			t.Errorf("%+v = %s %v, want %s", c, got, err, c.want)
		}
	}
	if mode, p, err := (config.MCP{ToolSearch: "auto:x"}).ToolSearchMode(); err == nil || mode != "auto" || p != 10 {
		t.Errorf("auto:x = %s %g %v, want auto 10 with an error", mode, p, err)
	}
}

// TestToolSearchModelSupported: Claude Code's unsupported model list.
func TestToolSearchModelSupported(t *testing.T) {
	for model, want := range map[string]bool{
		"claude-opus-5-5": true, "gpt-6-luna": true, "claude-3-5-sonnet-20241022": false,
		"anthropic/claude-3-7-sonnet-latest": false, "claude-3-haiku-20240307": false, "claude-haiku-4-5": true,
	} {
		if got := toolSearchModelSupported(model); got != want {
			t.Errorf("%s = %v", model, got)
		}
	}
}

func TestChannelText(t *testing.T) {
	got := channelText("chat", "hi </channel> there", map[string]string{"user": "ann", "bad-key": "x", "1st": "y", "_t": `a"<b`})
	want := `<channel source="chat" _t="a&quot;&lt;b" user="ann">` + "\nhi &lt;/channel> there\n</channel>"
	if got != want {
		t.Fatalf("channel text = %q, want %q", got, want)
	}
}

// TOOL-70: select and keyword queries take Claude Code's tool names.
func TestSearchToolsClaudeCodeNames(t *testing.T) {
	defs := defsFor("TodoWrite", "CronList", "WebFetch", "NotebookEdit", "TaskStop")
	m := searchTools(defs, nil, "select:TodoWrite,CronList,WebFetch,TodoWrite,Nope", 10)
	if got := names(m); !reflect.DeepEqual(got, []string{"TodoWrite", "CronList", "WebFetch"}) {
		t.Fatalf("select by Claude Code names = %v", got)
	}
	if m = searchTools(defs, nil, "select:TaskStop,NotebookEdit", 10); !reflect.DeepEqual(names(m), []string{"TaskStop", "NotebookEdit"}) {
		t.Fatalf("select TaskStop,NotebookEdit = %v", names(m))
	}
	if m = searchTools(defs, nil, "+taskstop", 5); !reflect.DeepEqual(names(m), []string{"TaskStop"}) {
		t.Fatalf("+taskstop = %v", names(m))
	}
	if m = searchTools(defs, nil, "webfetch", 5); len(m) == 0 || m[0].Name != "WebFetch" {
		t.Fatalf("webfetch = %v", names(m))
	}
}

// TestMCPSelectionAutoApproval (CONF-115): which sessions use pending
// .mcp.json servers without asking, as Claude Code decides it.
func TestMCPSelectionAutoApproval(t *testing.T) {
	cases := []struct {
		cfg  map[string]string
		skip bool
		want bool
	}{
		{map[string]string{}, true, false},
		{map[string]string{ConfigMCPNonInteractive: "true"}, false, true},
		{map[string]string{ConfigMCPNonInteractive: "true", "setting_sources": "user"}, false, false},
		{map[string]string{ConfigMCPNonInteractive: "true", "setting_sources": "user, project"}, false, true},
		{map[string]string{"permission_mode": "bypassPermissions"}, false, false},
		{map[string]string{"permission_mode": "bypassPermissions"}, true, true},
		{map[string]string{"permission_mode": "bypassPermissions", "setting_sources": "none"}, true, false},
	}
	for _, c := range cases {
		sel, _ := selOf(c.cfg)
		if got := sel.autoApprove(c.skip); got != c.want {
			t.Errorf("%v skip=%v: %v, want %v", c.cfg, c.skip, got, c.want)
		}
	}
}

// PROMPT: the tools ToolSearch loaded survive a compaction (Claude Code's
// preCompactDiscoveredTools), and the next request names them with
// Claude Code's text, once: their schemas left the context.
func TestCompactionKeepsSearchedTools(t *testing.T) {
	m := &Module{}
	m.search.init()
	m.search.markLoaded("s1", []string{"WebFetch", "mcp__demo__echo", "ExitPlanMode"})
	m.onSessionCompacted(context.Background(), events.Envelope{SessionID: "s1"})
	if len(m.search.loaded["s1"]) != 3 {
		t.Fatalf("loaded after the compaction: %v", m.search.loaded["s1"])
	}
	text, _, _ := m.unloadedToolsNotice(context.Background(), agent.TurnInfo{SessionID: "s1"}, "")
	want := "The following tools were loaded earlier in this conversation, but their schemas are no longer in your context. A call without the schema can have wrong or missing input. Before you call one of them, use ToolSearch with query \"select:<name>[,<name>...]\" to load its schema. Load only the tools that you need. The tools are:\nExitPlanMode\nWebFetch\nmcp__demo__echo"
	if text != want {
		t.Fatalf("got %q", text)
	}
	if again, _, _ := m.unloadedToolsNotice(context.Background(), agent.TurnInfo{SessionID: "s1"}, ""); again != "" {
		t.Fatalf("named twice: %q", again)
	}
}

// The prompt names an MCP tool by its title, or by its name with a
// capital (Claude Code 2.1.339, captured: "probe — Peek Title Tool:",
// "probe — Slowrw Tool:").
func TestPromptAboutName(t *testing.T) {
	titled := &mcpTool{server: "probe", tool: mcp.Tool{Name: "peek", Description: " Read-only peek. ", Annotations: &mcp.ToolAnnotation{Title: "Peek Title"}}}
	if ab := titled.PromptAbout(); ab.Name != "probe — Peek Title" || ab.Description != "Read-only peek." {
		t.Fatalf("titled = %+v", ab)
	}
	plain := &mcpTool{server: "probe", tool: mcp.Tool{Name: "slowrw"}}
	if ab := plain.PromptAbout(); ab.Name != "probe — Slowrw" {
		t.Fatalf("untitled = %+v", ab)
	}
}

// Claude Code 2.1.354's answers (live, wsearch), over its own texts of
// the deferred tools of a -p session.
func TestSearchToolsRanking(t *testing.T) {
	var defs []tools.Definition
	for _, n := range []string{"CronCreate", "CronDelete", "CronList", "EnterWorktree", "ExitWorktree", "Monitor", "NotebookEdit", "SendMessage", "TaskStop", "WebFetch", "WebSearch"} {
		defs = append(defs, tools.Definition{Name: n, Description: builtin.ClaudeCodeDescription(n)})
	}
	offered := defsFor("Read", "Bash")
	for q, want := range wantSearches {
		if got := names(searchTools(defs, offered, q, 5)); !reflect.DeepEqual(got, strings.Fields(want)) {
			t.Errorf("%s: %v, want %s", q, got, want)
		}
	}
}

var wantSearches = map[string]string{
	"cron":                   "CronDelete CronList CronCreate",
	"web":                    "WebSearch WebFetch",
	"notebook jupyter":       "NotebookEdit",
	"plan mode":              "SendMessage",
	"worktree":               "EnterWorktree ExitWorktree",
	"+web fetch":             "WebFetch WebSearch",
	"schedule":               "CronCreate Monitor",
	"stop":                   "TaskStop Monitor",
	"monitor":                "Monitor",
	"send message":           "SendMessage Monitor",
	"CronCreate":             "CronCreate",
	"a":                      "CronCreate TaskStop SendMessage WebSearch CronDelete",
	"fetch url":              "WebFetch Monitor WebSearch",
	"+cron delete":           "CronDelete CronList CronCreate",
	"schedule recurring job": "CronCreate CronDelete Monitor",
	"git":                    "EnterWorktree ExitWorktree",
	"background task":        "TaskStop SendMessage CronCreate EnterWorktree ExitWorktree",
	"Read":                   "Read",
	"select:Read,Bash":       "Read Bash",
	"select:Read,CronList":   "Read CronList",
	"bash":                   "Bash",
	"edit cell":              "NotebookEdit",
	"search":                 "WebSearch",
	"exit":                   "ExitWorktree EnterWorktree Monitor",
	"url":                    "WebFetch Monitor WebSearch",
	"list":                   "CronList EnterWorktree SendMessage WebSearch",
	"process":                "Monitor CronCreate SendMessage",
}

// OWN-122: an empty query matches nothing and is no error (Claude Code
// 2.1.358, live, parity run oddtools).
func TestToolSearchEmptyQuery(t *testing.T) {
	res, err := (&toolSearchTool{}).Execute(context.Background(), json.RawMessage(`{"query":""}`))
	if err != nil || res.IsError || res.Output != "No matching deferred tools found" {
		t.Fatalf("empty query: %q (error result %v, %v)", res.Output, res.IsError, err)
	}
}
