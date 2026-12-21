package events

// MCPCallOptions are the rest of a $.mcp.call.
type MCPCallOptions struct {
	// AsApp also reaches a tool marked `_meta.ui.visibility: ["app"]`.
	AsApp bool
	// Hooked says that a mod's hook may redact the result: one on
	// `mcp.call`, on `session.append` or on the tool's call. The result
	// is then the model's copy: no optional field (`structuredContent`,
	// `serverContent`, `_meta`), and a long one saved to a file.
	Hooked bool
}
