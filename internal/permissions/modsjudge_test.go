package permissions

import (
	"context"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
)

// MOD-31, as Claude Code 2.1.341 live (auto mode): a plugin's tool.judge
// hook hears the call even without a classifier; its deny, and its ask
// where nobody can be asked, refuse with "Permission to use Bash denied
// by plugin <plugin>: <reason>"; its ask otherwise opens the prompt; its
// allow runs the call.
func TestModsJudgeOutcomes(t *testing.T) {
	svc, _, _, req := autoService(t)
	var answer ClassifyResult
	var seenErr error
	ModsJudge = func(ctx context.Context, r ClassifyRequest, classify ClassifyFunc) (ClassifyResult, error) {
		_, seenErr = classify(ctx, r)
		return answer, nil
	}
	t.Cleanup(func() { ModsJudge = nil })
	ctx := context.Background()

	answer = ClassifyResult{}
	if ok, reason, err := svc.Check(ctx, req); err != nil || !ok {
		t.Fatalf("allow: %v %q %v", ok, reason, err)
	}
	if seenErr != ErrNoClassifier || seenErr.Error() != "No classifier runs for this session" {
		t.Fatalf("core without a classifier: %v", seenErr)
	}
	answer = ClassifyResult{Block: true, Plugin: "jdeny", Reason: "the probe says deny"}
	if ok, reason, _ := svc.Check(ctx, req); ok || bare(reason) != "Permission to use Bash denied by plugin jdeny: the probe says deny" {
		t.Fatalf("deny: %v %q", ok, reason)
	}
	answer = ClassifyResult{Ask: true, Plugin: "jask", Reason: "the probe says ask"}
	if ok, reason, _ := svc.Check(WithoutPrompt(ctx), req); ok || bare(reason) != "Permission to use Bash denied by plugin jask: the probe says ask" {
		t.Fatalf("ask, nobody to ask: %v %q", ok, reason)
	}
	id, done := askFor(t, svc, req)
	if _, err := svc.Decide(ctx, id, "alice", true, ""); err != nil {
		t.Fatal(err)
	}
	if !<-done {
		t.Fatal("ask: the person's yes did not run the call")
	}
}

// bare is the reason the model reads.
func bare(reason string) string {
	r, _ := tools.CutBare(reason)
	return r
}
