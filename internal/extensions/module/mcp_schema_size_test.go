package extmodule

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// TestOversizedMCPSchemas (S346-05): while the MCP tool definitions are
// over the context window, the largest is cut down to its description,
// its parameters' names and types, and the start of its schema as text
// (Claude Code 2.1.346's "Parameters of this tool, as a JSON schema
// …"); a tool cut once stays cut in the session; built-in tools are
// never cut.
func TestOversizedMCPSchemas(t *testing.T) {
	big := `{"type":"object","properties":{"query":{"type":"string","description":"` + strings.Repeat("x", 8000) + `"},"limit":{"type":"integer","minimum":1}},"required":["query"]}`
	defs := []tools.Definition{
		{Name: "Bash", Description: strings.Repeat("b", 9000), InputSchema: json.RawMessage(`{"type":"object"}`)},
		{Name: "mcp__db__search", Description: "Search the database.", InputSchema: json.RawMessage(big)},
		{Name: "mcp__db__ping", Description: "Ping.", InputSchema: json.RawMessage(`{"type":"object","properties":{}}`)},
	}
	st := &schemaCuts{bySession: map[string]map[string]bool{}}
	if out, now := st.apply("s1", defs, 100_000); len(now) != 0 || string(out[1].InputSchema) != big {
		t.Fatalf("cut under the window: %v", now)
	}
	out, now := st.apply("s1", defs, 1000)
	if len(now) != 1 || now[0].name != "mcp__db__search" || now[0].tokens < 2000 {
		t.Fatalf("cut = %+v", now)
	}
	got := out[1]
	if string(got.InputSchema) != `{"properties":{"limit":{"type":"integer"},"query":{"type":"string"}},"required":["query"],"type":"object"}` {
		t.Fatalf("cut schema = %s", got.InputSchema)
	}
	if !strings.HasPrefix(got.Description, "Search the database.\n\nParameters of this tool, as a JSON schema (the API does not check calls against it):\n{\"type\":\"object\"") ||
		!strings.HasSuffix(got.Description, "…") || len(got.Description) > 2200 {
		t.Fatalf("cut description = %q…", got.Description[:200])
	}
	if out[0].Description != defs[0].Description || string(out[2].InputSchema) != string(defs[2].InputSchema) {
		t.Fatal("a tool that was not the largest MCP tool was changed")
	}
	// It stays cut, and is not reported again.
	out, now = st.apply("s1", defs, 100_000)
	if len(now) != 0 || string(out[1].InputSchema) == big {
		t.Fatalf("second call: cut again %v, schema %s", now, out[1].InputSchema)
	}
	// Another session starts whole.
	if out, _ := st.apply("s2", defs, 100_000); string(out[1].InputSchema) != big {
		t.Fatal("another session sees the cut")
	}
}
