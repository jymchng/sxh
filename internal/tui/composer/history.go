package composer

import (
	"bufio"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/sxhhome"
)

// HistoryEntry is one submitted prompt of the local history file
// (~/.sxh/history.jsonl, plan D10). Text is the whole prompt, pastes
// expanded. Display and Pastes, when set, are the prompt as it was
// typed, with its large pastes collapsed, and the pasted texts: the
// file keeps that form, as Claude Code's history.jsonl does.
type HistoryEntry struct {
	TS        time.Time
	Workspace string
	SessionID string
	Text      string
	Display   string
	Pastes    map[int]string
}

// History is the prompt history: an append-only JSONL file plus an
// in-memory list (oldest first). The file has Claude Code's line shape
// ({display, pastedContents, timestamp, project, sessionId}); the lines
// older sxh versions wrote ({ts, workspace, session_id, text}) are read
// too. A missing or partly corrupt file is tolerated: bad lines are
// skipped.
type History struct {
	off     bool // Append records nothing (Options.NoHistory)
	path    string
	entries []HistoryEntry
	loaded  bool
	failed  bool // the file exists but could not be read
}

// historyLimit bounds the entries kept in memory (the newest win).
const historyLimit = 5000

// NewHistory opens (lazily) the history at path; "" keeps it in memory.
func NewHistory(path string) *History { return &History{path: path} }

// pasteDir is where the long pasted texts of the history are kept:
// paste-cache/ beside the file.
func (h *History) pasteDir() string {
	if h.path == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(h.path), sxhhome.PasteCacheDir)
}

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
		h.failed = !os.IsNotExist(err)
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4<<20)
	dir := h.pasteDir()
	defer func() { h.failed = h.failed || sc.Err() != nil }()
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		p, ok := sxhhome.DecodeHistory(dir, []byte(line))
		if !ok {
			continue
		}
		h.entries = append(h.entries, HistoryEntry{TS: p.Time, Workspace: p.Project, SessionID: p.SessionID, Text: p.Text, Display: p.Display, Pastes: p.Pastes})
	}
	if len(h.entries) > historyLimit {
		h.entries = h.entries[len(h.entries)-historyLimit:]
	}
}

// Append records a submitted prompt in memory and on disk (best effort:
// a write failure never blocks submitting).
func (h *History) Append(e HistoryEntry) error {
	if h.off {
		return nil
	}
	h.load()
	display, pastes := e.Display, e.Pastes
	h.entries = append(h.entries, e)
	if h.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(h.path), 0o700); err != nil {
		return err
	}
	b, err := sxhhome.EncodeHistory(h.pasteDir(),
		sxhhome.HistoryPrompt{Time: e.TS, Project: e.Workspace, SessionID: e.SessionID, Text: e.Text}, display, pastes)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(h.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(b, '\n'))
	return err
}

// ForgetLast drops the newest entry from this run's list when it is
// text; the file keeps its line. It is for a prompt an interrupt put
// back into the composer: Claude Code 2.1.358 (live) then no longer
// lists it under Ctrl+R, though its history.jsonl still has the line.
func (h *History) ForgetLast(text string) bool {
	h.load()
	n := len(h.entries)
	if n == 0 || h.entries[n-1].Text != text {
		return false
	}
	h.entries = h.entries[:n-1]
	return true
}

// Browse returns the texts to browse with Up, newest first, for a
// client that has no session: the prompts of this workspace (see
// browseOrder).
func (h *History) Browse(workspace string) []string {
	return browseOrder(h.Entries(), workspace, "")
}

// Failed reports a history file that exists but could not be read
// (Claude Code's picker then says "Couldn't read prompt history").
func (h *History) Failed() bool {
	h.load()
	return h.failed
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
