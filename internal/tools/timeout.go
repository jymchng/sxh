package tools

import "time"

// TimeoutProvider is optionally implemented by tools whose execution
// time is not bounded by the executor's default tool timeout (tools that
// wait on other executions, such as a foreground subagent). ToolTimeout
// returns the bound to apply: 0 keeps the executor default, a negative
// value means no timeout (the call still ends when its turn is
// cancelled).
type TimeoutProvider interface {
	ToolTimeout() time.Duration
}
