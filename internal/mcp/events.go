package mcp

// The MCP Events extension (SEP-3415, "io.modelcontextprotocol/events"),
// the protocol under Claude Code 2.1.346's McpEvents tool. It is defined
// for revision 2026-07-28 and later: a server declares the extension in
// the capabilities of server/discover, and the client asks with
//
//	events/list    the event types (name, description, delivery modes,
//	               inputSchema of the subscription arguments,
//	               payloadSchema of an event's data), paginated;
//	events/poll    one subscription's events since a cursor (poll mode);
//	events/stream  a long-lived request per subscription (push mode):
//	               the server confirms with notifications/events/active
//	               and sends notifications/events/event, /heartbeat,
//	               /error and /terminated, each carrying the request's id
//	               in _meta["io.modelcontextprotocol/subscriptionId"].
//
// Webhook delivery (events/subscribe, events/unsubscribe) is not used:
// Claude Code "takes events by push or poll". The client owns the
// subscription state (cursors); the server holds none for poll.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// EventsExtension is the capability extension of MCP events.
const EventsExtension = "io.modelcontextprotocol/events"

// metaSubscriptionID is the _meta key that ties a stream's
// notifications to its events/stream request.
const metaSubscriptionID = "io.modelcontextprotocol/subscriptionId"

// The notifications of a push stream, and the one outside it.
const (
	MethodEventsActive      = "notifications/events/active"
	MethodEventsEvent       = "notifications/events/event"
	MethodEventsHeartbeat   = "notifications/events/heartbeat"
	MethodEventsError       = "notifications/events/error"
	MethodEventsTerminated  = "notifications/events/terminated"
	MethodEventsListChanged = "notifications/events/list_changed"
)

// Delivery modes of an event type.
const (
	DeliveryPush    = "push"
	DeliveryPoll    = "poll"
	DeliveryWebhook = "webhook"
)

// The error codes the extension names (SEP-3415, Error Handling).
const (
	CodeInvalidParams     = -32602
	CodeNotFound          = -32023
	CodeForbidden         = -32024
	CodeResourceExhausted = -32025
	CodeUnsupported       = -32026
)

// MaxEventBytes bounds one event (and one event type descriptor): a
// larger one is skipped as unreadable or oversized.
const MaxEventBytes = 256 << 10

// maxEventTypes bounds a server's listing.
const maxEventTypes = 500

// ErrNoEvents: the connection cannot carry events (the server did not
// declare the extension, or it speaks a revision before 2026-07-28).
var ErrNoEvents = errors.New("mcp: the server does not offer events on this connection")

// EventType is one entry of events/list.
type EventType struct {
	Name          string          `json:"name"`
	Description   string          `json:"description,omitempty"`
	Delivery      []string        `json:"delivery"`
	InputSchema   json.RawMessage `json:"inputSchema,omitempty"`
	PayloadSchema json.RawMessage `json:"payloadSchema,omitempty"`
	// Headers are the arguments the inputSchema marks with
	// x-mcp-header (events_headers.go), on an HTTP connection.
	Headers []HeaderParam `json:"-"`
}

// Offers reports whether the event type lists a delivery mode.
func (e EventType) Offers(mode string) bool { return slices.Contains(e.Delivery, mode) }

// Event is one event occurrence. Raw is the occurrence as the server
// sent it (one JSON object, without the stream's _meta).
type Event struct {
	ID        string
	Name      string
	Timestamp string
	// Cursor is the position after this event (push only; nil when the
	// event type has no replay).
	Cursor *string
	Raw    json.RawMessage
}

// PollResult is the result of events/poll.
type PollResult struct {
	Events []Event
	// Skipped counts the entries that could not be read or were too
	// large.
	Skipped    int
	Cursor     *string
	Truncated  bool
	HasMore    bool
	NextPollMs int
}

// EventSubscription names one subscription on the wire.
type EventSubscription struct {
	Name      string
	Arguments json.RawMessage
	// Cursor nil starts from now.
	Cursor *string
	// MaxAgeMs bounds a replay from Cursor (0: not sent).
	MaxAgeMs int64
	// Headers are the event type's marked arguments, sent as HTTP
	// headers (EventType.Headers).
	Headers []HeaderParam
}

