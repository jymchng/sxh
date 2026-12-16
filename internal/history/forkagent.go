package history

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// Claude Code 2.1.337's results of the forking response's calls in the
// fork (bundle QBs, ZBs).
const (
	ForkStarted    = "Fork started \u2014 that fork is you."
	ForkParentCall = "This is the parent's call, not yours. It may not have run yet, and its result goes to the parent."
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
	respOf := func(it conversation.Item) string {
		var p struct {
			ResponseID string `json:"response_id"`
		}
		_ = json.Unmarshal(it.Content, &p)
		return p.ResponseID
	}
	// The calls of the forking response stay, as in Claude Code: the
	// fork's own call answered "Fork started — that fork is you.", the
	// others as the parent's.
	var own conversation.Item
	for _, it := range visible {
		if it.Seq == cut {
			own = it
		}
	}
	sameResponse := func(it conversation.Item) bool {
		return cut >= 0 && it.Type == conversation.ToolCall && it.TurnID == own.TurnID &&
			(it.Seq == cut || respOf(own) != "" && respOf(it) == respOf(own))
	}
	var items, pendingCalls []conversation.Item
	for _, it := range visible {
		if sameResponse(it) && !answered[callID2(it)] {
			items = append(items, it)
			pendingCalls = append(pendingCalls, it)
			continue
		}
		if cut >= 0 && it.Seq >= cut {
			continue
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
		for _, call := range pendingCalls {
			text := ForkParentCall
			if callID2(call) == callID {
				text = ForkStarted
			}
			content, _ := json.Marshal(map[string]any{"call_id": callID2(call), "output": text, "is_error": false})
			last++
			res := conversation.Item{ID: domain.NewItemID(), SessionID: dst, TurnID: turnMap[call.TurnID],
				Type: conversation.ToolResult, Content: content, Seq: last, CreatedAt: call.CreatedAt}
			if err := m.hist.InsertCopyTx(ctx, tx, &res); err != nil {
				return fmt.Errorf("history: fork result: %w", err)
			}
		}
		// A client-started fork's extra messages (/btw's question and
		// answer) follow the copy.
		for _, x := range application.ForkExtrasFrom(ctx) {
			typ := conversation.UserMessage
			if x.Role == "assistant" {
				typ = conversation.AssistantMessage
			}
			content, _ := json.Marshal(map[string]any{"text": x.Text})
			last++
			it := conversation.Item{ID: domain.NewItemID(), SessionID: dst, Type: typ, Content: content, Seq: last, CreatedAt: time.Now().UTC()}
			if err := m.hist.InsertCopyTx(ctx, tx, &it); err != nil {
				return fmt.Errorf("history: fork message: %w", err)
			}
		}
		return m.hist.SetItemSequenceTx(ctx, tx, dst, last)
	})
}

// latestCompaction is the latest compaction of a session
// (application.CompactionLookup): one indexed query, as notices ask for
// it on every model call.
func (m *Module) latestCompaction(ctx context.Context, sessionID string) (string, time.Time) {
	// The (session_id, type, seq) index (PERF-DMN-06) answers it without
	// walking the session's items; one statement.
	var id string
	var created int64
	if err := m.svc.DB().SQL().QueryRowContext(ctx, `SELECT id, created_at FROM conversation_items WHERE session_id=? AND type=? ORDER BY seq DESC LIMIT 1`,
		sessionID, string(ItemCompaction)).Scan(&id, &created); err != nil {
		return "", time.Time{}
	}
	return id, time.Unix(0, created).UTC()
}
