// Package teams is the on-disk state of Claude Code's agent teams
// (CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS, 2.1.339), laid out as Claude
// Code lays it out under its configuration directory, here sxh's home:
//
//	<home>/teams/session-<id8>/config.json         the team and its members
//	<home>/teams/session-<id8>/inboxes/<name>.json  one mailbox per member
//
// (the shared task list is <home>/tasks/session-<id8>/, package tasks).
//
// One sxh-daemon writes the files; a mutex per team serializes the
// writes. The texts the model sees (envelopes, protocol messages, tool
// results) are Claude Code's, captured from 2.1.339 (docs/protocol/agents.md
// "Agent teams").
package teams

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// LeadName is the team lead's member name (Claude Code's "team-lead").
const LeadName = "team-lead"

// Member types and backends as Claude Code writes them.
const (
	AgentTypeLead   = "team-lead"
	PaneLeader      = "leader"
	PaneInProcess   = "in-process"
	BackendInProces = "in-process"
)

// LeadColor is the colour Claude Code gives the lead in routing data.
const LeadColor = "red"

// Colors are the teammates' colours in the order Claude Code hands them
// out (captured: the first teammate blue, the second green; the lead
// holds red).
var Colors = []string{"blue", "green", "yellow", "purple", "orange", "pink", "cyan", "red"}

// NamePattern is the Agent tool's pattern for a teammate's name.
var NamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// Name is the team of a lead session: "session-" and the first eight
// characters of its id (Claude Code's session UUID; sxh's id without
// its "ses_" prefix).
func Name(leadSessionID string) string {
	id := leadSessionID
	if i := strings.IndexByte(id, '_'); i >= 0 {
		id = id[i+1:]
	}
	if len(id) > 8 {
		id = id[:8]
	}
	return "session-" + id
}

// AgentID is a member's agentId in the team config: "<name>@<team>".
func AgentID(name, team string) string { return name + "@" + team }

// LeadProcess is the lead's process record.
type LeadProcess struct {
	PID       int    `json:"pid"`
	PIDSpace  string `json:"pidSpace,omitempty"`
	ClaimedAt int64  `json:"claimedAt"`
	ProcStart string `json:"procStart,omitempty"`
}

// Member is one member of the team config, with Claude Code's field
// names and order.
type Member struct {
	AgentID           string   `json:"agentId"`
	Name              string   `json:"name"`
	AgentType         string   `json:"agentType"`
	Color             string   `json:"color,omitempty"`
	JoinedAt          int64    `json:"joinedAt"`
	TmuxPaneID        string   `json:"tmuxPaneId"`
	Model             string   `json:"model,omitempty"`
	PlanModeRequired  *bool    `json:"planModeRequired,omitempty"`
	CWD               string   `json:"cwd"`
	Subscriptions     []string `json:"subscriptions"`
	BackendType       string   `json:"backendType"`
	SessionID         string   `json:"sessionId,omitempty"` // sxh: the member's session
}

// Config is a team's config.json.
type Config struct {
	Name          string       `json:"name"`
	CreatedAt     int64        `json:"createdAt"`
	LeadAgentID   string       `json:"leadAgentId"`
	LeadSessionID string       `json:"leadSessionId"`
	LeadProcess   *LeadProcess `json:"leadProcess,omitempty"`
	Members       []Member     `json:"members"`
}

// Member returns the member called name.
func (c *Config) Member(name string) (Member, bool) {
	for _, m := range c.Members {
		if m.Name == name {
			return m, true
		}
	}
	return Member{}, false
}

// MemberBySession returns the member whose session is sessionID.
func (c *Config) MemberBySession(sessionID string) (Member, bool) {
	if sessionID == c.LeadSessionID {
		return c.Member(LeadName)
	}
	for _, m := range c.Members {
		if m.SessionID == sessionID && sessionID != "" {
			return m, true
		}
	}
	return Member{}, false
}

// NextColor is the colour of the next teammate.
func (c *Config) NextColor() string {
	n := 0
	for _, m := range c.Members {
		if m.Name != LeadName {
			n++
		}
	}
	return Colors[n%len(Colors)]
}

// Entry is one mailbox entry, with Claude Code's field names.
type Entry struct {
	From      string `json:"from"`
	Text      string `json:"text"`
	Summary   string `json:"summary,omitempty"`
	Color     string `json:"color,omitempty"`
	Timestamp string `json:"timestamp"`
	MsgV      int    `json:"msgV"`
	MsgID     string `json:"msg_id"`
	Type      string `json:"type"`
	Read      bool   `json:"read"`
}

// NewEntry is an unread entry from a member.
func NewEntry(from, color, summary, text string, now time.Time) Entry {
	return Entry{From: from, Text: text, Summary: summary, Color: color, Timestamp: Timestamp(now),
		MsgV: 1, MsgID: UUID(), Type: "message"}
}

// Timestamp is Claude Code's ISO time with milliseconds.
func Timestamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

// UUID returns a random version-4 UUID (Claude Code's msg_id).
func UUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// ErrNoTeam: the team has no config.
var ErrNoTeam = errors.New("teams: no such team")

