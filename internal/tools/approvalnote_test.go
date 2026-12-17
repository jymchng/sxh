package tools

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/observability"
)

type reasonGate struct{ reason string }

func (g reasonGate) Check(context.Context, CheckRequest) (bool, string, error) {
	return true, g.reason, nil
}

// PERM-05: the note a person types with their "Yes" (Claude Code
// 2.1.351's "Yes, <note>") rides on the result for the model; a
// --permission-prompt-tool's answer and an approval without a note
// carry none.
func TestExecutorApprovalNote(t *testing.T) {
	reg := NewRegistry()
	if err := reg.Register(&stubTool{}); err != nil {
		t.Fatal(err)
	}
	for reason, want := range map[string]string{
		"decided by sxh/user@h/1: and be careful": "and be careful",
		"decided by sxh/user@h/1":                 "",
		"decided by tool:mcp__p__ok: fine":        "",
		"allowed by settings rule Bash":           "",
	} {
		exec := NewExecutor(reg, reasonGate{reason}, time.Second, observability.NewNopLogger(), nil)
		res, err := exec.Execute(context.Background(), "ses", "trn", "agent", "stub", json.RawMessage(`{}`))
		if err != nil || res.IsError {
			t.Fatalf("%q: %v %+v", reason, err, res)
		}
		if got, _ := res.Data[DataApprovalNote].(string); got != want {
			t.Errorf("%q: note %q, want %q", reason, got, want)
		}
	}
}