// headerContext adds the subscription's marked arguments to the request
// as headers, on an HTTP connection; ErrHeaderValue when a value cannot
// be carried.
func (c *Client) headerContext(ctx context.Context, sub EventSubscription) (context.Context, error) {
	if !c.isHTTP() || len(sub.Headers) == 0 {
		return ctx, nil
	}
	h, err := ParamHeaders(sub.Headers, sub.Arguments)
	if err != nil {
		return ctx, err
	}
	return withRequestHeaders(ctx, h), nil
}

// isHTTP reports a Streamable HTTP connection (the one that carries
// headers).
func (c *Client) isHTTP() bool {
	_, ok := c.t.(*httpTransport)
	return ok
}

func (s EventSubscription) params() map[string]any {
	p := map[string]any{"name": s.Name, "cursor": s.Cursor}
	if len(s.Arguments) > 0 && string(s.Arguments) != "null" {
		p["arguments"] = s.Arguments
	} else {
		p["arguments"] = map[string]any{}
	}
	if s.MaxAgeMs > 0 && s.Cursor != nil {
		p["maxAgeMs"] = s.MaxAgeMs
	}
	return p
}

// HasEvents reports whether the connection can carry events.
func (c *Client) HasEvents() bool { return c.modern && c.info.HasEvents }

// ListEvents returns the server's event types (events/list, every
// page). left counts the entries that were left out: unreadable,
// oversized, without a name or a delivery mode, or named like an
// earlier entry; badHeaders those whose x-mcp-header declarations are
// invalid (on an HTTP connection, the one that sends them).
func (c *Client) ListEvents(ctx context.Context) (types []EventType, left, badHeaders int, err error) {
	if !c.HasEvents() {
		return nil, 0, 0, ErrNoEvents
	}
	seen := map[string]bool{}
	cursor := ""
	for page := 0; page < 100; page++ {
		var params any
		if cursor != "" {
			params = map[string]any{"cursor": cursor}
		}
		var res struct {
			Events     []json.RawMessage `json:"events"`
			NextCursor string            `json:"nextCursor"`
		}
		if err := c.call(ctx, "events/list", params, &res); err != nil {
			return nil, 0, 0, err
		}
		for _, raw := range res.Events {
			var t EventType
			if len(raw) > MaxEventBytes || json.Unmarshal(raw, &t) != nil || strings.TrimSpace(t.Name) == "" ||
				len(t.Delivery) == 0 || seen[t.Name] || len(types) >= maxEventTypes {
				left++
				continue
			}
			if c.isHTTP() {
				hp, herr := HeaderParams(t.InputSchema)
				if herr != nil {
					badHeaders++
					continue
				}
				t.Headers = hp
			}
			seen[t.Name] = true
			types = append(types, t)
		}
		if res.NextCursor == "" || res.NextCursor == cursor {
			break
		}
		cursor = res.NextCursor
	}
	return types, left, badHeaders, nil
}

// parseEvent reads one event occurrence; ok is false for an entry that
// is not an object with an eventId, or is too large.
func parseEvent(raw json.RawMessage) (Event, bool) {
	if len(raw) > MaxEventBytes {
		return Event{}, false
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return Event{}, false
	}
	var ev Event
	if json.Unmarshal(m["eventId"], &ev.ID) != nil || ev.ID == "" {
		return Event{}, false
	}
	_ = json.Unmarshal(m["name"], &ev.Name)
	_ = json.Unmarshal(m["timestamp"], &ev.Timestamp)
	if c, ok := m["cursor"]; ok && string(c) != "null" {
		var s string
		if json.Unmarshal(c, &s) == nil {
			ev.Cursor = &s
		}
	}
	// The model reads the event as the server sent it, without the
	// stream's routing envelope.
	if meta, ok := m["_meta"]; ok {
		var mm map[string]json.RawMessage
		if json.Unmarshal(meta, &mm) == nil {
			delete(mm, metaSubscriptionID)
			if len(mm) == 0 {
				delete(m, "_meta")
			} else if b, err := json.Marshal(mm); err == nil {
				m["_meta"] = b
			}
		}
	}
	b, err := json.Marshal(m)
	if err != nil {
		return Event{}, false
	}
	ev.Raw = b
	return ev, true
}

