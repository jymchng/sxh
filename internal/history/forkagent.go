package history

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// copyForAgentFork copies the conversation of src, as it stands when its
// tool call callID runs, into dst: the Agent tool's subagent_type "fork"
// (Claude Code 2.1.337: "the fork inherits your full conversation
// context"). Every item before the call is copied except tool calls whose
// results are not in yet (the call itself, and calls of the same
// response); the turns they belong to are copied as finished turns.
func (m *Module) copyForAgentFork(ctx context.Context, src, dst, callID string) error {
	db := m.svc.DB().SQL()
	visible, err := m.hist.VisibleTx(ctx, db, src)
	if err != nil {
		return err
	}
	callID2 := func(it conversation.Item) string {
		var p struct {
			CallID string `json:"call_id"`
		}
		_ = json.Unmarshal(it.Content, &p)
		return p.CallID
	}
	cut := int64(-1)
	for _, it := range visible {
		if it.Type == conversation.ToolCall && callID2(it) == callID {
			cut = it.Seq
			break
		}
	}
	answered := map[string]bool{}
	for _, it := range visible {
		if it.Type == conversation.ToolResult && (cut < 0 || it.Seq < cut) {
			answered[callID2(it)] = true
		}
	}
	var items []conversation.Item
	for _, it := range visible {
		if cut >= 0 && it.Seq >= cut {
			break
		}
		if it.Type == conversation.ToolCall && !answered[callID2(it)] {
			continue
		}
		items = append(items, it)
	}
	turnMap := map[string]string{}
	var newTurns []*turn.Turn
	for _, it := range items {
		if _, ok := turnMap[it.TurnID]; ok || it.TurnID == "" {
			continue
		}
		orig, err := m.svc.TurnLookup(ctx, it.TurnID)
		if err != nil {
			continue
		}
		cp := *orig
		cp.ID = domain.NewTurnID()
		cp.SessionID = dst
		cp.ExecutionID = ""
		cp.Metadata = copyMap(orig.Metadata)
		cp.Metadata["forked_from_turn"] = orig.ID
		if cp.Status.Active() {
			cp.Status = turn.Completed
		}
		turnMap[it.TurnID] = cp.ID
		newTurns = append(newTurns, &cp)
	}
	return m.svc.DB().WithTx(ctx, func(tx *sqlite.Tx) error {
		for _, t := range newTurns {
			if err := m.svc.Repos().Turns.InsertTx(ctx, tx, t); err != nil {
				return fmt.Errorf("history: fork turn: %w", err)
			}
		}
		var last int64
		for _, it := range items {
			cp := it
			cp.ID = domain.NewItemID()
			cp.SessionID = dst
			cp.TurnID = turnMap[it.TurnID]
			if err := m.hist.InsertCopyTx(ctx, tx, &cp); err != nil {
				return fmt.Errorf("history: fork item: %w", err)
			}
			last = it.Seq
		}
		return m.hist.SetItemSequenceTx(ctx, tx, dst, last)
	})
}
