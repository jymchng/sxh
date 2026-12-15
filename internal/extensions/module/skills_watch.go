package extmodule

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/settings"
)

// Live skill and command reload (OWN-063), as Claude Code 2.1.337's
// skillChangeDetector (bundle-2.1.337.js; docs/cc-parity/knowledge/
// 07-skills-and-plugins.md "skill watcher"): the skill and command
// folders of every workspace with sessions are watched; a change is
// debounced (reloadDebounce 300 ms), ConfigChange hooks with source
// "skills" run once for the batch with its first path and may block the
// reload (the skills in effect stay until a later change they accept or
// /reload-skills), and the sessions whose skills or commands changed get
// extensions.reloaded {reason: "files_changed"}: the TUI's "/" menu
// reads commands.list again.
//
// One watcher serves the daemon (one inotify instance): the system's
// file notifications (fsnotify) over each folder and its folders two
// levels down (Claude Code's depth 2), and polling when notifications
// cannot be had. The folder list is computed again every
// skillWatchResync: a folder created later (~/.sxh/commands, a project's
// .claude/skills) is watched from then on and its files count as a
// change, as Claude Code's "look for new folders".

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
	changes chan skillChange
	// applying serializes the reloads of one workspace.
	applying map[string]*sync.Mutex
	wg       sync.WaitGroup
	// ctx ends the reloads in flight when the module closes.
	ctx    context.Context
	cancel context.CancelFunc
}

// skillWatchWS is one watched workspace.
type skillWatchWS struct {
	sids    map[string]bool
	roots   []string
	present map[string]bool // roots that exist
	pending []string
	due     time.Time
	files   map[string]fileState // polling: the files seen
}

type skillChange struct {
	ws    string
	paths []string
}

// skillPin holds the skills and commands in effect of a snapshot while
// ConfigChange hooks decide on a change (or after they blocked it);
// disk is the fingerprint of the folders' contents that was gated.
type skillPin struct {
	skills   []extensions.Skill
	commands []extensions.Command
	disk     string
}

