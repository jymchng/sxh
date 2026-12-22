package application

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// The instruction files of a conversation, as sent (Claude Code 2.1.347
// and later, D347-18; captures/cc-2.1.351/resume-instructions).
//
// The instructions block that opens the first user message stays as it
// was first sent: the files are not read again for every request, so
// the cached prefix of the conversation does not move when a CLAUDE.md
// is edited. The copy is a context item with no text (source
// ContextSourceInstructions), written with the first model call; a
// fork's copy of the conversation holds it too. After a compaction that
// covers it, the next model call reads the files again and writes a new
// one.
//
// At a resume (a client attaches to the session: --continue, --resume,
// /resume; or the daemon restarted) the files are read again before the
// next prompt. When one differs from the copy the conversation holds,
// a context item (source ContextSourceInstructionsReread) is stored
// before the prompt: Claude Code's "Instruction files were re-read when
// this session started…" reminder, which the model reads in the same
// user message as the prompt. Each later resume with another change
// adds one; earlier ones stay.
const (
	ContextSourceInstructions       = "instructions"
	ContextSourceInstructionsReread = agent.ContextSourceInstructionsReread
)

// InstructionsRecord is the "instructions" member of such an item, as
// Claude Code's transcript attachment {type: "instructions"}: the first
// copy has the files alone; a re-read has changed true, reason
// "session_start", the files that differ and the paths that are gone.
type InstructionsRecord struct {
	Files   []InstructionsRecordFile `json:"files"`
	Removed []string                 `json:"removed,omitempty"`
	Changed bool                     `json:"changed,omitempty"`
	Reason  string                   `json:"reason,omitempty"`
}

// InstructionsRecordFile is one file of an InstructionsRecord; Type is
// Claude Code's kind (Project, Local, User, Managed).
type InstructionsRecordFile struct {
	Path    string `json:"path"`
	Type    string `json:"type"`
	Content string `json:"content"`
}

// instructionsItem is the content of both items.
type instructionsItem struct {
	Text         string             `json:"text"`
	Source       string             `json:"source"`
	Instructions InstructionsRecord `json:"instructions"`
}

// sentInstructions is the state kept in memory per session.
type sentInstructions struct {
	mu sync.Mutex
	// first caches a session's first copy: its item's seq and files.
	first map[string]sentCopy
	// resumed are the sessions a client attached to since their last
	// re-read, and checked the sessions re-read in this daemon's life
	// (a session not in it was last used by an earlier process).
	resumed, checked map[string]bool
}

type sentCopy struct {
	seq   int64
	files []ccprompt.InstructionFile
}

func recordFiles(files []ccprompt.InstructionFile) []InstructionsRecordFile {
	out := make([]InstructionsRecordFile, 0, len(files))
	for _, f := range files {
		out = append(out, InstructionsRecordFile{Path: f.Path, Type: f.Kind, Content: f.Content})
	}
	return out
}

func promptFiles(files []InstructionsRecordFile) []ccprompt.InstructionFile {
	out := make([]ccprompt.InstructionFile, 0, len(files))
	for _, f := range files {
		out = append(out, ccprompt.InstructionFile{Path: f.Path, Kind: f.Type, Content: f.Content})
	}
	return out
}

