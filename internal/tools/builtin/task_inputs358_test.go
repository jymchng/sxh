package builtin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// Claude Code 2.1.358 (live, tests/parity/told/auto-agent-inputs): an
// empty description and an empty prompt launch an agent that is sent
// "(no content)", and a name outside the pattern is refused.
func TestAgentEmptyTextsAndName(t *testing.T) {
	var got TaskRequest
	tool := NewTaskTool("d", func(_ context.Context, r TaskRequest) (tools.Result, error) {
		got = r
		return tools.Result{Output: "launched"}, nil
	})
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"description":"","prompt":""}`))
	if err != nil || res.IsError || got.Prompt != EmptyPrompt || got.Description != "" {
		t.Fatalf("empty texts: %+v %v, request %+v", res, err, got)
	}
	res, _ = tool.Execute(context.Background(), json.RawMessage(`{"description":"d","prompt":"p","name":"bad name!"}`))
	if !res.IsError || !strings.HasPrefix(res.Output, "InputValidationError: [") ||
		!strings.Contains(res.Output, `"pattern": "/^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/"`) ||
		!strings.Contains(res.Output, `"message": "name must start with a letter or digit and contain only letters, digits, underscores, or hyphens (max 64 chars)"`) {
		t.Fatalf("bad name: %+v", res)
	}
	res, _ = tool.Execute(context.Background(), json.RawMessage(`{"description":"d","prompt":"p","name":"good_name-1"}`))
	if res.IsError || got.Name != "good_name-1" {
		t.Fatalf("good name: %+v, %+v", res, got)
	}
}