// ensureSkillWatch makes the watcher follow a session of a workspace.
func (m *Module) ensureSkillWatch(workspace, sessionID string) {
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
			changes: make(chan skillChange, 64), ctx: ctx, cancel: cancel}
	}
	w := m.skillW
	m.mu.Unlock()
	w.mu.Lock()
	defer w.mu.Unlock()
	ws := w.wss[workspace]
	if ws != nil && ws.sids[sessionID] && w.running {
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
		ws = &skillWatchWS{sids: map[string]bool{}}
		w.wss[workspace] = ws
	}
	ws.sids[sessionID] = true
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
	delete(m.sessionCache, sessionID)
	m.mu.Unlock()
	if w == nil {
		return
	}
	w.mu.Lock()
	for _, ws := range w.wss {
		delete(ws.sids, sessionID)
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

// skillWatchRoots lists the folders whose files make a workspace's
// skills and commands: the managed skills, the user's skills and
// commands, the project's from the workspace up to its repository root,
// and its sessions' additional directories and nested folders.
func (m *Module) skillWatchRoots(ctx context.Context, workspace string, sids []string) []string {
	var roots []extensions.Root
	roots = append(roots, extensions.ManagedSkillRoots(settings.ResolvePaths().Managed)...)
	if m.userDir != "" {
		roots = append(roots, extensions.UserSkillRoots(m.userDir)...)
		roots = append(roots, extensions.UserCommandRoots(m.userDir)...)
	}
	roots = append(roots, extensions.ProjectSkillRoots(workspace)...)
	roots = append(roots, extensions.ProjectCommandRoots(workspace)...)
	for _, sid := range sids {
		if sess, err := m.app.SessionGet(ctx, sid); err == nil {
			for _, d := range sessionDirs(sess.Config) {
				roots = append(roots, extensions.DirSkillRoots(filepath.Clean(d))...)
				roots = append(roots, extensions.DirCommandRoots(filepath.Clean(d))...)
			}
		}
		m.mu.Lock()
		nested := append([]string(nil), m.nestedSkills[sid]...)
		m.mu.Unlock()
		for _, d := range nested {
			roots = append(roots, extensions.DirSkillRoots(d)...)
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, r := range roots {
		d := filepath.Clean(r.Dir)
		if r.Dir == "" || seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	sort.Strings(out)
	return out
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
		case c := <-w.changes:
			w.note(c.ws, c.paths...)
			arm()
		case <-timer.C:
			w.fire()
			arm()
		}
	}
}

// sync recomputes each workspace's folders and the folders given to
// fsnotify; a folder that appeared counts as a change. It drops the
// workspaces without sessions. False when a folder cannot be watched.
func (w *skillWatcher) sync(fw *fsnotify.Watcher, dirs map[string]bool) bool {
	w.mu.Lock()
	type item struct {
		name string
		sids []string
	}
	var list []item
	for name, ws := range w.wss {
		if len(ws.sids) == 0 {
			delete(w.wss, name)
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
			}
			w.mu.Unlock()
		}
		roots := w.m.skillWatchRoots(context.Background(), it.name, live)
		present := map[string]bool{}
		var appeared []string
		w.mu.Lock()
		ws := w.wss[it.name]
		w.mu.Unlock()
		if ws == nil {
			continue
		}
		for _, r := range roots {
			if fi, err := os.Stat(r); err == nil && fi.IsDir() {
				present[r] = true
				if ws.present != nil && !ws.present[r] {
					appeared = append(appeared, r)
				}
				if fw != nil {
					walkUnder(r, r, skillWatchDepth, func(d string) { want[d] = true }, func(string) {})
				}
			}
		}
		w.mu.Lock()
		first := ws.present == nil
		ws.roots, ws.present = roots, present
		w.mu.Unlock()
		if !first && len(appeared) > 0 {
			w.note(it.name, appeared...)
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
	if len(owners) == 0 || !relevantSkillPath(p, true) {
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
		walkUnder(root, p, skillWatchDepth, func(d string) {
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
func walkUnder(root, start string, depth int, dir, file func(string)) {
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
			if d.Name() == ".git" || level(p) > depth {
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
// The first change of a batch freezes the lists in effect when
// ConfigChange hooks are to decide (freezeSkills).
func (w *skillWatcher) note(workspace string, paths ...string) {
	w.mu.Lock()
	ws := w.wss[workspace]
	if ws == nil || len(paths) == 0 {
		w.mu.Unlock()
		return
	}
	if len(ws.pending) == 0 {
		defer w.m.freezeSkills(workspace)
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
		files map[string]fileState
	}
	var list []item
	for name, ws := range w.wss {
		list = append(list, item{name, ws.roots, ws.files})
	}
	w.mu.Unlock()
	for _, it := range list {
		now := map[string]fileState{}
		for _, r := range it.roots {
			walkUnder(r, r, skillWatchDepth, func(string) {}, func(f string) { now[f] = statFile(f) })
		}
		var changed []string
		if it.files != nil {
			for p, st := range now {
				if before, ok := it.files[p]; !ok || !before.mod.Equal(st.mod) || before.size != st.size {
					changed = append(changed, p)
				}
			}
			for p := range it.files {
				if _, ok := now[p]; !ok {
					changed = append(changed, p)
				}
			}
		}
		sort.Strings(changed)
		w.mu.Lock()
		if ws := w.wss[it.name]; ws != nil {
			ws.files = now
		}
		w.mu.Unlock()
		if len(changed) > 0 {
			w.note(it.name, changed...)
		}
	}
}

// skillChanged asks for the gate of a change the lazy rebuild found
// (snapshotKeyed): through the watcher when it runs, else at once.
func (m *Module) skillChanged(workspace string, paths []string) {
	m.mu.Lock()
	w := m.skillW
	closed := m.closed
	m.mu.Unlock()
	if closed {
		return
	}
	if w != nil {
		w.mu.Lock()
		watched := w.running && w.wss[workspace] != nil
		w.mu.Unlock()
		if watched {
			select {
			case w.changes <- skillChange{ws: workspace, paths: paths}:
			default: // a change is already on its way
			}
			return
		}
		w.apply(skillChange{ws: workspace, paths: paths})
		return
	}
	go m.applySkillChange(context.Background(), workspace, paths)
}

// applySkillChange is the reload of a change: the ConfigChange gate,
// then the skills and commands of the folders take effect and the
// sessions whose lists changed are told.
func (m *Module) applySkillChange(ctx context.Context, workspace string, paths []string) {
	if len(paths) == 0 {
		return
	}
	if m.gateSkills(ctx, workspace, paths[0]) {
		m.app.Logger().Debug("ConfigChange hook blocked skill reload ("+strconv.Itoa(len(paths))+" paths)", "workspace", workspace)
		m.holdSkills(workspace)
		return
	}
	m.acceptSkills(workspace)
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

// freezeSkills keeps the skills and commands in effect of a workspace
// (its snapshots' and its sessions' own folders') from the moment a
// change is seen until ConfigChange hooks of source "skills" let it
// through; nothing when no such hook applies.
func (m *Module) freezeSkills(workspace string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	gated := false
	for k, snap := range m.snapshots {
		if mcp.WorkspaceDir(k) == workspace && len(hooks.Select(snap.hooks, hooks.ConfigChange, "skills")) > 0 {
			gated = true
		}
	}
	if !gated {
		return
	}
	if m.frozenWS == nil {
		m.frozenWS = map[string]bool{}
	}
	m.frozenWS[workspace] = true
	if m.skillPins == nil {
		m.skillPins = map[string]*skillPin{}
	}
	for k, snap := range m.snapshots {
		if mcp.WorkspaceDir(k) == workspace && m.skillPins[k] == nil {
			m.skillPins[k] = &skillPin{skills: snap.skills, commands: snap.commands}
		}
	}
}

// holdSkills keeps the skills and commands in effect of the
// workspace's snapshots after a blocked reload.
func (m *Module) holdSkills(workspace string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.skillPins == nil {
		m.skillPins = map[string]*skillPin{}
	}
	for k, snap := range m.snapshots {
		if mcp.WorkspaceDir(k) != workspace || m.skillPins[k] != nil {
			continue
		}
		// disk "": the next rebuild learns what the folders hold now.
		m.skillPins[k] = &skillPin{skills: snap.skills, commands: snap.commands}
	}
}

// acceptSkills lets the folders' skills and commands take effect.
func (m *Module) acceptSkills(workspace string) {
	m.mu.Lock()
	for k := range m.skillPins {
		if mcp.WorkspaceDir(k) == workspace {
			delete(m.skillPins, k)
		}
	}
	delete(m.frozenWS, workspace)
	m.mu.Unlock()
	m.invalidate(workspace)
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
	fp := m.skillListFP(sessionID, snap)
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

// listsFP is the fingerprint of a snapshot's skills and commands as
// read from disk (the snapshot's own, before any session's view).
func listsFP(skills []extensions.Skill, commands []extensions.Command) string {
	h := sha256.New()
	for _, s := range skills {
		h.Write([]byte(strings.Join([]string{"s", s.Name, s.Description, s.ArgumentHint, strconv.FormatBool(s.UserInvocable),
			strings.Join(s.Paths, ","), s.Path, bodyHash(s.Body)}, "\x00")))
		h.Write([]byte{1})
	}
	for _, c := range commands {
		h.Write([]byte(strings.Join([]string{"c", c.Name, c.Description, c.ArgumentHint, c.Path, bodyHash(c.Body)}, "\x00")))
		h.Write([]byte{1})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func bodyHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

// changedFiles lists the skill and command files added, removed or
// edited between two lists.
func changedFiles(oldS, curS []extensions.Skill, oldC, curC []extensions.Command) []string {
	out := changedSkills(oldS, curS)
	before := map[string]string{}
	for _, c := range oldC {
		before[c.Path] = c.Body + "\x00" + c.Description + "\x00" + c.Name + "\x00" + c.ArgumentHint
	}
	for _, c := range curC {
		if v, ok := before[c.Path]; !ok || v != c.Body+"\x00"+c.Description+"\x00"+c.Name+"\x00"+c.ArgumentHint {
			out = append(out, c.Path)
		}
		delete(before, c.Path)
	}
	for p := range before {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}