// Store is the teams directory (<home>/teams).
type Store struct {
	root string

	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

// New returns the store rooted at dir.
func New(dir string) *Store { return &Store{root: dir, locks: map[string]*sync.Mutex{}} }

// Root is the teams directory.
func (s *Store) Root() string { return s.root }

// Dir is a team's directory.
func (s *Store) Dir(team string) string { return filepath.Join(s.root, safe(team)) }

func (s *Store) configPath(team string) string { return filepath.Join(s.Dir(team), "config.json") }

// InboxPath is a member's mailbox file.
func (s *Store) InboxPath(team, name string) string {
	return filepath.Join(s.Dir(team), "inboxes", safe(name)+".json")
}

var unsafe = regexp.MustCompile(`[^a-zA-Z0-9_.@-]`)

func safe(s string) string {
	s = unsafe.ReplaceAllString(s, "-")
	if s == "" || s == "." || s == ".." {
		return "-"
	}
	return s
}

func (s *Store) lock(team string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.locks[team]
	if l == nil {
		l = &sync.Mutex{}
		s.locks[team] = l
	}
	return l
}

// Load reads a team's config.
func (s *Store) Load(team string) (*Config, error) {
	l := s.lock(team)
	l.Lock()
	defer l.Unlock()
	return s.load(team)
}

func (s *Store) load(team string) (*Config, error) {
	b, err := os.ReadFile(s.configPath(team))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoTeam
	}
	if err != nil {
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("teams: %s: %w", s.configPath(team), err)
	}
	return &c, nil
}

func (s *Store) save(c *Config) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(s.configPath(c.Name), b)
}

// Ensure creates the team of a lead session when it has no config yet
// (Claude Code writes it when the session starts with agent teams on),
// and returns the config.
func (s *Store) Ensure(leadSessionID, cwd string, now time.Time) (*Config, error) {
	team := Name(leadSessionID)
	l := s.lock(team)
	l.Lock()
	defer l.Unlock()
	if c, err := s.load(team); err == nil {
		return c, nil
	} else if !errors.Is(err, ErrNoTeam) {
		return nil, err
	}
	ms := now.UnixMilli()
	c := &Config{
		Name: team, CreatedAt: ms, LeadAgentID: AgentID(LeadName, team), LeadSessionID: leadSessionID,
		LeadProcess: &LeadProcess{PID: os.Getpid(), ClaimedAt: ms},
		Members: []Member{{
			AgentID: AgentID(LeadName, team), Name: LeadName, AgentType: AgentTypeLead, JoinedAt: ms,
			TmuxPaneID: PaneLeader, CWD: cwd, Subscriptions: []string{}, BackendType: BackendInProces,
			SessionID: leadSessionID,
		}},
	}
	if err := s.save(c); err != nil {
		return nil, err
	}
	return c, nil
}

// Update changes a team's config under its lock.
func (s *Store) Update(team string, fn func(c *Config) error) (*Config, error) {
	l := s.lock(team)
	l.Lock()
	defer l.Unlock()
	c, err := s.load(team)
	if err != nil {
		return nil, err
	}
	if err := fn(c); err != nil {
		return nil, err
	}
	return c, s.save(c)
}

// AddMember adds (or replaces, by name) a member.
func (s *Store) AddMember(team string, m Member) (*Config, error) {
	return s.Update(team, func(c *Config) error {
		out := c.Members[:0]
		for _, o := range c.Members {
			if o.Name != m.Name {
				out = append(out, o)
			}
		}
		c.Members = append(out, m)
		return nil
	})
}

// RemoveMember removes a member (Claude Code: "[TeammateTool] Removed
// teammate from team file").
func (s *Store) RemoveMember(team, name string) (*Config, error) {
	return s.Update(team, func(c *Config) error {
		out := c.Members[:0]
		for _, o := range c.Members {
			if o.Name != name {
				out = append(out, o)
			}
		}
		c.Members = out
		return nil
	})
}

// Delete removes a team's config and mailboxes (Claude Code removes the
// team when its lead session ends; the task list stays).
func (s *Store) Delete(team string) error {
	l := s.lock(team)
	l.Lock()
	defer l.Unlock()
	return os.RemoveAll(s.Dir(team))
}

// Append writes an entry to a member's mailbox. A message counts as sent
// only when this write succeeds (Claude Code).
func (s *Store) Append(team, name string, e Entry) error {
	l := s.lock(team)
	l.Lock()
	defer l.Unlock()
	box, err := s.readInbox(team, name)
	if err != nil {
		return err
	}
	return s.writeInbox(team, name, append(box, e))
}

// TakeUnread returns a member's unread entries and empties its mailbox
// (Claude Code leaves "[]" once the entries are read). Malformed entries
// are dropped.
func (s *Store) TakeUnread(team, name string) ([]Entry, error) {
	l := s.lock(team)
	l.Lock()
	defer l.Unlock()
	box, err := s.readInbox(team, name)
	if err != nil || len(box) == 0 {
		return nil, err
	}
	var out []Entry
	for _, e := range box {
		if !e.Read && strings.TrimSpace(e.Text) != "" {
			out = append(out, e)
		}
	}
	return out, s.writeInbox(team, name, []Entry{})
}

// Unread counts a member's unread entries.
func (s *Store) Unread(team, name string) int {
	l := s.lock(team)
	l.Lock()
	defer l.Unlock()
	box, _ := s.readInbox(team, name)
	n := 0
	for _, e := range box {
		if !e.Read {
			n++
		}
	}
	return n
}

func (s *Store) readInbox(team, name string) ([]Entry, error) {
	b, err := os.ReadFile(s.InboxPath(team, name))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var raw []json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, nil // a damaged mailbox reads as empty and is rewritten
	}
	out := make([]Entry, 0, len(raw))
	for _, r := range raw {
		var e Entry
		if json.Unmarshal(r, &e) == nil && e.Text != "" {
			out = append(out, e)
		}
	}
	return out, nil
}

func (s *Store) writeInbox(team, name string, box []Entry) error {
	if box == nil {
		box = []Entry{}
	}
	b, err := json.MarshalIndent(box, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(s.InboxPath(team, name), b)
}

// writeFile writes b atomically (a temporary file renamed over path).
func writeFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}
