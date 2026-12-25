package server

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/protocol/dto"
)

// Self-contained events (PERF-WIRE-11, feature event_records_inline):
// message.created / message.updated carry their conversation item,
// turn.* their turn and permission.requested its approval, in the form
// conversation.get, turn.get and permission.get answer, so a client
// needs no follow-up request. The record is attached once per event when
// the dispatcher delivers it (from the commit's memory when the
// committing code handed it over: items, turns and approvals; else read
// by id), and on replayed
// frames, which come from the store without it. Stored events keep
// their ids only.
//
// Tool items also carry pre-decoded summary fields (PERF-WIRE-12): see
// inlineItem.

func init() {
	RegisterFeatures("event_records_inline", "event_tool_summary")
}

// recordReads counts the records read back by id because the commit did
// not hand them over (RecordReads). An event delivered from the outbox
// (events.Envelope.FromOutbox) is not one of them: its read came before
// the hand-off of its commit, or after a restart.
var recordReads struct{ items, turns, approvals atomic.Int64 }

// RecordReads returns how many item, turn and approval records the
// daemon read back by id to attach them to handed-over events since it
// started
// (the guard of PERF-WIRE-11: the commit sites hand them over).
func RecordReads() (items, turns, approvals int64) {
	return recordReads.items.Load(), recordReads.turns.Load(), recordReads.approvals.Load()
}

// recordLookupTimeout bounds the reads of one record attach.
const recordLookupTimeout = 5 * time.Second

// inlineKind names the record an event type announces ("" = none).
func inlineKind(typ string) string {
	switch {
	case typ == event.MessageCreated || typ == event.MessageUpdated:
		return "item"
	case typ == event.PermissionRequested:
		return "approval"
	case strings.HasPrefix(typ, "turn."):
		return "turn"
	}
	return ""
}

// wantsRecord reports whether env should carry a record it lacks.
func wantsRecord(env events.Envelope) bool {
	return env.Sequence > 0 && !env.HasInline() && inlineKind(env.Type) != ""
}

// attachRecord is the dispatcher's AttachFunc: env with its record
// attached (unchanged when the type announces none or the record cannot
// be read; the client then fetches it as with an older daemon).
func (s *Server) attachRecord(env events.Envelope) events.Envelope {
	if !wantsRecord(env) {
		return env
	}
	ctx, cancel := context.WithTimeout(context.Background(), recordLookupTimeout)
	defer cancel()
	return s.withRecord(ctx, env)
}

// withRecord attaches the record of one event (see attachRecord).
func (s *Server) withRecord(ctx context.Context, env events.Envelope) events.Envelope {
	if !wantsRecord(env) {
		return env
	}
	var ids struct {
		ItemID     string `json:"item_id"`
		TurnID     string `json:"turn_id"`
		ApprovalID string `json:"approval_id"`
	}
	if json.Unmarshal(env.Payload, &ids) != nil {
		return env
	}
	switch inlineKind(env.Type) {
	case "item":
		if ids.ItemID == "" {
			return env
		}
		var it *conversation.Item
		if rec, ok := env.Record.(conversation.Item); ok && rec.ID == ids.ItemID && !rec.CreatedAt.IsZero() {
			it = &rec
		} else {
			if !env.FromOutbox {
				recordReads.items.Add(1)
			}
			got, err := s.app.ConversationGet(ctx, ids.ItemID)
			if err != nil {
				return env
			}
			it = got
		}
		if raw, err := json.Marshal(newInlineItem(it)); err == nil {
			env.InlineItem = raw
		}
	case "turn":
		if ids.TurnID == "" {
			return env
		}
		var tr *turn.Turn
		if rec, ok := env.Record.(turn.Turn); ok && rec.ID == ids.TurnID && !rec.CreatedAt.IsZero() {
			tr = storedTurn(rec)
		} else {
			if !env.FromOutbox {
				recordReads.turns.Add(1)
			}
			got, err := s.app.TurnGet(ctx, env.SessionID, ids.TurnID)
			if err != nil {
				return env
			}
			tr = got
		}
		if raw, err := json.Marshal(dto.FromTurn(tr)); err == nil {
			env.InlineTurn = raw
		}
	case "approval":
		if ids.ApprovalID == "" {
			return env
		}
		var view *dto.ApprovalView
		if rec, ok := env.Record.(permissions.ApprovalRecord); ok && rec.Request.ID == ids.ApprovalID {
			view = approvalView(&rec.Request, &rec.Detail)
		} else {
			if !env.FromOutbox {
				recordReads.approvals.Add(1)
			}
			a, err := s.app.ApprovalGet(ctx, ids.ApprovalID)
			if err != nil {
				return env
			}
			view = approvalView(a, s.app.ApprovalDetail(ctx, a.ID))
		}
		if raw, err := json.Marshal(view); err == nil {
			env.InlineApproval = raw
		}
	}
	return env
}

