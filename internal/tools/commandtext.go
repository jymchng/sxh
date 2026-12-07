package tools

import (
	"fmt"
	"math"
	"strings"
)

// ExitCodeText is the first line of a failed command's result, as Claude
// Code 2.1.337 writes it: "Exit code 143".
func ExitCodeText(code int) string { return fmt.Sprintf("Exit code %d", code) }

// TimedOutText is the line of a command stopped at its timeout, as
// Claude Code 2.1.337 writes it: "Command timed out after 1m 30s"
// ("300ms" below one second).
func TimedOutText(timeoutMs int64) string {
	if timeoutMs <= 0 {
		return "Command timed out"
	}
	if timeoutMs < 1000 {
		return fmt.Sprintf("Command timed out after %dms", timeoutMs)
	}
	return "Command timed out after " + ccDuration(timeoutMs)
}

// FailedCommandText is the model-facing result of a failed command, as
// Claude Code 2.1.337's Bash tool writes it: "Exit code N", the timeout
// line when the command was stopped at its timeout, then the output.
// It is never empty: the Anthropic API rejects an empty error result.
// It serves the shell tool and the replay of a stored result that has
// no text (exit_code, timed_out and timeout_ms are stored with it).
func FailedCommandText(code int, timedOut bool, timeoutMs int64, output string) string {
	var lines []string
	if code != 0 {
		lines = append(lines, ExitCodeText(code))
	}
	if timedOut {
		lines = append(lines, TimedOutText(timeoutMs))
	}
	if output = strings.Trim(output, "\n"); strings.TrimSpace(output) != "" {
		lines = append(lines, output)
	}
	if len(lines) == 0 {
		return "Command failed with no output" // Claude Code's fallback
	}
	return strings.Join(lines, "\n")
}

// ccDuration is Claude Code's duration format (its Mn, without
// options): "45s", "1m 30s", "2m 0s", "1h 0m 5s", "2d 3h 4m".
func ccDuration(ms int64) string {
	if ms < 60000 {
		return fmt.Sprintf("%ds", ms/1000)
	}
	d := ms / 86400000
	h := ms % 86400000 / 3600000
	m := ms % 3600000 / 60000
	s := int64(math.Round(float64(ms%60000) / 1000))
	if s == 60 {
		s, m = 0, m+1
	}
	if m == 60 {
		m, h = 0, h+1
	}
	if h == 24 {
		h, d = 0, d+1
	}
	switch {
	case d > 0:
		return fmt.Sprintf("%dd %dh %dm", d, h, m)
	case h > 0:
		return fmt.Sprintf("%dh %dm %ds", h, m, s)
	case m > 0:
		return fmt.Sprintf("%dm %ds", m, s)
	}
	return fmt.Sprintf("%ds", s)
}
