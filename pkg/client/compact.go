package client

import (
	"bytes"
	"encoding/json"
	"strconv"
	"time"

	"github.com/sxh-io/sxh/internal/events"
)

// Compact delta frames (feature compact_delta, PERF-WIRE-14): a client
// that asks for them (Options.CompactDeltas) receives each text delta of
// a stream after the first as
//
//	{"jsonrpc":"2.0","method":"d","params":[sub,item_id,kind,index,"text"]}
//
// The first delta of a stream (an item and kind) comes as a full event
// frame, and again whenever its turn, iteration or attempt changes; the
// client takes what a compact frame leaves out from it. The stream
// hands compact deltas over as the events they stand for.

// AcceptCompactDelta is the accept list that asks for compact frames.
var AcceptCompactDelta = []string{"compact_delta"}

var compactPrefix = []byte(`{"jsonrpc":"2.0","method":"d","params":[`)

type deltaHdrKey struct {
	sub        uint64
	item, kind string
}

// deltaHdr is what a full delta frame tells about its stream.
type deltaHdr struct {
	typ, session string
	version      int
	turnQ        []byte // the turn id, quoted
	iteration    int64
	attempt      int64
}

// maxDeltaHeaders bounds the remembered streams (the daemon sends a full
// frame again for a stream it forgot; a client that forgot one
// rebuilds the event without its turn).
const maxDeltaHeaders = 1024

// noteDeltaHeader remembers the stream of a full delta frame.
func (c *Client) noteDeltaHeader(sub uint64, env events.Envelope) {
	d, ok := events.ParseDelta(env)
	if !ok {
		return
	}
	if c.deltaHdr == nil || len(c.deltaHdr) >= maxDeltaHeaders {
		c.deltaHdr = map[deltaHdrKey]deltaHdr{}
	}
	tq, _ := json.Marshal(d.Key.TurnID)
	c.deltaHdr[deltaHdrKey{sub, d.Key.ItemID, d.Key.Kind}] = deltaHdr{
		typ: env.Type, session: env.SessionID, version: env.Version, turnQ: tq,
		iteration: d.Key.Iteration, attempt: d.Key.Attempt,
	}
}

// handleCompact decodes the params of a compact frame (after "[") and
// routes the event it stands for.
func (c *Client) handleCompact(p []byte) {
	sub, item, kind, index, text, ok := parseCompact(p)
	if !ok {
		return
	}
	itemS, err1 := unquoteToken(item)
	kindS, err2 := unquoteToken(kind)
	if err1 != nil || err2 != nil {
		return
	}
	h, known := c.deltaHdr[deltaHdrKey{sub, itemS, kindS}]
	if !known {
		h = deltaHdr{typ: events.MessageDeltaType(kindS), turnQ: []byte(`""`), version: 1}
	}
	payload := make([]byte, 0, 96+len(text)+len(item)+len(h.turnQ))
	payload = append(payload, `{"attempt":`...)
	payload = strconv.AppendInt(payload, h.attempt, 10)
	payload = append(payload, `,"delta":`...)
	payload = append(payload, text...)
	payload = append(payload, `,"index":`...)
	payload = append(payload, index...)
	payload = append(payload, `,"item_id":`...)
	payload = append(payload, item...)
	payload = append(payload, `,"iteration":`...)
	payload = strconv.AppendInt(payload, h.iteration, 10)
	payload = append(payload, `,"kind":`...)
	payload = append(payload, kind...)
	payload = append(payload, `,"turn_id":`...)
	payload = append(payload, h.turnQ...)
	payload = append(payload, '}')
	env := events.Envelope{Type: h.typ, Version: h.version, SessionID: h.session,
		OccurredAt: time.Now().UTC(), Payload: payload}
	c.route(sub, streamItem{kind: itemEvent, sub: sub, env: env})
}

// parseCompact splits [sub,item,kind,index,text]} (after the "[").
func parseCompact(p []byte) (sub uint64, item, kind, index, text []byte, ok bool) {
	i := bytes.IndexByte(p, ',')
	if i <= 0 {
		return
	}
	n, err := strconv.ParseUint(string(p[:i]), 10, 64)
	if err != nil {
		return
	}
	var toks [4][]byte
	j := i + 1
	for k := range toks {
		j = skipSpace(p, j)
		end := skipValue(p, j)
		if end <= j {
			return
		}
		toks[k] = p[j:end]
		j = skipSpace(p, end)
		if k < 3 {
			if j >= len(p) || p[j] != ',' {
				return
			}
			j++
		}
	}
	if j >= len(p) || p[j] != ']' || toks[0][0] != '"' || toks[1][0] != '"' || toks[3][0] != '"' {
		return
	}
	return n, toks[0], toks[1], toks[2], toks[3], true
}

// unquoteToken decodes a JSON string token.
func unquoteToken(v []byte) (string, error) {
	if len(v) >= 2 && bytes.IndexByte(v, '\\') < 0 {
		return string(v[1 : len(v)-1]), nil
	}
	var s string
	err := json.Unmarshal(v, &s)
	return s, err
}
