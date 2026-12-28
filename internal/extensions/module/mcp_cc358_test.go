package extmodule

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
)

// TestCallResult358: what the model reads of an MCP call, as Claude
// Code 2.1.358 sends it (live, captures cc-2.1.358/extensions-runtime,
// cases mc1 to mc4).
func TestCallResult358(t *testing.T) {
	res := callResult("srv", "mixed", mcp.CallResult{Content: []mcp.Content{
		{Type: "text", Text: "first"},
		{Type: "resource", Resource: &mcp.ResourceContent{URI: "mem://note", Text: "embedded text"}},
		{Type: "resource_link", Name: "linked", URI: "mem://linked", Description: "A link"},
		{Type: "resource_link", Name: "bare", URI: "mem://bare"},
		{Type: "text", Text: "last"},
	}}, nil)
	want := []string{"first", "[Resource from srv at mem://note] embedded text", "[Resource link: linked] mem://linked (A link)", "[Resource link: bare] mem://bare", "last"}
	if res.Output != strings.Join(want, "\n") || res.IsError || len(res.Parts) != len(want) {
		t.Fatalf("result = %q, %d parts", res.Output, len(res.Parts))
	}
	for i, p := range res.Parts {
		if p.Type != tools.PartText || p.Text != want[i] {
			t.Errorf("part %d = %+v", i, p)
		}
	}
	// A result that failed is its text alone.
	failed := callResult("srv", "fail", mcp.CallResult{IsError: true, Content: []mcp.Content{{Type: "text", Text: "no"}}}, nil)
	if failed.Output != "no" || !failed.IsError || failed.Parts != nil || failed.Data["call_failed"] != nil {
		t.Errorf("failed = %+v", failed)
	}
	// Structured content alone: without the server's spaces.
	if s := callResult("srv", "s", mcp.CallResult{StructuredContent: json.RawMessage(`{"n": 7, "a": [1, 2]}`)}, nil); s.Output != `{"n":7,"a":[1,2]}` || s.Parts != nil {
		t.Errorf("structured = %+v", s)
	}
	// A call past its time limit.
	late := callResult("srv", "slow", mcp.CallResult{}, &mcp.CallTimeoutError{Server: "srv", Tool: "slow", After: 1500 * time.Millisecond})
	if late.Output != `MCP server "srv" tool "slow" timed out after 1s` || !late.IsError || late.Data["call_failed"] != true {
		t.Errorf("late = %+v", late)
	}
	if !errors.Is(&mcp.CallTimeoutError{}, context.DeadlineExceeded) {
		t.Error("a call timeout is a deadline")
	}
}

// TestMCPTextBlocksAndTheLimit: the text blocks stand while the text is
// whole; a text the output limit replaced is sent as it is.
func TestMCPTextBlocksAndTheLimit(t *testing.T) {
	res := tools.Result{Output: "a\nb", Parts: []tools.Part{{Type: tools.PartText, Text: "a"}, {Type: tools.PartText, Text: "b"}}}
	if got := withMCPImages(res, "a\nb", "srv", t.TempDir()); len(got.Parts) != 2 {
		t.Errorf("whole text: %+v", got.Parts)
	}
	res.Output = "Error: result (120,000 characters) exceeds maximum allowed tokens."
	if got := withMCPImages(res, "a\nb", "srv", t.TempDir()); got.Parts != nil {
		t.Errorf("replaced text: %+v", got.Parts)
	}
}

