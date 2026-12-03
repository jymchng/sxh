// Package module links the agents module of the application (subagents,
// agent definitions, inter-session messaging and the hub reads; see
// internal/application/agents.go) into the daemon. It is imported by
// internal/modules/all.
package module

import "github.com/sxh-io/sxh/internal/application"

func init() {
	application.RegisterModule(application.AgentsModuleName, application.NewAgentsModule)
}
