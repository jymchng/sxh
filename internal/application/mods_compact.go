package application

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/jsrt"
	modev "github.com/sxh-io/sxh/internal/mods/events"
	"github.com/sxh-io/sxh/internal/mods/host"
)

// compactSummaryHandle is the handle of the summary message core's
// compaction resolves to.
const compactSummaryHandle = "compact-summary"

// RunCompact runs a compaction through the session.compact hooks, as
// Claude Code 2.1.347+ does (d.ts SessionCompactInput and
// SessionCompactResult; changelog 2.1.347, D347-47):
//
//   - e.messages is the transcript being compacted, each message with
//     the engine's handle;
//   - next(e) runs core: the PreCompact hooks (a block is a skip), then
//     the summary of e.messages (a list the hook changed is what is
//     summarized), and resolves {messages: [the summary]};
//   - the answer is {skip} (the compaction is vetoed) or {messages}: what
//     the transcript becomes. A message with a handle stands as the
//     engine has it, one without is built from its role, text and tool
//     blocks; core's own answer handed on means core's compaction.
//
// Without a session.compact hook it is the PreCompact hooks and core.
func (c modsCompaction) RunCompact(ctx context.Context, sessionID, turnID, trigger, instructions string, items []conversation.Item, core CompactCore) (CompactOutcome, error) {
	classic := func(instr string) (string, bool, string) {
		if c.next == nil {
			return instr, false, ""
		}
		return c.next.RunPreCompact(ctx, sessionID, turnID, trigger, instr)
	}
	plain := func() (CompactOutcome, error) {
		instr, blocked, reason := classic(instructions)
		if blocked {
			return CompactOutcome{Skip: reason}, nil
		}
		if _, err := core(ctx, items, instr); err != nil {
			return CompactOutcome{}, err
		}
		return CompactOutcome{Instructions: instr, CoreRan: true}, nil
	}
	r, agentID := c.s.modsHooked(ctx, sessionID, "session.compact")
	if r == nil {
		return plain()
	}
	ptrs := make([]*conversation.Item, len(items))
	byID := make(map[string]conversation.Item, len(items))
	for i := range items {
		ptrs[i] = &items[i]
		byID[items[i].ID] = items[i]
	}
	msgs, ids := modsMessagesOf(ptrs, true)
	handles := make(map[string][]string, len(msgs))
	for i := range msgs {
		h := fmt.Sprintf("m%d", i)
		if len(ids[i]) > 0 {
			h += ":" + ids[i][0]
		}
		msgs[i].Handle, msgs[i].UUID = h, ""
		handles[h] = ids[i]
	}
	trig := trigger
	if trig == "" {
		trig = "manual"
	}
	var (
		coreRan  bool
		coreErr  error
		usedInst = instructions
	)
	res, err := r.h.Dispatch(ctx, host.Event{Name: "session.compact", Input: modev.SessionCompact(trig, agentID, instructions, msgs), AgentID: agentID,
		Core: func(cctx context.Context, e host.Value) (host.Value, error) {
			instr := instructions
			if _, ok := jsrt.Field(e, "instructions"); ok {
				instr = jsrt.StringField(e, "instructions")
			}
			instr, blocked, reason := classic(instr)
			if blocked {
				return jsrt.NewObject("skip", reason), nil
			}
			its := items
			if given := modev.ReadMessages(fieldOf(e, "messages")); !sameHandles(given, msgs) {
				its = compactItems(sessionID, turnID, given, handles, byID)
			}
			summary, err := core(cctx, its, instr)
			if err != nil {
				coreErr = err
				return nil, err
			}
			coreRan, usedInst = true, instr
			return jsrt.NewObject("messages", []any{modev.Message{Role: "user", Text: summary, Handle: compactSummaryHandle}.Value()}), nil
		}})
	if coreErr != nil {
		return CompactOutcome{}, coreErr
	}
	if err != nil {
		// A failed hook leaves the compaction to core.
		if coreRan {
			return CompactOutcome{Instructions: usedInst, CoreRan: true}, nil
		}
		return plain()
	}
	if skip, _ := modev.CompactAnswer(res); skip != "" {
		return CompactOutcome{Skip: skip, CoreRan: coreRan}, nil
	}
	out, ok := modev.CompactMessages(res)
	if !ok {
		if coreRan {
			return CompactOutcome{Instructions: usedInst, CoreRan: true}, nil
		}
		return plain()
	}
	if coreRan && len(out) == 1 && out[0].Handle == compactSummaryHandle {
		return CompactOutcome{Instructions: usedInst, CoreRan: true}, nil // core's compaction stands
	}
	list := make([]CompactMessage, 0, len(out))
	for _, m := range out {
		switch {
		case m.Handle == compactSummaryHandle && coreRan:
			list = append(list, CompactMessage{Summary: true})
		case handles[m.Handle] != nil:
			list = append(list, CompactMessage{Items: handles[m.Handle]})
		default:
			list = append(list, builtMessage(m))
		}
	}
	return CompactOutcome{Instructions: usedInst, CoreRan: coreRan, Replaced: true, Messages: list}, nil
}

