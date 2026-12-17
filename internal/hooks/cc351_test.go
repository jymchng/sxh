package hooks

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// S348-02: a PreToolUse prompt hook that cannot use its model (no
// access, unknown model, refused credentials) refuses the call with
// Claude Code 2.1.348's text; any other model failure stays a
// non-blocking error.
func TestPromptHookModelUnusable(t *testing.T) {
	var fail error
	r := &Runner{Prompt: func(context.Context, Hook, Payload, string) (Verdict, error) { return Verdict{}, fail }}
	in := Payload{ToolName: "Bash", ToolInput: json.RawMessage(`{"command":"ls"}`)}
	for _, err := range []error{
		providers.Classify("anthropic", 401, nil),
		providers.Classify("anthropic", 404, nil),
	} {
		fail = err
		o := r.Run(context.Background(), Hook{Event: PreToolUse, Type: "prompt", Prompt: "check"}, t.TempDir(), in)
		if !o.Blocked || o.Message != "This was not run, because the hook could not use its model to check it." {
			t.Fatalf("%v: %+v", err, o)
		}
	}
	fail = providers.Classify("anthropic", 500, nil)
	if o := r.Run(context.Background(), Hook{Event: PreToolUse, Type: "prompt", Prompt: "check"}, t.TempDir(), in); o.Blocked {
		t.Fatalf("server error blocked: %+v", o)
	}
	fail = providers.Classify("anthropic", 401, nil)
	if o := r.Run(context.Background(), Hook{Event: Stop, Type: "prompt", Prompt: "check"}, t.TempDir(), in); o.Blocked {
		t.Fatalf("Stop blocked: %+v", o)
	}
}
