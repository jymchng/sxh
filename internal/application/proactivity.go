package application

import (
	"context"
	"fmt"
	"slices"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/toolnames"
)

// Proactivity levels (Claude Code 2.1.337 `--proactivity <level>`,
// feature "proactivity_level"): the user says how much initiative the
// model takes in a session: ask, default or proactive.
//
// What Claude Code does (bundle 2.1.337; docs/cc-parity/knowledge/
// 02-system-prompt-and-context.md):
//   - Levels are off unless the session is started with --proactivity
//     (`G1l` turns the gate off at start, `z1l` turns it on for the
//     option). CLAUDE_CODE_DISABLE_PROACTIVITY, bare mode and
//     CLAUDE_CODE_DISABLE_ATTACHMENTS keep them off (`B`, `J`).
//   - The level is told to the model in a reminder (`g7t`,
//     ccprompt.Proactivity), once and again when the level or the tools
//     it names change (`Kpt`); when levels go off after one was
//     announced, ccprompt.ProactivityWithdrawn is sent.
//   - With no permission mode chosen on the command line, ask and
//     proactive choose the mode the session starts in (`Pot`), ahead of
//     the settings' defaultMode: auto when auto mode is available,
//     otherwise manual for ask and accept edits for proactive. The
//     client does this (cmd/sxh applySessionFlags): it asks for auto
//     mode and takes the other mode when the daemon refuses it.
//   - At the ask level, file edits (Edit, Write, NotebookEdit) raise
//     their prompt in auto mode too (`Gsn`;
//     permissions.ProactivityConfigKey).

// ConfigProactivity is the session config key of the level.
const ConfigProactivity = permissions.ProactivityConfigKey

// NoticeProactivity is the kind of the level's reminder.
const NoticeProactivity = "proactivity"

// envDisableProactivity is Claude Code's switch that keeps levels off
// (envx alias SXH_DISABLE_PROACTIVITY).
const envDisableProactivity = "CLAUDE_CODE_DISABLE_PROACTIVITY"

// initProactivity registers the config key and the reminder.
func (s *Services) initProactivity() {
	s.RegisterConfigValidator(ConfigProactivity, func(_ context.Context, c ConfigCheck) error {
		if c.Value == "" || slices.Contains(ccprompt.ProactivityLevels, c.Value) {
			return nil
		}
		return fmt.Errorf("proactivity_level must be one of ask, default, proactive")
	})
	// Claude Code builds it after plan mode and before auto mode.
	s.AddHooks(&agent.Hooks{Notices: []agent.Notice{{Kind: NoticeProactivity, Order: agent.NoticeOrderPlanMode + 1, Build: s.proactivityNotice}}})
}

// proactivityLevel is the level in force in a session: "" when none is
// set or levels are off.
func (s *Services) proactivityLevel(ctx context.Context, sessionID string) string {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return ""
	}
	level := s.inheritedConfig(ctx, sess, ConfigProactivity)
	if level == "" || EnvTruthy(s.SessionEnvLookup(ctx, sessionID), envDisableProactivity) || s.attachmentMode(ctx, sessionID) != attachAll {
		return ""
	}
	return level
}

// proactivityNotice announces the level, its change, and its end.
func (s *Services) proactivityNotice(ctx context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	level := s.proactivityLevel(ctx, info.SessionID)
	if level == "" {
		if announced == "" {
			return "", "", nil
		}
		return ccprompt.ProactivityWithdrawn, "", nil
	}
	var t ccprompt.ProactivityTools
	state := level + ":"
	for _, d := range s.sessionToolsDefinitions(ctx, info) {
		switch d.Name {
		case toolnames.AskUserQuestion:
			t.AskUserQuestion = true
		case toolnames.EnterPlanMode:
			t.EnterPlanMode = true
		case "ScheduleWakeup":
			t.ScheduleWakeup = true
		case "CronCreate":
			t.CronCreate = true
		}
	}
	for _, on := range []bool{t.AskUserQuestion, t.EnterPlanMode, t.ScheduleWakeup, t.CronCreate} {
		if on {
			state += "1"
		} else {
			state += "0"
		}
	}
	if state == announced {
		return "", announced, nil
	}
	return ccprompt.Proactivity(level, t), state, nil
}
