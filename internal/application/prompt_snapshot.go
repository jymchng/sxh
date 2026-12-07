package application

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// System prompt snapshot (Claude Code's --system-prompt-snapshot on):
// with session config system_prompt_snapshot "on", the system prompt of
// the session's first model call is recorded and every later call (and
// every call after a resume or a daemon restart) sends the record as
// is, until the conversation is compacted; the next call then records
// again. The record is a file under <data_dir>/system-prompts. Feature
// "system_prompt_snapshot".

// ConfigSystemPromptSnapshot is "on" or "off" ("" = off).
const ConfigSystemPromptSnapshot = "system_prompt_snapshot"

// PromptSnapshotModuleName is the module's name.
const PromptSnapshotModuleName = "prompt_snapshot"

func init() {
	RegisterModule(PromptSnapshotModuleName, func() Module { return &promptSnapshotModule{} })
}

type promptSnapshotModule struct{ s *Services }

func (*promptSnapshotModule) Name() string                  { return PromptSnapshotModuleName }
func (*promptSnapshotModule) Recover(context.Context) error { return nil }
func (*promptSnapshotModule) Close(context.Context) error   { return nil }

func (m *promptSnapshotModule) Init(s *Services) error {
	m.s = s
	s.RegisterConfigValidator(ConfigSystemPromptSnapshot, func(_ context.Context, c ConfigCheck) error {
		switch c.Value {
		case "", "on", "off":
			return nil
		}
		return fmt.Errorf(`system_prompt_snapshot must be "on" or "off"`)
	})
	s.AddHooks(&agent.Hooks{BeforeModelCall: []func(context.Context, *agent.CallState) error{m.beforeModel}})
	s.OnEvent(event.SessionCompacted, func(_ context.Context, env events.Envelope) {
		_ = os.Remove(m.path(env.SessionID))
	})
	return nil
}

func (m *promptSnapshotModule) path(sessionID string) string {
	return filepath.Join(m.s.cfg.DataDir, "system-prompts", sessionID+".txt")
}

func (m *promptSnapshotModule) beforeModel(ctx context.Context, cs *agent.CallState) error {
	sess, err := m.s.SessionGet(ctx, cs.SessionID)
	if err != nil || sess.Config[ConfigSystemPromptSnapshot] != "on" || m.s.cfg.DataDir == "" {
		return nil
	}
	p := m.path(cs.SessionID)
	if cs.ReloadHistory {
		_ = os.Remove(p) // compacted just now: record again
	}
	if data, err := os.ReadFile(p); err == nil {
		cs.Request.System = string(data)
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return nil
	}
	tmp := p + ".tmp"
	if os.WriteFile(tmp, []byte(cs.Request.System), 0o600) == nil {
		_ = os.Rename(tmp, p)
	}
	return nil
}
