package extmodule

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/hooks"
)

// Live skill and command reload (OWN-063, OWN-064), as Claude Code
// 2.1.337's skillChangeDetector (bundle-2.1.337.js; docs/cc-parity/
// knowledge/07-skills-and-plugins.md "skill watcher"): the folders of
// Claude Code's watch list (`me()`, skillWatchRoots) of every workspace
// with sessions are watched; a change is debounced (reloadDebounce
// 300 ms), ConfigChange hooks with source "skills" run once for the
// batch with its first path and may block the reload (the lists in
// effect stay until a later change they accept or /reload-skills), and
// then the folders are read again (skills_hold.go) and the sessions
// whose skills, commands or agents changed get extensions.reloaded
// {reason: "files_changed"}: the TUI's "/" menu reads commands.list
// again and its "@" list the agents.
//
// One watcher serves the daemon (one inotify instance): the system's
// file notifications (fsnotify) over each folder and its folders two
// levels down (Claude Code's depth 2), and polling when notifications
// cannot be had. Only the folders that exist are watched; the list is
// looked at again every skillWatchResync (Claude Code: on a keystroke,
// at most every 2 s): a folder that appears with files in it is watched
// from then on once ConfigChange hooks let it, and counts as a change,
// as Claude Code's "look for new folders" (`Ee()`); a watched folder
// removed and created again counts as a change. The watched list only
// grows while the workspace has sessions.

// ReasonFilesChanged is the extensions.reloaded reason of a change of
// skill or command files on disk; ReasonSkillsActivated the one of
// skills that a file of the session brought in (paths, nested folders).
const (
	ReasonFilesChanged    = "files_changed"
	ReasonSkillsActivated = "skills_activated"
)

// The watcher's timings: the folder list is recomputed (and, polling,
// the files compared) every skillWatchResync; a change is applied once
// no other came for skillReloadDebounce.
var (
	skillWatchResync    = time.Second
	skillReloadDebounce = 300 * time.Millisecond
	// skillWatchDepth is how many folder levels under a skills or
	// commands folder are watched (Claude Code's chokidar depth 2).
	skillWatchDepth = 2
)

// skillWatcher watches the skill and command folders of the workspaces
// with sessions.
type skillWatcher struct {
	m       *Module
	mu      sync.Mutex
	wss     map[string]*skillWatchWS
	running bool
	stop    chan struct{}
	done    chan struct{}
	found   chan foundRoot
	// applying serializes the reloads of one workspace.
	applying map[string]*sync.Mutex
	wg       sync.WaitGroup
	// ctx ends the reloads in flight when the module closes.
	ctx    context.Context
	cancel context.CancelFunc
}

// skillWatchWS is one watched workspace.
type skillWatchWS struct {
	sids map[string]bool
	// configRoot marks the sessions with a project configuration root:
	// no main-checkout fallback for them.
	configRoot map[string]bool
	// roots are the folders watched, in the order first seen (the list
	// only grows); present those of them that exist now.
	roots   []string
	watched map[string]bool
	present map[string]bool
	// asking are new folders whose ConfigChange gate runs; refused those
	// the hooks kept out (never asked about again, as Claude Code).
	asking  map[string]bool
	refused map[string]bool
	looked  bool // the first look was taken
	pending []string
	due     time.Time
	files   map[string]fileState // polling: the files seen
}

type skillChange struct {
	ws    string
	paths []string
}

// foundRoot is the ConfigChange answer on a new folder.
type foundRoot struct {
	ws, root string
	ok       bool
}

