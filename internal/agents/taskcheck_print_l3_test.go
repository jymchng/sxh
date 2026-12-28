package agents_test

import (
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// A -p session does not list McpTaskCheck (W-08), unless
// SXH_MCP_TASK_CHECK_PRINT is set (Claude Code 2.1.358 with the server
// flag tengu_glowing_lark; captures/cc-2.1.358/flags/print.diff). The
// terminal session lists it either way.
func TestMcpTaskCheckPrintSwitch(t *testing.T) {
	for _, c := range []struct {
		env  string
		want bool
	}{{"", false}, {"1", true}} {
		t.Setenv(application.EnvMcpTaskCheckPrint, c.env)
		h := start(t)
		h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
			{Name: "print", Match: "^print$", Steps: []fake.ScriptStep{text("ok")}},
			{Name: "term", Match: "^term$", Steps: []fake.ScriptStep{text("ok")}},
		}})
		sid := h.headlessSession("p", "controller")
		h.waitTurn(sid, h.submit(sid, "print"), "COMPLETED")
		if got := hasTool(h.req("print", 0), "McpTaskCheck"); got != c.want {
			t.Errorf("switch %q: -p lists McpTaskCheck %v, want %v (tools %v)", c.env, got, c.want, toolNames(h.req("print", 0)))
		}
		tid := h.session("t", "controller")
		h.waitTurn(tid, h.submit(tid, "term"), "COMPLETED")
		if !hasTool(h.req("term", 0), "McpTaskCheck") {
			t.Errorf("switch %q: the terminal session does not list McpTaskCheck (tools %v)", c.env, toolNames(h.req("term", 0)))
		}
	}
}
