package builtin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// Claude Code 2.1.358 (live, --model claude-3-haiku-20240307 and eight
// other names): the first Claude 3 models take no PDF document. Their
// Read text has no PDF line, and a PDF read without pages is refused
// with a text that names the pages parameter.
func TestReadOnAModelWithoutPDF(t *testing.T) {
	for model, want := range map[string]bool{
		"claude-3-haiku-20240307": true, "claude-3-haiku": true, "claude-3-opus-20240229": true, "claude-3-sonnet-20240229": true,
		"us.anthropic.claude-3-haiku-20240307-v1:0": true,
		"claude-3-5-haiku-20241022":                 false, "claude-3-5-sonnet-20241022": false, "claude-3-7-sonnet-20250219": false,
		"claude-haiku-4-5": false, "gpt-6-luna": false, "": false,
	} {
		if got := ReadsNoPDF(model); got != want {
			t.Errorf("ReadsNoPDF(%q) = %v", model, got)
		}
	}
	ws, reg := testWorkspace(t)
	putFile(t, ws.Root(), "one.pdf", minimalPDF(1))
	read := regGet(reg, "Read")
	def := LegacyDefinition(read.Definition(), true) // the text those models get
	if !strings.Contains(def.Description, readPDFLine) {
		t.Fatalf("the Read text has no PDF line to leave out: %q", def.Description)
	}
	if d := WithoutPDF(def); strings.Contains(d.Description, "PDF files") || len(d.Description) != len(def.Description)-len(readPDFLine) {
		t.Errorf("WithoutPDF: %q", d.Description)
	}
	on := func(model, input string) tools.Result {
		t.Helper()
		res, err := read.Execute(tools.WithCall(context.Background(), tools.CallContext{Model: model}), json.RawMessage(input))
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	const refusal = "Reading full PDFs is not supported with this model. Use a newer model (Sonnet 3.5 v2 or later), or use the pages parameter to read specific page ranges (e.g., pages: \"1-5\", maximum 20 pages per request). Page extraction requires poppler-utils: install with `brew install poppler` on macOS or `apt-get install poppler-utils` on Debian/Ubuntu."
	if res := on("claude-3-haiku-20240307", `{"path":"one.pdf"}`); !res.IsError || res.Output != refusal {
		t.Errorf("a whole PDF on claude-3-haiku: %q", res.Output)
	}
	// With pages the read goes on as on any model (to the page renderer).
	if res := on("claude-3-haiku-20240307", `{"path":"one.pdf","pages":"1"}`); res.Output == refusal {
		t.Errorf("pages on claude-3-haiku refused as a whole read")
	}
	if res := on("claude-3-5-haiku-20241022", `{"path":"one.pdf"}`); res.IsError || len(res.Parts) != 2 {
		t.Errorf("a whole PDF on claude-3-5-haiku: %q", res.Output)
	}
}