// ensureSkillWatch makes the watcher follow a session of a workspace.
func (m *Module) ensureSkillWatch(workspace, sessionID string, configRoot bool) {
	if workspace == "" || sessionID == "" {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	if m.skillW == nil {
		ctx, cancel := context.WithCancel(context.Background())
		m.skillW = &skillWatcher{m: m, wss: map[string]*skillWatchWS{}, applying: map[string]*sync.Mutex{},
			found: make(chan foundRoot, 64), ctx: ctx, cancel: cancel}
	}
	w := m.skillW
	m.mu.Unlock()
	w.mu.Lock()
	defer w.mu.Unlock()
	ws := w.wss[workspace]
	if ws != nil && ws.sids[sessionID] && ws.configRoot[sessionID] == configRoot && w.running {
		return
	}
	// A session whose folder changed (--project-config-root, a new
	// workspace) leaves the old one: Claude Code re-targets its watcher.
	for name, other := range w.wss {
		if name != workspace {
			delete(other.sids, sessionID)
		}
	}
	if ws == nil {
		ws = &skillWatchWS{sids: map[string]bool{}, configRoot: map[string]bool{}, watched: map[string]bool{},
			present: map[string]bool{}, asking: map[string]bool{}, refused: map[string]bool{}}
		w.wss[workspace] = ws
	}
	ws.sids[sessionID] = true
	ws.configRoot[sessionID] = configRoot
	if !w.running {
		w.running = true
		w.stop, w.done = make(chan struct{}), make(chan struct{})
		go w.loop(w.stop, w.done)
	}
}

// dropSkillWatch stops following an ended session; a workspace without
// sessions is no longer watched, and the watcher ends with the last.
func (m *Module) dropSkillWatch(sessionID string) {
	m.mu.Lock()
	w := m.skillW
	delete(m.skillSeen, sessionID)
	delete(m.sandboxSeen, sessionID)
	delete(m.nestedWithheld, sessionID)
	m.mu.Unlock()
	if w == nil {
		return
	}
	w.mu.Lock()
	for _, ws := range w.wss {
		delete(ws.sids, sessionID)
		delete(ws.configRoot, sessionID)
	}
	w.mu.Unlock()
}

// closeSkillWatch ends the watcher and waits for its reloads.
func (m *Module) closeSkillWatch() {
	m.mu.Lock()
	w := m.skillW
	m.mu.Unlock()
	if w == nil {
		return
	}
	w.mu.Lock()
	stop, done, running := w.stop, w.done, w.running
	w.running = false
	w.mu.Unlock()
	w.cancel()
	if running {
		close(stop)
		<-done
	}
	w.wg.Wait()
}

// skillWatchRoots lists the folders Claude Code 2.1.337 watches for a
// workspace (`me()`), in its order, with sxh's .sxh twin of each
// project folder: the user's skills folder and its synced folder, the
// user's commands; the project's skills (the workspace's own, or its
// project configuration root's) and, in a linked git worktree whose
// root has no such folder and when no session uses a configuration
// root, the main checkout's; the project's commands; the user's and the
// project's agents; each added directory's skills. Not the managed
// folder, the folders above the workspace, nested folders, nor an added
// directory's commands. Whether each exists is sync's business.
func (m *Module) skillWatchRoots(ctx context.Context, workspace string, sids []string, worktreeFallback bool) []string {
	var out []string
	add := func(dirs ...string) {
		for _, d := range dirs {
			if d == "" {
				continue
			}
			d = filepath.Clean(d)
			if !slices.Contains(out, d) {
				out = append(out, d)
			}
		}
	}
	if m.userDir != "" {
		add(filepath.Join(m.userDir, "skills"), filepath.Join(m.userDir, "skills", extensions.SyncedDir),
			filepath.Join(m.userDir, "commands"))
	}
	twin := func(kind string) []string {
		return []string{filepath.Join(workspace, ".sxh", kind), filepath.Join(workspace, ".claude", kind)}
	}
	add(twin("skills")...)
	if worktreeFallback {
		for _, d := range extensions.WorktreeFallbackDirs(workspace, "skills") {
			add(d.Dir)
		}
	}
	add(twin("commands")...)
	add(m.userAgentsDir())
	add(twin("agents")...)
	for _, sid := range sids {
		if sess, err := m.app.SessionGet(ctx, sid); err == nil {
			for _, d := range sessionDirs(sess.Config) {
				add(filepath.Join(d, ".sxh", "skills"), filepath.Join(d, ".claude", "skills"))
			}
		}
	}
	return out
}

// userAgentsDir is the user's agents folder.
func (m *Module) userAgentsDir() string {
	if am := m.app.Agents(); am != nil {
		return am.UserDir()
	}
	if d := m.cfg.Agents.UserDir; d != "" {
		return d
	}
	return agents.UserAgentsDir()
}

// loop is the watcher's goroutine.
func (w *skillWatcher) loop(stop, done chan struct{}) {
	defer close(done)
	var fw *fsnotify.Watcher
	if !w.m.SkillWatchPoll {
		if f, err := fsnotify.NewWatcher(); err == nil {
			fw = f
		}
	}
	closeFW := func() {
		if fw != nil {
			_ = fw.Close()
			fw = nil
		}
	}
	defer closeFW()
	dirs := map[string]bool{}
	resync := time.NewTicker(skillWatchResync)
	defer resync.Stop()
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	var events chan fsnotify.Event
	var errs chan error
	arm := func() {
		w.mu.Lock()
		var next time.Time
		for _, ws := range w.wss {
			if len(ws.pending) > 0 && (next.IsZero() || ws.due.Before(next)) {
				next = ws.due
			}
		}
		w.mu.Unlock()
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		if !next.IsZero() {
			timer.Reset(max(time.Until(next), 0))
		}
	}
	resyncNow := func() bool {
		if !w.sync(fw, dirs) && fw != nil {
			// Notifications cannot be had (no inotify watch left, an
			// unsupported file system): poll from now on.
			closeFW()
			clear(dirs)
			w.baselinePoll()
		}
		if fw != nil {
			events, errs = fw.Events, fw.Errors
		} else {
			events, errs = nil, nil
			w.poll()
		}
		arm()
		w.mu.Lock()
		defer w.mu.Unlock()
		if len(w.wss) == 0 {
			w.running = false
			return false
		}
		return true
	}
	if fw == nil {
		w.baselinePoll()
	}
	if !resyncNow() {
		return
	}
	for {
		select {
		case <-stop:
			return
		case <-resync.C:
			if !resyncNow() {
				return
			}
		case ev, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			w.event(fw, dirs, ev)
			arm()
		case _, ok := <-errs:
			if !ok {
				errs = nil
			}
		case f := <-w.found:
			w.admit(fw, dirs, f)
			arm()
		case <-timer.C:
			w.fire()
			arm()
		}
	}
}

// sync looks at each workspace's folders again: a folder of the list
// that exists at the first look is watched; one that appears later with
// files in it is asked about (ConfigChange) and watched if let; a
// watched folder that was removed and is back counts as a change. It
// drops the workspaces without sessions and gives fsnotify the folders.
// False when a folder cannot be watched.
func (w *skillWatcher) sync(fw *fsnotify.Watcher, dirs map[string]bool) bool {
	w.mu.Lock()
	type item struct {
		name string
		sids []string
	}
	var list []item
	var gone []string
	for name, ws := range w.wss {
		if len(ws.sids) == 0 {
			delete(w.wss, name)
			gone = append(gone, name)
			continue
		}
		var sids []string
		for s := range ws.sids {
			sids = append(sids, s)
		}
		sort.Strings(sids)
		list = append(list, item{name, sids})
	}
	w.mu.Unlock()
	for _, name := range gone {
		w.m.dropHeld(name) // read afresh while nobody watches it
		w.m.dropHeldStyles(name)
	}
	want := map[string]bool{}
	for _, it := range list {
		// A session that ended (archived, completed, failed, gone)
		// leaves; a workspace without sessions goes at the next look.
		live := it.sids[:0]
		for _, sid := range it.sids {
			if sess, err := w.m.app.SessionGet(context.Background(), sid); err == nil && sess.Status != session.Archived && !sess.Closed() {
				live = append(live, sid)
				continue
			}
			w.mu.Lock()
			if ws := w.wss[it.name]; ws != nil {
				delete(ws.sids, sid)
				delete(ws.configRoot, sid)
			}
			w.mu.Unlock()
		}
		w.mu.Lock()
		ws := w.wss[it.name]
		fallback := false
		if ws != nil {
			for _, sid := range live {
				fallback = fallback || !ws.configRoot[sid]
			}
		}
		w.mu.Unlock()
		if ws == nil {
			continue
		}
		cands := w.m.skillWatchRoots(context.Background(), it.name, live, fallback)
		w.mu.Lock()
		known := append([]string(nil), ws.roots...)
		w.mu.Unlock()
		exists := map[string]bool{}
		for _, r := range append(known, cands...) {
			if _, done := exists[r]; !done {
				fi, err := os.Stat(r)
				exists[r] = err == nil && fi.IsDir()
			}
		}
		var appeared, ask []string
		w.mu.Lock()
		first := !ws.looked
		ws.looked = true
		for _, r := range cands {
			if ws.watched[r] || !exists[r] {
				continue
			}
			if first {
				ws.watched[r], ws.present[r] = true, true
				ws.roots = append(ws.roots, r)
				continue
			}
			if ws.refused[r] || ws.asking[r] || emptyDir(r) {
				continue // an empty folder is looked at again later
			}
			ws.asking[r] = true
			ask = append(ask, r)
		}
		for _, r := range ws.roots {
			if exists[r] && !ws.present[r] {
				appeared = append(appeared, r)
			}
			ws.present[r] = exists[r]
		}
		var watchNow []string
		for _, r := range ws.roots {
			if ws.present[r] {
				watchNow = append(watchNow, r)
			}
		}
		w.mu.Unlock()
		for _, r := range ask {
			w.askNew(it.name, r)
		}
		if len(appeared) > 0 {
			w.note(it.name, appeared...)
		}
		if fw != nil {
			for _, r := range watchNow {
				walkUnder(w.trash(), r, r, skillWatchDepth, func(d string) { want[d] = true }, func(string) {})
			}
		}
	}
	if fw == nil {
		return true
	}
	for d := range want {
		if dirs[d] {
			continue
		}
		if err := fw.Add(d); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return false
		}
		dirs[d] = true
	}
	for d := range dirs {
		if !want[d] {
			_ = fw.Remove(d)
			delete(dirs, d)
		}
	}
	return true
}

