package providers

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"

	"github.com/sxh-io/sxh/internal/netx"
)

// EnvExtraBody is Claude Code's CLAUDE_CODE_EXTRA_BODY: a JSON object
// whose members are added to the body of every model request, over the
// members the adapter wrote (for gateways that take parameters of their
// own).
const EnvExtraBody = "CLAUDE_CODE_EXTRA_BODY"

// member is one member of a JSON object, in the order it was written.
type member struct {
	key string
	val json.RawMessage
}

// object is a JSON object that keeps the order of its members, as a
// JavaScript object does: Claude Code builds its request body with
// object spreads, so the order of the keys on the wire is the order of
// first insertion.
type object []member

func parseObject(data []byte) (object, bool) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, false
	}
	var out object
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, false
		}
		key, ok := t.(string)
		if !ok {
			return nil, false
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return nil, false
		}
		out.set(key, val)
	}
	if t, err := dec.Token(); err != nil || t != json.Delim('}') {
		return nil, false
	}
	if dec.More() {
		return nil, false
	}
	return out, true
}

func (o object) index(key string) int {
	for i := range o {
		if o[i].key == key {
			return i
		}
	}
	return -1
}

func (o object) get(key string) (json.RawMessage, bool) {
	if i := o.index(key); i >= 0 {
		return o[i].val, true
	}
	return nil, false
}

// set replaces the value of key where it stands, or appends it.
func (o *object) set(key string, val json.RawMessage) {
	if i := o.index(key); i >= 0 {
		(*o)[i].val = val
		return
	}
	*o = append(*o, member{key, val})
}

func (o *object) insert(at int, key string, val json.RawMessage) {
	*o = append(*o, member{})
	copy((*o)[at+1:], (*o)[at:])
	(*o)[at] = member{key, val}
}

func (o *object) remove(key string) {
	if i := o.index(key); i >= 0 {
		*o = append((*o)[:i], (*o)[i+1:]...)
	}
}

func (o object) encode() []byte {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(m.key)
		b.Write(k)
		b.WriteByte(':')
		b.Write(m.val)
	}
	b.WriteByte('}')
	return b.Bytes()
}

// bodySlots are the members Claude Code's request object always
// declares before it spreads CLAUDE_CODE_EXTRA_BODY, in its order
// (2.1.337 queryModel: `{model, messages, system, tools, tool_choice,
// betas, metadata, max_tokens, thinking, temperature,
// context_management, …, ...extraBody, output_config, speed, …}`). An
// extra member with one of these names takes that place even when sxh
// wrote no value there; any other new member lands where the spread
// stands, before bodyTail.
var bodySlots = []string{"model", "messages", "system", "tools", "tool_choice", "metadata", "max_tokens", "thinking", "temperature", "context_management"}

// bodyTail are the members Claude Code writes after the spread.
var bodyTail = []string{"output_config", "speed", "stream"}

var extraBodyWarned sync.Map

func warnOnce(msg string) {
	if _, seen := extraBodyWarned.LoadOrStore(msg, true); !seen {
		slog.Warn(msg)
	}
}

