package composer

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"time"
)

// Ctrl+S stash (COMP-07) and client-local drafts (plan D10).
//
// Ctrl+S on a non-empty draft stashes it (text, caret, pastes, shell
// mode) and clears the composer; on an empty draft it restores the
// stash; with both, it swaps them. The stash and the unsent draft of each
// session are kept in ~/.sxh/tui/drafts.json so they survive
// a restart and a reattach.

// stashed is a saved draft.
type stashed struct {
	Text   string         `json:"text"`
	Cursor int            `json:"cursor"`
	Pastes map[int]string `json:"pastes,omitempty"`
	PasteN int            `json:"paste_n,omitempty"`
	Shell  bool           `json:"shell,omitempty"`
}

func (s *stashed) empty() bool { return s == nil || s.Text == "" && !s.Shell }

// draftRecord is one session's entry in drafts.json.
type draftRecord struct {
	Draft   *stashed  `json:"draft,omitempty"`
	Stash   *stashed  `json:"stash,omitempty"`
	Updated time.Time `json:"updated"`
}

// draftsLimit bounds the sessions kept in drafts.json (oldest dropped).
const draftsLimit = 200

func (m *Model) capture() *stashed {
	return &stashed{Text: string(m.buf), Cursor: m.cur, Pastes: maps.Clone(m.pastes), PasteN: m.pasteN, Shell: m.shell}
}

func (m *Model) restore(s *stashed) {
	m.buf = []rune(s.Text)
	m.cur = clamp(s.Cursor, 0, len(m.buf))
	m.shell = s.Shell && m.shellReason() == ""
	if s.Pastes != nil {
		for n, c := range s.Pastes {
			m.pastes[n] = c
		}
	}
	m.pasteN = max(m.pasteN, s.PasteN)
	m.endBrowse()
	m.changed()
}

// Draft is a composer draft as the user left it: text, caret, collapsed
// pastes and shell mode (SESS-21: a session switch keeps all of them).
type Draft = stashed

// CaptureDraft returns the current draft (nil when the composer is empty).
func (m *Model) CaptureDraft() *Draft {
	if d := m.capture(); !d.empty() {
		return d
	}
	return nil
}

// SwitchSession moves the composer to session id: the outgoing draft and
// stash are saved under the outgoing session, the composer is emptied,
// and the incoming session's draft comes back with its caret and pastes,
// from parked (the draft it had when the user left it in this process)
// or else from drafts.json.
func (m *Model) SwitchSession(id string, parked *Draft) {
	if id != m.opts.SessionID {
		_ = m.SaveDraft()
		m.opts.SessionID = id
		m.stash = nil
	}
	m.pushUndo(false)
	m.endBrowse()
	m.clearedPending = false
	m.buf, m.cur, m.shell = nil, 0, false
	m.loadDrafts()
	if !parked.empty() {
		m.buf = nil
		m.restore(parked)
	}
	m.changed()
}

// toggleStash implements composer:stash.
func (m *Model) toggleStash() Result {
	cur := m.capture()
	switch {
	case cur.empty() && m.stash.empty():
		return Result{Handled: true, Toast: "nothing to stash"}
	case m.stash.empty():
		m.pushUndo(false)
		m.stash = cur
		m.buf, m.cur, m.shell = nil, 0, false
		m.endBrowse()
		m.changed()
		m.saveDrafts()
		return Result{Handled: true, Toast: "draft stashed"}
	case cur.empty():
		m.pushUndo(false)
		s := m.stash
		m.stash = nil
		m.restore(s)
		m.saveDrafts()
		return Result{Handled: true, Toast: "stash restored"}
	}
	m.pushUndo(false)
	s := m.stash
	m.stash = cur
	m.buf, m.cur, m.shell = nil, 0, false
	m.restore(s)
	m.saveDrafts()
	return Result{Handled: true, Toast: "draft stashed · stash restored"}
}

// HasStash reports a stashed draft.
func (m *Model) HasStash() bool { return !m.stash.empty() }

func (m *Model) draftsPath() string {
	if m.opts.HistoryPath == "" {
		return ""
	}
	if m.opts.DraftsPath != "" {
		return m.opts.DraftsPath
	}
	return filepath.Join(filepath.Dir(m.opts.HistoryPath), "tui", "drafts.json")
}

func readDrafts(path string) map[string]draftRecord {
	out := map[string]draftRecord{}
	data, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	_ = json.Unmarshal(data, &out) // a corrupt file starts over
	if out == nil {
		out = map[string]draftRecord{}
	}
	return out
}

// loadDrafts restores the session's stash and unsent draft (only into an
// empty composer).
func (m *Model) loadDrafts() {
	path := m.draftsPath()
	if path == "" || m.opts.SessionID == "" {
		return
	}
	rec, ok := readDrafts(path)[m.opts.SessionID]
	if !ok {
		return
	}
	m.stash = rec.Stash
	if !rec.Draft.empty() && len(m.buf) == 0 {
		m.restore(rec.Draft)
	}
}

// SavedDrafts are the sessions drafts.json keeps an unsent draft or a
// stash for (read from the file: other sessions than the composer's
// own too).
func (m *Model) SavedDrafts() map[string]bool {
	out := map[string]bool{}
	path := m.draftsPath()
	if path == "" {
		return out
	}
	for id, rec := range readDrafts(path) {
		if !rec.Draft.empty() || !rec.Stash.empty() {
			out[id] = true
		}
	}
	return out
}

// SaveDraft writes the unsent draft and the stash of the session to
// drafts.json (the app calls it on exit and when it switches sessions).
func (m *Model) SaveDraft() error { return m.saveDraftsWith(true) }

func (m *Model) saveDrafts() { _ = m.saveDraftsWith(false) }

func (m *Model) saveDraftsWith(withDraft bool) error {
	path := m.draftsPath()
	if path == "" || m.opts.SessionID == "" {
		return nil
	}
	all := readDrafts(path)
	rec := all[m.opts.SessionID]
	if withDraft {
		rec.Draft = nil
		if d := m.capture(); !d.empty() {
			rec.Draft = d
		}
	}
	rec.Stash = m.stash
	rec.Updated = m.opts.Now().UTC()
	if rec.Draft.empty() && rec.Stash.empty() {
		delete(all, m.opts.SessionID)
	} else {
		all[m.opts.SessionID] = rec
	}
	if len(all) > draftsLimit {
		trimDrafts(all)
	}
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func trimDrafts(all map[string]draftRecord) {
	type kv struct {
		id string
		at time.Time
	}
	var list []kv
	for id, r := range all {
		list = append(list, kv{id, r.Updated})
	}
	for len(all) > draftsLimit {
		oldest := 0
		for i := range list {
			if list[i].at.Before(list[oldest].at) {
				oldest = i
			}
		}
		delete(all, list[oldest].id)
		list = append(list[:oldest], list[oldest+1:]...)
	}
}
