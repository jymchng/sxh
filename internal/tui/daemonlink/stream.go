package daemonlink

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"runtime"
	"time"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/pkg/client"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// subscribeBuffer is large because the SDK drops events silently when its
// channel is full (audit B14b); gaps are still detected and backfilled.
const subscribeBuffer = 4096

// maxBatchBytes bounds one coalesced batch (design §7.3: 16 ms or 32 KiB).
const maxBatchBytes = 32 << 10

func randFloat() float64 { return rand.Float64() }

// Stream implements Link.Stream (see the interface doc).
//
// A lost connection is first retried quietly (Options.Quiet): a daemon
// restart closes every connection for a moment while its sockets stay,
// and the stream resumes on the same paths from its cursor without the
// UI showing anything (ConnMsg{Resumed}). Only an outage longer than
// that is reported (ConnReconnecting, then ConnConnected).
func (l *Client) Stream(ctx context.Context, sessionID string, after int64, out Sender) error {
	cursor := after
	attempt := 0
	var lastErr error
	var downSince time.Time // zero while connected
	announced := false      // ConnReconnecting sent for this outage
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		l.reopenSession(ctx, sessionID)
		c, err := l.connFor(sessionID)
		if errors.Is(err, client.ErrClosed) {
			return err
		}
		if err != nil {
			if downSince.IsZero() {
				downSince = time.Now()
			}
			wait := quietRetry
			if time.Since(downSince) >= l.opts.Quiet {
				attempt++
				wait = l.opts.Backoff(attempt)
				announced = true
				out.Send(ConnMsg{SessionID: sessionID, State: state.ConnReconnecting, Err: lastErr, RetryIn: wait, Attempt: attempt})
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(wait):
			}
			if err := l.redial(ctx); err != nil {
				lastErr = err
				continue
			}
			continue
		}
		stream, err := c.Subscribe(ctx, sessionID, cursor, subscribeBuffer)
		if err != nil {
			lastErr = translate("events.subscribe", err)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if downSince.IsZero() {
				downSince = time.Now()
			}
			l.markDown(c)
			continue
		}
		switch {
		case downSince.IsZero() || announced:
			out.Send(ConnMsg{SessionID: sessionID, State: state.ConnConnected})
		default:
			// Back within the quiet window: nothing was shown.
			out.Send(ConnMsg{SessionID: sessionID, State: state.ConnConnected, Resumed: true})
		}
		attempt, downSince, announced = 0, time.Time{}, false
		cursor, lastErr = l.pump(ctx, c, stream, sessionID, cursor, out)
		if ctx.Err() != nil {
			// A cancelled stream (the view moved to another session) ends
			// its own subscription only: the connection is shared with the
			// next stream and every call, and closing it made them fail
			// and reconnect.
			go stream.Unsubscribe()
			return ctx.Err()
		}
		l.markDown(c) // also closes the SDK stream (Client.Close closes subscriptions)
		downSince = time.Now()
		if lastErr == nil {
			lastErr = ErrDisconnected
		}
	}
}

// pump forwards one subscription until the connection dies or ctx ends,
// returning the last durable sequence delivered.
func (l *Client) pump(ctx context.Context, c *client.Client, stream *client.EventStream, sessionID string, cursor int64, out Sender) (int64, error) {
	dead := make(chan error, 1)
	hbCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go heartbeat(hbCtx, c, l.opts.Heartbeat, dead)

	for {
		var env events.Envelope
		var ok bool
		select {
		case <-ctx.Done():
			return cursor, ctx.Err()
		case err := <-dead:
			return cursor, err
		case env, ok = <-stream.C:
			if !ok {
				return cursor, ErrDisconnected
			}
		}
		b := &batch{}
		var err error
		cursor, err = l.add(ctx, c, sessionID, b, env, cursor, out)
		if err != nil {
			return cursor, err
		}
		// Send the batch as soon as the stream has nothing more queued
		// (PERF-WIRE-03): a lone token is not held back, and a backlog
		// still merges into one batch. A stream that never runs dry is
		// cut every Coalesce (or 32 KiB) so the screen keeps moving.
		start := time.Now()
		yielded := false
	collect:
		for b.bytes < maxBatchBytes {
			select {
			case env, ok = <-stream.C:
				if !ok {
					b.flush(out, sessionID, false)
					return cursor, ErrDisconnected
				}
				if cursor, err = l.add(ctx, c, sessionID, b, env, cursor, out); err != nil {
					b.flush(out, sessionID, false)
					return cursor, err
				}
				yielded = false
				if time.Since(start) >= l.opts.Coalesce {
					break collect
				}
			case <-ctx.Done():
				return cursor, ctx.Err()
			default:
				if yielded {
					break collect
				}
				// Let the SDK stream hand over a frame it is delivering.
				runtime.Gosched()
				yielded = true
			}
		}
		b.flush(out, sessionID, false)
	}
}

