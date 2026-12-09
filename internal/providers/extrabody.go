package providers

import (
	"encoding/json"
	"strings"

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
