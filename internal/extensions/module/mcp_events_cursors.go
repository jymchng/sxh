package extmodule

// The file of MCP event cursors (Claude Code 2.1.346's
// "mcp-event-cursors.json"): the position after the last event the
// model read of each subscription is kept across daemon restarts, so a
// subscription to the same event with the same arguments and delivery,
// in the same conversation reopened, resumes there up to an hour back
// (the in-memory map eventsState.cursors is its working copy).
//
// Claude Code's texts are kept: "MCP event cursor not saved: it is over
// the cap", "MCP event cursors: the file is full, and the <n> longest
// are left out", and a file not read because "the file is over the cap"
// or "the file is a later version". The file sits in sxh's directory
// (~/.sxh, as Claude Code keeps its files in ~/.claude); its bounds are
// sxh's (Claude Code's are not in its string table).

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const (
	// eventsCursorFileName is the file's name in the data directory.
	eventsCursorFileName = "mcp-event-cursors.json"
	// eventsCursorFileVersion is the file format this daemon writes.
	eventsCursorFileVersion = 1
	// eventsCursorMax bounds one cursor; eventsCursorFileMax the file.
	eventsCursorMax     = 4 << 10
	eventsCursorFileMax = 256 << 10
)

// cursorFile is the file's content.
type cursorFile struct {
	Version int           `json:"version"`
	Cursors []cursorEntry `json:"cursors"`
}

// cursorEntry is one held cursor: the subscription key (session,
// workspace, server, event, arguments, delivery), the position and
// when it was read.
type cursorEntry struct {
	Key    string    `json:"key"`
	Cursor string    `json:"cursor"`
	At     time.Time `json:"at"`
}

// cursorStore is the file of one module.
type cursorStore struct {
	once sync.Once
	mu   sync.Mutex // serializes writes
	// keep: the file is a later version's, never written over.
	keep bool
}

var cursorStores sync.Map // *Module -> *cursorStore

func (m *Module) cursorStore() *cursorStore {
	s, _ := cursorStores.LoadOrStore(m, &cursorStore{})
	return s.(*cursorStore)
}

// eventsCursorPath is the file's path ("" when the module has no data
// directory).
func (m *Module) eventsCursorPath() string {
	if m.cfg == nil || m.cfg.DataDir == "" {
		return ""
	}
	return filepath.Join(m.cfg.DataDir, eventsCursorFileName)
}

// loadEventCursors reads the file into st.cursors once per module; the
// entries more than an hour old are dropped.
func (m *Module) loadEventCursors(st *eventsState) {
	cs := m.cursorStore()
	cs.once.Do(func() {
		path := m.eventsCursorPath()
		if path == "" {
			return
		}
		fi, err := os.Stat(path)
		if err != nil {
			return
		}
		if fi.Size() > eventsCursorFileMax {
			m.cursorWarn("extensions: MCP event cursors not read: the file is over the cap", "file", path, "bytes", fi.Size())
			return
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			m.cursorWarn("extensions: MCP event cursors not read", "file", path, "err", err)
			return
		}
		var f cursorFile
		if err := json.Unmarshal(raw, &f); err != nil {
			m.cursorWarn("extensions: MCP event cursors not read", "file", path, "err", err)
			return
		}
		if f.Version > eventsCursorFileVersion {
			cs.keep = true
			m.cursorWarn("extensions: MCP event cursors not read: the file is a later version", "file", path, "version", f.Version)
			return
		}
		now := time.Now()
		st.mu.Lock()
		for _, e := range f.Cursors {
			if e.Key == "" || now.Sub(e.At) > eventsResume || len(e.Cursor) > eventsCursorMax {
				continue
			}
			if cur, ok := st.cursors[e.Key]; !ok || cur.at.Before(e.At) {
				st.cursors[e.Key] = heldCursor{cursor: e.Cursor, at: e.At}
			}
		}
		st.mu.Unlock()
	})
}

// saveEventCursors writes the held cursors of the last hour to the file.
// A cursor over the cap is not saved; when the file would be over its
// cap the longest cursors are left out.
func (m *Module) saveEventCursors() {
	path := m.eventsCursorPath()
	if path == "" {
		return
	}
	st := m.events()
	cs := m.cursorStore()
	now := time.Now()
	st.mu.Lock()
	entries := make([]cursorEntry, 0, len(st.cursors))
	for k, c := range st.cursors {
		if now.Sub(c.at) > eventsResume {
			delete(st.cursors, k)
			continue
		}
		entries = append(entries, cursorEntry{Key: k, Cursor: c.cursor, At: c.at.UTC()})
	}
	st.mu.Unlock()
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if cs.keep {
		return
	}
	kept := entries[:0]
	for _, e := range entries {
		if len(e.Cursor) > eventsCursorMax {
			m.cursorWarn("extensions: MCP event cursor not saved: it is over the cap", "bytes", len(e.Cursor), "cap", eventsCursorMax)
			continue
		}
		kept = append(kept, e)
	}
	// Longest last, so that leaving out the tail drops the longest.
	sort.SliceStable(kept, func(i, j int) bool {
		if len(kept[i].Cursor) != len(kept[j].Cursor) {
			return len(kept[i].Cursor) < len(kept[j].Cursor)
		}
		return kept[i].Key < kept[j].Key
	})
	var raw []byte
	left := 0
	for {
		b, err := json.Marshal(cursorFile{Version: eventsCursorFileVersion, Cursors: kept})
		if err != nil {
			return
		}
		if len(b) <= eventsCursorFileMax || len(kept) == 0 {
			raw = b
			break
		}
		kept = kept[:len(kept)-1]
		left++
	}
	if left > 0 {
		m.cursorWarn(fmt.Sprintf("extensions: MCP event cursors: the file is full, and the %d longest are left out", left), "file", path)
	}
	if err := writeFileAtomic(path, raw); err != nil {
		m.cursorWarn("extensions: MCP event cursors not saved", "file", path, "err", err)
	}
}

// writeFileAtomic writes a private file through a temporary one.
func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	return os.Rename(name, path)
}

// cursorWarn logs a warning about the file (nothing without an app, as
// in the package's unit tests).
func (m *Module) cursorWarn(msg string, args ...any) {
	if m.app != nil {
		m.app.Logger().Warn(msg, args...)
	}
}
