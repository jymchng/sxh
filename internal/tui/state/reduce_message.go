package state

import (
	"strings"
	"time"
)

// Conversation items and streaming.

func init() {
	Register("message.created", reduceMessageCreated)
	Register("message.updated", reduceMessageCreated)
	Register("message.delta", reduceMessageDelta)
	Register("hook.message_display", reduceMessageDisplay)
	Register("agent.thinking", reduceThinking)
	Register("agent.progress", reduceProgress)
}

// reduceMessageCreated handles message.created {item_id, turn_id, type}.
// The payload carries no content: daemonlink attaches the fetched Item.
// Without it a Missing stub keeps the transcript order honest.
func reduceMessageCreated(s *Session, e Event) Change {
	var p struct {
		ItemID string `json:"item_id"`
		TurnID string `json:"turn_id"`
		Type   string `json:"type"`
	}
	_ = e.Decode(&p)
	var it Item
	switch {
	case e.Item != nil && e.Item.ID != "":
		it = *e.Item
	case p.ItemID != "":
		if old := s.itemIndex[p.ItemID]; old != nil {
			return Change{} // already known (snapshot raced ahead of the event)
		}
		it = Item{ID: p.ItemID, SessionID: s.info.ID, TurnID: p.TurnID, Type: p.Type, CreatedAt: e.At(), Missing: true}
	default:
		return Change{}
	}
	_, existed := s.itemIndex[it.ID]
	if !s.upsertItem(&it) {
		return Change{}
	}
	ch := Change{Items: []string{it.ID}}
	if !existed {
		ch.NewItems = 1
	}
	stored := s.itemIndex[it.ID]
	if stored.Type == ItemToolResult {
		if t := s.turns[stored.TurnID]; t != nil && !IsTerminalTurn(t.Status) {
			at := e.Received
			if at.IsZero() {
				at = e.At()
			}
			s.noteCallStart(stored.TurnID, at) // the next model call follows
		}
	}
	// The durable record replaces what was streamed (design §4.6).
	if st := s.streams[stored.TurnID]; st != nil {
		switch stored.Type {
		case ItemAssistant:
			txt := stored.Text()
			switch {
			case strings.HasPrefix(st.Text, txt):
				st.Text = strings.TrimLeft(st.Text[len(txt):], "\n")
			case st.TextItem == "" || st.TextItem == stored.ID:
				st.Text = ""
			default:
				// A late item of an earlier model call: the streamed text
				// belongs to a later call and stays.
				return ch
			}
			st.Rev = s.nextRev()
			ch.Stream = true
		case ItemToolCall:
			// Text streamed before a tool call that was not persisted as an
			// assistant item (e.g. preamble) is superseded, but only by a
			// call of the same model call: a late tool call of an earlier
			// one leaves the next call's text alone.
			callID, _, _ := stored.ToolCall()
			sameCall := st.TextItem == ""
			if ts := s.tools[callID]; ts != nil && ts.ModelItem != "" && ts.ModelItem == st.TextItem {
				sameCall = true
			}
			if st.Text != "" && sameCall {
				st.Text = ""
				st.Rev = s.nextRev()
				ch.Stream = true
			}
		case ItemReasoning:
			st.Thinking = ""
			st.Rev = s.nextRev()
			ch.Stream = true
		}
	}
	return ch
}

// reduceMessageDelta handles message.delta {turn_id, delta, iteration?,
// item_id?, kind?: text|thinking}.
func reduceMessageDelta(s *Session, e Event) Change {
	var p struct {
		TurnID string `json:"turn_id"`
		Delta  string `json:"delta"`
		Kind   string `json:"kind"`
		ItemID string `json:"item_id"`
	}
	_ = e.Decode(&p)
	if p.TurnID == "" || p.Delta == "" {
		return Change{}
	}
	if t := s.turns[p.TurnID]; t != nil && IsTerminalTurn(t.Status) {
		return Change{} // late delta for a finished turn
	}
	st := s.stream(p.TurnID)
	now := e.Received
	if now.IsZero() {
		now = e.At()
	}
	sent := s.takeCallStart(p.TurnID)
	if p.Kind == "thinking" {
		appendThinking(st, p.ItemID, p.Delta, now, sent)
	} else {
		if st.Thinking != "" && st.ThinkingEnd.IsZero() {
			st.ThinkingEnd = now
		}
		st.Text += p.Delta
		st.TextItem = p.ItemID
		st.Phase = ""
	}
	st.Retry = nil
	st.LastActivity = now
	st.Rev = s.nextRev()
	return Change{Stream: true}
}

