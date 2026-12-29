package anthropic

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// TOOL-DEFER-WIRE: while tools are deferred behind ToolSearch, Claude
// Code 2.1.337's shape: DeferredToolPlaceholder before the last tool,
// ToolSearch results as tool_reference blocks, the referenced tools with
// defer_loading, the advanced-tool-use beta. A refusal gets one retry in
// sxh's own shape, which the provider keeps.
func TestDeferredToolWire(t *testing.T) {
	var mu sync.Mutex
	type seen struct {
		body map[string]any
		beta string
	}
	var got []seen
	refuse := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		got = append(got, seen{body, r.Header.Get("anthropic-beta")})
		mu.Unlock()
		if refuse && strings.Contains(string(raw), "defer_loading") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"tools.3.defer_loading: Extra inputs are not permitted"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, okSSE)
	}))
	defer srv.Close()

	search := `<functions>
<function>{"description": "Echo", "name": "mcp__demo__echo", "parameters": {"type":"object"}}</function>
</functions>
Not found: nope`
	req := providers.Request{
		Messages: []providers.Message{
			{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "find echo"}}},
			{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{providers.ToolUseBlock{CallID: "c1", Name: "ToolSearch", Input: json.RawMessage(`{"query":"select:mcp__demo__echo"}`)}}},
			{Role: providers.RoleTool, Blocks: []providers.ContentBlock{providers.ToolResultBlock{CallID: "c1", Content: search}}},
		},
		Tools: []providers.ToolDef{
			{Name: "Bash"}, {Name: "ToolSearch"}, {Name: "mcp__demo__echo", Deferred: true}, {Name: "Write"},
		},
	}
	names := func(b map[string]any) []string {
		var out []string
		for _, t := range b["tools"].([]any) {
			m := t.(map[string]any)
			n := m["name"].(string)
			if m["defer_loading"] == true {
				n += "*"
			}
			out = append(out, n)
		}
		return out
	}
	lastResult := func(b map[string]any) string {
		msgs := b["messages"].([]any)
		c := msgs[len(msgs)-1].(map[string]any)["content"].([]any)[0].(map[string]any)["content"]
		raw, _ := json.Marshal(c)
		return string(raw)
	}

	a := New(Options{BaseURL: srv.URL, Model: "claude-opus-4-7", Client: srv.Client()})
	if err := drain(t, a, req); err != nil {
		t.Fatal(err)
	}
	if g := strings.Join(names(got[0].body), ","); g != "Bash,ToolSearch,mcp__demo__echo*,DeferredToolPlaceholder*,Write" {
		t.Fatalf("tools %s", g)
	}
	if g := lastResult(got[0].body); g != `[{"tool_name":"mcp__demo__echo","type":"tool_reference"},{"text":"Not found: nope","type":"text"}]` {
		t.Fatalf("ToolSearch result %s", g)
	}
	if !strings.Contains(got[0].beta, betaAdvancedToolUse) {
		t.Fatalf("beta %q", got[0].beta)
	}
	// W-11: "Tool loaded." follows the result in the same user message.
	lastContent := func(b map[string]any) string {
		msgs := b["messages"].([]any)
		raw, _ := json.Marshal(msgs[len(msgs)-1].(map[string]any)["content"].([]any)[1:])
		return string(raw)
	}
	if g := lastContent(got[0].body); g != `[{"text":"Tool loaded.","type":"text"}]` {
		t.Fatalf("after the ToolSearch result: %s", g)
	}
	// With the cache on, the breakpoint is on "Tool loaded.", not on the
	// result (captures/cc-2.1.351/requests/p-toolsearch-2.1.351.json).
	cached := req
	cached.Cache = providers.PromptCache{On: true}
	got = nil
	if err := drain(t, a, cached); err != nil {
		t.Fatal(err)
	}
	if g := lastContent(got[0].body); g != `[{"cache_control":{"type":"ephemeral"},"text":"Tool loaded.","type":"text"}]` {
		t.Fatalf("cache breakpoint after the ToolSearch result: %s", g)
	}
	got = got[:1]

	// OWN-106: without ToolSearch too, for the main conversation of a
	// model that takes tool changes (an agent with `tools: Read, Grep`,
	// captures/cc-2.1.354/print/agent-tools.txt), not for a subagent.
	// The beta goes with the ToolSearch tool itself: none of these lists
	// has it (2.1.358, live, parity run oddcli/tools-list).
	short := req
	short.Tools = []providers.ToolDef{{Name: "Read"}, {Name: "Grep"}}
	short.Messages = req.Messages[:1]
	sub := short
	sub.Subagent = true
	off := short // ENABLE_TOOL_SEARCH=false
	off.NoToolSearch = true
	off.Tools = []providers.ToolDef{{Name: "Read"}, {Name: "Glob"}}
	for want, r := range map[string]providers.Request{"Read,DeferredToolPlaceholder*,Grep": short, "Read,Grep": sub, "Read,Glob": off} {
		got = nil
		if err := drain(t, New(Options{BaseURL: srv.URL, Model: "claude-opus-5-5", Client: srv.Client()}), r); err != nil {
			t.Fatal(err)
		}
		if g := strings.Join(names(got[0].body), ","); g != want || strings.Contains(got[0].beta, betaAdvancedToolUse) {
			t.Errorf("tools %s, want %s (beta %s)", g, want, got[0].beta)
		}
	}

	// Without ToolSearch (nothing deferred), or with experimental betas
	// off: sxh's shape.
	plain := req
	plain.Tools = []providers.ToolDef{{Name: "Bash"}, {Name: "mcp__demo__echo"}}
	nobetas := req
	nobetas.Cache.NoBetas = true
	for _, r := range []providers.Request{plain, nobetas} {
		got = nil
		if err := drain(t, a, r); err != nil {
			t.Fatal(err)
		}
		if g := strings.Join(names(got[0].body), ","); strings.Contains(g, "*") || strings.Contains(g, placeholderName) || strings.Contains(got[0].beta, betaAdvancedToolUse) {
			t.Fatalf("plain shape: tools %s beta %q", g, got[0].beta)
		}
		if g := lastResult(got[0].body); !strings.Contains(g, "functions") || strings.Contains(g, "tool_reference") {
			t.Fatalf("plain ToolSearch result %s", g)
		}
	}

	// A refusing gateway: one retry in sxh's shape, kept afterwards.
	refuse = true
	got = nil
	b := New(Options{BaseURL: srv.URL, Model: "claude-opus-4-7", Client: srv.Client()})
	for i := 0; i < 2; i++ {
		if err := drain(t, b, req); err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
	}
	if len(got) != 3 {
		t.Fatalf("requests = %d, want 3 (refused, retried, then sxh's shape)", len(got))
	}
	for _, s := range got[1:] {
		if g := strings.Join(names(s.body), ","); g != "Bash,ToolSearch,mcp__demo__echo,Write" || strings.Contains(s.beta, betaAdvancedToolUse) {
			t.Fatalf("after refusal: tools %s beta %q", g, s.beta)
		}
		msgs := s.body["messages"].([]any)
		if n := len(msgs[len(msgs)-1].(map[string]any)["content"].([]any)); n != 1 {
			t.Fatalf("after refusal: %d blocks in the result message, want 1 (no \"Tool loaded.\")", n)
		}
	}
}