// emptyDir reports a folder with nothing in it (or unreadable).
func emptyDir(dir string) bool {
	f, err := os.Open(dir)
	if err != nil {
		return true
	}
	defer f.Close()
	names, _ := f.Readdirnames(1)
	return len(names) == 0
}

// askNew runs the ConfigChange hooks of source "skills" on a new folder
// before it is watched (Claude Code's "look for new folders" gates each
// one with its path); the answer comes back to the loop (admit).
func (w *skillWatcher) askNew(workspace, root string) {
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		ok := w.ctx.Err() == nil && !w.m.gateSkills(w.ctx, workspace, root)
		select {
		case w.found <- foundRoot{ws: workspace, root: root, ok: ok}:
		default:
			// The loop is gone or behind: the folder is asked about
			// again at a later look.
			w.mu.Lock()
			if ws := w.wss[workspace]; ws != nil {
				delete(ws.asking, root)
			}
			w.mu.Unlock()
		}
	}()
}

// admit watches a new folder the hooks let in, and counts it as a
// change (Claude Code reports the folder's path); a refused one is never
// watched.
func (w *skillWatcher) admit(fw *fsnotify.Watcher, dirs map[string]bool, f foundRoot) {
	w.mu.Lock()
	ws := w.wss[f.ws]
	if ws == nil {
		w.mu.Unlock()
		return
	}
	delete(ws.asking, f.root)
	if !f.ok {
		ws.refused[f.root] = true
		w.mu.Unlock()
		w.m.app.Logger().Debug("ConfigChange hook kept a new skill folder from being watched", "folder", f.root)
		return
	}
	if !ws.watched[f.root] {
		ws.watched[f.root] = true
		ws.roots = append(ws.roots, f.root)
	}
	ws.present[f.root] = true
	w.mu.Unlock()
	if fw != nil {
		walkUnder(w.trash(), f.root, f.root, skillWatchDepth, func(d string) {
			if !dirs[d] && fw.Add(d) == nil {
				dirs[d] = true
			}
		}, func(string) {})
	} else {
		// Polling: its files are the baseline from now on (the folder
		// itself is the change, as Claude Code reports it).
		base := map[string]fileState{}
		walkUnder(w.trash(), f.root, f.root, skillWatchDepth, func(string) {}, func(p string) { base[p] = statFile(p) })
		w.mu.Lock()
		if ws.files != nil {
			for p, st := range base {
				ws.files[p] = st
			}
		}
		w.mu.Unlock()
	}
	w.note(f.ws, f.root)
}

