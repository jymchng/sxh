package state

import (
	"encoding/json"
	"unicode/utf8"
)

// Tool execution audit events and live tool output.

func init() {
	Register("tool.execution.started", reduceToolStarted)
	Register("tool.execution.completed", reduceToolEnded)
	Register("tool.execution.failed", reduceToolEnded)
	Register("tool.output", reduceToolOutput)
	Register("tool.started", reduceToolStarted)
	Register("tool.preview", reduceToolPreview)
}

// reduceToolPreview handles ephemeral tool.preview {call_id, tool,
// preview}: what the call would do, sent before its permission check.
func reduceToolPreview(s *Session, e Event) Change {
	var p struct {
		CallID  string          `json:"call_id"`
		Preview json.RawMessage `json:"preview"`
	}
	_ = e.Decode(&p)
	if p.CallID == "" || len(p.Preview) == 0 {
		return Change{}
	}
	s.tool(p.CallID).Preview = p.Preview
	if call := s.calls[p.CallID]; call != nil {
		s.Touch(call)
		return Change{Items: []string{call.ID}}
	}
	return Change{}
}

// callFor finds the tool call an audit event refers to: by call_id when
// present (contract D22), else the newest call of that tool in the turn
// without a result.
func (s *Session) callFor(callID, turnID, tool string) *Item {
	if callID != "" {
		return s.calls[callID]
	}
	return s.latestOpenCall(turnID, tool)
}

// reduceToolStarted handles tool.execution.started {tool, turn_id,
// resource, call_id?} and ephemeral tool.started {call_id, name}.
func reduceToolStarted(s *Session, e Event) Change {
	var p struct {
		Tool   string `json:"tool"`
		Name   string `json:"name"`
		TurnID string `json:"turn_id"`
		CallID string `json:"call_id"`
		// AmendedInput: the approver edited the input (PERM-05); the
		// call ran with it.
		AmendedInput json.RawMessage `json:"amended_input"`
	}
	_ = e.Decode(&p)
	if p.Tool == "" {
		p.Tool = p.Name
	}
	call := s.callFor(p.CallID, p.TurnID, p.Tool)
	callID := p.CallID
	if call != nil {
		callID, _, _ = call.ToolCall()
	}
	if callID == "" {
		return Change{}
	}
	ts := s.tool(callID)
	if s.results[callID] != nil {
		return Change{}
	}
	ts.Running = true
	ts.StartedAt = e.At()
	if call != nil && len(p.AmendedInput) > 0 && p.AmendedInput[0] == '{' {
		// The row shows what ran, not what the model asked for.
		var c map[string]json.RawMessage
		if json.Unmarshal(call.Content, &c) == nil && c != nil {
			c["arguments"] = p.AmendedInput
			if b, err := json.Marshal(c); err == nil {
				call.Content = b
			}
		}
	}
	ch := Change{}
	if call != nil {
		s.Touch(call)
		ch.Items = []string{call.ID}
	}
	return ch
}

// reduceToolEnded handles tool.execution.completed {tool, turn_id,
// resource, duration_ms, call_id?, exit_code?, is_error?} and .failed.
func reduceToolEnded(s *Session, e Event) Change {
	var p struct {
		Tool       string `json:"tool"`
		TurnID     string `json:"turn_id"`
		CallID     string `json:"call_id"`
		DurationMs int64  `json:"duration_ms"`
		IsError    bool   `json:"is_error"`
	}
	_ = e.Decode(&p)
	// Prefer the running call of this tool; else the newest call of the
	// tool in the turn that has not ended (the result item may already be
	// committed, so latestOpenCall alone could miss it).
	var call, fallback *Item
	if p.CallID != "" {
		call = s.calls[p.CallID]
	} else {
		for i := len(s.items) - 1; i >= 0 && call == nil; i-- {
			it := s.items[i]
			if it.Type != ItemToolCall || it.TurnID != p.TurnID {
				continue
			}
			cid, name, _ := it.ToolCall()
			if name != p.Tool {
				continue
			}
			st := s.tools[cid]
			switch {
			case st != nil && st.Running:
				call = it
			case fallback == nil && (st == nil || st.EndedAt.IsZero()):
				fallback = it
			}
		}
		if call == nil {
			call = fallback
		}
	}
	if call == nil {
		return Change{}
	}
	cid, _, _ := call.ToolCall()
	st := s.tool(cid)
	st.Running = false
	st.EndedAt = e.At()
	st.DurationMs = p.DurationMs
	if e.Type == "tool.execution.failed" || p.IsError {
		st.Failed = true
	}
	s.Touch(call)
	return Change{Items: []string{call.ID}}
}

// reduceToolOutput handles ephemeral tool.output {call_id, stream, chunk}.
func reduceToolOutput(s *Session, e Event) Change {
	var p struct {
		CallID string `json:"call_id"`
		Stream string `json:"stream"`
		Chunk  string `json:"chunk"`
		// Shell metadata (docs/protocol/shell.md).
		TimeoutMs   int64  `json:"timeout_ms"`
		Cwd         string `json:"cwd"`
		Description string `json:"description"`
	}
	_ = e.Decode(&p)
	if p.CallID == "" {
		return Change{}
	}
	if p.TimeoutMs > 0 || p.Cwd != "" || p.Description != "" {
		// Shell call metadata rides on every event, the empty first one
		// included.
		st := s.tool(p.CallID)
		changed := st.TimeoutMs != p.TimeoutMs || (p.Cwd != "" && st.Cwd != p.Cwd) || (p.Description != "" && st.Description != p.Description)
		if p.TimeoutMs > 0 {
			st.TimeoutMs = p.TimeoutMs
		}
		if p.Cwd != "" {
			st.Cwd = p.Cwd
		}
		if p.Description != "" {
			st.Description = p.Description
		}
		if call := s.calls[p.CallID]; call != nil && changed && p.Chunk == "" {
			s.Touch(call)
			return Change{Items: []string{call.ID}}
		}
	}
	if p.Chunk == "" {
		return Change{}
	}
	st := s.tool(p.CallID)
	st.Tail += p.Chunk
	if len(st.Tail) > TailCap {
		cut := len(st.Tail) - TailCap
		// Do not start the kept tail inside a multi-byte rune.
		for i := 0; i < utf8.UTFMax && cut < len(st.Tail) && !utf8.RuneStart(st.Tail[cut]); i++ {
			cut++
		}
		st.Tail = st.Tail[cut:]
	}
	if call := s.calls[p.CallID]; call != nil {
		s.Touch(call)
		if t := s.streams[call.TurnID]; t != nil {
			t.LastActivity = e.Received
		}
		return Change{Items: []string{call.ID}}
	}
	return Change{}
}

// SetToolFull records the state of the full-output fetch of a call
// (client-side: the output comes from artifact.get, not from an event)
// and invalidates the call's rendering; the Change names the call item.
func (s *Session) SetToolFull(callID string, st FullState, text, errText string, cut bool) Change {
	if callID == "" {
		return Change{}
	}
	ts := s.tool(callID)
	ts.FullState, ts.Full, ts.FullErr, ts.FullCut = st, text, errText, cut
	if call := s.calls[callID]; call != nil {
		s.Touch(call)
		return Change{Items: []string{call.ID}}
	}
	return Change{}
}
