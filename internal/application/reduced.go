package application

import (
	"context"
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// ConfigReducedMode is the session config key of Claude Code's reduced
// start modes (cmd/sxh sets it; LAUNCH-10):
//
//   - "bare" (--bare, CLAUDE_CODE_SIMPLE): no hooks, no installed
//     plugins, no custom agents, no auto memory, no instruction-file
//     discovery, only the command line's MCP servers; user and project
//     skills and commands are not listed but still run as /name;
//   - "safe" (--safe-mode, CLAUDE_CODE_SAFE_MODE): every customization
//     is off (instruction files, skills, installed plugins, hooks, MCP
//     servers, custom commands, agents and output styles, auto memory);
//     managed (policy) settings, built-in skills and tools stay.
//
// A subagent follows its nearest ancestor's value.
const ConfigReducedMode = "reduced_mode"

// The values of ConfigReducedMode.
const (
	ReducedBare = "bare"
	ReducedSafe = "safe"
)

func init() {
	RegisterModule("reduced_mode", func() Module { return &reducedModule{} })
}

type reducedModule struct{}

func (*reducedModule) Name() string                  { return "reduced_mode" }
func (*reducedModule) Recover(context.Context) error { return nil }
func (*reducedModule) Close(context.Context) error   { return nil }

func (*reducedModule) Init(s *Services) error {
	// CLAUDE_CODE_DISABLE_ATTACHMENTS and simple mode choose the notices
	// of a model call (attachments_gate.go).
	s.AddHooks(&agent.Hooks{NoticeGates: []agent.NoticeGate{s.attachmentsGate}})
	s.RegisterConfigValidator(ConfigReducedMode, func(_ context.Context, c ConfigCheck) error {
		switch c.Value {
		case "", ReducedBare, ReducedSafe:
			return nil
		}
		return fmt.Errorf(`reduced_mode must be "bare", "safe" or empty`)
	})
	return nil
}

// ReducedMode is a session's reduced mode: its own key, else its
// nearest ancestor's ("" = a normal session).
func (s *Services) ReducedMode(ctx context.Context, sessionID string) string {
	for depth, id := 0, sessionID; id != "" && depth < 16; depth++ {
		sess, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), id)
		if err != nil {
			return ""
		}
		if v := sess.Config[ConfigReducedMode]; v != "" {
			return v
		}
		id = sess.ParentSessionID
	}
	return ""
}

// SourceEnabled reports whether a settings source ("user", "project",
// "local") is among a session's setting_sources ("" = all three). The
// sources also decide which skills, commands, agents and hooks load, as
// Claude Code's --setting-sources does.
func SourceEnabled(sources, name string) bool {
	if strings.TrimSpace(sources) == "" {
		return true
	}
	for _, p := range strings.Split(sources, ",") {
		if strings.TrimSpace(p) == name {
			return true
		}
	}
	return false
}
