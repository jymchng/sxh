package application

// The dev-mods folder (<config>/dev-mods/<session-id>), where Claude
// writes the mods it makes with the plugin-authoring skill, and the
// first-write behaviour of Claude Code 2.1.339 (docs/mods/live-
// captures.md §1.3): the folder is made when the skill loads; the first
// write turns mods on silently in auto (and bypass) mode and starts a
// turn with a notice, and asks "Turn on the mods Claude writes in this
// session?" in the other modes. Once on, the folder's mods load and
// reload as their files change, after the running turn.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/sxh-io/sxh/internal/modjs"
	"github.com/sxh-io/sxh/internal/mods/host"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/plugins"
	"github.com/sxh-io/sxh/internal/procs"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
)

// TriggerModsHotReload marks (turn metadata "trigger") the turn the
// engine starts when mods turned on: its input is a task notification.
const TriggerModsHotReload = "mods_hot_reload"

// ModsNoticePlugin is the name the hot-reload rows are shown under
// ("∷ Mods: …").
const ModsNoticePlugin = "Mods"

// Texts of Claude Code 2.1.339 (live-captures §1.3).
const (
	modsOnSilentRow  = "In this permission mode the mods Claude writes turn on without asking."
	modsOnByMode     = "The permission mode turned on mod hot-reloading for this session and the mods under %s loaded: they load and reload by themselves as their files change; the transcript names any mod that failed."
	modsOffUnasked   = "Mod hot-reloading is off in this session (nobody could be asked): mods under %s are not loaded."
	modsOnByPerson   = "The person enabled mod hot-reloading for this session and the mods under %s loaded: they load and reload by themselves as their files change; the transcript names any mod that failed."
	devWatchDebounce = 250 * time.Millisecond
)

// ModsArmDevMods makes the session's dev-mods folder and starts watching
// it: Claude Code does this when the plugin-authoring skill loads. It
// returns the folder ("" when the session has no config home).
func (s *Services) ModsArmDevMods(ctx context.Context, sessionID string) string {
	s.armScan(ctx, sessionID) // and offers the secret scan (mods_scan.go)
	r, _ := s.modRoot(ctx, sessionID, true)
	if r == nil || r.devDir == "" {
		return ""
	}
	if err := os.MkdirAll(r.devDir, 0o700); err != nil {
		s.log.Warn("mods: dev-mods folder", "dir", r.devDir, "err", err)
		return ""
	}
	r.watch()
	if r.headless {
		r.nobodyToAsk(ctx)
	}
	return r.devDir
}

// nobodyToAsk tells the model of a print session, once, that the mods it
// writes are not loaded where the person would have been asked (2.1.354,
// live, xskill): after the results of the Skill call, or, where the
// person typed the skill, with the turn's other notices (xslash). The
// modes that turn them on, and dontAsk, say nothing.
func (r *modRoot) nobodyToAsk(ctx context.Context) {
	r.mu.Lock()
	told := r.hot != ""
	r.mu.Unlock()
	mode, _, _ := r.m.s.PermissionMode(ctx, r.sid())
	if told || mode == permissions.ModeAuto || mode == permissions.ModeBypass || mode == permissions.ModeDontAsk {
		return
	}
	r.setHot(ctx, "off")
	text := "<task-notification>\n" + fmt.Sprintf(modsOffUnasked, r.devDir) + "\n</task-notification>"
	if _, inCall := tools.CallFrom(ctx); !inCall {
		r.mu.Lock()
		r.offNote = text
		r.mu.Unlock()
		return
	}
	if _, err := r.m.s.EnqueueInput(ctx, r.sid(), text, SourceSystem, map[string]string{procs.MetaKind: TriggerModsHotReload}); err != nil {
		r.m.s.log.Warn("mods: hot-reload notice", "session", r.sid(), "err", err)
	}
}