func heartbeat(ctx context.Context, c *client.Client, every time.Duration, dead chan<- error) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		hctx, cancel := context.WithTimeout(ctx, 5*time.Second+every)
		_, err := c.Health(hctx)
		cancel()
		if err != nil && ctx.Err() == nil {
			select {
			case dead <- translate("runtime.health", err):
			default:
			}
			return
		}
	}
}

// batch accumulates events for one p.Send, merging consecutive deltas.
type batch struct {
	events []state.Event
	bytes  int
	// run is the merge in progress on the last event (deltas of one
	// stream): their text is appended to a buffer and the merged payload
	// is built once, when the run ends (PERF-WIRE-03).
	run deltaRun
}

func (b *batch) flush(out Sender, sessionID string, replay bool) {
	b.seal()
	if len(b.events) == 0 {
		return
	}
	out.Send(EventsMsg{SessionID: sessionID, Events: b.events, Replay: replay})
	b.events = nil
	b.bytes = 0
}

// appendDurable appends a durable event (it ends any merge).
func (b *batch) appendDurable(ev state.Event) {
	b.seal()
	b.events = append(b.events, ev)
	b.bytes += len(ev.Payload)
}

// add appends env (durable: gap-checked, backfilled, enriched; ephemeral:
// coalesced) and returns the new cursor.
func (l *Client) add(ctx context.Context, c *client.Client, sessionID string, b *batch, env events.Envelope, cursor int64, out Sender) (int64, error) {
	now := time.Now()
	if env.Sequence <= 0 {
		b.appendEphemeral(state.Event{Envelope: env, Received: now})
		return cursor, nil
	}
	if env.Sequence <= cursor {
		return cursor, nil // duplicate (replay-to-live overlap)
	}
	if env.Sequence > cursor+1 {
		filled, err := l.backfill(ctx, c, sessionID, cursor, env.Sequence-1, b)
		if err != nil {
			out.Send(GapMsg{SessionID: sessionID, After: filled, Got: env.Sequence, Err: err})
		}
	}
	ev := state.Event{Envelope: env, Received: now}
	l.enrich(ctx, c, &ev)
	b.appendDurable(ev)
	return env.Sequence, nil
}

// backfill fetches durable events (after, upto] with events.replay pages
// and appends them enriched. It returns the last sequence obtained.
func (l *Client) backfill(ctx context.Context, c *client.Client, sessionID string, after, upto int64, b *batch) (int64, error) {
	cur := after
	for cur < upto {
		var page struct {
			Events []events.Envelope `json:"events"`
		}
		rctx, cancel := context.WithTimeout(ctx, l.opts.RPCTimeout)
		err := c.Do(rctx, "events.replay", map[string]any{"session_id": sessionID, "after": cur, "limit": 256, "records": true}, &page)
		cancel()
		if err != nil {
			return cur, translate("events.replay", err)
		}
		progressed := false
		for _, env := range page.Events {
			if env.Sequence <= cur || env.Sequence > upto {
				continue
			}
			ev := state.Event{Envelope: env, Received: time.Now()}
			l.enrich(ctx, c, &ev)
			b.appendDurable(ev)
			cur = env.Sequence
			progressed = true
		}
		if !progressed {
			return cur, fmt.Errorf("events %d..%d are not available from sxh-daemon", cur+1, upto)
		}
	}
	return cur, nil
}

