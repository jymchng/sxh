package builtin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// OWN-122: MarkChapter as Claude Code 2.1.358 defines and answers it
// (live, parity run oddcli2/chapters-on).
func TestMarkChapterTool(t *testing.T) {
	tool := NewMarkChapterTool()
	def := tool.Definition()
	var schema struct {
		Required   []string                          `json:"required"`
		Properties map[string]map[string]interface{} `json:"properties"`
		Additional *bool                             `json:"additionalProperties"`
	}
	if err := json.Unmarshal(def.InputSchema, &schema); err != nil {
		t.Fatal(err)
	}
	if def.Name != "MarkChapter" || !strings.HasPrefix(def.Description, "Mark the start of a new chapter in this session.\n\nCall this when") ||
		len(schema.Required) != 1 || schema.Required[0] != "title" || len(schema.Properties) != 2 || schema.Additional == nil || *schema.Additional {
		t.Fatalf("definition %+v", def)
	}
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"title":"A title that is far longer than the forty characters the schema asks for"}`))
	if err != nil || res.IsError || res.Output != "Chapter marked. Continue your current work." {
		t.Fatalf("result %+v %v", res, err)
	}
}