// PollEvents asks for one subscription's events since its cursor
// (events/poll).
func (c *Client) PollEvents(ctx context.Context, sub EventSubscription) (PollResult, error) {
	if !c.HasEvents() {
		return PollResult{}, ErrNoEvents
	}
	var res struct {
		Events     *[]json.RawMessage `json:"events"`
		Cursor     *string            `json:"cursor"`
		Truncated  bool               `json:"truncated"`
		HasMore    bool               `json:"hasMore"`
		NextPollMs float64            `json:"nextPollMs"`
	}
	hctx, err := c.headerContext(ctx, sub)
	if err != nil {
		return PollResult{}, err
	}
	if err := c.call(hctx, "events/poll", sub.params(), &res); err != nil {
		if headersRefused(err) {
			return PollResult{}, ErrHeadersRefused
		}
		return PollResult{}, err
	}
	if res.Events == nil {
		return PollResult{}, fmt.Errorf("mcp: events/poll: the answer is not a poll result")
	}
	out := PollResult{Cursor: res.Cursor, Truncated: res.Truncated, HasMore: res.HasMore, NextPollMs: int(res.NextPollMs)}
	for _, raw := range *res.Events {
		if ev, ok := parseEvent(raw); ok {
			out.Events = append(out.Events, ev)
		} else {
			out.Skipped++
		}
	}
	return out, nil
}

// StreamMessage is one notification of a push stream.
type StreamMessage struct {
	// Method is one of the MethodEvents* notifications.
	Method string
	// Active and heartbeat: the position; active: the gap flag and the
	// granted heartbeat.
	Cursor      *string
	Truncated   bool
	HeartbeatMs int
	// Event: the occurrence (Unreadable when it could not be read).
	Event      Event
	Unreadable bool
	// Error and terminated: the server's error.
	Err *RPCError
}

// StreamEvents opens one subscription's push stream (events/stream) and
// passes its notifications to on until the server ends the stream (nil),
// refuses it (*RPCError), the connection ends or ctx is cancelled (the
// server is then told with notifications/cancelled on stdio, and by the
// aborted request on HTTP). on is called from the transport's reader and
// must not block. heartbeatMs suggests a heartbeat interval (0: none).
func (c *Client) StreamEvents(ctx context.Context, sub EventSubscription, heartbeatMs int, on func(StreamMessage)) error {
	if !c.HasEvents() {
		return ErrNoEvents
	}
	hctx, err := c.headerContext(ctx, sub)
	if err != nil {
		return err
	}
	p := sub.params()
	if heartbeatMs > 0 {
		p["heartbeatMs"] = heartbeatMs
	}
	env, err := c.envelope("events/stream", p)
	if err != nil {
		return err
	}
	b, err := json.Marshal(env)
	if err != nil {
		return err
	}
	id := c.nextID.Add(1)
	key := strconv.FormatInt(id, 10)
	c.streams.Store(key, on)
	defer c.streams.Delete(key)
	_, err = c.roundTrip(hctx, json.RawMessage(key), "events/stream", b, true)
	if headersRefused(err) {
		return ErrHeadersRefused
	}
	return err
}

// streamNotification routes a notifications/events/* message to its
// stream; false when it belongs to none (list_changed, a stale stream).
func (c *Client) streamNotification(method string, params json.RawMessage) bool {
	var p struct {
		Meta        map[string]json.RawMessage `json:"_meta"`
		Cursor      *string                    `json:"cursor"`
		Truncated   bool                       `json:"truncated"`
		HeartbeatMs float64                    `json:"heartbeatMs"`
		Error       *RPCError                  `json:"error"`
	}
	if json.Unmarshal(params, &p) != nil {
		return false
	}
	id := strings.Trim(string(p.Meta[metaSubscriptionID]), `"`)
	if id == "" {
		return false
	}
	h, ok := c.streams.Load(id)
	if !ok {
		return false
	}
	msg := StreamMessage{Method: method, Cursor: p.Cursor, Truncated: p.Truncated, HeartbeatMs: int(p.HeartbeatMs), Err: p.Error}
	if method == MethodEventsEvent {
		ev, ok := parseEvent(params)
		msg.Event, msg.Unreadable = ev, !ok
	}
	h.(func(StreamMessage))(msg)
	return true
}
