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

// bodyOrder are the members Claude Code's request object declares
// before it spreads CLAUDE_CODE_EXTRA_BODY, in its order (2.1.337
// queryModel: `{model, messages, system, tools, tool_choice, betas,
// metadata, max_tokens, thinking, temperature, context_management, …,
// ...extraBody, output_config, speed, …}`). bodySlots are the ones it
// always declares, even without a value: an extra member with such a
// name takes that place when sxh wrote no value there. Any other new
// member (tools, temperature and context_management are declared only
// when they have a value) lands where the spread stands, before
// bodyTail (probe 2026-12-13: `{"zeta":1,"temperature":1}` goes out
// as `…, context_management, zeta, temperature, output_config, stream`).
var bodyOrder = []string{"model", "messages", "system", "tools", "tool_choice", "metadata", "max_tokens", "thinking"}

var bodySlots = map[string]bool{"model": true, "messages": true, "system": true, "tool_choice": true, "metadata": true, "max_tokens": true, "thinking": true}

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
	return withExtraBody(payload, lookup, false)
}

// WithClaudeExtraBody is WithExtraBody for a Messages API request, with
// what Claude Code 2.1.352 changed ("CLAUDE_CODE_EXTRA_BODY failed all
// prompts when it turns thinking off on a model that allows it, and
// WebFetch and prompt hooks on a model that refuses its thinking";
// probes of 2026-12-21, capture cc-2.1.353/extra-body-thinking):
//
//   - a request that has no "thinking" of its own (a side request: a
//     prompt hook, WebFetch's summary) does not take the extra body's;
//   - when the extra body turns thinking off ({"type":"disabled"}), the
//     clear_thinking edit of "context_management" is not sent (the
//     member goes when that was its only edit), since the API refuses
//     the edit without thinking.
func WithClaudeExtraBody(payload []byte, lookup netx.Lookup) []byte {
	return withExtraBody(payload, lookup, true)
}

// extraGeo is the member of CLAUDE_CODE_EXTRA_BODY that says where the
// model runs.
const extraGeo = "inference_geo"

// ExtraInferenceGeo is the inference_geo of CLAUDE_CODE_EXTRA_BODY when
// it names a place ("" otherwise).
func ExtraInferenceGeo(lookup netx.Lookup) string {
	extra, _ := extraBodyObject(lookup)
	raw, _ := extra.get(extraGeo)
	var geo string
	_ = json.Unmarshal(raw, &geo)
	return geo
}

// WithInferenceGeo adds only the inference_geo of CLAUDE_CODE_EXTRA_BODY
// to an encoded request body (Request.ExtraGeoOnly).
func WithInferenceGeo(payload []byte, lookup netx.Lookup) []byte {
	extra, _ := extraBodyObject(lookup)
	raw, ok := extra.get(extraGeo)
	if !ok {
		return payload
	}
	body, ok := parseObject(payload)
	if !ok {
		return payload
	}
	if at := body.index(extraGeo); at >= 0 {
		body.set(extraGeo, raw)
	} else {
		body.insert(insertPoint(body, extraGeo), extraGeo, raw)
	}
	return body.encode()
}

