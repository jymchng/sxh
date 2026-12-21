package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// serverLog is the JSONL log of one server, as Claude Code writes
// ~/.cache/claude-cli-nodejs/<cwd slug>/mcp-logs-<server>/<start>.jsonl:
// one object per line, {"debug": msg} for connection events and
// stderr lines and {"error": msg} for failures, with "timestamp"
// (RFC 3339, milliseconds, UTC) and "cwd". The file is opened on the
// first line; a write error drops the line (a log never fails a
// connection).
type serverLog struct {
	path string
	cwd  string

	mu sync.Mutex
	f  *os.File
}

// serverLogPath is where a server's log goes: <root>/<cwd slug>/
// mcp-logs-<server>/<start>.jsonl, the slug being the folder with
// every character outside [A-Za-z0-9] made "-" and the server name
// with ":" made "-" (Claude Code's layout).
func serverLogPath(root, cwd, server string, start time.Time) string {
	stamp := strings.NewReplacer(":", "-", ".", "-").Replace(start.UTC().Format("2006-01-02T15:04:05.000Z"))
	return filepath.Join(root, logSlug(cwd), "mcp-logs-"+logSlug(server), stamp+".jsonl")
}

func logSlug(s string) string {
	b := []byte(s)
	for i, c := range b {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '.') {
			b[i] = '-'
		}
	}
	return string(b)
}

func (l *serverLog) write(kind, msg string) {
	if l == nil || l.path == "" {
		return
	}
	line, err := json.Marshal(map[string]string{
		kind:        msg,
		"timestamp": time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		"cwd":       l.cwd,
	})
	if err != nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		if err := os.MkdirAll(filepath.Dir(l.path), 0o700); err != nil {
			return
		}
		f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return
		}
		l.f = f
	}
	_, _ = l.f.Write(append(line, '\n'))
}

func (l *serverLog) debug(msg string) { l.write("debug", msg) }
func (l *serverLog) error(msg string) { l.write("error", msg) }

func (l *serverLog) close() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f != nil {
		_ = l.f.Close()
		l.f = nil
	}
}

// lineWriter splits a stream into lines for fn (the stderr of a stdio
// server); a partial last line waits for its end.
type lineWriter struct {
	mu   sync.Mutex
	buf  []byte
	line func(string)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	for {
		i := strings.IndexByte(string(w.buf), '\n')
		if i < 0 {
			break
		}
		if s := strings.TrimRight(string(w.buf[:i]), "\r"); strings.TrimSpace(s) != "" {
			w.line(s)
		}
		w.buf = w.buf[i+1:]
	}
	if len(w.buf) > stderrTail {
		w.line(string(w.buf))
		w.buf = nil
	}
	return len(p), nil
}

// flush hands a last line that has no line end to fn (the server
// ended, or was stopped, in the middle of a line).
func (w *lineWriter) flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if s := strings.TrimRight(string(w.buf), "\r"); strings.TrimSpace(s) != "" {
		w.line(s)
	}
	w.buf = nil
}

// DebugStderrLine is the debug log line of what a connected local
// server printed on its standard error (Claude Code 2.1.353, live:
// `<time> [DEBUG] MCP server "errsrv" Server stderr: probe-stderr: tool
// called`; the text after the time and the level). 2.1.352 wrote
// nothing for it. /debug's prompt tells the model to grep for "Server
// stderr:".
func DebugStderrLine(server, line string) string {
	return `MCP server "` + server + `" Server stderr: ` + line
}
