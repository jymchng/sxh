package agents_test

import (
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// HUB-07: a failed turn carries an error code and a retryable flag in
// turn.failed, turn.get and session.overview.
func TestFailedTurnCarriesErrorCodeAndRetryable(t *testing.T) {
	h := start(t)
	if caps, err := h.c.Capabilities(h.ctx); err != nil || !caps.Has("turn_error_codes") {
		t.Fatalf("runtime.capabilities lacks turn_error_codes (%v)", err)
	}
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "limited", Match: "^limited$", Then: "repeat_last", Steps: []fake.ScriptStep{
			{Error: &fake.ErrorSpec{Kind: "rate_limit", Retryable: true, Message: "slow down"}},
		}},
		{Name: "bad", Match: "^bad$", Steps: []fake.ScriptStep{
			{Error: &fake.ErrorSpec{Kind: "bad_request", Message: "malformed"}},
		}},
	}})
	// Claude Code 2.1.351 (hubstate): an API error the user can do
	// something about needs input; the error stays on the entry.
	for _, tc := range []struct {
		input, code, status string
		retryable           bool
	}{
		{"limited", "rate_limit", "needs_input", true},
		{"bad", "bad_request", "failed", false}, // a 400: Claude Code's unknown class
	} {
		sid := h.session(tc.input, "controller")
		tid := h.submit(sid, tc.input)
		h.waitTurn(sid, tid, "FAILED")

		evs := h.events(sid, "turn.failed")
		if len(evs) != 1 {
			t.Fatalf("%s: turn.failed events %d", tc.input, len(evs))
		}
		p := payload(evs[0])
		if p["error_code"] != tc.code || p["retryable"] != tc.retryable || p["error"] == "" {
			t.Fatalf("%s: turn.failed payload %v", tc.input, p)
		}

		tr, err := h.c.TurnGet(h.ctx, sid, tid)
		if err != nil {
			t.Fatal(err)
		}
		if tr.ErrorCode != tc.code || tr.Retryable != tc.retryable {
			t.Fatalf("%s: turn.get %+v", tc.input, tr)
		}

		// The job state is written after the turn ends (homestore, then
		// session.job_state): read the overview until it has it.
		var last client.OverviewEntry
		found, matched := false, false
		for deadline := time.Now().Add(15 * time.Second); !matched && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			ov, err := h.c.SessionOverview(h.ctx, client.OverviewOptions{WorkspacePath: h.ws})
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range ov.Sessions {
				if e.SessionID != sid {
					continue
				}
				found, last = true, e
				matched = e.Status == tc.status && e.ErrorCode == tc.code && e.Retryable == tc.retryable && e.Error != ""
			}
		}
		if found && !matched {
			t.Fatalf("%s: overview %+v", tc.input, last)
		}
		if !found {
			t.Fatalf("%s: session missing from the overview", tc.input)
		}
	}
}
