package extmodule

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/hooks"
)

// CwdChanged, FileChanged and DirectoryAdded hooks (Claude Code
// 2.1.337). FileChanged watches the files its matchers name (relative
// to the session's working directory) plus the paths CwdChanged and
// FileChanged hooks return in hookSpecificOutput.watchPaths, as Claude
// Code's chokidar watcher does (ignoreInitial, awaitWriteFinish
// {stabilityThreshold: 500, pollInterval: 200}, events add, change and
// unlink, a directory watched with its whole tree): sxh uses the
// system's file notifications (fsnotify) and polls only when they
// cannot be had (no inotify watch left, an unsupported file system).

// fileWatchInterval is how often the polling fallback checks the
// watched files.
var fileWatchInterval = 500 * time.Millisecond

// The watcher's timings: the watch list is recomputed every
// fileWatchResync (a hook change, a new working directory); a written
// file is reported once its size held for fileStableFor, checked every
// fileStablePoll (Claude Code's awaitWriteFinish).
var (
	fileWatchResync = time.Second
	fileStableFor   = 500 * time.Millisecond
	fileStablePoll  = 200 * time.Millisecond
)

// fileWatch is the FileChanged watcher of one session.
type fileWatch struct {
	mu      sync.Mutex
	dynamic []string // watchPaths returned by hooks
	stop    chan struct{}
}

// onShellCwdChanged runs CwdChanged hooks when the session's working
// directory changes; their watchPaths replace the FileChanged watch
// list.
func (m *Module) onShellCwdChanged(ctx context.Context, env events.Envelope) {
	var p struct {
		Cwd      string `json:"cwd"`
		Previous string `json:"previous"`
	}
	if json.Unmarshal(env.Payload, &p) != nil || p.Cwd == p.Previous {
		return
	}
	snap := m.sessionView(ctx, env.SessionID)
	if snap == nil || snap.off {
		return
	}
	if len(hooks.Select(snap.hooks, hooks.CwdChanged, "")) > 0 {
		old := p.Previous
		if old == "" {
			old = snap.workspace
		}
		res := m.run(ctx, snap, hookRun{log: env.SessionID, cannotBlock: "CwdChanged hooks cannot block"}, hooks.CwdChanged, "", p.Cwd, hooks.Payload{
			SessionID: env.SessionID, Cwd: p.Cwd, OldCwd: old, NewCwd: p.Cwd,
		})
		m.takeWatchPaths(env.SessionID, res)
		m.hookSystemMessages(env.SessionID, hooks.CwdChanged, res)
	}
	m.ensureFileWatch(env.SessionID, snap)
}

// takeWatchPaths replaces the dynamic watch list with the watchPaths of
// a dispatch, when a hook returned some.
func (m *Module) takeWatchPaths(sessionID string, res hooks.Result) {
	var paths []string
	set := false
	for _, o := range res.Outcomes {
		if o.WatchPaths != nil {
			set = true
			paths = append(paths, o.WatchPaths...)
		}
	}
	if !set {
		return
	}
	m.mu.Lock()
	w := m.fileWatches[sessionID]
	m.mu.Unlock()
	if w == nil {
		w = m.newFileWatch(sessionID)
	}
	w.mu.Lock()
	w.dynamic = paths
	w.mu.Unlock()
}

// hookSystemMessages shows the systemMessages and failures of non-tool
// hooks to the user (Claude Code's "<Event> hook error: ...").
func (m *Module) hookSystemMessages(sessionID, ev string, res hooks.Result) {
	var errs []string
	for _, o := range res.Outcomes {
		if o.SystemMessage != "" {
			m.app.Events().Ephemeral(context.Background(), sessionID, EventHookProgress, map[string]any{
				"event": ev, "state": "message", "status": o.SystemMessage,
			})
		}
		if o.ExitCode != 0 && o.Message != "" {
			errs = append(errs, o.Message)
		}
	}
	if len(errs) > 0 {
		m.app.Events().Ephemeral(context.Background(), sessionID, EventHookProgress, map[string]any{
			"event": ev, "state": "error", "status": ev + " hook error: " + strings.Join(errs, " · "),
		})
	}
}

