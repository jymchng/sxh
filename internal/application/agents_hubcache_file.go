package application

// The kept history facts on disk (OWN-122, docs/perf/results/hub-open.md).
//
// A daemon that has just started knows no session's history facts, so
// its first hub read read every session once: about half a second of
// work with 300 sessions, during which `sxh agents` showed `Loading
// sessions…` where Claude Code's first frame already holds its rows.
//
// The facts are therefore written to <data dir>/cache/hub-rest.json a
// few seconds after they change and when the daemon closes, and read
// back by the first hub read of the next daemon. Each entry carries the
// change stamp it was read under (the session row's version and the
// last event and item sequence numbers), and is used only for a session
// at rest whose stamp is still the same, exactly as an entry kept in
// memory is. A missing, unreadable or older file only means the
// sessions are read from the database as before.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// hubRestFileName is the file of the kept facts, in the cache folder of
// the data directory (the daemon's own state: no tool writes there).
const hubRestFileName = "hub-rest.json"

// hubRestFileVersion changes when the facts or how they are computed
// change: a file of another version is not read.
const hubRestFileVersion = 1

// hubRestSaveDelay is how long after a change the file is written:
// reads that follow each other closely (a hub polling while sessions
// finish) share one write.
var hubRestSaveDelay = 3 * time.Second

type hubRestFile struct {
	V        int                    `json:"v"`
	Sessions map[string]hubRestDisk `json:"sessions"`
}

// hubRestDisk is a hubRest as it is written.
type hubRestDisk struct {
	Version   int64             `json:"version"`
	Evt       int64             `json:"evt"`
	Itm       int64             `json:"itm"`
	Latest    *sqlite.TurnBrief `json:"latest,omitempty"`
	LastEvent int64             `json:"last_event,omitempty"` // Unix nanoseconds
	Usage     *sqlite.RunUsage  `json:"usage,omitempty"`
	Intent    string            `json:"intent,omitempty"`
	Result    *string           `json:"result,omitempty"`
}

// hubRestPath is where the facts are kept ("" without a data directory).
func (m *AgentsModule) hubRestPath() string {
	if m.s == nil || m.s.cfg == nil || m.s.cfg.DataDir == "" {
		return ""
	}
	return filepath.Join(sxhhome.For(m.s.cfg.DataDir).Join(sxhhome.CacheDir), hubRestFileName)
}

// restoreLocked fills an empty cache from the file, once. The caller
// holds c.mu.
func (c *hubRestCache) restoreLocked(path string) {
	if c.restored {
		return
	}
	c.restored = true
	if path == "" || c.off.Load() || len(c.m) > 0 {
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var f hubRestFile
	if json.Unmarshal(b, &f) != nil || f.V != hubRestFileVersion {
		return
	}
	c.m = make(map[string]*hubRest, len(f.Sessions))
	for id, d := range f.Sessions {
		e := &hubRest{stamp: hubStamp{version: d.Version, evt: d.Evt, itm: d.Itm}, intent: d.Intent}
		if d.Latest != nil {
			e.latest, e.hasLatest = *d.Latest, true
			e.latest.CreatedAt, e.latest.UpdatedAt = e.latest.CreatedAt.UTC(), e.latest.UpdatedAt.UTC()
		}
		if d.LastEvent != 0 {
			e.lastEvent = time.Unix(0, d.LastEvent).UTC()
		}
		if d.Usage != nil {
			e.usage, e.hasUsage = *d.Usage, true
		}
		if d.Result != nil {
			e.result, e.hasResult = *d.Result, true
		}
		c.m[id] = e
	}
}

// snapshotLocked is the cache as it is written. The caller holds c.mu.
func (c *hubRestCache) snapshotLocked() hubRestFile {
	f := hubRestFile{V: hubRestFileVersion, Sessions: make(map[string]hubRestDisk, len(c.m))}
	for id, e := range c.m {
		d := hubRestDisk{Version: e.stamp.version, Evt: e.stamp.evt, Itm: e.stamp.itm, Intent: e.intent}
		if e.hasLatest {
			l := e.latest
			d.Latest = &l
		}
		if !e.lastEvent.IsZero() {
			d.LastEvent = e.lastEvent.UnixNano()
		}
		if e.hasUsage {
			u := e.usage
			d.Usage = &u
		}
		if e.hasResult {
			r := e.result
			d.Result = &r
		}
		f.Sessions[id] = d
	}
	return f
}

// hubRestChanged notes that the kept facts changed: they are written
// after hubRestSaveDelay, once for every change until then.
func (m *AgentsModule) hubRestChanged() {
	c := &m.rest
	path := m.hubRestPath()
	if path == "" || c.off.Load() {
		return
	}
	c.mu.Lock()
	c.dirty = true
	if c.saving {
		c.mu.Unlock()
		return
	}
	c.saving = true
	c.mu.Unlock()
	time.AfterFunc(hubRestSaveDelay, func() {
		c.mu.Lock()
		c.saving = false
		closed := c.closed
		c.mu.Unlock()
		if !closed {
			m.saveHubRest()
		}
	})
}

// closeHubRest writes the kept facts a last time; a write still
// scheduled does nothing after it.
func (m *AgentsModule) closeHubRest() {
	m.saveHubRest()
	m.rest.mu.Lock()
	m.rest.closed = true
	m.rest.mu.Unlock()
}

// saveHubRest writes the kept facts when they changed since the last
// write.
func (m *AgentsModule) saveHubRest() {
	c := &m.rest
	path := m.hubRestPath()
	if path == "" || c.off.Load() {
		return
	}
	c.saveMu.Lock()
	defer c.saveMu.Unlock()
	c.mu.Lock()
	if !c.dirty {
		c.mu.Unlock()
		return
	}
	c.dirty = false
	f := c.snapshotLocked()
	c.mu.Unlock()
	if _, err := os.Stat(m.s.cfg.DataDir); err != nil {
		return // the data directory is gone: nothing is made again
	}
	b, err := json.Marshal(f)
	if err == nil {
		err = sxhhome.WriteFileAtomic(path, b, 0o600)
	}
	if err != nil {
		// Not kept: the next daemon reads the sessions itself.
		_ = os.Remove(path)
	}
}
