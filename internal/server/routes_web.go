package server

// Web tools (internal/application/web.go, docs/cc-parity/web-tools.md):
// web_fetch and web_search, whose results carry a "web" summary
// (docs/protocol/turns.md, "Web tool summaries").
func init() { RegisterFeatures(FeatureWebTools) }

// FeatureWebTools advertises web_fetch, web_search and the "web" field
// of their tool_result items.
const FeatureWebTools = "web_tools"
