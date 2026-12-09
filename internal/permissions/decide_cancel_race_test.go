package permissions

import (
	"context"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/tools"
)

// PERM-06: a decision committed before the turn is cancelled is the
// call's answer. The user refuses a call and the turn is cancelled right
// after (the TUI's "No, and tell sxh what to do differently", an SDK
// client that denies then cancels): the waiting execution has both the
// decision and its cancelled context ready, and must not report
// "approval cancelled" for a call the user refused, or the transcript
// loses the refusal and its "[Request interrupted by user for tool use]"
// row.
func TestDecisionBeforeCancelIsTheAnswer(t *testing.T) {
	svc, _, _ := newTestService(t, time.Minute, []config.RuleConfig{
		{Tools: []string{"Bash"}, Effect: "ask"},
	}, nil)
	type res struct {
		ok     bool
		reason string
		err    error
	}
	for i := 0; i < 200; i++ {
		sid := "ses_" + hexStr()
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan res, 1)
		go func() {
			ok, reason, err := svc.Check(ctx, tools.CheckRequest{SessionID: sid, TurnID: "trn_x", Tool: "Bash", CallID: "call_1"})
			done <- res{ok, reason, err}
		}()
		p := waitPending(t, svc, sid)
		if _, err := svc.Decide(context.Background(), p.ID, "user", false, ""); err != nil {
			cancel()
			t.Fatal(err)
		}
		cancel()
		r := <-done
		if r.ok || r.err != nil || r.reason != UserRejected {
			t.Fatalf("run %d: a refusal followed by a cancel: ok=%v reason=%q err=%v", i, r.ok, r.reason, r.err)
		}
	}
}
