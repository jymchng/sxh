package homestore

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/memory"
	"github.com/sxh-io/sxh/internal/toolnames"
	"github.com/sxh-io/sxh/internal/version"
)

// The rows of a transcript file that are not conversation items, as
// Claude Code 2.1.339 writes them (docs/cc-parity/claude-storage.md §5,
// live capture docs/cc-parity/captures/storage-3g/):
//
//	mode, permission-mode          at the head of the file and after each turn
//	last-prompt, custom-title,     after each turn (Claude Code writes the
//	ai-title, agent-name           session's facts again at the tail)
//	queue-operation                a prompt queued behind a turn, taken or removed
//	file-history-snapshot          before a prompt: the file versions kept so far
//	file-history-delta             a file version kept for a tool call
//	tools-used                     the tools called so far, when one is new
//	cost-state                     the session's cost figures, after a turn
//	system compact_boundary        before the summary row of a compaction
//	system turn_duration           after a turn that ran to its end
//	attachment instructions        the instruction files of the session
//	attachment nested_memory       an instruction file a touched path loaded
//
// The request records (api-request-route, api-request-shape,
// api-request-blob, api-request) and the prompt_snapshot attachment are
// in requests.go.
//
// Claude Code's continued-in row belongs to its hand-over of a session
// to a background process ("[bg] continued-in record not written"): a
// session of sxh lives in the daemon and is never handed over, so sxh
// has no such row. Its atis-latch row ({"atis": ""} in every capture)
// has no meaning sxh could give it and is not written.

// transcriptFacts is what a session's file holds beside its conversation
// rows (home_transcripts.facts).
type transcriptFacts struct {
	// EventSeq is the sequence of the last event the fact rows were
	// written for.
	EventSeq int64 `json:"event_seq,omitempty"`
	// LastItem is the last conversation item written, Leaf the uuid of
	// the last row of the parent chain (that item, or a row written
	// after it that is no item: a boundary, an attachment).
	LastItem string `json:"last_item,omitempty"`
	Leaf     string `json:"leaf,omitempty"`
	// Rows counts the rows of the parent chain written so far; Timed is
	// the last turn with a turn_duration row.
	Rows  int    `json:"rows,omitempty"`
	Timed string `json:"timed,omitempty"`
	// Failed is the last turn with an API error row.
	Failed string `json:"failed,omitempty"`
	// LastTurn is the turn of the last conversation item written.
	LastTurn string `json:"last_turn,omitempty"`
	// ModeTurn is the turn whose first message was written (Row.PermissionMode).
	ModeTurn string `json:"mode_turn,omitempty"`
	// Queued are the turns with an enqueue row and no dequeue yet.
	Queued []string `json:"queued,omitempty"`
	// Tools are the tools the last tools-used row names.
	Tools []string `json:"tools,omitempty"`
	// AITitle is the generated title last written; Cost and
	// Instructions identify the last cost-state row and the last
	// instructions attachment.
	AITitle      string `json:"ai_title,omitempty"`
	Cost         string `json:"cost,omitempty"`
	Instructions string `json:"instructions,omitempty"`
}

// CompactMetadata is the compactMetadata of a compact_boundary row.
type CompactMetadata struct {
	// Trigger is "manual" (/compact) or "auto".
	Trigger    string `json:"trigger"`
	PreTokens  int64  `json:"preTokens"`
	PostTokens int64  `json:"postTokens"`
	// PreservedSegment names the rows from before the compaction that
	// follow the summary as they were: the first, the summary they hang
	// under, and the last.
	PreservedSegment *PreservedSegment `json:"preservedSegment,omitempty"`
}

// PreservedSegment is the preservedSegment of a CompactMetadata.
type PreservedSegment struct {
	HeadUUID   string `json:"headUuid"`
	AnchorUUID string `json:"anchorUuid"`
	TailUUID   string `json:"tailUuid"`
}

// factEvent is a stored event the fact rows are written from.
type factEvent struct {
	seq     int64
	typ     string
	at      time.Time
	payload json.RawMessage
}

