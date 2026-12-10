package events

import (
	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
)

func init() {
	host.RegisterEvent(host.EventSpec{Name: "attribution.text", Pinned: []string{"kind"}, Validate: ev3Strings("text")})
}

// Attribution kinds (AttributionTextKind). Claude Code 2.1.341 raises
// only these two; 2.1.339's exemption and remedy are gone.
const (
	AttributionCommit = "commit"
	AttributionPR     = "pr"
)

// AttributionText is attribution.text's e: {kind, text}.
func AttributionText(kind, text string) *jsrt.Object {
	return jsrt.NewObject("kind", kind, "text", text)
}