// hotReloadNotice hands over the note nobodyToAsk left for a typed skill.
func (m *modsModule) hotReloadNotice(ctx context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	r, agentID := m.s.modRoot(ctx, info.SessionID, false)
	if r == nil || agentID != "" {
		return "", announced, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	text := r.offNote
	if text == "" {
		return "", announced, nil
	}
	r.offNote = ""
	return agent.FramedTaskNotification(text), "off", nil
}

func (r *modRoot) setHot(ctx context.Context, v string) {
	r.mu.Lock()
	r.hot = v
	r.mu.Unlock()
	if _, err := r.m.s.modsMetadata(ctx, r.sid(), map[string]string{MetaModsHotReload: v}); err != nil {
		r.m.s.log.Warn("mods: hot-reload answer", "session", r.sid(), "err", err)
	}
}

// devChanged runs after a change under the dev-mods folder settled.
func (r *modRoot) devChanged() {
	ctx := context.Background()
	r.mu.Lock()
	hot, asking, running := r.hot, r.asking, r.running
	r.mu.Unlock()
	switch hot {
	case "off":
		return
	case "on":
		if running > 0 {
			r.dev.setPending()
			return
		}
		r.syncDev(ctx)
		return
	}
	if asking {
		return
	}
	mode, _, _ := r.m.s.PermissionMode(ctx, r.sid())
	if mode == permissions.ModeAuto || mode == permissions.ModeBypass {
		r.turnOn(ctx, false)
		return
	}
	if mode == permissions.ModeDontAsk {
		// "dontAsk neither asks nor loads" (the skill's text).
		return
	}
	if r.ui == nil || r.headless {
		return
	}
	r.mu.Lock()
	r.asking = true
	r.mu.Unlock()
	// Area 4's dialog (mods.hot_reload_question); it draws the answer's
	// row itself. The question stays open until answered or the host
	// closes.
	go func() {
		answer, _ := r.curUI().AskHotReload(r.hostCtx(), r.devDir, running > 0)
		r.mu.Lock()
		r.asking = false
		r.mu.Unlock()
		if answer != "on" {
			r.setHot(ctx, "off")
			return
		}
		r.turnOn(ctx, true)
	}()
}

// confirmHotReload is the guard's question under forceHotReloadPrompt
// (Claude Code 2.1.337): asked once a session with the engine's
// question dialog, before the first mod Claude writes loads. A stored
// or earlier "Turn them on" stands; an earlier "Not now" stands for the
// running session; a question nobody answered is asked again at the
// next load.
func (r *modRoot) confirmHotReload(ctx context.Context) string {
	r.mu.Lock()
	yes, answer, ask := r.forceYes, r.forceAnswer, r.askForce
	r.mu.Unlock()
	if yes {
		return host.GuardTurnOn
	}
	if answer != "" {
		return answer
	}
	select {
	case <-r.ready:
	default:
		// The session's mods are still opening: nothing can be asked
		// yet, and the question would hold the session's start. The
		// mod is asked about at its next load.
		return ""
	}
	if ask == nil {
		ask = func(ctx context.Context) (string, error) {
			if r.headless {
				return "", nil // nobody to ask
			}
			return r.m.s.askOne(ctx, r.sid(), "toolu_guard_hot_reload", host.GuardHotReloadQuestion, host.GuardHotReloadHeader,
				[]string{host.GuardNotNow, host.GuardTurnOn})
		}
	}
	got, err := ask(ctx)
	if err != nil || got == "" {
		return ""
	}
	r.mu.Lock()
	r.forceAnswer = got
	r.forceYes = got == host.GuardTurnOn
	r.mu.Unlock()
	if got == host.GuardTurnOn {
		if _, err := r.m.s.modsMetadata(ctx, r.sid(), map[string]string{MetaModsHotReloadConfirmed: "yes"}); err != nil {
			r.m.s.log.Warn("mods: forceHotReloadPrompt answer", "session", r.sid(), "err", err)
		}
	}
	return got
}

// hostCtx ends when the session's mods close (an open question then
// answers not_now).
func (r *modRoot) hostCtx() context.Context {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ctx == nil {
		r.ctx, r.cancel = context.WithCancel(context.Background())
	}
	return r.ctx
}

// turnOn turns the mods Claude writes on: a row says so, the folder's
// mods load (after the running turn), and a turn tells the model.
func (r *modRoot) turnOn(ctx context.Context, byPerson bool) {
	r.setHot(ctx, "on")
	text := modsOnByMode
	if byPerson {
		// The dialog drew "… → Turn them on".
		text = modsOnByPerson
	} else if r.curUI() != nil {
		r.curUI().Notice(ModsNoticePlugin, modsOnSilentRow)
	}
	r.mu.Lock()
	running := r.running
	r.mu.Unlock()
	if running > 0 {
		if r.dev != nil {
			r.dev.setPending()
		}
		r.mu.Lock()
		r.pendingNote = fmt.Sprintf(text, r.devDir)
		r.mu.Unlock()
		return
	}
	r.applyOn(ctx, fmt.Sprintf(text, r.devDir))
}

// applyOn loads what turning mods on loads, then starts the notice turn.
func (r *modRoot) applyOn(ctx context.Context, note string) {
	// Turning them on reloads the session's plugins: a hot-reloaded one
	// whose files no longer load is unloaded.
	r.mu.Lock()
	var hot []host.ModSpec
	for _, sp := range r.specs {
		if sp.HotReload && sp.Source != host.SourceDevMods {
			hot = append(hot, sp)
		}
	}
	r.mu.Unlock()
	sort.Slice(hot, func(i, j int) bool { return hot[i].Name < hot[j].Name })
	for _, sp := range hot {
		if r.h.Mod(sp.Name) == nil {
			continue
		}
		if _, err := modjs.Build(modjs.Options{Root: sp.Root, Entry: sp.Module}); err != nil {
			r.h.Drop(sp, err.Error())
		}
	}
	r.syncDev(ctx)
	if note == "" {
		return
	}
	text := "<task-notification>\n" + note + "\n</task-notification>"
	if _, err := r.m.s.EnqueueInput(ctx, r.sid(), text, SourceSystem, map[string]string{procs.MetaKind: TriggerModsHotReload}); err != nil {
		r.m.s.log.Warn("mods: hot-reload notice turn", "session", r.sid(), "err", err)
	}
}

// syncDev loads the dev-mods folder's new mods, reloads the changed
// ones and unloads the removed ones.
func (r *modRoot) syncDev(ctx context.Context) {
	if r.devDir == "" {
		return
	}
	refs, probs := plugins.DevMods(r.userDir, filepath.Base(r.devDir))
	sink := &modsSink{s: r.m.s, root: r, headless: r.headless}
	for _, p := range probs {
		sink.problem(r.curUI(), p, nil, r.devDir)
	}
	seen := map[string]bool{}
	for _, ref := range refs {
		sp := host.SpecFrom(ref, "user")
		seen[sp.Name] = true
		fp := fingerprint(sp.Root)
		r.mu.Lock()
		old, known := r.specs[sp.Name]
		if known && old.Source != host.SourceDevMods {
			// The dev-mods copy wins over a --plugin-dir or installed one.
			known = false
		}
		changed := !known || r.dev == nil || r.dev.prints[sp.Name] != fp
		if r.dev != nil {
			r.dev.prints[sp.Name] = fp
		}
		if old.Name != "" {
			sp.Tier = old.Tier
		}
		r.specs[sp.Name] = sp
		r.mu.Unlock()
		switch {
		case r.h.Mod(sp.Name) == nil:
			_ = r.h.Load(ctx, []host.ModSpec{sp})
		case !known:
			// A same-named plugin from another source: the dev copy
			// takes its place.
			r.h.Unload(ctx, sp.Name)
			_ = r.h.Load(ctx, []host.ModSpec{sp})
		case changed:
			r.h.Reload(ctx, sp)
		}
	}
	r.mu.Lock()
	var gone []string
	for name, sp := range r.specs {
		if sp.Source == host.SourceDevMods && !seen[name] {
			gone = append(gone, name)
			delete(r.specs, name)
		}
	}
	r.mu.Unlock()
	for _, name := range gone {
		r.h.Unload(ctx, name)
	}
}

// fingerprint summarizes a mod folder's files (paths, sizes, times).
func fingerprint(root string) string {
	h := sha256.New()
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if n := d.Name(); p != root && (n == "node_modules" || n == ".git") {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		fmt.Fprintf(h, "%s\x00%d\x00%d\n", p, info.Size(), info.ModTime().UnixNano())
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))
}

