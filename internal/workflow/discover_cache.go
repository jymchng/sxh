package workflow

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
)

// discoverCache memoises Discover per argument set, keyed by a
// fingerprint of the folders it reads (dirState).
var discoverCache = &discoveries{entries: map[discoverKey]*discoverEntry{}}

type discoverKey struct {
	configDir, workspace            string
	includeProject, includeBuiltins bool
}

type discoverEntry struct {
	state string
	list  []Named
	d     Discovery
}

type discoveries struct {
	mu      sync.Mutex
	entries map[discoverKey]*discoverEntry
}

func (c *discoveries) get(configDir, workspace string, includeProject, includeBuiltins bool) ([]Named, Discovery) {
	k := discoverKey{configDir, workspace, includeProject, includeBuiltins}
	var dirs []string
	if u := UserDir(configDir); u != "" {
		dirs = append(dirs, u)
	}
	if includeProject {
		dirs = append(dirs, ProjectDirs(workspace)...)
	}
	state := dirsState(dirs)
	c.mu.Lock()
	e := c.entries[k]
	c.mu.Unlock()
	if e != nil && e.state == state {
		return slices.Clone(e.list), cloneDiscovery(e.d)
	}
	list, d := discover(configDir, workspace, includeProject, includeBuiltins)
	// A file changed while it was read is caught by the next call: the
	// state taken before the read no longer matches.
	c.mu.Lock()
	if len(c.entries) > 256 {
		c.entries = map[discoverKey]*discoverEntry{}
	}
	c.entries[k] = &discoverEntry{state: state, list: slices.Clone(list), d: cloneDiscovery(d)}
	c.mu.Unlock()
	return list, d
}

func cloneDiscovery(d Discovery) Discovery {
	d.Warnings = slices.Clone(d.Warnings)
	return d
}

// dirsState fingerprints what discovery reads in the folders: each
// entry's name and type, and for a script (*.js, a file or a link) the
// size, modification time and inode of what it leads to.
func dirsState(dirs []string) string {
	var b strings.Builder
	for _, dir := range dirs {
		b.WriteString(dir)
		ents, err := os.ReadDir(dir)
		if err != nil {
			b.WriteString("\x00-\n")
			continue
		}
		for _, e := range ents {
			fmt.Fprintf(&b, "\x00%s\x01%d", e.Name(), e.Type())
			if !strings.HasSuffix(e.Name(), ".js") || !(e.Type().IsRegular() || e.Type()&os.ModeSymlink != 0) {
				continue
			}
			st, err := os.Stat(filepath.Join(dir, e.Name()))
			if err != nil {
				b.WriteString("\x01!")
				continue
			}
			var ino uint64
			if sys, ok := st.Sys().(*syscall.Stat_t); ok {
				ino = sys.Ino
			}
			fmt.Fprintf(&b, "\x01%d\x01%d\x01%d\x01%d", st.Mode(), st.Size(), st.ModTime().UnixNano(), ino)
		}
		b.WriteByte('\n')
	}
	return b.String()
}
