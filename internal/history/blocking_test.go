package history

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// COMPACT-29 (Claude Code 2.1.358, live): the blocking limit is
// measured with the last response's usage plus one token for four bytes
// of what came after it; the threshold trusts the usage too, with the
// estimate of what came after.
func TestRoughAndCurrentTokens(t *testing.T) {
	text := func(role providers.Role, s string) providers.Message {
		return providers.Message{Role: role, Blocks: []providers.ContentBlock{providers.TextBlock{Text: s}}}
	}
	result := strings.Repeat("12345\t12345\n", 1000) // 12000 bytes
	msgs := []providers.Message{
		text(providers.RoleUser, strings.Repeat("a prompt ", 100)),
		text(providers.RoleAssistant, "the response"),
		{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.ToolResultBlock{Content: result}}},
	}
	cs := &agent.CallState{TurnInfo: agent.TurnInfo{SessionID: "s"}, Request: &providers.Request{Model: "claude-sonnet-4-6", System: strings.Repeat("system ", 5000), Messages: msgs}}
	m := &Module{calib: map[string]calibration{}, anchors: map[string]anchorPair{}}
	// No response seen: the messages alone, the system prompt left out.
	if got, want := m.roughTokens(cs), int64(900+12+12000+3)/4; got != want {
		t.Fatalf("rough without a usage = %d, want %d", got, want)
	}
	// After a response of 140000 tokens whose request had one message.
	m.anchors["s"] = anchorPair{last: responseAnchor{total: 140000, messages: 1}, hasLast: true}
	if got := m.roughTokens(cs); got != 140000+3000 {
		t.Fatalf("rough = %d, want 143000", got)
	}
	// The estimate of the same result is well over a quarter of its
	// bytes: digits cost more.
	before := &providers.Request{Model: cs.Request.Model, System: cs.Request.System, Messages: msgs[:2]}
	m.calib["s"] = calibration{real: 140000, estimate: requestEstimate(before)}
	cur, calibrated := m.currentTokens(cs)
	if grown := cur - 140000; !calibrated || grown != EstimateMessages(msgs[2:]) || grown <= 4000 {
		t.Fatalf("current = %d (calibrated %v), result estimate %d", cur, calibrated, EstimateMessages(msgs[2:]))
	}
	// A usage far under sxh's own estimate of the request is trusted.
	m.calib["s"] = calibration{real: 110, estimate: requestEstimate(before)}
	if cur, _ := m.currentTokens(cs); cur != 110+EstimateMessages(msgs[2:]) || cur >= requestEstimate(cs.Request) {
		t.Fatalf("current = %d, request estimate %d", cur, requestEstimate(cs.Request))
	}
}

// COMPACT-29: the error of a request not sent at the blocking limit and
// Claude Code's words for a failed compaction.
func TestBlockedError(t *testing.T) {
	if blockedIf(false, "x") != nil {
		t.Fatal("blocked below the limit")
	}
	err := fmt.Errorf("agent: before model call: %w", blockedIf(true, compactErrorText(fmt.Errorf("wrapped: %w", ErrEmptySummary))))
	if !errors.Is(err, ErrBlockingLimit) {
		t.Fatal("not ErrBlockingLimit")
	}
	m, ok := providers.DescribeAPIError(err)
	if want := "Prompt is too long · automatic compaction failed: summarization produced empty response"; !ok || m.Text != want ||
		m.Error != "invalid_request" || m.APIError != APIErrorBlockingLimit {
		t.Fatalf("message = %+v (%v)", m, ok)
	}
	if m, _ := providers.DescribeAPIError(blockedIf(true, "")); m.Text != PromptTooLongText {
		t.Fatalf("plain = %q", m.Text)
	}
	if got := compactErrorText(errors.New("boom")); got != "boom" {
		t.Fatalf("other error = %q", got)
	}
}

// OWN-122, COMPACT-30: Claude Code's coarse count, each text, call and
// result rounded on its own and a notice counted as its reminder text
// (compact_boundary of 2.1.358, live, probes k1 to k4 of 2026-12-29).
func TestCoarseTokens(t *testing.T) {
	text := func(role providers.Role, n int) providers.Message {
		return providers.Message{Role: role, Blocks: []providers.ContentBlock{providers.TextBlock{Text: strings.Repeat("x", n)}}}
	}
	// pre_tokens 159480 less the usage of 140010: a 77790-character result
	// and the tokens-left reminder (49 bytes, 86 with its tags).
	after := []providers.Message{
		{Role: providers.RoleTool, Blocks: []providers.ContentBlock{providers.ToolResultBlock{Content: strings.Repeat("r", 77790)}}},
		text(providers.RoleSystem, 49),
	}
	if got := coarseTokens(after); got != 159480-140010 {
		t.Errorf("after the response: %d, want %d", got, 159480-140010)
	}
	// Characters count, not bytes (probes nc1 to nc4 of 2026-12-30).
	for s, want := range map[string]int64{strings.Repeat("é", 8000): 2000, strings.Repeat("😀", 1000): 500} {
		if got := coarseTokens([]providers.Message{{Role: providers.RoleTool, Blocks: []providers.ContentBlock{providers.ToolResultBlock{Content: s}}}}); got != want {
			t.Errorf("%.4s: %d, want %d", s, got, want)
		}
	}
	// post_tokens 2704: the listings, the environment and the model as
	// reminders and the summary.
	var left []providers.Message
	for _, n := range []int{443, 1880, 6552, 846, 167} {
		left = append(left, text(providers.RoleSystem, n-reminderWrap))
	}
	left = append(left, text(providers.RoleUser, 923))
	if got := coarseTokens(left); got != 2704 {
		t.Errorf("after the compaction: %d, want 2704", got)
	}
}
