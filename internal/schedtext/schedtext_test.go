package schedtext

import (
	"testing"
	"time"
)

// HumanCron follows Claude Code's humanSchedule wording (BG-22).
func TestHumanCron(t *testing.T) {
	for expr, want := range map[string]string{
		"* * * * *":     "Every minute",
		"*/1 * * * *":   "Every minute",
		"*/5 * * * *":   "Every 5 minutes",
		"0 * * * *":     "Every hour",
		"15 * * * *":    "Every hour at :15",
		"0 */2 * * *":   "Every 2 hours",
		"30 */1 * * *":  "Every hour at :30",
		"0 9 * * *":     "Every day at 9:00 AM",
		"30 14 * * 1-5": "Weekdays at 2:30 PM",
		"0 8 * * 0":     "Every Sunday at 8:00 AM",
		"0 8 * * 7":     "Every Sunday at 8:00 AM",
		"30 14 28 2 *":  "30 14 28 2 *",
		"bogus":         "bogus",
	} {
		if got := HumanCron(expr); got != want {
			t.Errorf("HumanCron(%q) = %q, want %q", expr, got, want)
		}
	}
	for d, want := range map[time.Duration]string{
		time.Minute: "Every minute", 10 * time.Minute: "Every 10 minutes", 2 * time.Hour: "Every 2 hours",
		24 * time.Hour: "Every day", 30 * time.Second: "Every 30 seconds",
	} {
		if got := HumanInterval(d); got != want {
			t.Errorf("HumanInterval(%s) = %q, want %q", d, got, want)
		}
	}
}

// Claude Code 2.1.358 (live, probe auto-cron-more): how the schedule of
// a one-shot task is worded.
func TestHumanOnce(t *testing.T) {
	for expr, want := range map[string]string{
		"0 9 * * *":    "Once at 9:00 AM",
		"30 14 * * *":  "Once at 2:30 PM",
		"* * * * *":    "* * * * *",
		"*/5 * * * *":  "*/5 * * * *",
		"0 * * * *":    "0 * * * *",
		"0 11 * * 1-5": "0 11 * * 1-5",
		"30 14 28 2 *": "30 14 28 2 *",
		" 0  9 * * * ": "Once at 9:00 AM",
		"0 9 * * 1":    "0 9 * * 1",
		"not a cron":   "not a cron",
	} {
		if got := HumanOnce(expr); got != want {
			t.Errorf("HumanOnce(%q) = %q, want %q", expr, got, want)
		}
	}
}