// owners lists the workspaces whose folders hold p.
func (w *skillWatcher) owners(p string) []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []string
	for name, ws := range w.wss {
		for _, r := range ws.roots {
			if p == r || strings.HasPrefix(p, r+string(filepath.Separator)) {
				out = append(out, name)
				break
			}
		}
	}
	return out
}

// relevant reports whether a path is a skill or command file (Claude
// Code ignores every file not ending in .md, and .git folders).
func relevantSkillPath(p string, dir bool) bool {
	for _, part := range strings.Split(p, string(filepath.Separator)) {
		if part == ".git" {
			return false
		}
	}
	return dir || strings.HasSuffix(p, ".md")
}

// event handles one notification. As Claude Code's watcher (chokidar
// add, change and unlink of files), a change names the .md file; a new
// folder is watched and its files count as added.
func (w *skillWatcher) event(fw *fsnotify.Watcher, dirs map[string]bool, ev fsnotify.Event) {
	p := filepath.Clean(ev.Name)
	owners := w.owners(p)
	if t := w.trash(); len(owners) == 0 || !relevantSkillPath(p, true) || p == t || strings.HasPrefix(p, t+string(filepath.Separator)) {
		return
	}
	fi, err := os.Stat(p)
	var changed []string
	switch {
	case err == nil && fi.IsDir():
		if !ev.Has(fsnotify.Create) {
			return
		}
		root := w.rootOf(owners, p)
		if root == "" {
			return
		}
		walkUnder(w.trash(), root, p, skillWatchDepth, func(d string) {
			if !dirs[d] && fw.Add(d) == nil {
				dirs[d] = true
			}
		}, func(f string) { changed = append(changed, f) })
	case err == nil:
		if !relevantSkillPath(p, false) {
			return
		}
		changed = []string{p}
	default:
		// Removed or renamed away: an .md file, or a folder (its files
		// are gone with it).
		delete(dirs, p)
		if strings.HasSuffix(p, ".md") || filepath.Ext(p) == "" || w.isRoot(owners, p) {
			changed = []string{p}
		}
	}
	for _, name := range owners {
		w.note(name, changed...)
	}
}

