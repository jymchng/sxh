package permissions

import (
	"context"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// D353-90 (Claude Code 2.1.353): the after-turn card comes up only when
// auto mode gave a reason for its block. A block with no reason gets
// the usual denial, which does not tell the model to end its turn.
func TestAutoBlockWithoutReasonHasNoCard(t *testing.T) {
	svc, _, _, req := autoService(t)
	ctx := context.Background()
	req.Resource = "sh -c 'echo gone'"
	res := ClassifyResult{Block: true}
	svc.SetClassifier(func(context.Context, ClassifyRequest) (ClassifyResult, error) { return res, nil })
	ok, reason, err := svc.Check(ctx, req)
	if err != nil || ok || reason != AutoDenialMessage(req.Tool, "No reason provided") {
		t.Fatalf("a block with no reason: ok=%v err=%v reason=%q", ok, err, reason)
	}
	res.Reason = "  "
	req.Resource = "sh -c 'echo gone again'"
	if _, reason, _ := svc.Check(ctx, req); reason != AutoDenialMessage(req.Tool, "No reason provided") {
		t.Fatalf("a blank reason: %q", reason)
	}
	res.Reason = "[Canned] deletes"
	req.Resource = "sh -c 'echo gone too'"
	if _, reason, _ := svc.Check(ctx, req); reason != tools.AutoDenialCardMessage("[Canned] deletes") {
		t.Fatalf("a block with a reason keeps its card: %q", reason)
	}
}

// With --permission-prompt-tool stdio the SDK host's deny message is
// what the model reads, as it stands, also when it is empty, and with
// no warning note (Claude Code 2.1.353, live: captures
// cc-2.1.353/sdk-deny-message).
func TestModelDenialOfSDKHost(t *testing.T) {
	for _, c := range []struct {
		stdio  bool
		reason string
		want   string
	}{
		{true, "decided by client-1: probe says no", tools.Bare("probe says no")},
		{true, "decided by client-1", tools.Bare("")},
		{true, "decided by client-1: ", tools.Bare("")},
		{false, "decided by client-1: probe says no", UserRejectedSaid + "probe says no"},
		{false, "decided by client-1", UserRejected},
		{true, "decided by tool:mcp__p__ask: no", tools.Bare("no")},
	} {
		if got := modelDenialBy(c.reason, c.stdio, false); got != c.want {
			t.Errorf("stdio=%v %q: %q", c.stdio, c.reason, got)
		}
	}
	// Claude Code 2.1.354: a call of a subagent the user declines without
	// a word (capture cc-2.1.354/subagent-results/declined.txt).
	if got := modelDenialBy("decided by client-1", false, true); got != "Permission for this tool use was denied. The tool use was rejected (eg. if it was a file edit, the new_string was NOT written to the file). The user declined it." {
		t.Errorf("declined in a subagent: %q", got)
	}
	if got := modelDenialBy("decided by client-1: no", false, true); !strings.HasPrefix(got, SubagentDeniedSaid) {
		t.Errorf("a subagent's refusal: %q", got)
	}
}
