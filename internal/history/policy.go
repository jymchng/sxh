package history

import (
	"context"
	"math"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/settings"
)

// The automatic compaction policy of a session, as Claude Code 2.1.337
// computes it (bundle: Ag, xme, sH, nro, _ro):
//
//   - the window compaction is computed against is the model's context
//     window, lowered to the auto-compact window when one is configured:
//     CLAUDE_CODE_AUTO_COMPACT_WINDOW (SXH_AUTO_COMPACT_WINDOW), else the
//     settings autoCompactWindow / modelSettings.<model>.autoCompactWindow;
//   - the effective window keeps room for the answer: the window minus
//     the model's maximum output tokens, at most 20000;
//   - compaction triggers at the effective window minus a 13000-token
//     buffer (sxh's auto_compact_ratio, when set, lowers it further to
//     that share of the effective window, as Claude Code's
//     CLAUDE_AUTOCOMPACT_PCT_OVERRIDE does);
//   - the background summary (precomputeCompactionEnabled) starts at 80%
//     of the effective window, or at the trigger when that is lower; a
//     configured window below 200000 tokens compacts without one.

const (
	// outputReserveCap caps the room kept for the model's answer.
	outputReserveCap = 20000
	// autoCompactBuffer is the margin below the effective window.
	autoCompactBuffer = 13000
	// precomputeFraction is the share of the effective window kept
	// below the start of the background summary.
	precomputeFraction = 0.2
	// precomputeMinWindow: a configured window below it compacts
	// without a background summary (Claude Code's billing boundary).
	precomputeMinWindow = 200000
	// idleMinTokens and idleFloorTokens bound idle compaction: a
	// conversation smaller than max(idleFloorTokens,
	// CLAUDE_CODE_IDLE_COMPACT_MIN_TOKENS or idleMinTokens) is left alone.
	idleMinTokens   = 200000
	idleFloorTokens = 100000
)

// compactPolicy is the automatic compaction policy of one session and
// model.
type compactPolicy struct {
	// Enabled: automatic compaction runs (autoCompactEnabled, the
	// session key auto_compact, history.auto_compact).
	Enabled bool
	// Window is the model's context window and WindowSource where it
	// comes from (see contextWindowFor).
	Window       int64
	WindowSource string
	// Configured is the auto-compact window in force (0 = none) and
	// ConfiguredSource "env" or "settings".
	Configured       int64
	ConfiguredSource string
	// Effective is the window compaction is computed against, the
	// answer's room deducted.
	Effective int64
	// Threshold is the context size that triggers compaction.
	Threshold int64
	// Ratio is the session's or daemon's auto_compact_ratio (0 = unset).
	Ratio float64
	// ArmAt is the context size at which the background summary starts
	// (0 = no background summary).
	ArmAt int64
	// Idle: idle compaction may run (idleCompaction).
	Idle bool
	// IdleMin is the smallest context idle compaction handles.
	IdleMin int64
}

// sessionSettings returns the merged settings of a session (nil without
// the settings module).
func (m *Module) sessionSettings(ctx context.Context, sessionID string) *settings.Snapshot {
	snap, err := m.svc.SettingsForSession(ctx, sessionID)
	if err != nil {
		return nil
	}
	return snap
}

// envLookup reads the session's effective environment (the daemon's
// environment overlaid with its settings files' env), aliases resolved.
func (m *Module) envLookup(ctx context.Context, sess *session.Session) netx.Lookup {
	if e := m.svc.SessionNetEnv(ctx, sess); e != nil && e.Lookup() != nil {
		return e.Lookup()
	}
	return netx.Aliased(nil)
}