// enrich fetches the records the reducer needs (message.created has no
// content; turn and approval events lack the input/timestamps). Failures
// leave the event as is; the reducer then records a Missing stub.
func (l *Client) enrich(ctx context.Context, c *client.Client, ev *state.Event) {
	if inlineRecord(ev) {
		return
	}
	rctx, cancel := context.WithTimeout(ctx, l.opts.RPCTimeout)
	defer cancel()
	switch ev.Type {
	case "message.created", "message.updated":
		var p struct {
			ItemID string `json:"item_id"`
		}
		if json.Unmarshal(ev.Payload, &p) == nil && p.ItemID != "" {
			var it state.Item
			if c.Do(rctx, "conversation.get", map[string]any{"item_id": p.ItemID}, &it) == nil && it.ID != "" {
				ev.Item = &it
			}
		}
	case "turn.started", "turn.queued":
		var p struct {
			TurnID string `json:"turn_id"`
		}
		if json.Unmarshal(ev.Payload, &p) == nil && p.TurnID != "" {
			var t state.Turn
			if c.Do(rctx, "turn.get", map[string]any{"session_id": ev.SessionID, "turn_id": p.TurnID}, &t) == nil && t.ID != "" {
				ev.Turn = &t
			}
		}
	case "permission.requested":
		var p struct {
			ApprovalID string `json:"approval_id"`
		}
		if json.Unmarshal(ev.Payload, &p) == nil && p.ApprovalID != "" {
			var a state.Approval
			if c.Do(rctx, "permission.get", map[string]any{"approval_id": p.ApprovalID}, &a) == nil && a.ID != "" {
				ev.Approval = &a
			}
		}
	}
}

// inlineRecord takes the record an event carries inline (a daemon with
// event_records_inline, PERF-WIRE-11) into ev and reports whether that
// is all enrich needs: the event types enrich fetches for, whose record
// is in the event, need no request. Older daemons send none: enrich
// fetches it.
func inlineRecord(ev *state.Event) bool {
	switch ev.Type {
	case "message.created", "message.updated":
		if len(ev.InlineItem) == 0 {
			return false
		}
		var it state.Item
		if json.Unmarshal(ev.InlineItem, &it) != nil || it.ID == "" {
			return false
		}
		ev.Item = &it
	case "turn.started", "turn.queued":
		if len(ev.InlineTurn) == 0 {
			return false
		}
		var t state.Turn
		if json.Unmarshal(ev.InlineTurn, &t) != nil || t.ID == "" {
			return false
		}
		ev.Turn = &t
	case "permission.requested":
		if len(ev.InlineApproval) == 0 {
			return false
		}
		var a state.Approval
		if json.Unmarshal(ev.InlineApproval, &a) != nil || a.ID == "" {
			return false
		}
		ev.Approval = &a
	}
	return true
}

// deltaKey identifies one stream of deltas that merge (a comparable
// value: no string is built per delta).
type deltaKey struct {
	typ     string
	a, b, c string
}

// deltaFields are the payload fields of the mergeable ephemerals,
// decoded once per event.
type deltaFields struct {
	TurnID string `json:"turn_id"`
	CallID string `json:"call_id"`
	ItemID string `json:"item_id"`
	Kind   string `json:"kind"`
	Stream string `json:"stream"`
	Delta  string `json:"delta"`
	Text   string `json:"text"`
	Chunk  string `json:"chunk"`
}

// deltaOf returns the merge key of a streaming delta, the payload field
// that carries its text and that text (ok false: never merge).
func deltaOf(ev state.Event) (key deltaKey, field, text, alias string, ok bool) {
	switch ev.Type {
	case "message.delta", "agent.thinking", "tool.output", "process.output":
	default:
		return deltaKey{}, "", "", "", false
	}
	var p deltaFields
	if json.Unmarshal(ev.Payload, &p) != nil {
		return deltaKey{}, "", "", "", false
	}
	switch ev.Type {
	case "message.delta":
		return deltaKey{ev.Type, p.TurnID, p.ItemID, p.Kind}, "delta", p.Delta, p.Text, true
	case "agent.thinking":
		return deltaKey{ev.Type, p.TurnID, "", ""}, "delta", p.Delta, p.Text, true
	default: // tool.output, process.output
		return deltaKey{ev.Type, p.CallID, p.Stream, ""}, "chunk", p.Chunk, "", true
	}
}

// deltaRun is a merge in progress: the text of the deltas merged into
// the batch's last event.
type deltaRun struct {
	active bool
	key    deltaKey
	field  string
	n      int
	text   []byte
	// alias is the concatenated "text" field (the alias of "delta" that
	// older daemons send), kept only when one of the deltas had one.
	alias    []byte
	aliasSet bool
}