// trash is the user's skills/.trash folder, which Claude Code's watcher
// ignores.
func (w *skillWatcher) trash() string {
	if w.m.userDir == "" {
		return ""
	}
	return filepath.Join(w.m.userDir, "skills", ".trash")
}

// rootOf is the deepest watched folder of the workspaces holding p.
func (w *skillWatcher) rootOf(owners []string, p string) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	root := ""
	for _, name := range owners {
		if ws := w.wss[name]; ws != nil {
			for _, r := range ws.roots {
				if (p == r || strings.HasPrefix(p, r+string(filepath.Separator))) && len(r) > len(root) {
					root = r
				}
			}
		}
	}
	return root
}

func (w *skillWatcher) isRoot(owners []string, p string) bool {
	return w.rootOf(owners, p) == p
}

// walkUnder calls dir for each folder under start (start included) that
// lies at most depth levels under root, and file for each .md file in
// them.
func walkUnder(trash, root, start string, depth int, dir, file func(string)) {
	level := func(p string) int {
		rel, err := filepath.Rel(root, p)
		if err != nil || rel == "." {
			return 0
		}
		return strings.Count(rel, string(filepath.Separator)) + 1
	}
	_ = filepath.WalkDir(start, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if d.Name() == ".git" || level(p) > depth || p == trash {
				return filepath.SkipDir
			}
			dir(p)
			return nil
		}
		if relevantSkillPath(p, false) {
			file(p)
		}
		return nil
	})
}

// note queues changed paths of a workspace and (re)starts its debounce.
// The lists in effect stay (skills_hold.go) until the batch is applied.
func (w *skillWatcher) note(workspace string, paths ...string) {
	w.mu.Lock()
	ws := w.wss[workspace]
	if ws == nil || len(paths) == 0 {
		w.mu.Unlock()
		return
	}
	defer w.mu.Unlock()
	for _, p := range paths {
		dup := false
		for _, q := range ws.pending {
			if q == p {
				dup = true
				break
			}
		}
		if !dup {
			ws.pending = append(ws.pending, p)
		}
	}
	ws.due = time.Now().Add(skillReloadDebounce)
}

