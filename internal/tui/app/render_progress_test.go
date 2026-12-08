package app

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// Claude Code shows /security-review's progressMessage while its prompt
// is made; Esc stops waiting and the late prompt is dropped.
func TestRenderProgressRow(t *testing.T) {
	f := newFixture(t, daemonlink.RoleApprover)
	_ = f.m.renderCustom("security-review", "")
	rows := strings.Join(f.m.builtinPromptLiveRows(80), "\n")
	if !strings.Contains(rows, "/security-review") || !strings.Contains(rows, "analyzing code changes for security risks…") {
		t.Fatalf("live rows:\n%s", rows)
	}
	seq := builtinPending(f.m).seq
	builtinPending(f.m).cancel()
	*builtinPending(f.m) = builtinPendingState{seq: seq}
	if cmd := f.m.rendered(renderedMsg{seq: seq, name: "security-review", prompt: "x"}); cmd != nil {
		t.Fatal("a cancelled render still ran")
	}
	if len(f.m.builtinPromptLiveRows(80)) != 0 {
		t.Fatal("progress row left after Esc")
	}
}
