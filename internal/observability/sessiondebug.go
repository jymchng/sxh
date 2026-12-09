package observability

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Session debug logs (the bundled /debug skill, as Claude Code 2.1.337's
// /debug): once a session's debug log is on, every record of the
// daemon's logger that names the session ("session" or "session_id"
// attribute), at any level, is also written to the session's file as a
// line "<time> [LEVEL] message key=value ...". Records of other sessions
// and records without a session never go there.

var sessionLogs sync.Map // session id -> *sessionLog

type sessionLog struct {
	mu     sync.Mutex
	path   string
	f      *os.File
	failed bool
}

// EnableSessionDebug turns on the debug log of a session at path. The
// file (0600, appended to) is created by the first record, as Claude
// Code's. wasOn reports that it was already on.
func EnableSessionDebug(sessionID, path string) (wasOn bool, err error) {
	_, loaded := sessionLogs.LoadOrStore(sessionID, &sessionLog{path: path})
	return loaded, nil
}

func (l *sessionLog) write(line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		if l.failed {
			return
		}
		if err := os.MkdirAll(filepath.Dir(l.path), 0o700); err != nil {
			l.failed = true
			return
		}
		f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			l.failed = true
			return
		}
		l.f = f
	}
	_, _ = l.f.WriteString(line)
}

// SessionDebugOn reports whether a session's debug log is on.
func SessionDebugOn(sessionID string) bool {
	_, ok := sessionLogs.Load(sessionID)
	return ok
}

// DisableSessionDebug closes a session's debug log (the session ended).
func DisableSessionDebug(sessionID string) {
	if v, ok := sessionLogs.LoadAndDelete(sessionID); ok {
		l := v.(*sessionLog)
		l.mu.Lock()
		if l.f != nil {
			l.f.Close()
		}
		l.f, l.failed = nil, true
		l.mu.Unlock()
	}
}

func anySessionDebug() bool {
	on := false
	sessionLogs.Range(func(_, _ any) bool { on = true; return false })
	return on
}

// WithSessionDebug wraps a logger so that records naming a session with
// its debug log on are copied there.
func WithSessionDebug(l *slog.Logger) *slog.Logger {
	return slog.New(&sessionTee{base: l.Handler()})
}

type sessionTee struct {
	base    slog.Handler
	attrs   []slog.Attr
	groups  string
	session string
}

func (h *sessionTee) Enabled(ctx context.Context, lv slog.Level) bool {
	return h.base.Enabled(ctx, lv) || anySessionDebug()
}

func (h *sessionTee) Handle(ctx context.Context, r slog.Record) error {
	var err error
	if h.base.Enabled(ctx, r.Level) {
		err = h.base.Handle(ctx, r)
	}
	sid := h.session
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "session" || a.Key == "session_id" {
			sid = a.Value.String()
		}
		return true
	})
	if sid == "" {
		return err
	}
	v, ok := sessionLogs.Load(sid)
	if !ok {
		return err
	}
	var b strings.Builder
	t := r.Time
	if t.IsZero() {
		t = time.Now()
	}
	fmt.Fprintf(&b, "%s [%s] %s", t.UTC().Format("2006-01-02T15:04:05.000Z"), r.Level.String(), r.Message)
	for _, a := range h.attrs {
		fmt.Fprintf(&b, " %s=%v", a.Key, a.Value)
	}
	r.Attrs(func(a slog.Attr) bool {
		fmt.Fprintf(&b, " %s%s=%v", h.groups, a.Key, a.Value)
		return true
	})
	b.WriteByte('\n')
	v.(*sessionLog).write(b.String())
	return err
}

func (h *sessionTee) WithAttrs(attrs []slog.Attr) slog.Handler {
	c := *h
	c.base = h.base.WithAttrs(attrs)
	c.attrs = append(append([]slog.Attr(nil), h.attrs...), attrs...)
	for _, a := range attrs {
		if a.Key == "session" || a.Key == "session_id" {
			c.session = a.Value.String()
		}
	}
	return &c
}

func (h *sessionTee) WithGroup(name string) slog.Handler {
	c := *h
	c.base = h.base.WithGroup(name)
	c.groups = h.groups + name + "."
	return &c
}