// fire applies the changes whose debounce ran out.
func (w *skillWatcher) fire() {
	now := time.Now()
	w.mu.Lock()
	var batches []skillChange
	for name, ws := range w.wss {
		if len(ws.pending) > 0 && !now.Before(ws.due) {
			batches = append(batches, skillChange{ws: name, paths: ws.pending})
			ws.pending = nil
		}
	}
	w.mu.Unlock()
	for _, b := range batches {
		w.apply(b)
	}
}

// apply runs a workspace's reload off the watcher's goroutine (hooks
// may take long), one at a time per workspace.
func (w *skillWatcher) apply(c skillChange) {
	w.mu.Lock()
	mu := w.applying[c.ws]
	if mu == nil {
		mu = &sync.Mutex{}
		w.applying[c.ws] = mu
	}
	w.wg.Add(1)
	w.mu.Unlock()
	go func() {
		defer w.wg.Done()
		mu.Lock()
		defer mu.Unlock()
		if w.ctx.Err() == nil {
			w.m.applySkillChange(w.ctx, c.ws, c.paths)
		}
	}()
}

// baselinePoll records the files of every folder (polling).
func (w *skillWatcher) baselinePoll() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, ws := range w.wss {
		ws.files = nil
	}
}

// poll compares each workspace's files with the last look.
func (w *skillWatcher) poll() {
	w.mu.Lock()
	type item struct {
		name  string
		roots []string
	}
	var list []item
	for name, ws := range w.wss {
		var roots []string
		for _, r := range ws.roots {
			if ws.present[r] {
				roots = append(roots, r)
			}
		}
		list = append(list, item{name, roots})
	}
	w.mu.Unlock()
	for _, it := range list {
		now := map[string]fileState{}
		for _, r := range it.roots {
			walkUnder(w.trash(), r, r, skillWatchDepth, func(string) {}, func(f string) { now[f] = statFile(f) })
		}
		var changed []string
		w.mu.Lock()
		ws := w.wss[it.name]
		if ws != nil && ws.files != nil {
			for p, st := range now {
				if before, ok := ws.files[p]; !ok || !before.mod.Equal(st.mod) || before.size != st.size {
					changed = append(changed, p)
				}
			}
			for p := range ws.files {
				if _, ok := now[p]; !ok {
					changed = append(changed, p)
				}
			}
		}
		if ws != nil {
			ws.files = now
		}
		w.mu.Unlock()
		sort.Strings(changed)
		if len(changed) > 0 {
			w.note(it.name, changed...)
		}
	}
}

// applySkillChange is the reload of a change: the ConfigChange gate,
// then the skills and commands of the folders take effect and the
// sessions whose lists changed are told.
func (m *Module) applySkillChange(ctx context.Context, workspace string, paths []string) {
	if len(paths) == 0 {
		return
	}
	if m.gateSkills(ctx, workspace, paths[0]) {
		// The folders stay as last read (skills_hold.go).
		m.app.Logger().Debug("ConfigChange hook blocked skill reload ("+strconv.Itoa(len(paths))+" paths)", "workspace", workspace)
		return
	}
	m.acceptSkills(ctx, workspace)
	m.checkSkillSessions(ctx, workspace, ReasonFilesChanged)
}

// gateSkills runs the ConfigChange hooks of source "skills" once per
// session of the workspace with the batch's first path; true when one
// blocks the reload (Claude Code: "ConfigChange hook blocked skill
// reload (N paths)").
func (m *Module) gateSkills(ctx context.Context, workspace, path string) bool {
	for _, sid := range m.skillSessions(workspace) {
		snap, err := m.view(ctx, sid, false)
		if err != nil || snap.off || len(hooks.Select(snap.hooks, hooks.ConfigChange, "skills")) == 0 {
			continue
		}
		res := m.run(ctx, snap, hookRun{log: sid}, hooks.ConfigChange, "skills", snap.workspace,
			hooks.Payload{SessionID: sid, Source: "skills", FilePath: path})
		if res.Blocked {
			return true
		}
	}
	return false
}