func withExtraBody(payload []byte, lookup netx.Lookup, claude bool) []byte {
	extra, ok := extraBodyObject(lookup)
	if !ok {
		return payload
	}
	body, ok := parseObject(payload)
	if !ok {
		return payload
	}
	if claude {
		if raw, has := extra.get("thinking"); has {
			var th struct {
				Type string `json:"type"`
			}
			switch _ = json.Unmarshal(raw, &th); {
			case body.index("thinking") < 0:
				extra.remove("thinking")
			case th.Type == "disabled":
				dropClearThinking(&body)
			}
		}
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

// dropClearThinking takes the clear_thinking edits out of the body's
// context_management, and the member with them when none is left.
func dropClearThinking(body *object) {
	raw, ok := body.get("context_management")
	if !ok {
		return
	}
	cm, ok := parseObject(raw)
	if !ok {
		return
	}
	edits, _ := cm.get("edits")
	var list []json.RawMessage
	if json.Unmarshal(edits, &list) != nil {
		return
	}
	kept := list[:0]
	for _, e := range list {
		var t struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(e, &t) == nil && strings.HasPrefix(t.Type, "clear_thinking") {
			continue
		}
		kept = append(kept, e)
	}
	if len(kept) == 0 {
		body.remove("context_management")
		return
	}
	b, _ := json.Marshal(kept)
	cm.set("edits", b)
	body.set("context_management", cm.encode())
}

// insertPoint is where a member the body lacks goes.
func insertPoint(body object, key string) int {
	if bodySlots[key] {
		for i, slot := range bodyOrder {
			if slot != key {
				continue
			}
			// After the nearest earlier member the body has.
			for j := i - 1; j >= 0; j-- {
				if at := body.index(bodyOrder[j]); at >= 0 {
					return at + 1
				}
			}
			return 0
		}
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
// of `metadata.user_id` of every request of an anthropic provider,
// before Claude Code's own members (2.1.337 `PGt`; probe 2026-12-13:
// `{"team":"x","n":2,"device_id":…,"account_uuid":"","session_id":…}`).
const EnvExtraMetadata = "CLAUDE_CODE_EXTRA_METADATA"

// EnvAttributionHeader is Claude Code's CLAUDE_CODE_ATTRIBUTION_HEADER:
// a false value leaves cc_entrypoint out of metadata.user_id.
const EnvAttributionHeader = "CLAUDE_CODE_ATTRIBUTION_HEADER"

// Metadata is what Claude Code 2.1.346 writes into `metadata.user_id`
// of a Messages request: the JSON text
// `{"device_id":…,"account_uuid":"","session_id":…,"cc_entrypoint":…}`.
// sxh sends it through an LLM gateway only, never to Anthropic's own
// API host (owner decisions 2026-12-10 and 2026-12-13, OWN-031).
type Metadata struct {
	// DeviceID is the installation's anonymous id (64 hex digits).
	DeviceID string
	// SessionID is the session's id: the main conversation's, for a
	// subagent or a teammate (Claude Code's process session).
	SessionID string
	// ParentSessionID is the lead's session id in a teammate's requests
	// (Claude Code 2.1.351, parity harness teams.tui); "" = left out.
	ParentSessionID string
	// Entrypoint is "cli" or "sdk-cli" ("" = left out).
	Entrypoint string
}

// extraMetadataReserved are the member names Claude Code keeps for
// itself and drops from CLAUDE_CODE_EXTRA_METADATA (2.1.337 `tt`).
var extraMetadataReserved = map[string]bool{
	"ti": true, "os": true, "sb": true, "he": true, "uf": true, "ap": true,
	"tk": true, "cd": true, "cc_entrypoint": true, "fallback_check": true,
}

// Claude Code's caps on the user_id text: extra members that take it
// over userIDMax are left out, and cc_entrypoint is added only while
// the text stays within userIDEntrypointMax (or userIDMax when it was
// already longer).
const (
	userIDMax           = 512
	userIDEntrypointMax = 255
)

var extraMetadataWarned sync.Map

// extraMetadata is the usable part of CLAUDE_CODE_EXTRA_METADATA. A
// value that is not a JSON object is ignored, with one message per
// value.
func extraMetadata(lookup netx.Lookup) object {
	if lookup == nil {
		return nil
	}
	raw, ok := lookup(EnvExtraMetadata)
	if !ok || strings.TrimSpace(raw) == "" {
		return nil
	}
	extra, isObject := parseObject([]byte(strings.TrimSpace(raw)))
	if !isObject {
		if _, seen := extraMetadataWarned.LoadOrStore(raw, true); !seen {
			slog.Error("CLAUDE_CODE_EXTRA_METADATA env var must be a JSON object, but was given " + truncateForLog(raw))
		}
		return nil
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
	return kept
}

// MetadataUserID is the text of `metadata.user_id`: the members of
// CLAUDE_CODE_EXTRA_METADATA, then m's (nil = none), as Claude Code
// builds it. "" means the request carries no metadata.
func MetadataUserID(m *Metadata, lookup netx.Lookup) string {
	str := func(v string) json.RawMessage { b, _ := json.Marshal(v); return b }
	var own object
	if m != nil {
		own = object{{"device_id", str(m.DeviceID)}, {"account_uuid", str("")}, {"session_id", str(m.SessionID)}}
		if m.ParentSessionID != "" {
			own = append(own, member{"parent_session_id", str(m.ParentSessionID)})
		}
	}
	extra := extraMetadata(lookup)
	all := append(object(nil), extra...)
	for _, o := range own {
		all.remove(o.key)
		all = append(all, o)
	}
	if len(extra) > 0 && len(all.encode()) > userIDMax {
		all = own
	}
	if len(all) == 0 {
		return ""
	}
	base := string(all.encode())
	if m == nil || m.Entrypoint == "" || envFalsy(lookup, EnvAttributionHeader) {
		return base
	}
	with := string(append(append(object(nil), all...), member{"cc_entrypoint", str(m.Entrypoint)}).encode())
	limit := userIDEntrypointMax
	if len(base) > userIDEntrypointMax {
		limit = userIDMax
	}
	if len(with) <= limit {
		return with
	}
	return base
}

// envFalsy reports whether name is set to a false value.
func envFalsy(lookup netx.Lookup, name string) bool {
	if lookup == nil {
		return false
	}
	v, ok := lookup(name)
	if !ok {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "0", "false", "no", "off":
		return true
	}
	return false
}

// WithMetadata sets `metadata.user_id` of an encoded request body to
// MetadataUserID(m, lookup), in the place Claude Code writes "metadata"
// (after tools and tool_choice, before max_tokens). Without a user_id
// the body is left as it is.
func WithMetadata(payload []byte, m *Metadata, lookup netx.Lookup) []byte {
	userID := MetadataUserID(m, lookup)
	if userID == "" {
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

// WithExtraMetadata is WithMetadata without members of sxh's own: the
// members of CLAUDE_CODE_EXTRA_METADATA alone.
func WithExtraMetadata(payload []byte, lookup netx.Lookup) []byte {
	return WithMetadata(payload, nil, lookup)
}

func truncateForLog(s string) string {
	if len(s) > 200 {
		return s[:200] + "…"
	}
	return s
}
