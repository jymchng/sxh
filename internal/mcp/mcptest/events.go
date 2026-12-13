package mcptest

import (
	"encoding/json"
	"strings"
)

// EventsExtension is the MCP events extension (SEP-3415) the "events"
// mode declares.
const EventsExtension = "io.modelcontextprotocol/events"

// EventTypes are the event types of the "events" mode: build.finished
// by push or poll, with a branch argument, and ticket.changed by poll
// only.
var EventTypes = []map[string]any{
	{"name": "build.finished", "description": "A CI build finished.", "delivery": []string{"push", "poll"},
		"inputSchema":   json.RawMessage(`{"type":"object","properties":{"branch":{"type":"string"}}}`),
		"payloadSchema": json.RawMessage(`{"type":"object","properties":{"branch":{"type":"string"},"status":{"type":"string"}}}`)},
	{"name": "ticket.changed", "description": "A ticket changed.", "delivery": []string{"poll"},
		"inputSchema": json.RawMessage(`{"type":"object","properties":{}}`)},
}

// handleEvents answers events/list, events/poll and events/stream.
//
//   - events/poll: a poll without a cursor gives the position "0" and no
//     event; from "0" it gives one event (eventId "e1", data {branch,
//     status: "passed"}) and the position "1"; from "1" nothing more.
//   - events/stream: notifications/events/active (cursor "0"), then one
//     event (eventId "p1", cursor "1"); the request stays open.
//   - The branch "reject" is refused (-32602); an unknown event type is
//     not found (-32023); the branch "end" terminates the stream.
func (s *Server) handleEvents(req request, resp *response) *response {
	var p struct {
		Name      string `json:"name"`
		Cursor    *string
		Arguments struct {
			Branch string `json:"branch"`
		} `json:"arguments"`
	}
	_ = json.Unmarshal(req.Params, &p)
	complete := func(m map[string]any) map[string]any {
		m["resultType"] = "complete"
		return m
	}
	if req.Method == "events/list" {
		resp.Result = complete(map[string]any{"events": append(append([]map[string]any(nil), EventTypes...), s.ExtraEventTypes...)})
		return resp
	}
	known := false
	for _, et := range append(append([]map[string]any(nil), EventTypes...), s.ExtraEventTypes...) {
		if et["name"] == p.Name {
			known = true
		}
	}
	if !known {
		resp.Error = &rpcError{Code: -32023, Message: "no such event type: " + p.Name}
		return resp
	}
	if p.Arguments.Branch == "reject" {
		resp.Error = &rpcError{Code: -32602, Message: "branch rejected"}
		return resp
	}
	event := func(id string, cursor *string) map[string]any {
		ev := map[string]any{"eventId": id, "name": p.Name, "timestamp": "2026-12-13T00:00:00Z",
			"data": map[string]any{"branch": p.Arguments.Branch, "status": "passed"}}
		if cursor != nil {
			ev["cursor"] = *cursor
		}
		return ev
	}
	str := func(v string) *string { return &v }
	if req.Method == "events/poll" {
		var cur *string
		if p.Cursor != nil {
			cur = p.Cursor
		}
		switch {
		case cur == nil:
			resp.Result = complete(map[string]any{"events": []any{}, "cursor": "0", "nextPollMs": 50})
		case *cur == "0":
			resp.Result = complete(map[string]any{"events": []any{event("e1", nil)}, "cursor": "1", "nextPollMs": 50})
		default:
			resp.Result = complete(map[string]any{"events": []any{}, "cursor": strings.TrimSpace(*cur), "nextPollMs": 50})
		}
		return resp
	}
	// events/stream
	s.mu.Lock()
	n := s.notifyP
	s.mu.Unlock()
	if n == nil {
		resp.Error = &rpcError{Code: -32026, Message: "push needs a connection that carries notifications"}
		return resp
	}
	meta := map[string]any{"io.modelcontextprotocol/subscriptionId": req.ID}
	n("notifications/events/active", map[string]any{"_meta": meta, "cursor": "0"})
	ev := event("p1", str("1"))
	ev["_meta"] = meta
	n("notifications/events/event", ev)
	if p.Arguments.Branch == "end" {
		n("notifications/events/terminated", map[string]any{"_meta": meta})
		resp.Result = complete(map[string]any{})
		return resp
	}
	return nil // stays open
}
