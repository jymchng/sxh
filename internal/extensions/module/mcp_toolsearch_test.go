package extmodule

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/tools"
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
	m, missing := searchTools(defs, "select:mcp__github__create_issue, nope ,mcp__github__create_issue", 5)
	if got := names(m); !reflect.DeepEqual(got, []string{"mcp__github__create_issue"}) || !reflect.DeepEqual(missing, []string{"nope"}) {
		t.Fatalf("select = %v missing %v", got, missing)
	}
	m, _ = searchTools(defs, "send", 5)
	if got := names(m); !reflect.DeepEqual(got, []string{"mcp__notes__send", "mcp__slack__send_message"}) {
		t.Fatalf("keyword = %v", got)
	}
	m, _ = searchTools(defs, "+slack send", 5)
	if got := names(m); len(got) != 2 || got[0] != "mcp__slack__send_message" {
		t.Fatalf("+required = %v", got)
	}
	m, _ = searchTools(defs, "send", 1)
	if len(m) != 1 {
		t.Fatalf("limit = %v", names(m))
	}
	if m, _ = searchTools(defs, "zzz", 5); len(m) != 0 {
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

func TestToolSearchMode(t *testing.T) {
	for v, want := range map[string]string{"": "auto/10", "auto": "auto/10", "auto:25": "auto/25", "auto:0": "on/0", "auto:100": "off/0", "true": "on/0", "false": "off/0"} {
		mode, p, err := config.MCP{ToolSearch: v}.ToolSearchMode()
		if err != nil || mode+"/"+itoa(p) != want {
			t.Errorf("%q = %s/%d %v, want %s", v, mode, p, err, want)
		}
	}
	if _, _, err := (config.MCP{ToolSearch: "auto:x"}).ToolSearchMode(); err == nil {
		t.Error("auto:x accepted")
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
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
	defs := defsFor("todo_write", "cron_list", "web_fetch", "notebook_edit", "process_stop")
	m, missing := searchTools(defs, "select:TodoWrite,CronList,WebFetch,todo_write,Nope", 10)
	if got := names(m); !reflect.DeepEqual(got, []string{"todo_write", "cron_list", "web_fetch"}) || !reflect.DeepEqual(missing, []string{"Nope"}) {
		t.Fatalf("select by Claude Code names = %v missing %v", got, missing)
	}
	if m, _ = searchTools(defs, "select:TaskStop,NotebookEdit", 10); !reflect.DeepEqual(names(m), []string{"process_stop", "notebook_edit"}) {
		t.Fatalf("select TaskStop,NotebookEdit = %v", names(m))
	}
	if m, _ = searchTools(defs, "+taskstop", 5); !reflect.DeepEqual(names(m), []string{"process_stop"}) {
		t.Fatalf("+taskstop = %v", names(m))
	}
	if m, _ = searchTools(defs, "webfetch", 5); len(m) == 0 || m[0].Name != "web_fetch" {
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
