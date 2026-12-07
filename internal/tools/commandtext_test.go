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
		{143, true, 1000, "begun\nerr-begun\n", "Exit code 143\nCommand timed out after 1s\nbegun\nerr-begun"}, // captured
		{4, false, 0, "out-text\nerr-text\n", "Exit code 4\nout-text\nerr-text"},                               // captured
		{1, false, 0, "\n\n  indented\n", "Exit code 1\n\n\n  indented"},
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

// TOOL-87: the result text of a command, success and failure, with the
// notes Claude Code 2.1.337 adds.
func TestCommandText(t *testing.T) {
	viol := []string{"deny network-outbound example.com:443 (host is not on the allow list)"}
	block := "<sandbox_violations>\n" + viol[0] + "\n</sandbox_violations>"
	for _, tc := range []struct {
		name string
		o    CommandOutcome
		want string
	}{
		{"quiet success", CommandOutcome{}, ""},
		{"success trimmed", CommandOutcome{Output: "\n \n  a\n b \n\n"}, "  a\n b"},
		{"success with cwd reset", CommandOutcome{Output: "x\n", CwdResetTo: "/w"}, "x\nShell cwd was reset to /w"},
		{"quiet success with cwd reset", CommandOutcome{CwdResetTo: "/w"}, "Shell cwd was reset to /w"},
		{"success with violations", CommandOutcome{Output: "x\n", CwdResetTo: "/w", Violations: viol}, "x\nShell cwd was reset to /w\n" + block},
		{"failure leaves out the cwd note", CommandOutcome{Failed: true, Code: 2, Output: "e\n", CwdResetTo: "/w"}, "Exit code 2\ne"},
		{"failure with violations", CommandOutcome{Failed: true, Code: 6, Output: "curl: (6)\n", Violations: viol}, "Exit code 6\ncurl: (6)\n\n" + block},
		{"quiet failure with violations", CommandOutcome{Failed: true, Code: 6, Violations: viol}, "Exit code 6\n\n" + block},
	} {
		if got := CommandText(tc.o); got != tc.want {
			t.Errorf("%s: CommandText = %q, want %q", tc.name, got, tc.want)
		}
	}
}