// turnBegan and turnEnded count the turns of the session's tree; the
// watchers hold their reloads while any runs ("A save made while the
// model's turn runs reloads when the turn ends").
func (r *modRoot) turnBegan() {
	r.mu.Lock()
	r.running++
	first := r.running == 1
	w := r.w
	r.mu.Unlock()
	if first && w != nil {
		w.Hold()
	}
}

func (r *modRoot) turnEnded() {
	r.mu.Lock()
	if r.running > 0 {
		r.running--
	}
	last := r.running == 0
	w, dev, note := r.w, r.dev, r.pendingNote
	if last {
		r.pendingNote = ""
	}
	r.mu.Unlock()
	if !last {
		return
	}
	if w != nil {
		w.Flush()
	}
	ctx := context.Background()
	if note != "" {
		go r.applyOn(ctx, note)
		return
	}
	if dev != nil && dev.takePending() {
		go r.devChanged()
	}
}

// devWatcher watches the dev-mods folder, all of it.
type devWatcher struct {
	r       *modRoot
	fw      *fsnotify.Watcher
	mu      sync.Mutex
	timer   *time.Timer
	pending bool
	prints  map[string]string
	done    chan struct{}
}

func newDevWatcher(r *modRoot) *devWatcher {
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil
	}
	d := &devWatcher{r: r, fw: fw, prints: map[string]string{}, done: make(chan struct{})}
	d.addTree(r.devDir)
	// What loaded at the start is the baseline of "changed".
	if refs, _ := plugins.DevMods(r.userDir, filepath.Base(r.devDir)); len(refs) > 0 {
		for _, ref := range refs {
			d.prints[ref.Name] = fingerprint(ref.Root)
		}
	}
	go d.run()
	return d
}