// sameHandles reports whether a hook passed the transcript on as given.
func sameHandles(given, orig []modev.Message) bool {
	if len(given) != len(orig) {
		return false
	}
	for i := range given {
		if given[i].Handle == "" || given[i].Handle != orig[i].Handle {
			return false
		}
	}
	return true
}

// builtMessage is a message a hook built, as the compaction stores it.
func builtMessage(m modev.Message) CompactMessage {
	cm := CompactMessage{Role: m.Role, Text: m.Text}
	for _, u := range m.ToolUses {
		in, _ := json.Marshal(u.Input)
		if u.Input == nil {
			in = json.RawMessage(`{}`)
		}
		cm.ToolUses = append(cm.ToolUses, CompactToolUse{ID: u.ID, Name: u.Name, Input: in})
	}
	for _, r := range m.ToolResults {
		cm.ToolResults = append(cm.ToolResults, CompactToolResult{ToolUseID: r.ToolUseID, Text: r.Text, IsError: r.IsError})
	}
	return cm
}

// compactItems is what core summarizes when a hook changed e.messages
// before next(e): the engine's items of each message it kept, and items
// built from the messages it made.
func compactItems(sessionID, turnID string, given []modev.Message, handles map[string][]string, byID map[string]conversation.Item) []conversation.Item {
	var out []conversation.Item
	for _, m := range given {
		if ids := handles[m.Handle]; ids != nil {
			for _, id := range ids {
				if it, ok := byID[id]; ok {
					out = append(out, it)
				}
			}
			continue
		}
		out = append(out, CompactMessageItems(sessionID, turnID, "", builtMessage(m))...)
	}
	return out
}

// CompactMessageItems builds the conversation items of a message a hook
// built (not stored: the model context is made from them). idPrefix
// names them ("" gives fresh ids).
func CompactMessageItems(sessionID, turnID, idPrefix string, m CompactMessage) []conversation.Item {
	var out []conversation.Item
	add := func(typ conversation.ItemType, content any) {
		raw, _ := json.Marshal(content)
		it, err := conversation.New(sessionID, turnID, typ, raw)
		if err != nil {
			return
		}
		if idPrefix != "" {
			it.ID = fmt.Sprintf("%s/%d", idPrefix, len(out))
		}
		out = append(out, *it)
	}
	if m.Role == "assistant" {
		if m.Text != "" || len(m.ToolUses) == 0 {
			add(conversation.AssistantMessage, map[string]any{"text": m.Text})
		}
		for _, u := range m.ToolUses {
			in := u.Input
			if len(in) == 0 {
				in = json.RawMessage(`{}`)
			}
			add(conversation.ToolCall, map[string]any{"call_id": u.ID, "name": u.Name, "arguments": in})
		}
		return out
	}
	for _, r := range m.ToolResults {
		add(conversation.ToolResult, map[string]any{"call_id": r.ToolUseID, "output": r.Text, "is_error": r.IsError})
	}
	if m.Text != "" || len(m.ToolResults) == 0 {
		add(conversation.UserMessage, map[string]any{"text": m.Text})
	}
	return out
}

// CompactRewritten reports whether a mod hooks session.compact for the
// session: its answer is what the transcript becomes, so a compaction
// it sees hands it every message (the history module keeps no round
// outside it).
func (s *Services) CompactRewritten(ctx context.Context, sessionID string) bool {
	r, _ := s.modsHooked(ctx, sessionID, "session.compact")
	return r != nil
}
