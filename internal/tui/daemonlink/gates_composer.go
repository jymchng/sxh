package daemonlink

// Composer gates (TUI-2). Each opens on its feature string or its method.
const (
	// GateAgentDefinitions lists agent definitions for "@agent" mentions
	// (BE-E2): feature agent_definitions | method agent.definitions.list.
	GateAgentDefinitions Gate = "agent_definitions"
	// GateMCPResources lists MCP resources for "@server:resource" mentions
	// (BE-D2): feature mcp_resources | method mcp.resources.
	GateMCPResources Gate = "mcp_resources"
	// GateImageInput is image input on turns (Ctrl+V image paste,
	// turn.submit image blocks and input.image.upload): feature
	// image_input.
	GateImageInput Gate = "image_input"
)

func init() {
	RegisterGate(GateAgentDefinitions, []string{"agent.definitions.list"})
	RegisterGate(GateMCPResources, []string{"mcp.resources"})
	RegisterGate(GateImageInput, nil)
}
