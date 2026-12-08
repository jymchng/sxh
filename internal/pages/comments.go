package pages

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Comment threads on a page. A viewer (a person using a client, or the
// page's own comment endpoint) opens a thread or adds to one; a comment
// "sent to Claude" activates the thread, which then accepts the
// model's replies and resolution (Claude Code's activation).

// Authors.
const (
	AuthorClaude = "Claude"
)

// Comment is one comment.
type Comment struct {
	ID           string    `json:"id"`
	Author       string    `json:"author"`
	Text         string    `json:"text"`
	At           time.Time `json:"at"`
	SentToClaude bool      `json:"sent_to_claude,omitempty"`
}

// Thread is a comment thread.
type Thread struct {
	ID         string     `json:"id"`
	Path       string     `json:"path,omitempty"`   // the published file it is on
	Anchor     string     `json:"anchor,omitempty"` // quoted text it is on
	Activated  bool       `json:"activated"`
	Resolved   bool       `json:"resolved"`
	ResolvedBy string     `json:"resolved_by,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	Comments   []Comment  `json:"comments"`
	ResolvedAt *time.Time `json:"resolved_at,omitempty"`
}

// Errors of comment actions.
var (
	ErrNotActivated = errors.New("pages: the thread is not activated for Claude")
	ErrNoThread     = errors.New("pages: no such thread")
)

func (s *Store) commentsFile(id string) string { return filepath.Join(s.pageDir(id), "comments.json") }

// Threads lists a page's comment threads, oldest first.
func (s *Store) Threads(id string) ([]*Thread, error) {
	if _, err := s.Get(id); err != nil {
		return nil, err
	}
	return s.loadThreads(id)
}

func (s *Store) loadThreads(id string) ([]*Thread, error) {
	b, err := os.ReadFile(s.commentsFile(id))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []*Thread
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) saveThreads(id string, ts []*Thread) error {
	b, err := json.MarshalIndent(ts, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(s.commentsFile(id), b)
}

// CommentRequest adds a comment from a viewer.
type CommentRequest struct {
	ThreadID     string // empty opens a thread
	Author       string
	Text         string
	Path, Anchor string
	SentToClaude bool
}

// AddComment adds a viewer's comment and returns its thread.
func (s *Store) AddComment(id string, req CommentRequest) (*Thread, error) {
	if strings.TrimSpace(req.Text) == "" {
		return nil, errors.New("a comment needs text")
	}
	if len(req.Text) > 16<<10 {
		return nil, errors.New("a comment is at most 16 KB")
	}
	if req.Author == "" {
		req.Author = "you"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.Get(id); err != nil {
		return nil, err
	}
	ts, err := s.loadThreads(id)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	c := Comment{ID: "c" + newID()[:8], Author: req.Author, Text: req.Text, At: now, SentToClaude: req.SentToClaude}
	var th *Thread
	if req.ThreadID != "" {
		for _, t := range ts {
			if t.ID == req.ThreadID {
				th = t
			}
		}
		if th == nil {
			return nil, ErrNoThread
		}
	} else {
		th = &Thread{ID: "t" + newID()[:8], Path: req.Path, Anchor: req.Anchor, CreatedAt: now}
		ts = append(ts, th)
	}
	th.Comments = append(th.Comments, c)
	if req.SentToClaude || mentionsClaude(req.Text) {
		th.Activated = true
		th.Comments[len(th.Comments)-1].SentToClaude = true
	}
	return th, s.saveThreads(id, ts)
}

func mentionsClaude(text string) bool {
	return strings.Contains(strings.ToLower(text), "@claude")
}

// Reply posts the model's reply into an activated thread.
func (s *Store) Reply(id, threadID, text string) (*Thread, error) {
	if len(text) > MaxCommentBytes {
		return nil, fmt.Errorf("a reply is at most %d bytes of UTF-8; this one is %d", MaxCommentBytes, len(text))
	}
	if strings.TrimSpace(text) == "" {
		return nil, errors.New("`text` is required")
	}
	return s.updateThread(id, threadID, func(th *Thread) {
		th.Comments = append(th.Comments, Comment{ID: "c" + newID()[:8], Author: AuthorClaude, Text: text, At: time.Now().UTC()})
	})
}

// Resolve marks an activated thread resolved.
func (s *Store) Resolve(id, threadID, by string) (*Thread, error) {
	return s.updateThread(id, threadID, func(th *Thread) {
		now := time.Now().UTC()
		th.Resolved, th.ResolvedBy, th.ResolvedAt = true, by, &now
	})
}

// Reopen marks a thread open again (a person's action).
func (s *Store) Reopen(id, threadID string) (*Thread, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ts, err := s.loadThreads(id)
	if err != nil {
		return nil, err
	}
	for _, th := range ts {
		if th.ID == threadID {
			th.Resolved, th.ResolvedBy, th.ResolvedAt = false, "", nil
			return th, s.saveThreads(id, ts)
		}
	}
	return nil, ErrNoThread
}

func (s *Store) updateThread(id, threadID string, fn func(*Thread)) (*Thread, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.Get(id); err != nil {
		return nil, err
	}
	ts, err := s.loadThreads(id)
	if err != nil {
		return nil, err
	}
	for _, th := range ts {
		if th.ID != threadID {
			continue
		}
		if !th.Activated {
			return th, ErrNotActivated
		}
		fn(th)
		return th, s.saveThreads(id, ts)
	}
	return nil, ErrNoThread
}