// latestEvent is the sequence of the session's last stored event.
func (m *Module) latestEvent(ctx context.Context, sessionID string) int64 {
	var seq int64
	_ = m.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(sequence), 0) FROM events WHERE session_id=?`, sessionID).Scan(&seq)
	return seq
}

// factEvents loads the session's events after seq, up to through, that
// have a row.
func (m *Module) factEvents(ctx context.Context, sessionID string, seq, through int64) []factEvent {
	if through <= seq {
		return nil
	}
	rows, err := m.db.QueryContext(ctx, `SELECT sequence, type, occurred_at, payload FROM events
		WHERE session_id=? AND sequence>? AND sequence<=? AND type IN (?,?,?,?,?) ORDER BY sequence`,
		sessionID, seq, through, event.TurnQueued, event.TurnStarted, event.TurnQueuedDelivered, event.TurnCancelled, event.InstructionsLoaded)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []factEvent
	for rows.Next() {
		var ev factEvent
		var at int64
		var payload string
		if rows.Scan(&ev.seq, &ev.typ, &at, &payload) != nil {
			continue
		}
		ev.at, ev.payload = time.Unix(0, at), json.RawMessage(payload)
		out = append(out, ev)
	}
	return out
}

// factWriter writes the rows of one pass over a session.
type factWriter struct {
	m    *Module
	ctx  context.Context
	sess *session.Session
	st   *transcriptState
	rc   rowContext
	enc  *json.Encoder
	// sub: the file is a subagent's (conversation rows only).
	sub bool
}

// fact writes a row without a uuid.
func (w *factWriter) fact(v map[string]any) {
	v["sessionId"] = w.rc.sessionID
	_ = w.enc.Encode(orderedFact(v))
}

// orderedFact writes "type" first, as Claude Code's rows read.
type orderedFact map[string]any

func (f orderedFact) MarshalJSON() ([]byte, error) {
	keys := make([]string, 0, len(f))
	for k := range f {
		if k != "type" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteByte('{')
	put := func(k string, first bool) error {
		if !first {
			b.WriteByte(',')
		}
		kb, _ := json.Marshal(k)
		vb, err := marshalNoEscape(f[k])
		if err != nil {
			return err
		}
		b.Write(kb)
		b.WriteByte(':')
		b.Write(vb)
		return nil
	}
	first := true
	if _, ok := f["type"]; ok {
		if err := put("type", true); err != nil {
			return nil, err
		}
		first = false
	}
	for _, k := range keys {
		if err := put(k, first); err != nil {
			return nil, err
		}
		first = false
	}
	b.WriteByte('}')
	return []byte(b.String()), nil
}

// marshalNoEscape encodes v without escaping <, > and &.
func marshalNoEscape(v any) ([]byte, error) {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return []byte(strings.TrimSuffix(b.String(), "\n")), nil
}

// chainRow writes a row that is no conversation item at the end of the
// parent chain and makes it the chain's last row.
func (w *factWriter) chainRow(row Row, at time.Time) {
	row.IsSidechain, row.SessionID, row.AgentID = w.rc.side, w.rc.sessionID, w.rc.agentID
	row.CWD, row.Version, row.GitBranch, row.UserType, row.Entrypoint = w.rc.cwd, version.String(), w.rc.branch, "external", "sxh-daemon"
	row.Timestamp = at.UTC().Format(timeLayout)
	if row.UUID == "" {
		row.UUID = domain.NewID("row")
	}
	if row.Sxh == nil {
		// No conversation item: a row the daemon made for the file.
		kind, _ := row.Attachment["type"].(string)
		row.Sxh = &RowOrigin{ItemType: kind}
	}
	if row.Subtype != "compact_boundary" {
		row.ParentUUID = w.leaf()
	}
	_ = w.enc.Encode(row)
	w.st.facts.Leaf = row.UUID
	w.st.facts.Rows++
}

// turnDuration writes Claude Code's turn_duration system row of a turn
// that ran to its end: how long it took and how many rows the
// conversation has.
func (w *factWriter) turnDuration(turnID string) {
	if w.sub || turnID == "" || turnID == w.st.facts.Timed || w.st.facts.Leaf == "" {
		return
	}
	tr, err := w.m.app.TurnLookup(w.ctx, turnID)
	if err != nil || tr.SessionID != w.sess.ID || tr.Status != turn.Completed || tr.StartedAt == nil || tr.CompletedAt == nil {
		return
	}
	ms := tr.CompletedAt.Sub(*tr.StartedAt).Milliseconds()
	w.st.facts.Timed = turnID
	w.chainRow(Row{Type: "system", Subtype: "turn_duration", DurationMs: &ms, MessageCount: w.st.facts.Rows,
		Sxh: &RowOrigin{TurnID: turnID, ItemType: "turn_duration"}}, *tr.CompletedAt)
}

// apiErrorRow writes Claude Code's API error message of a turn a
// provider failure ended: an assistant row (model "<synthetic>") whose
// text is what the user read, with the request id, the HTTP status, the
// error class and, where Claude Code keeps it, the raw error
// (errorDetails).
func (w *factWriter) apiErrorRow(turnID string) {
	if w.sub || turnID == "" || turnID == w.st.facts.Failed || w.st.facts.Leaf == "" {
		return
	}
	tr, err := w.m.app.TurnLookup(w.ctx, turnID)
	if err != nil || tr.SessionID != w.sess.ID || tr.Status != turn.Failed || tr.CompletedAt == nil {
		return
	}
	text := application.TurnErrorMessage(tr)
	if text == "" {
		return
	}
	w.st.facts.Failed = turnID
	status, _ := strconv.Atoi(tr.Metadata[application.MetaErrorStatus])
	w.chainRow(Row{Type: "assistant",
		Message:           &Message{Role: "assistant", Model: "<synthetic>", Content: []map[string]any{{"type": "text", "text": text}}},
		IsAPIErrorMessage: true, Error: tr.Metadata[application.MetaErrorClass], APIError: tr.Metadata[application.MetaErrorAPI],
		ErrorDetails: tr.Metadata[application.MetaErrorDetails], RequestID: tr.Metadata[application.MetaErrorRequestID], APIErrorStatus: status,
		Sxh: &RowOrigin{TurnID: turnID, ItemType: "api_error"}}, *tr.CompletedAt)
}

// leaf is the last row of the parent chain (nil for an empty file).
func (w *factWriter) leaf() *string {
	if w.st.facts.Leaf == "" {
		return nil
	}
	leaf := w.st.facts.Leaf
	return &leaf
}

// item writes the row of a conversation item, with the rows that go
// before it. prev is the item before it in the conversation.
func (w *factWriter) item(it *conversation.Item, prev *string) error {
	if last := w.st.facts.LastTurn; it.TurnID != "" && last != "" && it.TurnID != last {
		// The first row of another turn: the turn before it ended (its
		// row is written here when the next turn began at once, and
		// when the file is written again from the start).
		w.apiErrorRow(last)
		w.turnDuration(last)
	}
	if it.TurnID != "" {
		w.st.facts.LastTurn = it.TurnID
	}
	// The item hangs under the chain's last row when that row follows
	// the item before it; after a rewind it hangs under the item it was
	// rewound to, so the file branches there as Claude Code's does.
	parent := prev
	if f := &w.st.facts; f.Leaf != "" && ((prev == nil && f.LastItem == "") || (prev != nil && *prev == f.LastItem)) {
		parent = w.leaf()
	}
	if !w.sub {
		switch it.Type {
		case conversation.UserMessage:
			w.dequeued(it.TurnID, it.CreatedAt)
			w.fileHistorySnapshot(it)
		case conversation.ToolCall:
			w.toolsUsed(it)
		case conversation.ToolResult:
			w.fileHistoryDeltas(it)
		}
	}
	if it.Type == conversation.Compaction {
		boundary := w.compactBoundary(it, parent)
		parent = &boundary
	}
	row := rowFor(it, parent, w.rc)
	if it.Type == conversation.UserMessage && !w.sub && it.TurnID != "" && it.TurnID != w.st.facts.ModeTurn {
		w.st.facts.ModeTurn = it.TurnID // a message sent while the turn works has none
		if row.RowSource == "" {
			if tr, err := w.m.app.TurnGet(w.ctx, w.sess.ID, it.TurnID); err == nil {
				row.PermissionMode = tr.Metadata[turn.MetaPermissionMode]
			}
		}
	}
	if err := w.enc.Encode(row); err != nil {
		return err
	}
	w.st.facts.LastItem, w.st.facts.Leaf = it.ID, it.ID
	w.st.facts.Rows++
	return nil
}

// compactBoundary writes Claude Code's compact_boundary system row of a
// compaction and returns its uuid: the summary row hangs under it. The
// row starts a new chain (parentUuid null) and names the row it follows
// in logicalParentUuid.
func (w *factWriter) compactBoundary(it *conversation.Item, parent *string) string {
	var c struct {
		ThroughSeq   int64  `json:"through_seq"`
		TokensBefore int64  `json:"tokens_before"`
		TokensAfter  int64  `json:"tokens_after"`
		Automatic    bool   `json:"automatic"`
		Scope        string `json:"scope"`
		Kept         bool   `json:"kept"`
	}
	_ = json.Unmarshal(it.Content, &c)
	meta := &CompactMetadata{Trigger: "manual", PreTokens: c.TokensBefore, PostTokens: c.TokensAfter}
	if c.Automatic {
		meta.Trigger = "auto"
	}
	if c.Kept && (c.Scope == "" || c.Scope == "all") {
		// The rows after the compacted range, kept as they were.
		var head, tail sql.NullString
		_ = w.m.db.QueryRowContext(w.ctx, `SELECT
			(SELECT id FROM conversation_items WHERE session_id=?1 AND seq>?2 AND seq<?3 AND rewound_at IS NULL ORDER BY seq LIMIT 1),
			(SELECT id FROM conversation_items WHERE session_id=?1 AND seq>?2 AND seq<?3 AND rewound_at IS NULL ORDER BY seq DESC LIMIT 1)`,
			it.SessionID, c.ThroughSeq, it.Seq).Scan(&head, &tail)
		if head.String != "" && tail.String != "" {
			meta.PreservedSegment = &PreservedSegment{HeadUUID: head.String, AnchorUUID: it.ID, TailUUID: tail.String}
		}
	}
	row := Row{
		Type: "system", Subtype: "compact_boundary", Content: "Conversation compacted", Level: "info",
		UUID: "bnd_" + strings.TrimPrefix(it.ID, domain.PrefixItem+"_"), LogicalParentUUID: parent, CompactMetadata: meta,
		Sxh: &RowOrigin{Seq: it.Seq, TurnID: it.TurnID, ItemType: string(it.Type)},
	}
	w.chainRow(row, it.CreatedAt)
	return row.UUID
}

// toolsUsed writes Claude Code's tools-used row when a call names a tool
// the session had not called yet: the tools called so far, in the order
// of their first call.
func (w *factWriter) toolsUsed(it *conversation.Item) {
	var call struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(it.Content, &call) != nil || call.Name == "" {
		return
	}
	name := toolnames.Current(call.Name)
	for _, t := range w.st.facts.Tools {
		if t == name {
			return
		}
	}
	w.st.facts.Tools = append(w.st.facts.Tools, name)
	w.fact(map[string]any{"type": "tools-used", "tools": append([]string{}, w.st.facts.Tools...)})
}

// fileBackup is a trackedFileBackups entry of Claude Code's file
// history rows.
type fileBackup struct {
	BackupFileName *string `json:"backupFileName"`
	Version        int     `json:"version"`
	BackupTime     string  `json:"backupTime"`
	RealParentDir  string  `json:"realParentDir"`
}

// fileHistorySnapshot writes Claude Code's file-history-snapshot row of
// a prompt: the newest version kept of every file tracked so far
// (file-history/<session>/<backupFileName>), by workspace path.
func (w *factWriter) fileHistorySnapshot(it *conversation.Item) {
	if !w.m.app.FileCheckpointingEnabled(w.ctx, w.sess.ID) {
		return
	}
	tracked := map[string]fileBackup{}
	rows, err := w.m.db.QueryContext(w.ctx, `SELECT path, version, backup, created_at FROM home_file_versions
		WHERE session_id=? AND created_at<=? ORDER BY path, version`, w.sess.ID, it.CreatedAt.UnixNano())
	if err == nil {
		for rows.Next() {
			var path, backup string
			var version int
			var at int64
			if rows.Scan(&path, &version, &backup, &at) != nil {
				continue
			}
			name := backup
			tracked[path] = fileBackup{BackupFileName: &name, Version: version,
				BackupTime: time.Unix(0, at).UTC().Format(timeLayout), RealParentDir: w.sess.WorkspacePath}
		}
		_ = rows.Close()
	}
	ts := it.CreatedAt.UTC().Format(timeLayout)
	w.fact(map[string]any{
		"type": "file-history-snapshot", "messageId": it.ID, "isSnapshotUpdate": false,
		"snapshot": map[string]any{"messageId": it.ID, "trackedFileBackups": tracked, "timestamp": ts},
	})
}

// fileHistoryDeltas writes Claude Code's file-history-delta rows of a
// tool call, before its result: one per file whose state was kept
// before the call ran. backupFileName is null for a file that did not
// exist (rewind deletes it).
func (w *factWriter) fileHistoryDeltas(result *conversation.Item) {
	var res struct {
		CallID string `json:"call_id"`
	}
	if json.Unmarshal(result.Content, &res) != nil || res.CallID == "" {
		return
	}
	rows, err := w.m.db.QueryContext(w.ctx, `SELECT f.path, f.existed, f.created_at, COALESCE(h.version, 0), COALESCE(h.backup, '')
		FROM file_snapshots f LEFT JOIN home_file_versions h ON h.snapshot_id=f.id
		WHERE f.session_id=? AND f.call_id=? AND f.turn_id=? AND f.skipped='' ORDER BY f.created_at, f.rowid`,
		w.sess.ID, res.CallID, result.TurnID)
	if err != nil {
		return
	}
	type delta struct {
		path, backup string
		existed      bool
		at           int64
		version      int
	}
	var deltas []delta
	for rows.Next() {
		var d delta
		if rows.Scan(&d.path, &d.existed, &d.at, &d.version, &d.backup) == nil {
			deltas = append(deltas, d)
		}
	}
	_ = rows.Close()
	if len(deltas) == 0 {
		return
	}
	var callItem, prompt sql.NullString
	_ = w.m.db.QueryRowContext(w.ctx, `SELECT
		(SELECT id FROM conversation_items WHERE session_id=?1 AND type=?2 AND json_extract(content, '$.call_id')=?3 ORDER BY seq DESC LIMIT 1),
		(SELECT id FROM conversation_items WHERE session_id=?1 AND type=?4 AND seq<?5 AND rewound_at IS NULL ORDER BY seq DESC LIMIT 1)`,
		w.sess.ID, string(conversation.ToolCall), res.CallID, string(conversation.UserMessage), result.Seq).Scan(&callItem, &prompt)
	for _, d := range deltas {
		at := time.Unix(0, d.at).UTC().Format(timeLayout)
		b := fileBackup{Version: d.version, BackupTime: at, RealParentDir: w.sess.WorkspacePath}
		if d.backup != "" {
			name := d.backup
			b.BackupFileName = &name
		}
		if b.Version == 0 {
			// No version file: the file did not exist. It is the version
			// after the newest one kept.
			var n int
			_ = w.m.db.QueryRowContext(w.ctx, `SELECT COALESCE(MAX(version), 0) FROM home_file_versions
				WHERE session_id=? AND path=? AND created_at<=?`, w.sess.ID, d.path, d.at).Scan(&n)
			b.Version = n + 1
		}
		w.fact(map[string]any{
			"type": "file-history-delta", "messageId": callItem.String, "snapshotMessageId": prompt.String,
			"trackingPath": d.path, "backup": b, "timestamp": at,
		})
	}
}

// event writes the rows of a stored event.
func (w *factWriter) event(ev factEvent) {
	w.st.facts.EventSeq = ev.seq
	var p struct {
		TurnID       string `json:"turn_id"`
		QueuedTurnID string `json:"queued_turn_id"`
		Error        string `json:"error"`
		Trigger      string `json:"trigger"`
		Files        []struct {
			Path  string   `json:"path"`
			Scope string   `json:"scope"`
			Bytes int      `json:"bytes"`
			Globs []string `json:"globs"`
		} `json:"files"`
	}
	_ = json.Unmarshal(ev.payload, &p)
	switch ev.typ {
	case event.TurnQueued:
		if p.TurnID == "" {
			return
		}
		content := ""
		if tr, err := w.m.app.TurnLookup(w.ctx, p.TurnID); err == nil {
			content = tr.Input
		}
		w.st.facts.Queued = append(w.st.facts.Queued, p.TurnID)
		w.fact(map[string]any{"type": "queue-operation", "operation": "enqueue",
			"timestamp": ev.at.UTC().Format(timeLayout), "content": content})
	case event.TurnStarted:
		w.dequeued(p.TurnID, ev.at)
	case event.TurnQueuedDelivered:
		w.dequeued(p.QueuedTurnID, ev.at)
	case event.TurnCancelled:
		if p.Error == "delivered_mid_turn" {
			// Taken by the running turn at a tool-round boundary.
			w.dequeued(p.TurnID, ev.at)
			return
		}
		// A queued prompt taken back before it ran.
		if w.unqueue(p.TurnID) {
			w.fact(map[string]any{"type": "queue-operation", "operation": "remove",
				"timestamp": ev.at.UTC().Format(timeLayout)})
		}
	case event.InstructionsLoaded:
		switch p.Trigger {
		case "turn_start":
			var sig strings.Builder
			files := make([]map[string]any, 0, len(p.Files))
			for _, f := range p.Files {
				sig.WriteString(f.Path + "\x00" + f.Scope + "\x00" + strconv.Itoa(f.Bytes) + "\n")
				files = append(files, map[string]any{"path": f.Path, "type": instructionType(f.Scope), "content": readInstruction(f.Path)})
			}
			// The memory index is part of the instructions: Claude
			// Code's type AutoMem.
			if path, content, ok := w.m.memoryIndex(w.ctx, w.sess.ID); ok {
				sig.WriteString(path + "\x00AutoMem\x00" + strconv.Itoa(len(content)) + "\n")
				files = append(files, map[string]any{"path": path, "type": "AutoMem", "content": content})
			}
			if sig.String() == w.st.facts.Instructions || len(files) == 0 {
				return
			}
			w.st.facts.Instructions = sig.String()
			w.chainRow(Row{Type: "attachment", Attachment: map[string]any{"type": "instructions", "files": files}}, ev.at)
		case "path":
			for _, f := range p.Files {
				c := map[string]any{"path": f.Path, "type": instructionType(f.Scope), "content": readInstruction(f.Path)}
				if len(f.Globs) > 0 {
					// A rule whose paths: matched the touched file.
					c["globs"], c["isRule"] = f.Globs, true
				}
				w.chainRow(Row{Type: "attachment", Attachment: map[string]any{"type": "nested_memory", "path": f.Path, "content": c}}, ev.at)
			}
		}
	}
}

// unqueue takes a turn from the queued list; false when it is not there.
func (w *factWriter) unqueue(turnID string) bool {
	for i, id := range w.st.facts.Queued {
		if id == turnID && turnID != "" {
			w.st.facts.Queued = append(w.st.facts.Queued[:i:i], w.st.facts.Queued[i+1:]...)
			return true
		}
	}
	return false
}

// dequeued writes the dequeue row of a queued prompt that was taken.
func (w *factWriter) dequeued(turnID string, at time.Time) {
	if w.unqueue(turnID) {
		w.fact(map[string]any{"type": "queue-operation", "operation": "dequeue", "timestamp": at.UTC().Format(timeLayout)})
	}
}

// memoryIndex is the session's memory index (the project's MEMORY.md):
// its path and content; false when memory is off or there is none.
func (m *Module) memoryIndex(ctx context.Context, sessionID string) (string, string, bool) {
	if !m.app.MemoryEnabled() {
		return "", "", false
	}
	content, _, err := m.app.MemoryGet(ctx, sessionID, memory.ScopeProject, memory.IndexFile)
	if err != nil || strings.TrimSpace(content) == "" {
		return "", "", false
	}
	list, err := m.app.MemoryList(ctx, sessionID)
	if err != nil || list.Roots[memory.ScopeProject] == "" {
		return "", "", false
	}
	return filepath.Join(list.Roots[memory.ScopeProject], memory.IndexFile), content, true
}

// instructionType is Claude Code's type of an instruction file (User,
// Project, Local, Managed) for sxh's scope; the memory index is AutoMem.
func instructionType(scope string) string {
	switch scope {
	case "user", "user_rule":
		return "User"
	case "local":
		return "Local"
	case "managed":
		return "Managed"
	}
	return "Project"
}

// readInstruction reads an instruction file for its attachment ("" when
// it cannot be read any more).
func readInstruction(path string) string {
	const max = 1 << 20
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	if len(b) > max {
		b = b[:max]
	}
	return strings.ToValidUTF8(string(b), "�")
}

// modeFacts writes the mode rows: Claude Code's "mode" (normal, or
// coordinator for its coordinator sessions, which sxh does not have) and
// the permission mode.
func (w *factWriter) modeFacts(mode string) {
	w.fact(map[string]any{"type": "mode", "mode": "normal"})
	if mode != "" {
		w.fact(map[string]any{"type": "permission-mode", "permissionMode": mode})
		w.st.mode = mode
	}
}

// aiTitle is the title the daemon generated for the session ("" for a
// name a user gave or a client derived).
func aiTitle(sess *session.Session) string {
	if sess.Metadata[session.MetaNameSource] == session.NameSourceAuto {
		return sess.Name
	}
	return ""
}

// sessionFacts writes the session's facts that changed and, with tail
// (a turn just ended, or the file was written from the start), all of
// them again as Claude Code does at the tail of the file: last-prompt,
// custom-title, ai-title, agent-name, mode, permission-mode, then the
// cost figures when they changed.
func (w *factWriter) sessionFacts(mode string, tail bool) {
	st := w.st
	title, ai := customTitle(w.sess), aiTitle(w.sess)
	titleFacts := func() {
		if title != "" {
			// Claude Code's /rename writes both: the session's name is
			// also the name of its agent.
			w.fact(map[string]any{"type": "custom-title", "customTitle": title})
		}
	}
	if title != st.title {
		if !tail {
			titleFacts()
			if title != "" {
				w.fact(map[string]any{"type": "agent-name", "agentName": title})
			}
		}
		w.m.writeCustomTitle(st.project, w.sess, title)
		st.title = title
	}
	if ai != st.facts.AITitle {
		if !tail && ai != "" {
			w.fact(map[string]any{"type": "ai-title", "aiTitle": ai})
		}
		st.facts.AITitle = ai
	}
	if mode != st.mode && mode != "" {
		if !tail {
			w.fact(map[string]any{"type": "permission-mode", "permissionMode": mode})
		}
		st.mode = mode
	}
	if !tail {
		return
	}
	last := map[string]any{"type": "last-prompt", "leafUuid": st.facts.Leaf}
	if p := w.m.lastPrompt(w.ctx, w.sess.ID); p != "" {
		last["lastPrompt"] = clip(p, 400)
	}
	if st.facts.Leaf != "" {
		w.fact(last)
	}
	titleFacts()
	if ai != "" {
		w.fact(map[string]any{"type": "ai-title", "aiTitle": ai})
	}
	if title != "" {
		w.fact(map[string]any{"type": "agent-name", "agentName": title})
	}
	w.fact(map[string]any{"type": "mode", "mode": "normal"})
	if mode != "" {
		w.fact(map[string]any{"type": "permission-mode", "permissionMode": mode})
	}
	w.costState()
}

// lastPrompt is the text of the session's last prompt.
func (m *Module) lastPrompt(ctx context.Context, sessionID string) string {
	rows, err := m.db.QueryContext(ctx, `SELECT content FROM conversation_items
		WHERE session_id=? AND type=? AND rewound_at IS NULL ORDER BY seq DESC LIMIT 20`, sessionID, string(conversation.UserMessage))
	if err != nil {
		return ""
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) != nil {
			continue
		}
		var c struct {
			Text string `json:"text"`
		}
		if json.Unmarshal([]byte(raw), &c) == nil && strings.TrimSpace(c.Text) != "" {
			return c.Text
		}
	}
	return ""
}

// costState writes Claude Code's cost-state row, the session's cost
// figures (Claude Code writes it when it exits and reads it on resume;
// a session of sxh does not exit, so the row follows a turn that added
// to the figures).
func (w *factWriter) costState() {
	type modelUsage struct {
		InputTokens                         int64   `json:"inputTokens"`
		OutputTokens                        int64   `json:"outputTokens"`
		ThinkingTokens                      int64   `json:"thinkingTokens"`
		CacheReadInputTokens                int64   `json:"cacheReadInputTokens"`
		CacheCreationInputTokens            int64   `json:"cacheCreationInputTokens"`
		CacheCreationEphemeral5mInputTokens int64   `json:"cacheCreationEphemeral5mInputTokens"`
		CacheCreationEphemeral1hInputTokens int64   `json:"cacheCreationEphemeral1hInputTokens"`
		WebSearchRequests                   int64   `json:"webSearchRequests"`
		CostUSD                             float64 `json:"costUSD"`
	}
	usage := map[string]modelUsage{}
	var apiMs, records, unpriced int64
	var cost float64
	rows, err := w.m.db.QueryContext(w.ctx, `SELECT model, COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0),
		COALESCE(SUM(cache_read_tokens),0), COALESCE(SUM(cache_write_tokens),0), COALESCE(SUM(duration_ms),0),
		COALESCE(SUM(cost_micro_usd),0), COUNT(*), COALESCE(SUM(CASE WHEN priced=0 THEN 1 ELSE 0 END),0)
		FROM usage_records WHERE session_id=? GROUP BY model ORDER BY model`, w.sess.ID)
	if err != nil {
		return
	}
	for rows.Next() {
		var model string
		var in, out, read, write, ms, micro, n, np int64
		if rows.Scan(&model, &in, &out, &read, &write, &ms, &micro, &n, &np) != nil {
			continue
		}
		usd := float64(micro) / 1e6
		usage[model] = modelUsage{InputTokens: in, OutputTokens: out, CacheReadInputTokens: read,
			CacheCreationInputTokens: write, CacheCreationEphemeral5mInputTokens: write, CostUSD: usd}
		apiMs, cost, records, unpriced = apiMs+ms, cost+usd, records+n, unpriced+np
	}
	_ = rows.Close()
	if records == 0 {
		return
	}
	var added, removed int64
	_ = w.m.db.QueryRowContext(w.ctx, `SELECT COALESCE(SUM(added),0), COALESCE(SUM(removed),0) FROM usage_line_changes WHERE session_id=?`, w.sess.ID).
		Scan(&added, &removed)
	sig := strconv.FormatInt(records, 10) + ":" + strconv.FormatFloat(cost, 'g', -1, 64) + ":" +
		strconv.FormatInt(added, 10) + ":" + strconv.FormatInt(removed, 10)
	if sig == w.st.facts.Cost {
		return
	}
	w.st.facts.Cost = sig
	w.fact(map[string]any{
		"type": "cost-state", "totalCostUSD": cost,
		// A usage record times the attempt that succeeded: both figures.
		"totalAPIDuration": apiMs, "totalAPIDurationWithoutRetries": apiMs,
		"totalLinesAdded": added, "totalLinesRemoved": removed,
		"totalDuration": w.m.now().Sub(w.sess.CreatedAt).Milliseconds(), "startTime": w.sess.CreatedAt.UnixMilli(),
		"modelUsage": usage, "hasUnknownModelCost": unpriced > 0,
	})
}