// ensureFileWatch starts the session's FileChanged watcher when it has
// FileChanged hooks.
func (m *Module) ensureFileWatch(sessionID string, snap *snapshot) {
	if snap == nil || snap.off || !hasEvent(snap.hooks, hooks.FileChanged) {
		return
	}
	m.mu.Lock()
	w := m.fileWatches[sessionID]
	m.mu.Unlock()
	if w == nil {
		m.newFileWatch(sessionID)
	}
}

func hasEvent(list []hooks.Hook, ev string) bool {
	for _, h := range list {
		if h.Event == ev {
			return true
		}
	}
	return false
}

func (m *Module) newFileWatch(sessionID string) *fileWatch {
	m.mu.Lock()
	defer m.mu.Unlock()
	if w := m.fileWatches[sessionID]; w != nil {
		return w
	}
	if m.fileWatches == nil {
		m.fileWatches = map[string]*fileWatch{}
	}
	w := &fileWatch{stop: make(chan struct{})}
	m.fileWatches[sessionID] = w
	go m.watchFiles(sessionID, w)
	return w
}

// stopFileWatch ends a session's watcher.
func (m *Module) stopFileWatch(sessionID string) {
	m.mu.Lock()
	w := m.fileWatches[sessionID]
	delete(m.fileWatches, sessionID)
	m.mu.Unlock()
	if w != nil {
		close(w.stop)
	}
}

// fileState is what the watcher compares.
type fileState struct {
	exists bool
	mod    time.Time
	size   int64
}

func statFile(p string) fileState {
	fi, err := os.Stat(p)
	if err != nil {
		return fileState{}
	}
	return fileState{exists: true, mod: fi.ModTime(), size: fi.Size()}
}

// watchedPaths is the watch list of a session: each FileChanged
// matcher alternative (split on "|"; a relative name is taken from the
// working directory), and the hooks' watchPaths.
func (m *Module) watchedPaths(ctx context.Context, sessionID string, w *fileWatch) (map[string]bool, *snapshot, string) {
	snap := m.sessionView(ctx, sessionID)
	if snap == nil || snap.off {
		return nil, nil, ""
	}
	cwd := snap.workspace
	if sess, err := m.app.SessionGet(ctx, sessionID); err == nil {
		if c := sess.Config["shell.cwd"]; c != "" {
			cwd = c
		}
	}
	out := map[string]bool{}
	for _, h := range snap.hooks {
		if h.Event != hooks.FileChanged {
			continue
		}
		for _, alt := range strings.Split(h.Matcher, "|") {
			alt = strings.TrimSpace(alt)
			if alt == "" || alt == "*" {
				continue
			}
			if !filepath.IsAbs(alt) {
				alt = filepath.Join(cwd, alt)
			}
			out[filepath.Clean(alt)] = true
		}
	}
	w.mu.Lock()
	for _, p := range w.dynamic {
		if filepath.IsAbs(p) {
			out[filepath.Clean(p)] = true
		}
	}
	w.mu.Unlock()
	return out, snap, cwd
}

// watchFiles is the session's FileChanged watcher (see the top of the
// file); it falls back to pollFiles when notifications fail.
func (m *Module) watchFiles(sessionID string, w *fileWatch) {
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		m.pollFiles(sessionID, w)
		return
	}
	nw := &notifyWatch{m: m, sid: sessionID, fw: fw, known: map[string]bool{}, dirs: map[string]bool{}, pending: map[string]*pendingWrite{}}
	defer fw.Close()
	if !nw.sync() {
		fw.Close()
		m.pollFiles(sessionID, w)
		return
	}
	resync := time.NewTicker(fileWatchResync)
	defer resync.Stop()
	stable := time.NewTicker(fileStablePoll)
	defer stable.Stop()
	for {
		select {
		case <-w.stop:
			return
		case <-resync.C:
			if !nw.sync() {
				if nw.snap == nil {
					m.stopFileWatch(sessionID)
					return
				}
				fw.Close()
				m.pollFiles(sessionID, w)
				return
			}
		case <-stable.C:
			nw.settle(time.Now())
		case ev, ok := <-fw.Events:
			if !ok {
				return
			}
			nw.event(ev, time.Now())
		case _, ok := <-fw.Errors:
			if !ok {
				return
			}
		}
	}
}

