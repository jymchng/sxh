package server

import (
	"encoding/json"
	"strconv"

	"github.com/sxh-io/sxh/internal/events"
)

// Event frames built once per event (PERF-WIRE-14): the envelope's
// JSON is encoded once (events.Envelope.JSON, cached by the bus for
// every connection) and the per-connection parts are spliced around
// it. The bytes are those of jsonrpc.NewNotification("event",
// dto.EventFrame{...}) (TestEventFrameBytes).

// FeatureCompactDelta and FeatureMergedDeltas name the streaming
// features (docs/protocol.md "Compact delta frames", "Merged deltas").
const (
	FeatureCompactDelta = "compact_delta"
	FeatureMergedDeltas = "merged_deltas"
)

func init() { RegisterFeatures(FeatureCompactDelta, FeatureMergedDeltas) }

// eventFrame is the "event" notification of env on subscription sub.
func eventFrame(sub uint64, sessionID, kind string, env events.Envelope) ([]byte, error) {
	envJSON, err := env.JSON()
	if err != nil {
		return nil, err
	}
	b := make([]byte, 0, len(envJSON)+len(sessionID)+112)
	b = append(b, `{"jsonrpc":"2.0","method":"event","params":{"subscription_id":`...)
	b = strconv.AppendUint(b, sub, 10)
	b = append(b, `,"session_id":`...)
	b = appendJSONString(b, sessionID)
	b = append(b, `,"kind":`...)
	b = appendJSONString(b, kind)
	b = append(b, `,"envelope":`...)
	b = append(b, envJSON...)
	return append(b, "}}"...), nil
}

// compactFrame is the compact delta frame (feature compact_delta):
// {"jsonrpc":"2.0","method":"d","params":[sub,item_id,kind,index,text]}.
// The tokens come from the payload (d's Raw fields) when the delta was
// not merged, and are encoded otherwise.
func compactFrame(sub uint64, d events.Delta) []byte {
	b := make([]byte, 0, 64+len(d.RawItemID)+len(d.RawText)+len(d.Text))
	b = append(b, `{"jsonrpc":"2.0","method":"d","params":[`...)
	b = strconv.AppendUint(b, sub, 10)
	b = append(b, ',')
	b = appendToken(b, d.RawItemID, d.Key.ItemID)
	b = append(b, ',')
	b = appendToken(b, d.RawKind, d.Key.Kind)
	b = append(b, ',')
	if len(d.RawIndex) > 0 {
		b = append(b, d.RawIndex...)
	} else {
		b = strconv.AppendInt(b, d.Index, 10)
	}
	b = append(b, ',')
	b = appendToken(b, d.RawText, d.Text)
	return append(b, "]}"...)
}

// appendToken appends raw (a JSON string token) or, when it is empty,
// s encoded as json.Marshal encodes it.
func appendToken(b, raw []byte, s string) []byte {
	if len(raw) > 0 {
		return append(b, raw...)
	}
	return appendJSONString(b, s)
}

// appendJSONString appends s as json.Marshal encodes it: directly when
// no character needs escaping, else through json.Marshal.
func appendJSONString(b []byte, s string) []byte {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' || c >= 0x80 {
			q, _ := json.Marshal(s)
			return append(b, q...)
		}
	}
	b = append(b, '"')
	b = append(b, s...)
	return append(b, '"')
}

// deltaHeader is what a compact frame leaves out: the fields of the
// stream the client takes from the full frame it received first.
type deltaHeader struct {
	typ, turnID        string
	iteration, attempt int64
}

// compactState is the per-subscription memory of the streams whose
// full frame the client was sent (keyed by item and kind).
type compactState struct {
	sent map[[2]string]deltaHeader
}

// maxCompactStreams bounds compactState (a new full frame is cheap).
const maxCompactStreams = 256

// use reports whether d may go as a compact frame (its stream's full
// frame went first), recording d's stream when it may not.
func (c *compactState) use(d events.Delta) bool {
	k := [2]string{d.Key.ItemID, d.Key.Kind}
	h := deltaHeader{typ: d.Key.Type, turnID: d.Key.TurnID, iteration: d.Key.Iteration, attempt: d.Key.Attempt}
	if got, ok := c.sent[k]; ok && got == h {
		return true
	}
	if c.sent == nil || len(c.sent) >= maxCompactStreams {
		c.sent = map[[2]string]deltaHeader{}
	}
	c.sent[k] = h
	return false
}
