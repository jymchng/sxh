// Package all links every optional daemon area into the binary. Each
// area package registers itself from init() — application.RegisterModule
// for its Module, server.RegisterRoutes for its protocol methods,
// builtin.RegisterToolProvider, config.RegisterValidator,
// event.RegisterEphemeral, conversation.RegisterItemType — and is pulled
// in here by one blank import.
//
// APPEND-ONLY: each workstream adds exactly one import line for its area
// package; keep the list sorted. cmd/sxh-daemon and the test harness
// (internal/testutil/daemontest) import this package, so an area
// registered here is live in the real daemon and in end-to-end tests.
package all

import (
	_ "github.com/sxh-io/sxh/internal/agents/module"
	_ "github.com/sxh-io/sxh/internal/extensions/module"
	_ "github.com/sxh-io/sxh/internal/history"
	_ "github.com/sxh-io/sxh/internal/homestore"
	_ "github.com/sxh-io/sxh/internal/interactions"
	_ "github.com/sxh-io/sxh/internal/mods/engine"
	_ "github.com/sxh-io/sxh/internal/mods/wire"
	_ "github.com/sxh-io/sxh/internal/trust"
	_ "github.com/sxh-io/sxh/internal/usage"
)