// notifyWatch is the state of one session's notification watcher.
type notifyWatch struct {
	m       *Module
	sid     string
	fw      *fsnotify.Watcher
	targets map[string]bool // the watch list (files or directories)
	snap    *snapshot
	cwd     string
	known   map[string]bool // files seen to exist (add vs change)
	dirs    map[string]bool // directories given to fsnotify
	pending map[string]*pendingWrite
}

// pendingWrite is a written file waiting for its size to settle.
type pendingWrite struct {
	kind  string
	size  int64
	since time.Time
}

// sync recomputes the watch list and the directories watched; false
// when the session is gone or a directory cannot be watched.
func (n *notifyWatch) sync() bool {
	paths, snap, cwd := n.m.watchedPaths(context.Background(), n.sid, n.m.fileWatch(n.sid))
	if snap == nil {
		n.snap = nil
		return false
	}
	n.snap, n.cwd = snap, cwd
	want := map[string]bool{}
	for p := range paths {
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			_ = filepath.WalkDir(p, func(q string, d os.DirEntry, err error) error {
				if err != nil {
					return nil
				}
				if d.IsDir() {
					want[q] = true
				} else if !n.targets[p] {
					n.known[q] = true // ignoreInitial
				}
				return nil
			})
			continue
		}
		if !n.targets[p] {
			n.known[p] = statFile(p).exists
		}
		// A file is watched through the nearest directory that exists:
		// a save by rename and a later creation are both seen.
		for d := filepath.Dir(p); ; d = filepath.Dir(d) {
			if fi, err := os.Stat(d); err == nil && fi.IsDir() {
				want[d] = true
				break
			}
			if filepath.Dir(d) == d {
				break
			}
		}
	}
	for d := range want {
		if n.dirs[d] {
			continue
		}
		if err := n.fw.Add(d); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return false
		}
		n.dirs[d] = true
	}
	for d := range n.dirs {
		if !want[d] {
			_ = n.fw.Remove(d)
			delete(n.dirs, d)
		}
	}
	n.targets = paths
	return true
}

// covered reports whether p is a watched file or lies in a watched
// directory's tree.
func (n *notifyWatch) covered(p string) bool {
	if n.targets[p] {
		return true
	}
	for t := range n.targets {
		if strings.HasPrefix(p, t+string(filepath.Separator)) {
			if fi, err := os.Stat(t); err == nil && fi.IsDir() {
				return true
			}
		}
	}
	return false
}

// event handles one notification.
func (n *notifyWatch) event(ev fsnotify.Event, now time.Time) {
	p := filepath.Clean(ev.Name)
	fi, err := os.Stat(p)
	exists := err == nil
	if exists && fi.IsDir() {
		if ev.Has(fsnotify.Create) {
			// A new directory: inside a watched tree its files are
			// additions; above a watched file it may hold it.
			if n.covered(p) {
				_ = filepath.WalkDir(p, func(q string, d os.DirEntry, err error) error {
					if err == nil && !d.IsDir() {
						n.wrote(q, d, now)
					}
					return nil
				})
			}
			n.sync()
		}
		return
	}
	if !n.covered(p) {
		return
	}
	if !exists {
		delete(n.pending, p)
		if n.known[p] {
			n.known[p] = false
			n.fire(p, "unlink")
		}
		return
	}
	if ev.Has(fsnotify.Create) || ev.Has(fsnotify.Write) || ev.Has(fsnotify.Rename) {
		n.wrote(p, nil, now)
	}
}

