package composer

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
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

// historyLimit bounds the entries kept in memory (the newest win).
const historyLimit = 5000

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
	if len(h.entries) > historyLimit {
		h.entries = h.entries[len(h.entries)-historyLimit:]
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

// Browse returns the texts to browse with Up, newest first, for a
// client that has no session: the prompts of this workspace (see
// browseOrder).
func (h *History) Browse(workspace string) []string {
	return browseOrder(h.Entries(), workspace, "")
}

// Entries returns all entries, oldest first.
func (h *History) Entries() []HistoryEntry {
	h.load()
	return h.entries
}

// browseWindow is how many of the workspace's newest prompts Up walks
// (Claude Code 2.1.336 reads a window of 100 history entries of the
// project).
const browseWindow = 100

// browseOrder orders entries (oldest first) for Up the way Claude Code
// 2.1.336 does (history readForProject): only the prompts of this
// workspace (Claude Code's project) are walked, from a window of its
// browseWindow newest prompts; the prompts of this session come first,
// newest first, then the other sessions' prompts of the workspace,
// newest first. So two sessions in one workspace each recall their own
// prompts before the other's, and other workspaces' prompts are never
// walked (Ctrl+R "everywhere" finds them). A text shows once, at its
// first position.
func browseOrder(entries []HistoryEntry, workspace, sessionID string) []string {
	var mine, others []HistoryEntry
	n := 0
	for i := len(entries) - 1; i >= 0 && n < browseWindow; i-- {
		e := entries[i]
		own := sessionID != "" && e.SessionID == sessionID
		if !own && e.Workspace != workspace {
			continue
		}
		n++
		if own {
			mine = append(mine, e)
		} else {
			others = append(others, e)
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, e := range append(mine, others...) {
		if seen[e.Text] {
			continue
		}
		seen[e.Text] = true
		out = append(out, e.Text)
	}
	return out
}

// Scope is the Ctrl+R search scope (COMP-06); Ctrl+S cycles it in
// Claude Code's order: everywhere (the default) → session → project →
// everywhere.
type Scope uint8

const (
	ScopeAll       Scope = iota // every prompt in the history file (Claude Code "everywhere")
	ScopeSession                // prompts of this session, from any client ("session")
	ScopeWorkspace              // prompts typed in this workspace ("project")
	numScopes
)

// String is Claude Code's name for the scope.
func (s Scope) String() string {
	switch s {
	case ScopeSession:
		return "session"
	case ScopeWorkspace:
		return "project"
	}
	return "everywhere"
}

// Next returns the following scope.
func (s Scope) Next() Scope { return (s + 1) % numScopes }

// mergedEntries joins the local history file, the session's prompts from
// other clients (Options.SessionPrompts, the session's user_message
// items) and the drafts cleared with Ctrl+C / Esc Esc, oldest first by
// time (stable).
func (m *Model) mergedEntries() []HistoryEntry {
	local := m.history.Entries()
	var extra []HistoryEntry
	if m.opts.SessionPrompts != nil {
		extra = append(extra, m.opts.SessionPrompts()...)
	}
	extra = append(extra, m.recalls...)
	if len(extra) == 0 {
		return local
	}
	all := make([]HistoryEntry, 0, len(local)+len(extra))
	all = append(all, local...)
	all = append(all, extra...)
	sort.SliceStable(all, func(i, j int) bool { return all[i].TS.Before(all[j].TS) })
	return all
}

// browseList is the Up/Down list: this session's prompts (local file,
// the session's prompts from other clients, cleared drafts), then the
// workspace's other prompts, each newest first (browseOrder).
func (m *Model) browseList() []string {
	return browseOrder(m.mergedEntries(), m.opts.Workspace, m.opts.SessionID)
}

// scopeList is the Ctrl+R candidate list for a scope, newest first,
// deduplicated.
func (m *Model) scopeList(s Scope) []string {
	entries := m.mergedEntries()
	seen := map[string]bool{}
	var out []string
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		switch s {
		case ScopeWorkspace:
			if e.Workspace != m.opts.Workspace {
				continue
			}
		case ScopeSession:
			if e.SessionID != m.opts.SessionID {
				continue
			}
		}
		if seen[e.Text] {
			continue
		}
		seen[e.Text] = true
		out = append(out, e.Text)
	}
	return out
}

// recallLimit is how many cleared drafts Up can recover (COMP-08).
const recallLimit = 10

// remember keeps a cleared draft for Up.
func (m *Model) remember(text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	for i, r := range m.recalls {
		if r.Text == text {
			m.recalls = append(m.recalls[:i], m.recalls[i+1:]...)
			break
		}
	}
	m.recalls = append(m.recalls, HistoryEntry{TS: m.opts.Now().UTC(), Workspace: m.opts.Workspace, SessionID: m.opts.SessionID, Text: text})
	if len(m.recalls) > recallLimit {
		m.recalls = m.recalls[len(m.recalls)-recallLimit:]
	}
}
