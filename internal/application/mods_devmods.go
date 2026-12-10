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
)

// Answers of Services.ModsHotReloadAnswer.
const (
	ModsAnswerOn     = "on"
	ModsAnswerNotNow = "not_now"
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
	modsQuestion     = "Turn on the mods Claude writes in this session?"
	modsOnAskedRow   = modsQuestion + " → Turn them on"
	modsNotNowRow    = modsQuestion + " → Not now"
	modsOnByMode     = "The permission mode turned on mod hot-reloading for this session and the mods under %s loaded: they load and reload by themselves as their files change; the transcript names any mod that failed."
	modsOnByPerson   = "The person enabled mod hot-reloading for this session and the mods under %s loaded: they load and reload by themselves as their files change; the transcript names any mod that failed."
	modsLoadedRow    = "This mod is now loaded."
	devWatchDebounce = 250 * time.Millisecond
)

// ModsArmDevMods makes the session's dev-mods folder and starts watching
// it: Claude Code does this when the plugin-authoring skill loads. It
// returns the folder ("" when the session has no config home).
func (s *Services) ModsArmDevMods(ctx context.Context, sessionID string) string {
	r, _ := s.modRoot(ctx, sessionID, true)
	if r == nil || r.devDir == "" {
		return ""
	}
	if err := os.MkdirAll(r.devDir, 0o700); err != nil {
		s.log.Warn("mods: dev-mods folder", "dir", r.devDir, "err", err)
		return ""
	}
	r.watch()
	return r.devDir
}

// ModsHotReloadAnswer answers the "Turn on the mods Claude writes in
// this session?" question (EventModsHotReloadQuestion): ModsAnswerOn
// or ModsAnswerNotNow. It is a conflict when no question is open.
func (s *Services) ModsHotReloadAnswer(ctx context.Context, sessionID, answer string) error {
	r, _ := s.modRoot(ctx, sessionID, false)
	if r == nil {
		return fmt.Errorf("%w: no mods question is open in session %s", ErrConflict, sessionID)
	}
	if answer != ModsAnswerOn && answer != ModsAnswerNotNow {
		return fmt.Errorf("%w: answer must be %q or %q", ErrInvalidConfig, ModsAnswerOn, ModsAnswerNotNow)
	}
	r.mu.Lock()
	if !r.asking {
		r.mu.Unlock()
		return fmt.Errorf("%w: no mods question is open in session %s", ErrConflict, sessionID)
	}
	r.asking = false
	r.mu.Unlock()
	_ = s.events.Durable(ctx, r.id, EventModsHotReloadAnswered, map[string]any{"session_id": r.id, "answer": answer})
	if answer == ModsAnswerNotNow {
		r.setHot(ctx, "off")
		(&modsSink{s: s, sessionID: r.id, headless: r.headless}).Notice(ModsNoticePlugin, modsNotNowRow)
		return nil
	}
	r.turnOn(ctx, true)
	return nil
}

// ModsHotReloadAsking reports whether the question is open (a client
// that attaches draws it again).
func (s *Services) ModsHotReloadAsking(ctx context.Context, sessionID string) (asking, duringTurn bool) {
	r, _ := s.modRoot(ctx, sessionID, false)
	if r == nil {
		return false, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.asking, r.running > 0
}

func (r *modRoot) setHot(ctx context.Context, v string) {
	r.mu.Lock()
	r.hot = v
	r.mu.Unlock()
	if _, err := r.m.s.SessionMergeMetadata(ctx, r.id, map[string]string{MetaModsHotReload: v}); err != nil {
		r.m.s.log.Warn("mods: hot-reload answer", "session", r.id, "err", err)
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
	mode, _, _ := r.m.s.PermissionMode(ctx, r.id)
	if mode == permissions.ModeAuto || mode == permissions.ModeBypass {
		r.turnOn(ctx, false)
		return
	}
	r.mu.Lock()
	r.asking = true
	r.mu.Unlock()
	_ = r.m.s.events.Durable(ctx, r.id, EventModsHotReloadQuestion, map[string]any{
		"session_id": r.id, "during_turn": running > 0, "question": modsQuestion,
	})
}

// turnOn turns the mods Claude writes on: a row says so, the folder's
// mods load (after the running turn), and a turn tells the model.
func (r *modRoot) turnOn(ctx context.Context, byPerson bool) {
	r.setHot(ctx, "on")
	row, text := modsOnSilentRow, modsOnByMode
	if byPerson {
		row, text = modsOnAskedRow, modsOnByPerson
	}
	sink := &modsSink{s: r.m.s, sessionID: r.id, headless: r.headless}
	sink.Notice(ModsNoticePlugin, row)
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
	if _, err := r.m.s.EnqueueInput(ctx, r.id, text, SourceSystem, map[string]string{procs.MetaKind: TriggerModsHotReload}); err != nil {
		r.m.s.log.Warn("mods: hot-reload notice turn", "session", r.id, "err", err)
	}
}

// syncDev loads the dev-mods folder's new mods, reloads the changed
// ones and unloads the removed ones.
func (r *modRoot) syncDev(ctx context.Context) {
	if r.devDir == "" {
		return
	}
	refs, probs := plugins.DevMods(r.userDir, r.id)
	sink := &modsSink{s: r.m.s, sessionID: r.id, headless: r.headless}
	for _, p := range probs {
		sink.problem(p, nil, r.devDir)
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
			if fails := r.h.Load(ctx, []host.ModSpec{sp}); len(fails) == 0 {
				sink.Notice(sp.Name, modsLoadedRow)
			}
		case !known:
			// A same-named plugin from another source: the dev copy
			// takes its place.
			r.h.Unload(ctx, sp.Name)
			if fails := r.h.Load(ctx, []host.ModSpec{sp}); len(fails) == 0 {
				sink.Notice(sp.Name, modsLoadedRow)
			}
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
	if refs, _ := plugins.DevMods(r.userDir, r.id); len(refs) > 0 {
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