// wrote starts (or restarts) the wait for p's size to settle.
func (n *notifyWatch) wrote(p string, _ os.DirEntry, now time.Time) {
	size := int64(-1)
	if fi, err := os.Stat(p); err == nil {
		size = fi.Size()
	}
	if pw := n.pending[p]; pw != nil {
		if pw.size != size {
			pw.size, pw.since = size, now
		}
		return
	}
	kind := "add"
	if n.known[p] {
		kind = "change"
	}
	n.pending[p] = &pendingWrite{kind: kind, size: size, since: now}
}

// settle reports the written files whose size held for fileStableFor.
func (n *notifyWatch) settle(now time.Time) {
	for p, pw := range n.pending {
		fi, err := os.Stat(p)
		if err != nil {
			delete(n.pending, p)
			continue
		}
		if fi.Size() != pw.size {
			pw.size, pw.since = fi.Size(), now
			continue
		}
		if now.Sub(pw.since) < fileStableFor {
			continue
		}
		delete(n.pending, p)
		n.known[p] = true
		n.fire(p, pw.kind)
	}
}

func (n *notifyWatch) fire(p, kind string) {
	if n.snap == nil {
		return
	}
	n.m.fileChanged(context.Background(), n.sid, n.snap, n.cwd, p, kind)
}

// fileWatch returns a session's watcher state.
func (m *Module) fileWatch(sessionID string) *fileWatch {
	m.mu.Lock()
	defer m.mu.Unlock()
	if w := m.fileWatches[sessionID]; w != nil {
		return w
	}
	return &fileWatch{}
}

// fileChanged runs the FileChanged hooks of one change (matcher: the
// file's base name).
func (m *Module) fileChanged(ctx context.Context, sessionID string, snap *snapshot, cwd, p, kind string) {
	base := filepath.Base(p)
	if len(hooks.Select(snap.hooks, hooks.FileChanged, p)) == 0 && len(hooks.Select(snap.hooks, hooks.FileChanged, base)) == 0 {
		return
	}
	res := m.run(ctx, snap, hookRun{log: sessionID, cannotBlock: "FileChanged hooks cannot block"}, hooks.FileChanged, base, cwd, hooks.Payload{
		SessionID: sessionID, Cwd: cwd, FilePath: p, Event: kind,
	})
	m.takeWatchPaths(sessionID, res)
	m.hookSystemMessages(sessionID, hooks.FileChanged, res)
}

// pollFiles is the fallback watcher: it polls the watched files and
// runs FileChanged hooks on a change, an addition or a removal.
func (m *Module) pollFiles(sessionID string, w *fileWatch) {
	ctx := context.Background()
	seen := map[string]fileState{}
	first := true
	t := time.NewTicker(fileWatchInterval)
	defer t.Stop()
	for {
		paths, snap, cwd := m.watchedPaths(ctx, sessionID, w)
		if snap == nil {
			m.stopFileWatch(sessionID)
			return
		}
		for p := range paths {
			now := statFile(p)
			before, known := seen[p]
			seen[p] = now
			if first || !known {
				continue // ignoreInitial: the state when watching starts
			}
			kind := ""
			switch {
			case !before.exists && now.exists:
				kind = "add"
			case before.exists && !now.exists:
				kind = "unlink"
			case now.exists && (!now.mod.Equal(before.mod) || now.size != before.size):
				kind = "change"
			}
			if kind == "" {
				continue
			}
			m.fileChanged(ctx, sessionID, snap, cwd, p, kind)
		}
		for p := range seen {
			if !paths[p] {
				delete(seen, p)
			}
		}
		first = false
		select {
		case <-w.stop:
			return
		case <-t.C:
		}
	}
}

