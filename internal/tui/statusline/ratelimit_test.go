package statusline

import (
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// TestRateLimitWarning: Claude Code's "You've used N% of your <limit> ·
// resets <time>" for the fullest window past a threshold.
func TestRateLimitWarning(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	soon := now.Add(3*time.Hour + 30*time.Minute).Unix()
	later := now.Add(48 * time.Hour).Unix()
	ls := []state.RateLimit{
		{Name: "requests", Label: "request limit", UsedPercentage: 40, Warning: false},
		{Name: "tokens", Label: "token limit", UsedPercentage: 82.7, ResetsAt: &soon, Warning: true},
		{Name: "five_hour", Label: "5-hour limit", UsedPercentage: 76, ResetsAt: &later, Warning: true},
	}
	if got, want := RateLimitWarning(ls, now), "You've used 82% of your token limit · resets 3:30pm (UTC)"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got, want := RateLimitWarning(ls[2:], now), "You've used 76% of your 5-hour limit · resets Dec 4, 12pm (UTC)"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got := RateLimitWarning(ls[:1], now); got != "" {
		t.Fatalf("no warning expected: %q", got)
	}
}
