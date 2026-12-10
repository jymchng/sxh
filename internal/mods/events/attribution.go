package events

import (
	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
)

func init() {
	host.RegisterEvent(host.EventSpec{Name: "attribution.text", Pinned: []string{"kind"}, Validate: ev3Strings("text")})
}

// Attribution kinds (AttributionTextKind).
const (
	AttributionCommit    = "commit"
	AttributionPR        = "pr"
	AttributionExemption = "exemption"
	AttributionRemedy    = "remedy"
)

// AttributionText is attribution.text's e: {kind, text}.
func AttributionText(kind, text string) *jsrt.Object {
	return jsrt.NewObject("kind", kind, "text", text)
}