// instructionsSent returns the first copy the session's conversation
// holds: the newest one no compaction has replaced.
func (m *workspaceModule) instructionsSent(ctx context.Context, sessionID string) (sentCopy, bool) {
	db := m.s.db.SQL()
	// covered: the copy at seq is gone from the conversation (rewound)
	// or a later compaction summarized the part that holds it.
	covered := func(seq int64) bool {
		var live, over int
		err := db.QueryRowContext(ctx, `SELECT
			(SELECT COUNT(*) FROM conversation_items WHERE session_id = ?1 AND seq = ?2 AND rewound_at IS NULL),
			(SELECT COUNT(*) FROM conversation_items
			  WHERE session_id = ?1 AND type = ?3 AND rewound_at IS NULL AND seq > ?2
			    AND COALESCE(json_extract(content, '$.from_seq'), 0) <= ?2 AND json_extract(content, '$.through_seq') >= ?2)`,
			sessionID, seq, string(conversation.Compaction)).Scan(&live, &over)
		return err != nil || live == 0 || over > 0
	}
	m.sent.mu.Lock()
	c, ok := m.sent.first[sessionID]
	m.sent.mu.Unlock()
	if ok {
		if !covered(c.seq) {
			return c, true
		}
		m.sent.mu.Lock()
		delete(m.sent.first, sessionID)
		m.sent.mu.Unlock()
	}
	var seq int64
	var raw string
	err := db.QueryRowContext(ctx, `SELECT seq, content FROM conversation_items
		WHERE session_id = ? AND type = ? AND rewound_at IS NULL AND json_extract(content, '$.source') = ?
		ORDER BY seq DESC LIMIT 1`, sessionID, string(conversation.Context), ContextSourceInstructions).Scan(&seq, &raw)
	if err != nil || covered(seq) {
		return sentCopy{}, false
	}
	var it instructionsItem
	if json.Unmarshal([]byte(raw), &it) != nil {
		return sentCopy{}, false
	}
	c = sentCopy{seq: seq, files: promptFiles(it.Instructions.Files)}
	m.rememberSent(sessionID, c)
	return c, true
}

func (m *workspaceModule) rememberSent(sessionID string, c sentCopy) {
	m.sent.mu.Lock()
	defer m.sent.mu.Unlock()
	if m.sent.first == nil {
		m.sent.first = map[string]sentCopy{}
	}
	if len(m.sent.first) > 4096 {
		clear(m.sent.first)
	}
	m.sent.first[sessionID] = c
}

// commitInstructionsItem stores one of the two items and returns its
// seq.
func (m *workspaceModule) commitInstructionsItem(ctx context.Context, sessionID, turnID string, content instructionsItem) (int64, error) {
	raw, err := json.Marshal(content)
	if err != nil {
		return 0, err
	}
	item, err := conversation.New(sessionID, turnID, conversation.Context, raw)
	if err != nil {
		return 0, err
	}
	s := m.s
	if _, err := s.events.Commit(ctx, sessionID, func(tx *sqlTx) error {
		return s.repos.Items.AppendTx(ctx, tx, item)
	}, evm(event.MessageCreated, map[string]any{"item_id": item.ID, "turn_id": turnID, "type": string(item.Type), "source": content.Source})); err != nil {
		return 0, err
	}
	return item.Seq, nil
}

// instructionsForCall is the files of the instructions block of a model
// call: the conversation's first copy when it has one; else current,
// the files as they are on disk now, which a model call (not a preview)
// records as the first copy.
func (m *workspaceModule) instructionsForCall(ctx context.Context, info agent.TurnInfo, current []ccprompt.InstructionFile) []ccprompt.InstructionFile {
	if c, ok := m.instructionsSent(ctx, info.SessionID); ok {
		return c.files
	}
	if info.Iteration < 1 || info.TurnID == "" {
		return current // a preview: what the first call would send
	}
	seq, err := m.commitInstructionsItem(context.WithoutCancel(ctx), info.SessionID, info.TurnID, instructionsItem{
		Source: ContextSourceInstructions, Instructions: InstructionsRecord{Files: recordFiles(current)},
	})
	if err != nil {
		if ctx.Err() == nil {
			m.s.log.Warn("workspace: instructions as sent not recorded", "session", info.SessionID, "error", err.Error())
		}
		return current
	}
	m.rememberSent(info.SessionID, sentCopy{seq: seq, files: current})
	m.noteInstructionsShown(ctx, info.SessionID, current)
	// The files were read now: nothing to read again for this resume.
	m.sent.mu.Lock()
	delete(m.sent.resumed, info.SessionID)
	if m.sent.checked == nil {
		m.sent.checked = map[string]bool{}
	}
	m.sent.checked[info.SessionID] = true
	m.sent.mu.Unlock()
	return current
}

// noteInstructionsShown counts the instruction files of an interactive
// session's first message as seen, as Claude Code's terminal does (under
// -p they are not counted; live, 2.1.354).
func (m *workspaceModule) noteInstructionsShown(ctx context.Context, sessionID string, files []ccprompt.InstructionFile) {
	sess, err := m.s.SessionGet(ctx, sessionID)
	if err != nil || sess.Metadata[MetaInteractive] != "true" {
		return
	}
	for _, f := range files {
		noteInstructionFile(sessionID, f.Path)
	}
}

