package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// daemonLogSize is the size of the daemon's log before a start (0 when
// there is none): what the daemon writes while it starts comes after.
func daemonLogSize(dataDir string) int64 {
	if dataDir == "" {
		return 0
	}
	st, err := os.Stat(filepath.Join(dataDir, sxhhome.DaemonLogFile))
	if err != nil {
		return 0
	}
	return st.Size()
}

// startFailure is the text of a failed daemon start. A daemon that
// gave up while starting (a settings file it refuses, such as a
// "sandbox" setting it cannot read) wrote its reason to its log as
// "sxh-daemon: <reason>": that reason is put before the pointer to the
// log, so the user is told why and not only where to look.
func startFailure(err error, logFrom int64) string {
	var se *daemonlink.StartError
	if !errors.As(err, &se) || se.Log == "" {
		return err.Error()
	}
	why := daemonReasons(se.Log, logFrom)
	if why == "" {
		return err.Error()
	}
	msg := se.Err.Error() + ":\n" + why
	if se.Hint != "" {
		msg += "\n" + se.Hint
	}
	return msg
}

// daemonReasons are the "sxh-daemon: " lines the daemon wrote to its
// log from offset from on, without that prefix, at most the last three.
func daemonReasons(logPath string, from int64) string {
	f, err := os.Open(logPath)
	if err != nil {
		return ""
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || st.Size() < from {
		from = 0 // the log was replaced meanwhile
	}
	if _, err := f.Seek(from, io.SeekStart); err != nil {
		return ""
	}
	b, err := io.ReadAll(io.LimitReader(f, 64<<10))
	if err != nil {
		return ""
	}
	var out []string
	for _, line := range strings.Split(string(b), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "sxh-daemon: "); ok && rest != "" {
			// The daemon's command line names the area again before a
			// settings error that already starts with it.
			for strings.HasPrefix(rest, "config: config: ") {
				rest = strings.TrimPrefix(rest, "config: ")
			}
			out = append(out, rest)
		}
	}
	if len(out) > 3 {
		out = out[len(out)-3:]
	}
	return strings.Join(out, "\n")
}