// CACHE-18: a deferred MCP tool sent with defer_loading keeps the global
// cache scope; an MCP tool inline takes it away.
func TestDeferredMCPToolKeepsGlobalScope(t *testing.T) {
	a := New(Options{})
	if a.systemLayout(true, []providers.ToolDef{{Name: "mcp__x__y", Deferred: true}}) != providers.LayoutGlobal {
		t.Fatal("deferred MCP tool dropped the global scope")
	}
	if a.systemLayout(true, []providers.ToolDef{{Name: "mcp__x__y"}}) != providers.LayoutPlain {
		t.Fatal("inline MCP tool kept the global scope")
	}
}

// Which models hear "Tool loaded." (live 2.1.354, ztl).
func TestToolLoadedModels(t *testing.T) {
	for model, want := range map[string]bool{
		"claude-opus-5-6": true, "claude-sonnet-5-6": true, "claude-haiku-4-5": true, "claude-fable-5-1": true, "claude-mythos-5-1": true, "claude-opus-4-8": true,
		"claude-fable-5-2": false, "claude-mythos-5-2": false, "claude-unknown-9": false,
	} {
		if got := saysToolLoaded(model); got != want {
			t.Errorf("%s: %v", model, got)
		}
	}
}

// Several ToolSearch and Skill calls in one step (live 2.1.354, ztm): the
// results stand together, then "Tool loaded." and the skills' texts in
// the order of the calls.
func TestToolLoadedAfterAllResults(t *testing.T) {
	res := func(id, text string) block { return block{Type: "tool_result", ToolUseID: id, Content: text} }
	def := `<functions><function>{"name": "SendMessage"}</function></functions>`
	orig := []block{res("t1", def), res("b", "a"), res("s1", "Launching skill: run"), res("t2", def), res("s2", "Launching skill: x"),
		{Type: "text", Text: "run text\n"}, {Type: "text", Text: "x text"}}
	body := &anthropicRequest{Model: "claude-opus-5-6", Messages: []anthropicMessage{{Role: "user", Content: append([]block(nil), orig...)}}}
	marked := [][2]int{{0, 6}}
	_, undo := applyDeferWire(body, providers.Request{}, map[string]string{"t1": "ToolSearch", "t2": "ToolSearch", "s1": "Skill", "s2": "Skill", "b": "Bash"}, marked)
	var got []string
	for _, b := range body.Messages[0].Content {
		if b.Type == "tool_result" {
			got = append(got, b.ToolUseID)
		} else {
			got = append(got, b.Text)
		}
	}
	want := []string{"t1", "b", "s1", "t2", "s2", "Tool loaded.", "run text\n", "Tool loaded.\n", "x text"}
	if strings.Join(got, "|") != strings.Join(want, "|") || marked[0][1] != len(want)-1 {
		t.Fatalf("got %q, breakpoint %v", got, marked)
	}
	undo.restore(body)
	if n := len(body.Messages[0].Content); n != len(orig) || len(body.Messages[0].Content[0].Blocks) != 0 {
		t.Fatalf("restored %d blocks", n)
	}
}
