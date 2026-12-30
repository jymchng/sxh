package application

import (
	"context"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
)

// The slow-command reminder follows a command that itself ran for 15
// seconds; the wait for the answer to its permission prompt does not
// count (Claude Code 2.1.358, live: parity run bash/prompt.tui, approved
// after 30 seconds, has none).
func TestSlowCommandCountsTheCommandsOwnTime(t *testing.T) {
	call := &agent.ToolCallInfo{TurnInfo: agent.TurnInfo{SessionID: "ses_1", Model: "claude-opus-5-6"}, Name: "Bash"}
	var c slowCommands
	c.afterCall(context.Background(), call, &tools.Result{Duration: 30 * time.Second, Ran: 20 * time.Millisecond})
	if c.take("ses_1") {
		t.Error("a quick command approved after 30 seconds was taken for a slow one")
	}
	c.afterCall(context.Background(), call, &tools.Result{Duration: 16 * time.Second, Ran: 15 * time.Second})
	if !c.take("ses_1") || c.take("ses_1") {
		t.Error("a command that ran for 15 seconds is slow, once")
	}
}

// The commands of one response count together: one after the other their
// times add up, at the same time they do not; those of two responses
// are apart (Claude Code 2.1.358, live, probes sl-sum, sl-three,
// sl-par, sl-par2 and sl-two of 2026-12-30).
func TestSlowCommandsOfOneResponse(t *testing.T) {
	at := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	type run struct{ iteration, end, ran int }
	for name, c := range map[string]struct {
		runs []run
		want bool
	}{
		"two one after the other":   {[]run{{1, 8, 8}, {1, 16, 8}}, true},
		"three one after the other": {[]run{{1, 5, 5}, {1, 10, 5}, {1, 15, 5}}, true},
		"with a wait between":       {[]run{{1, 7, 7}, {1, 60, 7}}, false},
		"at the same time, short":   {[]run{{1, 11, 11}, {1, 11, 11}}, false},
		"at the same time, long":    {[]run{{1, 17, 17}, {1, 17, 16}}, true},
		"in two responses":          {[]run{{1, 8, 8}, {2, 16, 8}}, false},
	} {
		var s slowCommands
		for _, r := range c.runs {
			call := &agent.ToolCallInfo{TurnInfo: agent.TurnInfo{SessionID: "ses_1", TurnID: "t", Iteration: r.iteration, Model: "claude-opus-5-6"}, Name: "Bash"}
			s.ranUntil(call, &tools.Result{Ran: time.Duration(r.ran) * time.Second}, at.Add(time.Duration(r.end)*time.Second))
		}
		if got := s.take("ses_1"); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
