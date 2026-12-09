package sandbox

import (
	"bufio"
	"io"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
)

// The macOS monitor of sandbox violations, as Claude Code 2.1.337's
// (`log stream --predicate '(eventMessage ENDSWITH "<suffix>")' --style
// compact`): every deny rule of the Seatbelt profile carries a message
// that names the command's run and ends in the daemon's suffix, the
// kernel logs each refusal with it, and the lines read here become the
// violations "<process>(<pid>) deny(1) file-write-create /path".
//
// UNTESTED on a Mac, as the whole macOS backend: the parsing is tested
// on every platform.

// logTagPrefix opens the message of a profile's deny rules.
const logTagPrefix = "SXHRUN_"

// LogMonitorSupported reports whether violations are read from the
// system log (macOS).
func LogMonitorSupported() bool { return runtime.GOOS == "darwin" }

// logMessage is the message of the deny rules of one run.
func logMessage(tag, suffix string) string { return logTagPrefix + tag + "_END_" + suffix }

var (
	logTagRe  = regexp.MustCompile(`SXHRUN_(.+?)_END`)
	logLineRe = regexp.MustCompile(`Sandbox:\s+(.+)$`)
)

// ParseLogEntry reads one entry of the log stream: the refusal ("" when
// the entry is none, or one of the system's own that Claude Code leaves
// out) and the run it belongs to.
func ParseLogEntry(entry string) (line, tag string) {
	var deny, msg string
	for _, l := range strings.Split(entry, "\n") {
		if deny == "" && strings.Contains(l, "Sandbox:") && strings.Contains(l, "deny") {
			deny = l
		}
		if msg == "" && strings.HasPrefix(l, logTagPrefix) {
			msg = l
		}
	}
	m := logLineRe.FindStringSubmatch(strings.TrimRight(deny, "\r"))
	if m == nil {
		return "", ""
	}
	line = m[1]
	if strings.Contains(line, "mDNSResponder") || strings.Contains(line, "mach-lookup com.apple.diagnosticd") ||
		strings.Contains(line, "mach-lookup com.apple.analyticsd") {
		return "", ""
	}
	if t := logTagRe.FindStringSubmatch(msg); t != nil {
		tag = t[1]
	}
	// The message may close the refusal's own line.
	if i := strings.Index(line, " "+logTagPrefix); i >= 0 {
		if t := logTagRe.FindStringSubmatch(line[i:]); t != nil && tag == "" {
			tag = t[1]
		}
		line = line[:i]
	}
	return strings.TrimSpace(line), tag
}

// StartLogMonitor follows the system log for the refusals whose message
// ends in suffix and hands each to fn. stop ends it.
func StartLogMonitor(suffix string, fn func(line, tag string)) (stop func(), err error) {
	cmd := exec.Command("log", "stream", "--predicate", `(eventMessage ENDSWITH "`+suffix+`")`, "--style", "compact")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go func() {
		defer func() { _ = cmd.Wait() }()
		readLogEntries(out, fn)
	}()
	return func() { _ = cmd.Process.Kill() }, nil
}

// readLogEntries splits the stream into entries: an entry begins with a
// line that is not a continuation (the message follows the refusal on
// its own line).
func readLogEntries(r io.Reader, fn func(line, tag string)) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	var entry []string
	flush := func() {
		if len(entry) == 0 {
			return
		}
		if line, tag := ParseLogEntry(strings.Join(entry, "\n")); line != "" {
			fn(line, tag)
		}
		entry = nil
	}
	for sc.Scan() {
		l := sc.Text()
		if strings.HasPrefix(l, logTagPrefix) {
			entry = append(entry, l)
			flush()
			continue
		}
		if strings.Contains(l, "Sandbox:") {
			flush()
		}
		entry = append(entry, l)
		if strings.Contains(l, " "+logTagPrefix) {
			flush()
		}
	}
	flush()
}