// skillSessions lists the sessions of a workspace (the snapshot's and
// the watcher's).
func (m *Module) skillSessions(workspace string) []string {
	set := map[string]bool{}
	for _, s := range m.sessionsOf(workspace) {
		set[s] = true
	}
	m.mu.Lock()
	w := m.skillW
	m.mu.Unlock()
	if w != nil {
		w.mu.Lock()
		if ws := w.wss[workspace]; ws != nil {
			for s := range ws.sids {
				set[s] = true
			}
		}
		w.mu.Unlock()
	}
	out := make([]string, 0, len(set))
	for s := range set {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// acceptSkills lets a workspace's folders be read again, as Claude
// Code's watcher clears its skill and command caches (T4) and its agent
// caches (KSe: the agent definitions, the markdown folders and, through
// Fpr, the plugins' agents), then reloads commands and agents
// (reloadCommandsAndAgents). sxh reads the agent files when it needs
// them; the plugin agents its sessions hold are read again.
func (m *Module) acceptSkills(ctx context.Context, workspace string) {
	m.dropHeld(workspace)
	m.invalidate(workspace)
	for _, sid := range m.skillSessions(workspace) {
		m.reloadPluginAgents(ctx, sid)
	}
}

// checkSkillSessions tells each session of a workspace whose skills or
// commands changed (checkSkillSession).
func (m *Module) checkSkillSessions(ctx context.Context, workspace, reason string) {
	for _, sid := range m.skillSessions(workspace) {
		m.checkSkillSession(ctx, sid, reason)
	}
}

// checkSkillSession sends extensions.reloaded {reason} to a session
// whose skills or commands (what commands.list and skills.list show)
// differ from the last look.
func (m *Module) checkSkillSession(ctx context.Context, sessionID, reason string) {
	sess, err := m.app.SessionGet(ctx, sessionID)
	if err != nil {
		return
	}
	snap := m.viewFor(ctx, sess.ID, sess.WorkspacePath, sess.Config, false)
	fp := m.skillListFP(sessionID, snap) + m.agentListFP(ctx, sessionID)
	m.mu.Lock()
	if m.skillSeen == nil {
		m.skillSeen = map[string]string{}
	}
	prev, ok := m.skillSeen[sessionID]
	m.skillSeen[sessionID] = fp
	closed := m.closed
	m.mu.Unlock()
	if closed || (ok && prev == fp) {
		return
	}
	m.app.Events().Ephemeral(ctx, sessionID, EventExtensionsReloaded, map[string]any{
		"reason": reason, "workspace": sess.WorkspacePath, "counts": countsOf(snap),
	})
}

// skillListFP is the fingerprint of what a session's lists show of its
// skills and commands.
func (m *Module) skillListFP(sessionID string, snap *snapshot) string {
	if snap == nil || snap.off {
		return "off"
	}
	h := sha256.New()
	put := func(parts ...string) {
		for _, p := range parts {
			h.Write([]byte(p))
			h.Write([]byte{0})
		}
		h.Write([]byte{1})
	}
	for _, s := range snap.skills {
		put("s", s.Name, s.Description, s.ArgumentHint, strconv.FormatBool(s.UserInvocable), strconv.FormatBool(s.DisableModelInvocation),
			strings.Join(s.Paths, ","), strconv.FormatBool(m.skillOffered(sessionID, s)), s.Override, string(s.Scope), s.Source, s.Path,
			s.MenuDescription, strings.Join(s.Aliases, ","), bodyHash(s.Body))
	}
	for _, c := range snap.commands {
		put("c", c.Name, c.Description, c.ArgumentHint, string(c.Scope), c.Source, c.Path, bodyHash(c.Body))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// agentListFP is the fingerprint of the agent types a session can use
// (the Agent tool's list, the "@" list); "" without the agents module.
func (m *Module) agentListFP(ctx context.Context, sessionID string) string {
	am := m.app.Agents()
	if am == nil {
		return ""
	}
	set, err := am.DefinitionsFor(ctx, sessionID)
	if err != nil {
		return ""
	}
	b, _ := json.Marshal(set.Definitions)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func bodyHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}
