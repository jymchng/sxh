// Package tasks is the task list of Claude Code 2.1.337's TaskCreate,
// TaskGet, TaskList and TaskUpdate tools, stored as Claude Code stores
// it: one directory per task list under the configuration directory
// (~/.sxh/tasks/<list id>/, Claude Code's ~/.claude/tasks/<list id>/),
// one pretty-printed JSON file per task (<id>.json), an empty .lock file
// and a .highwatermark file holding the highest id ever handed out, so
// that the id of a deleted task is never reused.
//
// The files are the store (as in Claude Code): a subagent and the
// session that started it, or the teammates of a team, share a list by
// sharing its id. One daemon writes them; a mutex per list serializes
// the writes.
package tasks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Statuses.
const (
	Pending    = "pending"
	InProgress = "in_progress"
	Completed  = "completed"
	// Deleted is TaskUpdate's status that removes the task.
	Deleted = "deleted"
)

// Task is one task file, with Claude Code's field names and order.
type Task struct {
	ID          string         `json:"id"`
	Subject     string         `json:"subject"`
	Description string         `json:"description"`
	ActiveForm  string         `json:"activeForm,omitempty"`
	Owner       string         `json:"owner,omitempty"`
	Status      string         `json:"status"`
	Blocks      []string       `json:"blocks"`
	BlockedBy   []string       `json:"blockedBy"`
	Metadata    map[string]any `json:"metadata,omitempty"`
}

// Files of a list directory.
const (
	highWaterMark = ".highwatermark"
	lockName      = ".lock"
)

var unsafeID = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

// Sanitize is Claude Code's PU: every character other than a letter, a
// digit, "_" and "-" becomes "-".
func Sanitize(id string) string { return unsafeID.ReplaceAllString(id, "-") }

// Store is the tasks directory (<config>/tasks).
type Store struct {
	root string

	mu    sync.Mutex
	locks map[string]*sync.Mutex
	subs  []func(listID string)
}

// New returns the store rooted at dir (<config>/tasks).
func New(dir string) *Store { return &Store{root: dir, locks: map[string]*sync.Mutex{}} }

// Root is the tasks directory.
func (s *Store) Root() string { return s.root }

// Dir is the directory of a list.
func (s *Store) Dir(listID string) string { return filepath.Join(s.root, Sanitize(listID)) }

func (s *Store) file(listID, id string) string {
	return filepath.Join(s.Dir(listID), Sanitize(id)+".json")
}

// Subscribe registers fn to run after a list changed (outside the
// list's lock).
func (s *Store) Subscribe(fn func(listID string)) {
	s.mu.Lock()
	s.subs = append(s.subs, fn)
	s.mu.Unlock()
}

func (s *Store) changed(listID string) {
	s.mu.Lock()
	subs := append([]func(string){}, s.subs...)
	s.mu.Unlock()
	for _, fn := range subs {
		fn(listID)
	}
}

func (s *Store) lock(listID string) func() {
	key := Sanitize(listID)
	s.mu.Lock()
	m := s.locks[key]
	if m == nil {
		m = &sync.Mutex{}
		s.locks[key] = m
	}
	s.mu.Unlock()
	m.Lock()
	return m.Unlock
}

// ensure creates the list directory and its .lock file.
func (s *Store) ensure(listID string) error {
	dir := s.Dir(listID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if f, err := os.OpenFile(filepath.Join(dir, lockName), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600); err == nil {
		_ = f.Close()
	}
	return nil
}

func (s *Store) readMark(listID string) int {
	b, err := os.ReadFile(filepath.Join(s.Dir(listID), highWaterMark))
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		return 0
	}
	return n
}

func (s *Store) writeMark(listID string, n int) error {
	return os.WriteFile(filepath.Join(s.Dir(listID), highWaterMark), []byte(strconv.Itoa(n)), 0o600)
}

// highestFile is the highest numeric id among the list's files.
func (s *Store) highestFile(listID string) int {
	ents, err := os.ReadDir(s.Dir(listID))
	if err != nil {
		return 0
	}
	max := 0
	for _, e := range ents {
		name := e.Name()
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		if n, err := strconv.Atoi(strings.TrimSuffix(name, ".json")); err == nil && n > max {
			max = n
		}
	}
	return max
}