// noteInstructionFile counts an instruction file in the context as seen.
func noteInstructionFile(sessionID, path string) {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	if data, err := os.ReadFile(path); err == nil {
		builtin.NoteFileShown(sessionID, path, data, false)
	}
}

// noteResumed marks a session a client attached to: its instruction
// files are read again before its next prompt.
func (m *workspaceModule) noteResumed(sessionID string) {
	m.sent.mu.Lock()
	defer m.sent.mu.Unlock()
	if m.sent.resumed == nil {
		m.sent.resumed = map[string]bool{}
	}
	m.sent.resumed[sessionID] = true
}

// rereadInstructions runs at a turn's start, before its user message is
// stored: after a resume it reads the instruction files again and
// stores Claude Code's re-read reminder when they differ from the
// copies the conversation holds.
func (m *workspaceModule) rereadInstructions(ctx context.Context, t TurnStart) {
	s := m.s
	m.sent.mu.Lock()
	due := m.sent.resumed[t.SessionID] || !m.sent.checked[t.SessionID]
	delete(m.sent.resumed, t.SessionID)
	if m.sent.checked == nil {
		m.sent.checked = map[string]bool{}
	}
	if len(m.sent.checked) > 65536 {
		clear(m.sent.checked)
	}
	m.sent.checked[t.SessionID] = true
	m.sent.mu.Unlock()
	if !due || s.cfg.Instructions.Disabled {
		return
	}
	sess, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), t.SessionID)
	if err != nil || sess.Kind == session.KindSubagent {
		return // nobody resumes a subagent's conversation
	}
	first, ok := m.instructionsSent(ctx, t.SessionID)
	if !ok {
		return // nothing sent yet: the first call reads the files
	}
	// The copies the conversation holds: the first one, then what each
	// re-read replaced or removed.
	held := map[string]string{}
	var order []string
	for _, f := range first.files {
		held[f.Path] = f.Content
		order = append(order, f.Path)
	}
	rows, err := s.db.SQL().QueryContext(ctx, `SELECT content FROM conversation_items
		WHERE session_id = ? AND type = ? AND rewound_at IS NULL AND seq > ? AND json_extract(content, '$.source') = ?
		ORDER BY seq`, t.SessionID, string(conversation.Context), first.seq, ContextSourceInstructionsReread)
	if err != nil {
		return
	}
	for rows.Next() {
		var raw string
		var it instructionsItem
		if rows.Scan(&raw) != nil || json.Unmarshal([]byte(raw), &it) != nil {
			continue
		}
		for _, f := range it.Instructions.Files {
			if _, had := held[f.Path]; !had {
				order = append(order, f.Path)
			}
			held[f.Path] = f.Content
		}
		for _, p := range it.Instructions.Removed {
			delete(held, p)
		}
	}
	rows.Close()
	ms, err := s.modelSettings(sess)
	if err != nil {
		return
	}
	current := m.instructionFiles(ctx, sess, ms.ProviderName, ms.Model)
	var changed []ccprompt.InstructionFile
	now := map[string]bool{}
	for _, f := range current {
		now[f.Path] = true
		if old, had := held[f.Path]; !had || old != f.Content {
			changed = append(changed, f)
		}
	}
	var removed []string
	for _, p := range order {
		if _, had := held[p]; had && !now[p] {
			removed = append(removed, p)
		}
	}
	text := ccprompt.InstructionsReread(changed, removed)
	if text == "" {
		return
	}
	if _, err := m.commitInstructionsItem(ctx, t.SessionID, "", instructionsItem{
		Text: text, Source: ContextSourceInstructionsReread,
		Instructions: InstructionsRecord{Files: recordFiles(changed), Removed: removed, Changed: true, Reason: "session_start"},
	}); err != nil && ctx.Err() == nil {
		s.log.Warn("workspace: instructions re-read not recorded", "session", t.SessionID, "error", err.Error())
	}
}
