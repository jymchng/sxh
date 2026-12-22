package builtin

import (
	"testing"
	"time"
)

// OWN-106: a wake-up fires at a whole minute, as Claude Code 2.1.354
// schedules it, and early enough to find the prompt cache warm.
func TestWakeupAtWholeMinute(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse("15:04:05", s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, c := range []struct {
		now   string
		delay int
		want  string
	}{
		{"11:33:26", 70, "11:35:00"},
		{"11:33:00", 60, "11:34:00"},
		{"11:33:10", 270, "11:37:00"},  // 11:38:00 is past the 5-minute cache
		{"11:33:10", 600, "11:44:00"},  // a longer delay is not held to it
		{"11:33:10", 3600, "12:32:00"}, // nor past the hour
		{"11:33:50", 60, "11:35:00"},
	} {
		if got := wakeupAt(at(c.now), time.Duration(c.delay)*time.Second).Format("15:04:05"); got != c.want {
			t.Errorf("%s + %ds: %s, want %s", c.now, c.delay, got, c.want)
		}
	}
}
