package main

import (
	"fmt"
	"github.com/sxh-io/sxh/internal/envx"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/sxhhome"
)

// debugLog is the launcher's debug log (-d, --debug [filter],
// --debug-file <path>, --debug-to-stderr). As in Claude Code the log
// goes to a file under the configuration directory
// (~/.sxh/debug/<time>-<pid>.txt, with a `latest` link) unless
// --debug-file or CLAUDE_CODE_DEBUG_LOGS_DIR names one, and the filter chooses categories:
// `--debug=cli,session` logs only those, `--debug='!events'` everything
// but those. The launcher's categories are cli, daemon, session,
// settings and events (print mode). A nil *debugLog logs nothing.
type debugLog struct {
	filter debugFilter
	path   string
	stderr bool
	// quiet: -p, where Claude Code does not say where the log is.
	quiet bool

	mu sync.Mutex
	f  *os.File
}

// debugFilter is a parsed --debug value.
type debugFilter struct {
	only, not map[string]bool
}

func parseDebugFilter(v string) debugFilter {
	var f debugFilter
	for _, part := range strings.Split(v, ",") {
		part = strings.ToLower(strings.TrimSpace(part))
		switch {
		case part == "":
		case strings.HasPrefix(part, "!"):
			if f.not == nil {
				f.not = map[string]bool{}
			}
			f.not[part[1:]] = true
		default:
			if f.only == nil {
				f.only = map[string]bool{}
			}
			f.only[part] = true
		}
	}
	return f
}

func (f debugFilter) allows(category string) bool {
	if f.not[category] {
		return false
	}
	return f.only == nil || f.only[category]
}

// open creates the log file and says where it is, as Claude Code does.
func (d *debugLog) open(configDir string) error {
	if d == nil || d.stderr {
		return nil
	}
	path := d.path
	if path == "" {
		dir := filepath.Join(configDir, sxhhome.DebugDir)
		name := fmt.Sprintf("%s-%d.txt", time.Now().Format("20060102-150405"), os.Getpid())
		path = filepath.Join(dir, name)
		// CLAUDE_CODE_DEBUG_LOGS_DIR (SXH_DEBUG_LOGS_DIR) is, despite
		// its name, the path of the log file (Claude Code 2.1.337
		// logPath(); live 2.1.346: the file is written there, with a
		// `latest` link beside it).
		if file := strings.TrimSpace(envx.Get("CLAUDE_CODE_DEBUG_LOGS_DIR")); file != "" {
			path, dir = file, filepath.Dir(file)
			// A folder that exists gets the log inside it (2.1.337
			// resolveDirToFile: <dir>/<session id>.txt; sxh's client
			// names the file as in its own debug folder).
			if st, err := os.Stat(file); err == nil && st.IsDir() {
				path, dir = filepath.Join(file, name), file
			}
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		latest := filepath.Join(dir, "latest")
		_ = os.Remove(latest)
		_ = os.Symlink(path, latest)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	d.f, d.path = f, path
	if !d.quiet {
		fmt.Fprintln(os.Stderr, "Debug mode enabled")
		fmt.Fprintln(os.Stderr, "Logging to: "+path)
	}
	return nil
}

// logf writes one line: `<time> [DEBUG] [category] text`.
func (d *debugLog) logf(category, format string, args ...any) {
	if d == nil || !d.filter.allows(category) {
		return
	}
	line := fmt.Sprintf("%s [DEBUG] [%s] %s\n", time.Now().UTC().Format("2006-01-02T15:04:05.000Z"), category, fmt.Sprintf(format, args...))
	d.mu.Lock()
	defer d.mu.Unlock()
	switch {
	case d.stderr:
		_, _ = os.Stderr.WriteString(line)
	case d.f != nil:
		_, _ = d.f.WriteString(line)
	}
}

func sortStrings(s []string) { sort.Strings(s) }