// encode is JSON.stringify(task, null, 2).
func encode(t Task) []byte {
	if t.Blocks == nil {
		t.Blocks = []string{}
	}
	if t.BlockedBy == nil {
		t.BlockedBy = []string{}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(t)
	return bytes.TrimRight(buf.Bytes(), "\n")
}

func (s *Store) write(listID string, t Task) error {
	path := s.file(listID, t.ID)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, encode(t), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// read reads one task; nil when it does not exist or does not parse.
func (s *Store) read(listID, id string) *Task {
	b, err := os.ReadFile(s.file(listID, id))
	if err != nil {
		return nil
	}
	var t Task
	if json.Unmarshal(b, &t) != nil || t.ID == "" {
		return nil
	}
	switch t.Status {
	case Pending, InProgress, Completed:
	default:
		return nil
	}
	if t.Blocks == nil {
		t.Blocks = []string{}
	}
	if t.BlockedBy == nil {
		t.BlockedBy = []string{}
	}
	return &t
}

// Create adds a pending task and returns its id: one more than the
// highest id the list ever had.
func (s *Store) Create(listID string, t Task) (string, error) {
	unlock := s.lock(listID)
	if err := s.ensure(listID); err != nil {
		unlock()
		return "", err
	}
	next := s.highestFile(listID)
	if m := s.readMark(listID); m > next {
		next = m
	}
	t.ID = strconv.Itoa(next + 1)
	if t.Status == "" {
		t.Status = Pending
	}
	err := s.write(listID, t)
	unlock()
	if err != nil {
		return "", err
	}
	s.changed(listID)
	return t.ID, nil
}

// Get reads one task (nil when there is none).
func (s *Store) Get(listID, id string) *Task { return s.read(listID, id) }

// List returns the list's tasks in id order.
func (s *Store) List(listID string) []Task {
	ents, err := os.ReadDir(s.Dir(listID))
	if err != nil {
		return []Task{}
	}
	out := []Task{}
	for _, e := range ents {
		name := e.Name()
		if !strings.HasSuffix(name, ".json") || strings.HasPrefix(name, ".") {
			continue
		}
		if t := s.read(listID, strings.TrimSuffix(name, ".json")); t != nil {
			out = append(out, *t)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, _ := strconv.Atoi(out[i].ID)
		b, _ := strconv.Atoi(out[j].ID)
		return a < b
	})
	return out
}

// ErrNotFound: no task has the id.
var ErrNotFound = errors.New("task not found")

// Update applies fn to a task and writes the result (the id is kept).
func (s *Store) Update(listID, id string, fn func(*Task)) (*Task, error) {
	unlock := s.lock(listID)
	t := s.read(listID, id)
	if t == nil {
		unlock()
		return nil, ErrNotFound
	}
	fn(t)
	t.ID = id
	err := s.write(listID, *t)
	unlock()
	if err != nil {
		return nil, err
	}
	s.changed(listID)
	return t, nil
}

// Delete removes a task, raises the high-water mark to its id and takes
// it out of the other tasks' blocks and blockedBy. It reports whether
// the task existed.
func (s *Store) Delete(listID, id string) (bool, error) {
	unlock := s.lock(listID)
	if n, err := strconv.Atoi(id); err == nil && n > s.readMark(listID) {
		_ = s.ensure(listID)
		_ = s.writeMark(listID, n)
	}
	err := os.Remove(s.file(listID, id))
	if errors.Is(err, os.ErrNotExist) {
		unlock()
		return false, nil
	}
	if err != nil {
		unlock()
		return false, err
	}
	for _, t := range s.List(listID) {
		if contains(t.Blocks, id) || contains(t.BlockedBy, id) {
			t.Blocks, t.BlockedBy = without(t.Blocks, id), without(t.BlockedBy, id)
			_ = s.write(listID, t)
		}
	}
	unlock()
	s.changed(listID)
	return true, nil
}

// Block records that from blocks to (from.blocks gets to, to.blockedBy
// gets from). It reports false when either task is missing.
func (s *Store) Block(listID, from, to string) (bool, error) {
	unlock := s.lock(listID)
	a, b := s.read(listID, from), s.read(listID, to)
	if a == nil || b == nil {
		unlock()
		return false, nil
	}
	if from == to {
		// A task set to block itself has both lists (Claude Code 2.1.358,
		// live, tests/parity/told/auto-tasklist: "Blocked by: #2" and
		// "Blocks: #2"); two copies would write one list over the other.
		b = a
	}
	var err error
	if !contains(a.Blocks, to) {
		a.Blocks = append(a.Blocks, to)
		err = s.write(listID, *a)
	}
	if err == nil && !contains(b.BlockedBy, from) {
		b.BlockedBy = append(b.BlockedBy, from)
		err = s.write(listID, *b)
	}
	unlock()
	if err != nil {
		return false, err
	}
	s.changed(listID)
	return true, nil
}

// Reset empties a list whose tasks are all completed, keeping the
// high-water mark so ids keep growing (Claude Code's resetTaskList). It
// reports whether it did.
func (s *Store) Reset(listID string) bool {
	unlock := s.lock(listID)
	list := s.List(listID)
	if len(list) == 0 {
		unlock()
		return false
	}
	for _, t := range list {
		if t.Status != Completed {
			unlock()
			return false
		}
	}
	if hi := s.highestFile(listID); hi > s.readMark(listID) {
		_ = s.writeMark(listID, hi)
	}
	for _, t := range list {
		_ = os.Remove(s.file(listID, t.ID))
	}
	unlock()
	s.changed(listID)
	return true
}

// RemoveList deletes a list's directory.
func (s *Store) RemoveList(listID string) error {
	unlock := s.lock(listID)
	err := os.RemoveAll(s.Dir(listID))
	unlock()
	s.changed(listID)
	return err
}

// Unassign gives the open tasks of an owner back (owner cleared, status
// pending), as Claude Code does when a teammate shuts down. It returns
// the tasks it changed.
func (s *Store) Unassign(listID string, owners ...string) []Task {
	unlock := s.lock(listID)
	var out []Task
	for _, t := range s.List(listID) {
		if t.Status == Completed || t.Owner == "" || !contains(owners, t.Owner) {
			continue
		}
		t.Owner, t.Status = "", Pending
		if s.write(listID, t) == nil {
			out = append(out, t)
		}
	}
	unlock()
	if len(out) > 0 {
		s.changed(listID)
	}
	return out
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func without(list []string, v string) []string {
	out := []string{}
	for _, x := range list {
		if x != v {
			out = append(out, x)
		}
	}
	return out
}

// String is a debugging form.
func (t Task) String() string { return fmt.Sprintf("#%s [%s] %s", t.ID, t.Status, t.Subject) }
