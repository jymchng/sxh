package tools

import "testing"

// TOOL-86: the texts of a failed command are Claude Code 2.1.337's.
func TestFailedCommandText(t *testing.T) {
	for _, tc := range []struct {
		code      int
		timedOut  bool
		timeoutMs int64
		out, want string
	}{
		{143, false, 90000, "", "Exit code 143"},
		{3, false, 0, "boom\n", "Exit code 3\nboom"},
		{5, false, 0, "  \n\n", "Exit code 5"},
		{143, true, 1000, "", "Exit code 143\nCommand timed out after 1s"}, // captured from Claude Code
		{137, true, 90000, "", "Exit code 137\nCommand timed out after 1m 30s"},
		{137, true, 120000, "begun", "Exit code 137\nCommand timed out after 2m 0s\nbegun"},
		{137, true, 300, "", "Exit code 137\nCommand timed out after 300ms"},
		{137, true, 0, "", "Exit code 137\nCommand timed out"},
		{0, true, 2000, "", "Command timed out after 2s"},
		{0, false, 0, "", "Command failed with no output"},
	} {
		if got := FailedCommandText(tc.code, tc.timedOut, tc.timeoutMs, tc.out); got != tc.want {
			t.Errorf("FailedCommandText(%d, %v, %d, %q) = %q, want %q", tc.code, tc.timedOut, tc.timeoutMs, tc.out, got, tc.want)
		}
	}
}

func TestCCDuration(t *testing.T) {
	for ms, want := range map[int64]string{
		1000: "1s", 1999: "1s", 59999: "59s", 60000: "1m 0s", 90000: "1m 30s", 119600: "2m 0s",
		600000: "10m 0s", 3600000: "1h 0m 0s", 3725000: "1h 2m 5s", 90000000: "1d 1h 0m",
	} {
		if got := ccDuration(ms); got != want {
			t.Errorf("ccDuration(%d) = %q, want %q", ms, got, want)
		}
	}
}
