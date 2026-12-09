package providers

import (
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

// WithExtraBody merges the object of CLAUDE_CODE_EXTRA_BODY into an
// encoded request body. Anything but a JSON object leaves the body as
// it is.
func WithExtraBody(payload []byte, lookup netx.Lookup) []byte {
	if lookup == nil {
		return payload
	}
	raw, ok := lookup(EnvExtraBody)
	if raw = strings.TrimSpace(raw); !ok || !strings.HasPrefix(raw, "{") {
		return payload
	}
	var extra map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &extra) != nil || len(extra) == 0 {
		return payload
	}
	var body map[string]json.RawMessage
	if json.Unmarshal(payload, &body) != nil {
		return payload
	}
	for k, v := range extra {
		body[k] = v
	}
	out, err := json.Marshal(body)
	if err != nil {
		return payload
	}
	return out
}

// EnvExtraMetadata is Claude Code's CLAUDE_CODE_EXTRA_METADATA: a JSON
// object whose members go into the "metadata" object of every request
// of an anthropic provider (best guess, docs/differences-from-cc.md:
// the bundle holds only the error "CLAUDE_CODE_EXTRA_METADATA env var
// must be a JSON object, but was given ..."). sxh writes no metadata of
// its own, so the object is the request's whole "metadata".
const EnvExtraMetadata = "CLAUDE_CODE_EXTRA_METADATA"

var extraMetadataWarned sync.Map

// WithExtraMetadata sets the "metadata" member of an encoded request
// body from CLAUDE_CODE_EXTRA_METADATA, merged over a metadata object
// the body already has. A value that is not a JSON object is ignored,
// with one warning per value.
func WithExtraMetadata(payload []byte, lookup netx.Lookup) []byte {
	if lookup == nil {
		return payload
	}
	raw, ok := lookup(EnvExtraMetadata)
	if raw = strings.TrimSpace(raw); !ok || raw == "" {
		return payload
	}
	var extra map[string]json.RawMessage
	if !strings.HasPrefix(raw, "{") || json.Unmarshal([]byte(raw), &extra) != nil {
		if _, seen := extraMetadataWarned.LoadOrStore(raw, true); !seen {
			slog.Warn("CLAUDE_CODE_EXTRA_METADATA env var must be a JSON object, but was given " + truncateForLog(raw))
		}
		return payload
	}
	if len(extra) == 0 {
		return payload
	}
	var body map[string]json.RawMessage
	if json.Unmarshal(payload, &body) != nil {
		return payload
	}
	meta := map[string]json.RawMessage{}
	if cur, ok := body["metadata"]; ok {
		_ = json.Unmarshal(cur, &meta)
	}
	for k, v := range extra {
		meta[k] = v
	}
	enc, err := json.Marshal(meta)
	if err != nil {
		return payload
	}
	body["metadata"] = enc
	out, err := json.Marshal(body)
	if err != nil {
		return payload
	}
	return out
}

func truncateForLog(s string) string {
	if len(s) > 200 {
		return s[:200] + "…"
	}
	return s
}
