package server

// Web tools (internal/application/web.go, docs/cc-parity/web-tools.md):
// WebFetch and WebSearch, whose results carry a "web" summary
// (docs/protocol/turns.md, "Web tool summaries").
func init() { RegisterFeatures(FeatureWebTools) }

// FeatureWebTools advertises WebFetch, WebSearch and the "web" field
// of their tool_result items.
const FeatureWebTools = "web_tools"