// storedTurn is a turn handed over from memory in the form the store
// returns it (UTC times without a monotonic reading, metadata never
// nil).
func storedTurn(t turn.Turn) *turn.Turn {
	at := func(p *time.Time) *time.Time {
		if p == nil {
			return nil
		}
		v := p.UTC().Round(0)
		return &v
	}
	t.StartedAt, t.CompletedAt = at(t.StartedAt), at(t.CompletedAt)
	t.CreatedAt, t.UpdatedAt = t.CreatedAt.UTC().Round(0), t.UpdatedAt.UTC().Round(0)
	if t.Metadata == nil {
		t.Metadata = map[string]string{}
	}
	return &t
}

// inlineItem is the item a message event carries: conversation.get's
// answer plus, for tool items, summary fields decoded once by the daemon
// so a client need not decode the content (PERF-WIRE-12; all optional).
type inlineItem struct {
	*dto.Item
	// ToolName is a tool call's tool, as the model named it.
	ToolName string `json:"tool_name,omitempty"`
	// CallID is the call id of a tool call or result.
	CallID string `json:"call_id,omitempty"`
	// ExitCode is the exit code a tool result reports (a shell command).
	ExitCode *int `json:"exit_code,omitempty"`
	// MemoryKind is the memory activity a tool result reports: read,
	// write or search.
	MemoryKind string `json:"memory_kind,omitempty"`
}

func newInlineItem(it *conversation.Item) inlineItem {
	c := *it
	c.CreatedAt = c.CreatedAt.UTC().Round(0) // as the store returns it
	out := inlineItem{Item: dto.FromItem(&c)}
	switch c.Type {
	case conversation.ToolCall:
		var call struct {
			CallID string `json:"call_id"`
			Name   string `json:"name"`
		}
		if json.Unmarshal(c.Content, &call) == nil {
			out.ToolName, out.CallID = call.Name, call.CallID
		}
	case conversation.ToolResult:
		out.CallID, out.ExitCode, out.MemoryKind = toolResultSummary(c.Content)
	}
	return out
}

// toolResultSummary decodes a tool result's call id, exit code and
// memory activity, the way the TUI reads them (exit_code at the top or
// under output; data.memory at the top or under output).
func toolResultSummary(content json.RawMessage) (callID string, exitCode *int, memory string) {
	var r struct {
		CallID   string `json:"call_id"`
		ExitCode *int   `json:"exit_code"`
		Data     struct {
			Memory string `json:"memory"`
		} `json:"data"`
		Output json.RawMessage `json:"output"`
	}
	if json.Unmarshal(content, &r) != nil {
		return "", nil, ""
	}
	callID, exitCode, memory = r.CallID, r.ExitCode, r.Data.Memory
	if out := bytes.TrimSpace(r.Output); len(out) > 0 && out[0] == '{' {
		var o struct {
			ExitCode *int `json:"exit_code"`
			Data     struct {
				Memory string `json:"memory"`
			} `json:"data"`
		}
		if json.Unmarshal(out, &o) == nil {
			if exitCode == nil {
				exitCode = o.ExitCode
			}
			memory += o.Data.Memory
		}
	}
	switch memory {
	case "read", "write", "search":
	default:
		memory = ""
	}
	return callID, exitCode, memory
}
