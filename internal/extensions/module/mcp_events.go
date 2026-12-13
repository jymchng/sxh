package extmodule

import "encoding/json"

// McpEventsName is Claude Code 2.1.346's tool that lists the event
// types of MCP servers and subscribes to one.
const McpEventsName = "McpEvents"

func (m *Module) eventsNeedsUser(input json.RawMessage) (bool, string) { return false, "" }
