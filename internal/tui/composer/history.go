package composer

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// HistoryEntry is one submitted prompt in the local history file
// ($XDG_STATE_HOME/sxh/history.jsonl, plan D10).
type HistoryEntry struct {
	TS        time.Time `json:"ts"`
	Workspace string    `json:"workspace"`
	SessionID string    `json:"session_id"`
	Text      string    `json:"text"`
}

// History is the prompt history: an append-only JSONL file plus an
// in-memory list (oldest first). A missing or partly corrupt file is
// tolerated: bad lines are skipped.
type History struct {
	path    string
	entries []HistoryEntry
	loaded  bool
}

// NewHistory opens (lazily) the history at path; "" keeps it in memory.
func NewHistory(path string) *History { return &History{path: path} }

func (h *History) load() {
	if h.loaded {
		return
	}
	h.loaded = true
	if h.path == "" {
		return
	}
	f, err := os.Open(h.path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var e HistoryEntry
		if json.Unmarshal([]byte(line), &e) != nil || e.Text == "" {
			continue
		}
		h.entries = append(h.entries, e)
	}
}

// Append records a submitted prompt in memory and on disk (best effort:
// a write failure never blocks submitting).
func (h *History) Append(e HistoryEntry) error {
	h.load()
	h.entries = append(h.entries, e)
	if h.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(h.path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(h.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	return err
}

// Browse returns the texts to browse with Up, newest first: entries for
// workspace first, then the rest; duplicates keep their newest position.
func (h *History) Browse(workspace string) []string {
	h.load()
	seen := map[string]bool{}
	var out []string
	add := func(match bool) {
		for i := len(h.entries) - 1; i >= 0; i-- {
			e := h.entries[i]
			if (e.Workspace == workspace) != match || seen[e.Text] {
				continue
			}
			seen[e.Text] = true
			out = append(out, e.Text)
		}
	}
	add(true)
	add(false)
	return out
}

// Entries returns all entries, oldest first (for TUI-2's Ctrl+R search).
func (h *History) Entries() []HistoryEntry {
	h.load()
	return h.entries
}