// ExtraBodySpeed returns the "speed" of CLAUDE_CODE_EXTRA_BODY when it
// is a value of the gateway's own (not "", "fast" or "standard").
// Claude Code takes such a value out of the extra body and sends it as
// the speed of fast-mode requests in place of "fast" (2.1.337 `vrt`).
func ExtraBodySpeed(lookup netx.Lookup) string {
	extra, ok := extraBodyObject(lookup)
	if !ok {
		return ""
	}
	raw, ok := extra.get("speed")
	if !ok {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	switch s {
	case "", "fast", "standard":
		return ""
	}
	return s
}

// extraBodyObject parses CLAUDE_CODE_EXTRA_BODY; anything but a JSON
// object is reported once and ignored, with Claude Code's words.
func extraBodyObject(lookup netx.Lookup) (object, bool) {
	if lookup == nil {
		return nil, false
	}
	raw, ok := lookup(EnvExtraBody)
	if !ok || strings.TrimSpace(raw) == "" {
		return nil, false
	}
	trimmed := strings.TrimSpace(raw)
	if !json.Valid([]byte(trimmed)) {
		warnOnce("Error parsing CLAUDE_CODE_EXTRA_BODY: invalid JSON")
		return nil, false
	}
	extra, ok := parseObject([]byte(trimmed))
	if !ok {
		warnOnce("CLAUDE_CODE_EXTRA_BODY env var must be a JSON object, but was given " + truncateForLog(raw))
		return nil, false
	}
	return extra, len(extra) > 0
}

// WithExtraBody merges the object of CLAUDE_CODE_EXTRA_BODY into an
// encoded request body the way Claude Code's object spread does
// (2.1.337 `rDn` and queryModel):
//
//   - a member the body has keeps its place and takes the extra value;
//   - a new member goes where Claude Code spreads the extra body: before
//     output_config, speed and stream (or in its own slot, bodySlots);
//   - "output_config" is merged: the extra object's members first, then
//     the ones sxh wrote that it does not name (so an extra "effort" or
//     "format" wins);
//   - "thread" is dropped ("Only Claude Code itself sets that field"),
//     the afk-mode beta is dropped from "betas" and "anthropic_beta",
//     and a "speed" of the gateway's own is taken out (ExtraBodySpeed).
//
// Anything but a JSON object leaves the body as it is.
func WithExtraBody(payload []byte, lookup netx.Lookup) []byte {
	extra, ok := extraBodyObject(lookup)
	if !ok {
		return payload
	}
	body, ok := parseObject(payload)
	if !ok {
		return payload
	}
	if ExtraBodySpeed(lookup) != "" {
		extra.remove("speed")
	}
	if _, has := extra.get("thread"); has {
		warnOnce("CLAUDE_CODE_EXTRA_BODY thread: dropped. Only sxh itself sets that field.")
		extra.remove("thread")
	}
	for _, k := range []string{"betas", "anthropic_beta"} {
		dropAFKBeta(&extra, k)
	}
	for _, m := range extra {
		if m.key == "output_config" {
			mergeOutputConfig(&body, m.val)
			continue
		}
		if body.index(m.key) >= 0 {
			body.set(m.key, m.val)
			continue
		}
		body.insert(insertPoint(body, m.key), m.key, m.val)
	}
	return body.encode()
}

// insertPoint is where a member the body lacks goes.
func insertPoint(body object, key string) int {
	for i, slot := range bodySlots {
		if slot != key {
			continue
		}
		// After the nearest earlier slot the body has.
		for j := i - 1; j >= 0; j-- {
			if at := body.index(bodySlots[j]); at >= 0 {
				return at + 1
			}
		}
		return 0
	}
	for _, tail := range bodyTail {
		if at := body.index(tail); at >= 0 {
			return at
		}
	}
	return len(body)
}

// mergeOutputConfig writes the extra output_config first and then the
// members of the body's own that it does not name, where output_config
// stands (Claude Code: `{...extra.output_config}` is the object its own
// effort and format are added to, each only when absent).
func mergeOutputConfig(body *object, extra json.RawMessage) {
	base, ok := parseObject(extra)
	if !ok {
		// Not an object: Claude Code spreads nothing from it.
		return
	}
	if cur, has := body.get("output_config"); has {
		if own, ok := parseObject(cur); ok {
			for _, m := range own {
				if base.index(m.key) < 0 {
					base = append(base, m)
				}
			}
		}
	}
	if len(base) == 0 {
		return
	}
	if body.index("output_config") >= 0 {
		body.set("output_config", base.encode())
		return
	}
	body.insert(insertPoint(*body, "output_config"), "output_config", base.encode())
}

// dropAFKBeta removes the afk-mode beta from a beta list of the extra
// body ("only auto mode itself sends that beta"). The list is a JSON
// array or a comma-separated string.
func dropAFKBeta(extra *object, key string) {
	raw, ok := extra.get(key)
	if !ok {
		return
	}
	var list []string
	if json.Unmarshal(raw, &list) != nil {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return
		}
		list = strings.Split(s, ",")
	}
	var all, kept []string
	for _, b := range list {
		if b = strings.TrimSpace(b); b == "" {
			continue
		}
		all = append(all, b)
		if !strings.Contains(strings.ToLower(b), "afk-mode") {
			kept = append(kept, b)
		}
	}
	if len(kept) == len(all) {
		return
	}
	warnOnce("CLAUDE_CODE_EXTRA_BODY " + key + ": dropped afk-mode — only auto mode itself sends that beta")
	if len(kept) == 0 {
		extra.remove(key)
		return
	}
	enc, _ := json.Marshal(kept)
	extra.set(key, enc)
}

