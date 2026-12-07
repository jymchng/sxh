package history

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
)

// File pre-image snapshots (D11). Before a tool with the write effect
// runs, the current content of the path it names (its ResourceKey, "path"
// by default) is stored in the artifact store (deduplicated by sha256)
// and a file_snapshots row records it with the session's newest item
// sequence. After the call the row gets the file's post state, which is
// what a later restore compares against to detect edits made since.
// Tools with the write effect whose resource is not a path (git_commit,
// worktrees) and shell commands are not snapshotted: rewind lists them as
// not restorable.

// snapshotPath returns the workspace-relative path a write tool call
// touches, or "" when the tool is not snapshotted.
func snapshotPath(def tools.Definition, input json.RawMessage, root string) string {
	if !hasEffect(def.Effects, tools.EffectWrite) {
		return ""
	}
	key := def.ResourceKey
	if key == "" {
		key = "path"
	}
	if key != "path" {
		return ""
	}
	var fields map[string]any
	if json.Unmarshal(input, &fields) != nil {
		return ""
	}
	p, _ := fields[key].(string)
	if strings.TrimSpace(p) == "" {
		return ""
	}
	rel, err := RelPath(root, p)
	if err != nil {
		return ""
	}
	return rel
}

func hasEffect(effects []tools.Effect, e tools.Effect) bool {
	for _, x := range effects {
		if x == e {
			return true
		}
	}
	return false
}

// beforeTool captures the pre-image of a write tool's path. Failures never
// block the tool: a path without a pre-image is recorded as skipped.
func (m *Module) beforeTool(ctx context.Context, c *agent.ToolCallInfo) (*tools.Result, error) {
	rel := snapshotPath(c.Definition, c.Input, c.WorkspacePath)
	if rel == "" {
		return nil, nil
	}
	// fileCheckpointingEnabled false: no pre-image, so rewind cannot
	// restore the file (Claude Code 2.1.337).
	if m.svc != nil && !m.svc.FileCheckpointingEnabled(ctx, c.SessionID) {
		return nil, nil
	}
	pre, err := m.snap.Capture(ctx, c.SessionID, c.WorkspacePath, rel)
	if err != nil {
		m.svc.Logger().Warn("snapshot: capture", "session", c.SessionID, "path", rel, "err", err)
		return nil, nil
	}
	db := m.svc.DB()
	seq, err := m.svc.Repos().Items.LatestSeqTx(ctx, db.SQL(), c.SessionID)
	if err != nil {
		seq = 0
	}
	row := &sqlite.FileSnapshot{
		ID: domain.NewID("snp"), SessionID: c.SessionID, TurnID: c.TurnID, CallID: c.CallID, Tool: c.Name,
		Path: rel, Existed: pre.Existed, ArtifactID: pre.ArtifactID, SHA256: pre.SHA256, Size: pre.Size,
		Mode: pre.Mode, Skipped: pre.Skipped, ItemSeq: seq,
	}
	if err := db.WithTx(ctx, func(tx *sqlite.Tx) error {
		if err := m.snaps.InsertTx(ctx, tx, row); err != nil {
			return err
		}
		_, err := m.snaps.PruneTx(ctx, tx, c.SessionID, m.cfg.EffectiveSnapshotRetention())
		return err
	}); err != nil {
		m.svc.Logger().Warn("snapshot: store", "session", c.SessionID, "path", rel, "err", err)
		return nil, nil
	}
	m.mu.Lock()
	k := m.callKey(c.TurnID, c.CallID)
	m.pending[k] = append(m.pending[k], pendingSnap{id: row.ID, rel: rel})
	m.mu.Unlock()
	return nil, nil
}

// afterTool records the post state of the paths captured for the call and
// closes the call's live output tail.
func (m *Module) afterTool(ctx context.Context, c *agent.ToolCallInfo, _ *tools.Result) {
	m.tails.Finish(c.CallID)
	m.mu.Lock()
	k := m.callKey(c.TurnID, c.CallID)
	snaps := m.pending[k]
	delete(m.pending, k)
	m.mu.Unlock()
	for _, sn := range snaps {
		state, sha := Probe(c.WorkspacePath, sn.rel)
		if state == StateOther {
			continue // leave unknown: restore will refuse without force
		}
		if err := m.snaps.SetPostTx(ctx, m.svc.DB().SQL(), sn.id, state, sha); err != nil {
			m.svc.Logger().Warn("snapshot: post state", "snapshot", sn.id, "err", err)
		}
	}
}

// toolEvent keeps the replayable tail of live tool output.
func (m *Module) toolEvent(sessionID, eventType string, payload map[string]any) {
	if eventType != "tool.output" {
		return
	}
	chunk, _ := payload["chunk"].(string)
	callID, _ := payload["call_id"].(string)
	turnID, _ := payload["turn_id"].(string)
	tool, _ := payload["tool"].(string)
	stream, _ := payload["stream"].(string)
	off := int64(-1)
	switch v := payload["offset"].(type) {
	case int64:
		off = v
	case int:
		off = int64(v)
	case float64:
		off = int64(v)
	}
	m.tails.AppendStream(sessionID, turnID, callID, tool, stream, off, chunk)
}