// policyFor computes the compaction policy of a session's calls to
// model on provider.
func (m *Module) policyFor(ctx context.Context, sess *session.Session, provider, model string) compactPolicy {
	snap := m.sessionSettings(ctx, sess.ID)
	lookup := m.envLookup(ctx, sess)
	p := compactPolicy{Enabled: m.autoCompactOn(sess.Config, snap)}
	p.Window, p.WindowSource = m.contextWindowFor(ctx, provider, model)
	if v, ok := lookup("CLAUDE_CODE_AUTO_COMPACT_WINDOW"); ok {
		if n, ok := settings.ParseAutoCompactWindow(v); ok {
			p.Configured, p.ConfiguredSource = n, "env"
		}
	}
	if p.ConfiguredSource == "" {
		if n := snap.AutoCompactWindow(model); n > 0 {
			p.Configured, p.ConfiguredSource = n, "settings"
		}
	}
	window := p.Window
	if p.Configured > 0 && p.Configured < window {
		window = p.Configured
	}
	reserve := int64(outputReserveCap)
	if mo := m.maxOutputFor(ctx, provider, model); mo > 0 && mo < reserve {
		reserve = mo
	}
	p.Effective = window - reserve
	if r, ok := m.ratioSet(sess.Config); ok {
		p.Ratio = r
	}
	p.Threshold = p.Effective - autoCompactBuffer
	if p.Ratio > 0 {
		if v := int64(math.Floor(float64(p.Effective) * p.Ratio)); v < p.Threshold {
			p.Threshold = v
		}
	}
	if p.Threshold <= 0 {
		// A window too small for Claude Code's reserves (no Claude
		// model has one): the share of the window alone decides.
		ratio := p.Ratio
		if ratio <= 0 {
			ratio = m.cfg.EffectiveRatio()
		}
		p.Threshold = Threshold(window, ratio)
	}
	if p.Enabled && boolSetting(snap, settings.KeyPrecomputeCompaction, true) &&
		(p.Configured == 0 || window >= precomputeMinWindow) {
		arm := p.Effective - int64(math.Round(float64(p.Effective)*precomputeFraction))
		if arm > p.Threshold {
			arm = p.Threshold
		}
		if arm > 0 {
			p.ArmAt = arm
		}
	}
	p.Idle = p.Enabled && boolSetting(snap, settings.KeyIdleCompaction, true)
	p.IdleMin = idleMinTokens
	if v, ok := lookup("CLAUDE_CODE_IDLE_COMPACT_MIN_TOKENS"); ok {
		if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
			p.IdleMin = n
		}
	}
	if p.IdleMin < idleFloorTokens {
		p.IdleMin = idleFloorTokens
	}
	return p
}

// autoCompactOn resolves automatic compaction: the session key
// auto_compact when set, else the settings autoCompactEnabled, else the
// daemon's history.auto_compact.
func (m *Module) autoCompactOn(sessCfg map[string]string, snap *settings.Snapshot) bool {
	switch sessCfg[ConfigAutoCompact] {
	case "true":
		return true
	case "false":
		return false
	}
	if v, set := snap.Bool(settings.KeyAutoCompact); set {
		return v
	}
	return m.cfg.AutoCompactEnabled()
}

// boolSetting reads a boolean key with its default.
func boolSetting(snap *settings.Snapshot, key string, def bool) bool {
	if v, set := snap.Bool(key); set {
		return v
	}
	return def
}

// ratioSet is the auto_compact_ratio that applies to a session when one
// is set: the session key, else history.auto_compact_ratio.
func (m *Module) ratioSet(sessCfg map[string]string) (float64, bool) {
	if r, ok := parseRatio(sessCfg[ConfigAutoCompactRatio]); ok {
		return r, true
	}
	if m.cfg.AutoCompactRatio > 0 && m.cfg.AutoCompactRatio <= 1 {
		return m.cfg.AutoCompactRatio, true
	}
	return 0, false
}

// maxOutputFor is the model's maximum output tokens from the model
// catalog (0 when unknown).
func (m *Module) maxOutputFor(ctx context.Context, provider, model string) int64 {
	if cat := m.catalog(); cat != nil {
		if info, known, _ := cat.Resolve(ctx, provider, model); known && info.MaxOutput > 0 {
			return int64(info.MaxOutput)
		}
	}
	return 0
}
