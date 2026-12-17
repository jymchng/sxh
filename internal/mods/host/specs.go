package host

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/sxh-io/sxh/internal/plugins"
)

// SpecFrom turns a discovered hooks module into the spec the host loads.
// tier is plugins.ModuleTier's answer.
func SpecFrom(ref plugins.ModuleRef, tier string) ModSpec {
	t, ok := ParseTier(tier)
	if !ok {
		t = TierUser
	}
	src := SourceInstalled
	switch ref.Source {
	case plugins.ModulePluginDir:
		src = SourcePluginDir
	case plugins.ModuleDevMods:
		src = SourceDevMods
	case plugins.ModuleSkillsDir:
		src = SourceSkillsDir
	case plugins.ModuleBuiltin:
		src = SourceBuiltin
	}
	parent := ""
	if src == SourcePluginDir {
		parent = filepath.Dir(ref.Root)
	}
	return ModSpec{Name: ref.Name, Root: ref.Root, Module: ref.Module, Tier: t, Provenance: ref.ID,
		Version: ref.Version, Source: src, Parent: parent, HotReload: ref.HotReload}
}

// Watcher reloads hot-reloaded mods when their files change (250 ms
// after the last change), and loads new mods that appear in a watched
// folder of plugins.
type Watcher struct {
	h        *Host
	w        *fsnotify.Watcher
	mu       sync.Mutex
	specs    map[string]ModSpec // root -> spec
	folders  map[string]func() []ModSpec
	pending  map[string]bool
	timer    *time.Timer
	hold     bool
	Debounce time.Duration
}

// Watch starts watching the folders of the given hot-reloaded specs.
// folders maps a watched parent folder (a folder of plugins, a dev-mods
// folder) to a function that re-discovers its mods.
func (h *Host) Watch(specs []ModSpec, folders map[string]func() []ModSpec) (*Watcher, error) {
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	w := &Watcher{h: h, w: fw, specs: map[string]ModSpec{}, folders: folders, pending: map[string]bool{}, Debounce: 250 * time.Millisecond}
	for _, s := range specs {
		if s.HotReload {
			w.add(s)
		}
	}
	for f := range folders {
		_ = fw.Add(f)
	}
	go w.run()
	return w, nil
}

func (w *Watcher) add(s ModSpec) {
	w.specs[s.Root] = s
	_ = filepath.WalkDir(s.Root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if n := d.Name(); p != s.Root && (n == "node_modules" || n == ".git" || n == "types") {
				return filepath.SkipDir
			}
			_ = w.w.Add(p)
		}
		return nil
	})
}

// Hold defers reloads (a turn is running); Flush runs the held ones.
func (w *Watcher) Hold() { w.mu.Lock(); w.hold = true; w.mu.Unlock() }

// Flush ends a Hold and reloads what changed meanwhile.
func (w *Watcher) Flush() {
	w.mu.Lock()
	w.hold = false
	w.mu.Unlock()
	w.fire()
}

// Close stops watching.
func (w *Watcher) Close() { _ = w.w.Close() }

func (w *Watcher) run() {
	for {
		select {
		case ev, ok := <-w.w.Events:
			if !ok {
				return
			}
			w.changed(ev.Name)
		case _, ok := <-w.w.Errors:
			if !ok {
				return
			}
		}
	}
}

func (w *Watcher) changed(path string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	key := ""
	for root := range w.specs {
		if path == root || hasPrefixDir(path, root) {
			key = root
		}
	}
	if key == "" {
		for f := range w.folders {
			if filepath.Dir(path) == f || hasPrefixDir(path, f) {
				key = "folder:" + f
			}
		}
	}
	if key == "" {
		return
	}
	w.pending[key] = true
	if w.timer != nil {
		w.timer.Stop()
	}
	w.timer = time.AfterFunc(w.Debounce, w.fire)
}

func hasPrefixDir(p, dir string) bool {
	r, err := filepath.Rel(dir, p)
	return err == nil && r != ".." && !filepath.IsAbs(r) && (len(r) < 3 || r[:3] != "../")
}

func (w *Watcher) fire() {
	w.mu.Lock()
	if w.hold || len(w.pending) == 0 {
		w.mu.Unlock()
		return
	}
	pending := w.pending
	w.pending = map[string]bool{}
	w.mu.Unlock()
	ctx := context.Background()
	for key := range pending {
		if len(key) > 7 && key[:7] == "folder:" {
			f := key[7:]
			w.mu.Lock()
			discover := w.folders[f]
			w.mu.Unlock()
			if discover == nil {
				continue
			}
			for _, s := range discover() {
				w.mu.Lock()
				_, known := w.specs[s.Root]
				if !known {
					w.add(s)
				}
				w.mu.Unlock()
				if !known && w.h.Mod(s.Name) == nil {
					w.h.Load(ctx, []ModSpec{s})
					if m := w.h.Mod(s.Name); m != nil {
						// Debug log only: 2.1.347 keeps routine lines
						// out of the transcript (D347-70).
						w.h.debug(m.info.Name + ": " + newLoadedText(s))
					}
				}
			}
			continue
		}
		w.mu.Lock()
		s, ok := w.specs[key]
		w.mu.Unlock()
		if !ok {
			continue
		}
		if _, err := os.Stat(s.Module); err != nil {
			w.h.Unload(ctx, s.Name)
			continue
		}
		w.h.Reload(ctx, s)
	}
}

// newLoadedText is the row of a mod that appeared while the session ran.
func newLoadedText(s ModSpec) string {
	if s.Source == SourceDevMods {
		return "This mod is now loaded."
	}
	return "loaded (new in " + filepath.Base(s.Parent) + "/)"
}

// SetDebounce changes the wait after the last change (default 250 ms).
func (w *Watcher) SetDebounce(d time.Duration) {
	w.mu.Lock()
	w.Debounce = d
	w.mu.Unlock()
}
