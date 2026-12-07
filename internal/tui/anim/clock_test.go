package anim

import (
	"testing"
	"time"
)

// CONF-160: timeFormat and timeZone as Claude Code reads them.
func TestTimeFormatPresetsPatternsAndZones(t *testing.T) {
	at := time.Date(2026, 12, 7, 18, 5, 9, 0, time.UTC)
	cases := []struct {
		format, zone string
		auto24       bool
		want, secs   string
	}{
		{"24-hour-utc", "Europe/Dublin", false, "18:05Z", "18:05:09Z"},
		{"24-hour", "UTC", false, "18:05", "18:05:09"},
		{"12-hour", "UTC", true, "6:05 PM", "06:05:09 PM"},
		{"auto", "UTC", true, "18:05", "18:05:09"},
		{"nonsense", "UTC", false, "6:05 PM", "06:05:09 PM"},
		{"24-hour", "Asia/Tokyo", false, "03:05", "03:05:09"},
		{"24-hour", "Not/AZone", false, at.Local().Format("15:04"), at.Local().Format("15:04:05")},
		{"%Y-%m-%d %H:%M", "UTC", false, "2026-12-07 18:05", "2026-12-07 18:05"},
		{"%I:%M %p %Z %%", "UTC", false, "06:05 PM UTC %", "06:05 PM UTC %"},
		{"%a %b %e %j %q", "UTC", false, "Mon Dec  7 341 %q", "Mon Dec  7 341 %q"},
	}
	for _, c := range cases {
		tf := ParseClock(c.format, c.zone, c.auto24)
		if got := tf.Format(at); got != c.want {
			t.Errorf("%q %q: %q, want %q", c.format, c.zone, got, c.want)
		}
		if got := tf.FormatSeconds(at); got != c.secs {
			t.Errorf("%q %q seconds: %q, want %q", c.format, c.zone, got, c.secs)
		}
	}
}

// CONF-163: spinnerVerbs {mode, verbs}: replace uses only the verbs,
// append adds them to the built-in list.
func TestSpinnerVerbSet(t *testing.T) {
	only := VerbSet{Mode: "replace", Verbs: []string{"Pondering"}}
	for _, id := range []string{"t1", "t2", "t3"} {
		if got := SpinnerVerb(id, false, only); got != "Pondering" {
			t.Fatalf("replace: %q", got)
		}
	}
	if got := SpinnerVerb("t1", true, VerbSet{}); got != PlainVerb.Present {
		t.Fatalf("plain: %q", got)
	}
	seen := map[string]bool{}
	for i := 0; i < 400; i++ {
		seen[SpinnerVerb(string(rune('a'+i%26))+string(rune('A'+i/26)), false, VerbSet{Mode: "append", Verbs: []string{"Pondering"}})] = true
	}
	if !seen["Pondering"] || !seen[Verbs[0].Present] && len(seen) < 3 {
		t.Fatalf("append: %v", seen)
	}
}