// TestCoerceMCPInput: the strings Claude Code 2.1.358 turns into the
// value the tool's schema names, and the ones it leaves (live, case mc4).
func TestCoerceMCPInput(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{"n":{"type":"number"},"i":{"type":"integer"},"b":{"type":"boolean"},
		"arr":{"type":"array"},"obj":{"type":"object"},"s":{"type":"string"},"neg":{"type":"number"},"exp":{"type":"number"},
		"sp":{"type":"number"},"empty":{"type":"number"},"nul":{"type":["number","null"]},"b2":{"type":"boolean"},"i2":{"type":"integer"},
		"any":{},"nested":{"type":"object","properties":{"k":{"type":"number"}}},"list":{"type":"array","items":{"type":"integer"}},"zero":{"type":"number"}}}`)
	in := json.RawMessage(`{"n":"1.5","i":"7","b":"true","arr":"[1,2]","obj":"{\"k\":1}","s":5,"neg":"-3","exp":"1e3","sp":" 4 ","empty":"","nul":"null","b2":"False","i2":"7.5","any":"9","nested":{"k":"3"},"list":["1","2"],"zero":"007","other":"12"}`)
	want := `{"n":1.5,"i":7,"b":true,"arr":[1,2],"obj":{"k":1},"s":5,"neg":-3,"exp":"1e3","sp":" 4 ","empty":"","nul":"null","b2":"False","i2":"7.5","any":9,"nested":{"k":"3"},"list":["1","2"],"zero":"007","other":"12"}`
	if got := string(coerceMCPInput(schema, in)); got != want {
		t.Errorf("coerced:\n%s\nwant\n%s", got, want)
	}
	same := json.RawMessage(`{"n": 2, "s": "3"}`)
	if got := coerceMCPInput(schema, same); string(got) != string(same) {
		t.Errorf("nothing to change: %s", got)
	}
	if got := coerceMCPInput(nil, in); string(got) != string(in) {
		t.Errorf("no schema: %s", got)
	}
}

// TestSaveMCPResource: a binary content goes to
// tool-results/mcp-resource-<12 letters>.<ext> (live, case mc1).
func TestSaveMCPResource(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tool-results")
	path := saveMCPResource([]byte("\x89PNG"), "image/png", dir)
	if !regexp.MustCompile(`^mcp-resource-[a-z]{12}\.png$`).MatchString(filepath.Base(path)) || filepath.Dir(path) != dir {
		t.Fatalf("path = %q", path)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "\x89PNG" {
		t.Fatalf("saved %q, %v", b, err)
	}
	if p := saveMCPResource([]byte("x"), "application/x-thing", dir); !strings.HasSuffix(p, ".bin") {
		t.Errorf("unknown type: %q", p)
	}
	if p := saveMCPResource([]byte("x"), "image/png", ""); p != "" {
		t.Errorf("no folder: %q", p)
	}
}

// TestNotLoadedHintOnlyForToolErrors: the "input schema was not in your
// prompt" text follows a tool's own failure, not an error of the
// protocol or a connection that ended (live, case mc3).
func TestNotLoadedHintOnlyForToolErrors(t *testing.T) {
	m := &Module{}
	m.search.init()
	def := tools.Definition{Name: "mcp__srv__boom", InputSchema: json.RawMessage(`{"type":"object","properties":{}}`)}
	m.search.unloaded["s1"] = map[string]tools.Definition{def.Name: def}
	call := &agent.ToolCallInfo{TurnInfo: agent.TurnInfo{SessionID: "s1"}, Name: def.Name}

	res := callResult("srv", "boom", mcp.CallResult{}, &mcp.RPCError{Code: -32000, Message: "boom happened"})
	m.notLoadedFailed(context.Background(), call, &res)
	if res.Output != "boom happened" {
		t.Errorf("protocol error: %q", res.Output)
	}
	res = callResult("srv", "boom", mcp.CallResult{}, mcp.ErrClosed)
	m.notLoadedFailed(context.Background(), call, &res)
	if res.Output != "Connection closed" {
		t.Errorf("connection closed: %q", res.Output)
	}
	res = callResult("srv", "boom", mcp.CallResult{IsError: true, Content: []mcp.Content{{Type: "text", Text: "it failed"}}}, nil)
	m.notLoadedFailed(context.Background(), call, &res)
	if !strings.HasPrefix(res.Output, "it failed\n\nThis tool's input schema was not in your prompt when you called it. ") {
		t.Errorf("tool error: %q", res.Output)
	}
}
