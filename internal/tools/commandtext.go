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
	return CommandText(CommandOutcome{Failed: true, Code: code, TimedOut: timedOut, TimeoutMs: timeoutMs, Output: output})
}

// CommandOutcome is what the model-facing text of a shell command's
// result is made of.
type CommandOutcome struct {
	// Failed: the command failed (a nonzero exit code that is a failure,
	// or the timeout).
	Failed    bool
	Code      int
	TimedOut  bool
	TimeoutMs int64
	// Output is the command's output as written (stdout and stderr in
	// one stream, untrimmed).
	Output string
	// Violations are the sandbox's lines for what it refused while the
	// command ran ("deny network-outbound host:443 (host is not on the
	// allow list)").
	Violations []string
	// CwdResetTo is the directory the shell's working directory was
	// reset to after the command ("" when it was not).
	CwdResetTo string
}

// CwdResetText is Claude Code 2.1.337's note of a working directory
// reset: "Shell cwd was reset to /home/dev/proj".
func CwdResetText(dir string) string { return "Shell cwd was reset to " + dir }

// SandboxViolationsBlock is Claude Code 2.1.337's block of the sandbox's
// refusals during a command ("" without any).
func SandboxViolationsBlock(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return "<sandbox_violations>\n" + strings.Join(lines, "\n") + "\n</sandbox_violations>"
}

// CommandText is the model-facing text of a shell command's result, as
// Claude Code 2.1.337's Bash tool builds it.
//
// A success is the output without its leading blank lines and trailing
// white space, then the notes: "Shell cwd was reset to <dir>" and the
// <sandbox_violations> block. It may be empty (the adapters send
// "(<tool> completed with no output)").
//
// A failure is "Exit code N", then "Command timed out after <t>" when
// the command was stopped at its timeout, then the output as written and
// the <sandbox_violations> block, with trailing white space removed. It
// has no cwd note (Claude Code leaves it out of a failure) and is never
// empty.
func CommandText(o CommandOutcome) string {
	block := SandboxViolationsBlock(o.Violations)
	if !o.Failed {
		var notes []string
		if o.CwdResetTo != "" {
			notes = append(notes, CwdResetText(o.CwdResetTo))
		}
		if block != "" {
			notes = append(notes, block)
		}
		return joinNonEmpty(trimCommandOutput(o.Output), strings.TrimSpace(strings.Join(notes, "\n")))
	}
	out := o.Output
	if o.TimedOut {
		// Claude Code puts the timeout line at the head of the output.
		if out != "" {
			out = TimedOutText(o.TimeoutMs) + "\n" + out
		} else {
			out = TimedOutText(o.TimeoutMs)
		}
	}
	if block != "" {
		out += "\n" + block
	}
	var head string
	if o.Code != 0 {
		head = ExitCodeText(o.Code)
	}
	text := strings.TrimSpace(joinNonEmpty(head, out))
	if text == "" {
		return "Command failed with no output" // Claude Code's fallback
	}
	return text
}

// SpaceNULs is a command's output as the model gets it: a space for each
// NUL byte ("find -print0"). Some gateways refuse a request with one, and
// then every later request of the conversation (Claude Code 2.1.354,
// D354-65). The saved output keeps them.
func SpaceNULs(s string) string { return strings.ReplaceAll(s, "\x00", " ") }

// trimCommandOutput is Claude Code's reading of a successful command's
// output: leading blank lines and trailing white space removed; the
// indentation of the first line kept.
func trimCommandOutput(s string) string {
	s = strings.TrimRight(s, " \t\r\n\v\f")
	lead := len(s) - len(strings.TrimLeft(s, " \t\r\n\v\f"))
	if i := strings.LastIndexByte(s[:lead], '\n'); i >= 0 {
		s = s[i+1:]
	}
	return s
}

// joinNonEmpty joins the non-empty strings with newlines.
func joinNonEmpty(parts ...string) string {
	var keep []string
	for _, p := range parts {
		if p != "" {
			keep = append(keep, p)
		}
	}
	return strings.Join(keep, "\n")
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