// EnvExtraMetadata is Claude Code's CLAUDE_CODE_EXTRA_METADATA: a JSON
// object whose string, number and boolean members go into the JSON text
// of `metadata.user_id` of every request of an anthropic provider
// (2.1.337 `PGt`: `{...extra, device_id, account_uuid, session_id}`).
// sxh writes none of Claude Code's identifying members (owner decision
// 2026-12-10), so the extra members are the whole user_id.
const EnvExtraMetadata = "CLAUDE_CODE_EXTRA_METADATA"

// extraMetadataReserved are the member names Claude Code keeps for
// itself and drops from CLAUDE_CODE_EXTRA_METADATA (2.1.337 `tt`).
var extraMetadataReserved = map[string]bool{
	"ti": true, "os": true, "sb": true, "he": true, "uf": true, "ap": true,
	"tk": true, "cd": true, "cc_entrypoint": true, "fallback_check": true,
}

// extraMetadataMax is Claude Code's cap on the user_id text: extra
// members that take it over the cap are left out.
const extraMetadataMax = 512

var extraMetadataWarned sync.Map

// WithExtraMetadata sets `metadata.user_id` of an encoded request body
// from CLAUDE_CODE_EXTRA_METADATA, in the place Claude Code writes
// "metadata" (after tools and tool_choice, before max_tokens). A value
// that is not a JSON object is ignored, with one warning per value.
func WithExtraMetadata(payload []byte, lookup netx.Lookup) []byte {
	if lookup == nil {
		return payload
	}
	raw, ok := lookup(EnvExtraMetadata)
	if !ok || strings.TrimSpace(raw) == "" {
		return payload
	}
	extra, isObject := parseObject([]byte(strings.TrimSpace(raw)))
	if !isObject {
		if _, seen := extraMetadataWarned.LoadOrStore(raw, true); !seen {
			slog.Error("CLAUDE_CODE_EXTRA_METADATA env var must be a JSON object, but was given " + truncateForLog(raw))
		}
		return payload
	}
	var kept object
	for _, m := range extra {
		if extraMetadataReserved[m.key] {
			continue
		}
		switch t := bytes.TrimSpace(m.val); {
		case len(t) == 0:
		case t[0] == '"', t[0] == 't', t[0] == 'f', t[0] == '-', t[0] >= '0' && t[0] <= '9':
			kept.set(m.key, m.val)
		}
	}
	if len(kept) == 0 {
		return payload
	}
	userID := string(kept.encode())
	if len(userID) > extraMetadataMax {
		return payload
	}
	body, ok := parseObject(payload)
	if !ok {
		return payload
	}
	enc, _ := json.Marshal(userID)
	meta := object{{"user_id", enc}}
	if body.index("metadata") >= 0 {
		body.set("metadata", meta.encode())
	} else {
		body.insert(insertPoint(body, "metadata"), "metadata", meta.encode())
	}
	return body.encode()
}

func truncateForLog(s string) string {
	if len(s) > 200 {
		return s[:200] + "…"
	}
	return s
}