// onRootsChanged runs DirectoryAdded hooks after /add-dir (source
// "slash_command"): their systemMessages reach the model as context,
// and failures are counted for it.
func (m *Module) onRootsChanged(ctx context.Context, env events.Envelope) {
	var p struct {
		Added string `json:"added"`
		By    string `json:"by"`
	}
	if json.Unmarshal(env.Payload, &p) != nil || p.Added == "" {
		return
	}
	snap := m.sessionView(ctx, env.SessionID)
	source := "slash_command"
	if snap == nil || snap.off || len(hooks.Select(snap.hooks, hooks.DirectoryAdded, source)) == 0 {
		return
	}
	res := m.run(ctx, snap, hookRun{log: env.SessionID, cannotBlock: "DirectoryAdded hooks cannot block"}, hooks.DirectoryAdded, source, snap.workspace, hooks.Payload{
		SessionID: env.SessionID, Directory: p.Added, Source: source,
	})
	var notes []string
	failed := 0
	for _, o := range res.Outcomes {
		if o.SystemMessage != "" {
			notes = append(notes, "DirectoryAdded hook: "+clipText(o.SystemMessage, 2000))
		}
		if o.ExitCode != 0 {
			failed++
		}
	}
	if failed > 0 {
		notes = append(notes, strconv.Itoa(failed)+" DirectoryAdded hook(s) failed; output is in the debug log, not shown here")
	}
	m.addHookNotes(env.SessionID, notes...)
}

// addHookNotes queues texts for the session's next model call.
func (m *Module) addHookNotes(sessionID string, texts ...string) {
	if len(texts) == 0 {
		return
	}
	m.mu.Lock()
	if m.modelNotes == nil {
		m.modelNotes = map[string][]string{}
	}
	m.modelNotes[sessionID] = append(m.modelNotes[sessionID], texts...)
	m.mu.Unlock()
}

// registerFileHooks wires the events of this file.
func (m *Module) registerFileHooks(on func(string, application.EventListener)) {
	on(event.ShellCwdChanged, m.onShellCwdChanged)
	on(event.WorkspaceRootsChanged, m.onRootsChanged)
	on(event.MessageCreated, m.onMessageCreated)
}

// onMessageCreated runs MessageDisplay hooks on a completed assistant
// message (Claude Code's SDK behaviour: once per message, index 0,
// final, the whole text as delta): a displayContent replaces the text on
// screen only (hook.message_display); an error or a non-zero exit keeps
// the original.
func (m *Module) onMessageCreated(ctx context.Context, env events.Envelope) {
	var p struct {
		ItemID string `json:"item_id"`
		TurnID string `json:"turn_id"`
		Type   string `json:"type"`
	}
	if json.Unmarshal(env.Payload, &p) != nil || p.Type != string(conversation.AssistantMessage) || p.ItemID == "" {
		return
	}
	snap := m.sessionView(ctx, env.SessionID)
	if snap == nil || snap.off || len(hooks.Select(snap.hooks, hooks.MessageDisplay, "")) == 0 {
		return
	}
	it, err := m.app.ConversationGet(ctx, p.ItemID)
	if err != nil {
		return
	}
	var c struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(it.Content, &c) != nil || strings.TrimSpace(c.Text) == "" {
		return
	}
	index, final := 0, true
	res := m.run(ctx, snap, hookRun{log: env.SessionID, turnID: p.TurnID, cannotBlock: "MessageDisplay hooks cannot block"}, hooks.MessageDisplay, "", snap.workspace, hooks.Payload{
		SessionID: env.SessionID, TurnID: p.TurnID, MessageID: p.ItemID, Index: &index, Final: &final, Delta: &c.Text,
	})
	var display *string
	for _, o := range res.Outcomes {
		if o.ExitCode == 0 && o.DisplayContent != nil {
			display = o.DisplayContent
		}
	}
	if display == nil || *display == c.Text {
		return
	}
	if err := m.app.Events().Durable(context.WithoutCancel(ctx), env.SessionID, EventHookMessageDisplay, map[string]any{
		"item_id": p.ItemID, "turn_id": p.TurnID, "display_content": *display,
	}); err != nil {
		m.app.Logger().Warn("extensions: hook.message_display not recorded", "err", err)
	}
}