// appendThinking adds reasoning text. sent is when the model call was
// sent, when this is its first output: a segment that opens the call
// counts from there (Session.noteCallStart).
func appendThinking(st *Stream, itemID, delta string, now, sent time.Time) {
	if st.ThinkingStart.IsZero() || !st.ThinkingEnd.IsZero() {
		st.ThinkingStart = now
		if !sent.IsZero() && sent.Before(now) {
			st.ThinkingStart = sent
		}
		st.ThinkingEnd = time.Time{}
		st.ThinkingItem = itemID
		if itemID != "" && itemID == st.TextItem {
			st.ThinkingItem = "" // the call's text came first
		}
	}
	st.Thinking += delta
	st.Phase = "thinking"
}

// reduceThinking handles agent.thinking {turn_id, item_id?, delta|text}.
func reduceThinking(s *Session, e Event) Change {
	var p struct {
		TurnID string `json:"turn_id"`
		ItemID string `json:"item_id"`
		Delta  string `json:"delta"`
		Text   string `json:"text"`
	}
	_ = e.Decode(&p)
	if p.TurnID == "" {
		return Change{}
	}
	st := s.stream(p.TurnID)
	now := e.Received
	if now.IsZero() {
		now = e.At()
	}
	appendThinking(st, p.ItemID, p.Delta+p.Text, now, s.takeCallStart(p.TurnID))
	st.LastActivity = now
	st.Rev = s.nextRev()
	return Change{Stream: true}
}

// reduceProgress handles agent.progress {phase, tool, call_id} and
// {phase:"awaiting_approval", approval_id, tool}.
func reduceProgress(s *Session, e Event) Change {
	var p struct {
		TurnID     string `json:"turn_id"`
		Phase      string `json:"phase"`
		Tool       string `json:"tool"`
		CallID     string `json:"call_id"`
		ApprovalID string `json:"approval_id"`
		Attempt    int    `json:"attempt"`
		Limit      int    `json:"limit"`
	}
	_ = e.Decode(&p)
	turnID := p.TurnID
	if turnID == "" {
		if t := s.ActiveTurn(); t != nil {
			turnID = t.ID
		}
	}
	ch := Change{}
	now := e.Received
	if now.IsZero() {
		now = e.At()
	}
	if turnID != "" {
		st := s.stream(turnID)
		if st.Thinking != "" && st.ThinkingEnd.IsZero() {
			st.ThinkingEnd = now
		}
		st.Phase, st.Tool = p.Phase, p.Tool
		st.Attempt, st.Limit = p.Attempt, p.Limit
		st.LastActivity = now
		st.Rev = s.nextRev()
		ch.Stream = true
	}
	if p.Phase == "tool_call" && p.CallID != "" {
		ts := s.tool(p.CallID)
		if !ts.Running && ts.EndedAt.IsZero() && s.results[p.CallID] == nil {
			ts.Running = true
			if ts.StartedAt.IsZero() {
				ts.StartedAt = e.At()
			}
			if call := s.calls[p.CallID]; call != nil {
				s.Touch(call)
				ch.Items = append(ch.Items, call.ID)
			}
		}
	}
	return ch
}

// reduceMessageDisplay handles hook.message_display {item_id,
// display_content}: a MessageDisplay hook's on-screen text of an
// assistant message.
func reduceMessageDisplay(s *Session, e Event) Change {
	var p struct {
		ItemID         string `json:"item_id"`
		DisplayContent string `json:"display_content"`
	}
	_ = e.Decode(&p)
	it := s.itemIndex[p.ItemID]
	if it == nil {
		return Change{}
	}
	d := p.DisplayContent
	it.Display = &d
	s.Touch(it)
	return Change{Items: []string{it.ID}}
}
