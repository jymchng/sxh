package events

import (
	"bytes"
	"encoding/json"
	"strconv"
	"sync"
)

// Lossless merged deltas (PERF-WIRE-13, feature merged_deltas): under
// backlog the queues between the agent loop and a client (a bus
// subscription, a connection's outbound queue, the SDK stream) merge
// adjacent text deltas of the same stream into one instead of dropping
// them. The merged delta is the first one with the texts concatenated:
// its index is the first merged index, so a client sees index skip.

// Mergeable delta types: their payloads are {attempt, delta, index,
// item_id, iteration, kind, turn_id} (internal/runtime/agent).
const (
	typeMessageDelta  = "message.delta"
	typeAgentThinking = "agent.thinking"
)

// IsMergeableDelta reports whether events of the type merge.
func IsMergeableDelta(typ string) bool {
	return typ == typeMessageDelta || typ == typeAgentThinking
}

// DeltaKey identifies one stream of deltas: deltas merge only with the
// same key.
type DeltaKey struct {
	Type, SessionID, TurnID, ItemID, Kind string
	Iteration, Attempt                    int64
}

// Delta is a mergeable delta's key, index and text. The Raw fields are
// the payload's JSON tokens (quoted strings, the index number), so a
// frame can be built from them without encoding again.
type Delta struct {
	Key   DeltaKey
	Index int64
	Text  string

	RawItemID, RawKind, RawIndex, RawText []byte
}

// ParseDelta reads a mergeable delta from its payload without decoding
// it into a map (ok false: not a mergeable delta, or a payload of
// another shape).
func ParseDelta(env Envelope) (Delta, bool) {
	if !IsMergeableDelta(env.Type) {
		return Delta{}, false
	}
	d := Delta{Key: DeltaKey{Type: env.Type, SessionID: env.SessionID}}
	var have int
	ok := scanMembers(env.Payload, func(name string, v []byte) bool {
		var err error
		switch name {
		case "attempt":
			d.Key.Attempt, err = parseInt(v)
		case "iteration":
			d.Key.Iteration, err = parseInt(v)
		case "index":
			d.Index, err = parseInt(v)
			d.RawIndex = v
			have |= 1
		case "item_id":
			d.Key.ItemID, err = unquote(v)
			d.RawItemID = v
			have |= 2
		case "kind":
			d.Key.Kind, err = unquote(v)
			d.RawKind = v
			have |= 4
		case "turn_id":
			d.Key.TurnID, err = unquote(v)
		case "delta":
			d.Text, err = unquote(v)
			d.RawText = v
			have |= 8
		}
		return err == nil
	})
	return d, ok && have == 15
}

// DeltaRun is a merge in progress: the first delta of a run and the
// text of the deltas merged into it.
type DeltaRun struct {
	head  Envelope
	first Delta
	text  []byte
	n     int
}

// NewDeltaRun starts a run with env (d is ParseDelta(env)).
func NewDeltaRun(env Envelope, d Delta) *DeltaRun {
	return &DeltaRun{head: env, first: d, text: append([]byte(nil), d.Text...), n: 1}
}

// Add merges d into the run when it is of the same stream.
func (r *DeltaRun) Add(d Delta) bool {
	if d.Key != r.first.Key {
		return false
	}
	r.text = append(r.text, d.Text...)
	r.n++
	return true
}

// Len is the number of deltas in the run.
func (r *DeltaRun) Len() int { return r.n }

// Key is the run's stream.
func (r *DeltaRun) Key() DeltaKey { return r.first.Key }

// Delta is the merged delta: the first's key and index, every text.
func (r *DeltaRun) Delta() Delta {
	if r.n == 1 {
		return r.first
	}
	d := r.first
	d.Text = string(r.text)
	d.RawText = nil
	return d
}

// Envelope is the merged event: the first event with the merged text
// (its encoding cache is not shared: the bytes changed).
func (r *DeltaRun) Envelope() Envelope {
	if r.n == 1 {
		return r.head
	}
	env := r.head
	env.Wire = nil
	env.Payload = SetStringMembers(env.Payload, "delta", string(r.text), nil)
	return env
}

// Wire caches what is computed once per event for every connection that
// delivers it (PERF-WIRE-14): the envelope's JSON and its delta fields.
// The bus attaches one to each event it publishes; an envelope that is
// changed afterwards must drop it (Wire = nil).
type Wire struct {
	once sync.Once
	json []byte
	err  error

	donce sync.Once
	delta Delta
	isD   bool
}

// NewWire returns an empty cache.
func NewWire() *Wire { return &Wire{} }

// JSON returns the envelope's JSON, encoded once per event when it
// carries a cache.
func (e Envelope) JSON() ([]byte, error) {
	w := e.Wire
	if w == nil {
		return json.Marshal(e)
	}
	w.once.Do(func() { w.json, w.err = json.Marshal(e) })
	return w.json, w.err
}

// DeltaOf is ParseDelta, computed once per event when it carries a
// cache.
func (e Envelope) DeltaOf() (Delta, bool) {
	w := e.Wire
	if w == nil {
		return ParseDelta(e)
	}
	w.donce.Do(func() { w.delta, w.isD = ParseDelta(e) })
	return w.delta, w.isD
}

// SetStringMembers returns the JSON object obj with the member field
// set to value and, when alias is not nil, the member "text" set to
// *alias; every other member is kept as it is. obj must be a valid
// object.
func SetStringMembers(obj []byte, field, value string, alias *string) json.RawMessage {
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

// scanMembers calls f with each member of the JSON object obj; it
// reports false when obj is not an object or f returned false.
func scanMembers(obj []byte, f func(name string, value []byte) bool) bool {
	i := skipSpace(obj, 0)
	if i >= len(obj) || obj[i] != '{' {
		return false
	}
	i++
	for {
		i = skipSpace(obj, i)
		if i >= len(obj) {
			return false
		}
		if obj[i] == '}' {
			return true
		}
		if obj[i] != '"' {
			return false
		}
		kEnd := skipString(obj, i)
		name := memberName(obj[i:kEnd])
		i = skipSpace(obj, kEnd)
		if i >= len(obj) || obj[i] != ':' {
			return false
		}
		i = skipSpace(obj, i+1)
		vEnd := skipValue(obj, i)
		if vEnd <= i || !f(name, obj[i:vEnd]) {
			return false
		}
		i = skipSpace(obj, vEnd)
		if i < len(obj) && obj[i] == ',' {
			i++
		}
	}
}

// parseInt parses a JSON integer token without allocating.
func parseInt(v []byte) (int64, error) {
	if len(v) == 0 || len(v) > 18 {
		return strconv.ParseInt(string(v), 10, 64)
	}
	neg := v[0] == '-'
	if neg {
		v = v[1:]
	}
	var n int64
	for _, c := range v {
		if c < '0' || c > '9' {
			return strconv.ParseInt(string(v), 10, 64)
		}
		n = n*10 + int64(c-'0')
	}
	if neg {
		n = -n
	}
	return n, nil
}

// unquote decodes a JSON string token.
func unquote(v []byte) (string, error) {
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' && bytes.IndexByte(v, '\\') < 0 {
		return string(v[1 : len(v)-1]), nil
	}
	var s string
	err := json.Unmarshal(v, &s)
	return s, err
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

// MessageDeltaType is the event type of a delta of kind ("thinking":
// agent.thinking, else message.delta).
func MessageDeltaType(kind string) string {
	if kind == "thinking" {
		return typeAgentThinking
	}
	return typeMessageDelta
}