// appendEphemeral appends ev, merging it into the previous event when both
// are deltas of the same stream (order is preserved: only adjacent events
// merge). Each payload is decoded once, into a struct.
func (b *batch) appendEphemeral(ev state.Event) {
	b.bytes += len(ev.Payload)
	key, field, text, alias, ok := deltaOf(ev)
	if ok && b.run.active && b.run.key == key && len(b.events) > 0 {
		r := &b.run
		r.text = append(r.text, text...)
		if field == "delta" {
			r.alias = append(r.alias, alias...)
			r.aliasSet = r.aliasSet || alias != ""
		}
		r.n++
		b.events[len(b.events)-1].Received = ev.Received
		return
	}
	b.seal()
	b.events = append(b.events, ev)
	if ok {
		b.run = deltaRun{active: true, key: key, field: field, n: 1,
			text: append(b.run.text[:0], text...), alias: append(b.run.alias[:0], alias...), aliasSet: alias != ""}
	}
}

// seal ends the merge in progress: the last event gets one payload
// carrying the merged text (its other fields are the first delta's).
func (b *batch) seal() {
	r := &b.run
	if !r.active {
		return
	}
	r.active = false
	if r.n < 2 || len(b.events) == 0 {
		return
	}
	last := &b.events[len(b.events)-1]
	var alias *string
	if r.field == "delta" && r.aliasSet {
		a := string(r.alias)
		alias = &a
	}
	last.Payload = setStringMembers(last.Payload, r.field, string(r.text), alias)
}

// setStringMembers returns the JSON object obj with the member field
// set to value and, when alias is not nil, the member "text" set to
// *alias; every other member is kept as it is. obj was decoded
// successfully before (deltaOf), so it is a valid object.
func setStringMembers(obj []byte, field, value string, alias *string) json.RawMessage {
	out := make([]byte, 0, len(obj)+len(value)+len(field)+8)
	out = append(out, '{')
	members := 0
	i := skipSpace(obj, 0)
	if i < len(obj) && obj[i] == '{' {
		i++
		for {
			i = skipSpace(obj, i)
			if i >= len(obj) || obj[i] == '}' {
				break
			}
			start := i
			kEnd := skipString(obj, i)
			name := memberName(obj[start:kEnd])
			i = skipSpace(obj, kEnd)
			i = skipSpace(obj, i+1) // the colon
			i = skipValue(obj, i)
			if name != field && (alias == nil || name != "text") {
				if members > 0 {
					out = append(out, ',')
				}
				out = append(out, obj[start:i]...)
				members++
			}
			i = skipSpace(obj, i)
			if i < len(obj) && obj[i] == ',' {
				i++
			}
		}
	}
	add := func(k, v string) {
		if members > 0 {
			out = append(out, ',')
		}
		kq, _ := json.Marshal(k)
		vq, _ := json.Marshal(v)
		out = append(out, kq...)
		out = append(out, ':')
		out = append(out, vq...)
		members++
	}
	add(field, value)
	if alias != nil {
		add("text", *alias)
	}
	return append(out, '}')
}

func skipSpace(b []byte, i int) int {
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\n' || b[i] == '\r') {
		i++
	}
	return i
}

// skipString returns the index after the JSON string starting at i.
func skipString(b []byte, i int) int {
	for i++; i < len(b); i++ {
		switch b[i] {
		case '\\':
			i++
		case '"':
			return i + 1
		}
	}
	return i
}

// skipValue returns the index after the JSON value starting at i.
func skipValue(b []byte, i int) int {
	if i >= len(b) {
		return i
	}
	switch b[i] {
	case '"':
		return skipString(b, i)
	case '{', '[':
		depth := 0
		for i < len(b) {
			switch b[i] {
			case '"':
				i = skipString(b, i)
				continue
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return i + 1
				}
			}
			i++
		}
		return i
	default: // number, true, false, null
		for i < len(b) && b[i] != ',' && b[i] != '}' && b[i] != ']' && b[i] != ' ' && b[i] != '\t' && b[i] != '\n' && b[i] != '\r' {
			i++
		}
		return i
	}
}

// memberName is the name of a member from its quoted key.
func memberName(q []byte) string {
	if len(q) >= 2 && bytes.IndexByte(q, '\\') < 0 {
		return string(q[1 : len(q)-1])
	}
	var s string
	_ = json.Unmarshal(q, &s)
	return s
}