func (d *devWatcher) addTree(dir string) {
	_ = filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil || !e.IsDir() {
			return nil
		}
		if n := e.Name(); p != dir && (n == "node_modules" || n == ".git") {
			return filepath.SkipDir
		}
		_ = d.fw.Add(p)
		return nil
	})
}

func (d *devWatcher) run() {
	for {
		select {
		case ev, ok := <-d.fw.Events:
			if !ok {
				return
			}
			if ev.Op&fsnotify.Create != 0 {
				if st, err := os.Stat(ev.Name); err == nil && st.IsDir() {
					d.addTree(ev.Name)
				}
			}
			d.mu.Lock()
			if d.timer != nil {
				d.timer.Stop()
			}
			d.timer = time.AfterFunc(devWatchDebounce, d.r.devChanged)
			d.mu.Unlock()
		case _, ok := <-d.fw.Errors:
			if !ok {
				return
			}
		case <-d.done:
			return
		}
	}
}

func (d *devWatcher) setPending() {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.pending = true
	d.mu.Unlock()
}

func (d *devWatcher) takePending() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	p := d.pending
	d.pending = false
	return p
}

func (d *devWatcher) close() {
	d.mu.Lock()
	if d.timer != nil {
		d.timer.Stop()
	}
	d.mu.Unlock()
	select {
	case <-d.done:
	default:
		close(d.done)
	}
	_ = d.fw.Close()
}
