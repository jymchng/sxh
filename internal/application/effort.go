package application

import (
	"context"
	"os"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/settings"
)

// EnvEffortLevel overrides the effort of every session of the daemon
// (Claude Code: CLAUDE_CODE_EFFORT_LEVEL), below the cap.
const EnvEffortLevel = "SXH_EFFORT_LEVEL"

// EffortChoice is a session's effective effort and where it comes from
// (CFG-10). Precedence: the cap clamps everything; then the per-turn
// override, SXH_EFFORT_LEVEL, the session pick (/effort, --effort),
// modelSettings.<model>.effortLevel, effortLevel, the model's default.
type EffortChoice struct {
	Level  string // "" = the model's default
	Source string // settings.EffortSource*
	Cap    string // the applicable maxEffortLevel ("" = none)
	Capped bool   // Level was lowered to Cap
}

// lookupEnv is os.Getenv (tests replace it).
var lookupEnv = os.Getenv

// ResolveEffort resolves the effort of a session's model. turn is a
// per-turn override ("" = none); models are the names the model goes by
// (the configured name and the canonical id).
func (s *Services) ResolveEffort(sess *session.Session, turn string, models ...string) EffortChoice {
	var snap *settings.Snapshot
	if m := s.settingsMod(); m != nil && sess != nil {
		snap = m.sessionSnapshot(context.Background(), sess.ID, sess.WorkspacePath)
	}
	var c EffortChoice
	env := strings.TrimSpace(lookupEnv(EnvEffortLevel))
	if env != "" && !s.knownEffort(env) {
		env = ""
	}
	cfg := ""
	if sess != nil {
		cfg = sess.Config[ConfigEffort]
	}
	switch {
	case turn != "":
		c.Level, c.Source = turn, settings.EffortSourceTurn
	case env != "":
		c.Level, c.Source = env, settings.EffortSourceEnv
	case cfg != "":
		c.Level, c.Source = cfg, settings.EffortSourceSession
	default:
		if snap != nil {
			c.Level, c.Source = snap.SavedEffort(models...)
		}
		if c.Level == "" {
			c.Source = settings.EffortSourceDefault
		}
	}
	if snap != nil {
		c.Cap = snap.EffortCap(models...)
		c.Level, c.Capped = settings.ClampEffort(c.Level, c.Cap)
	}
	return c
}
