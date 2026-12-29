package history

import (
	"context"
	"github.com/sxh-io/sxh/internal/providers"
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
//   - the threshold is enforced unless the window's source is "auto"
//     (Source, Enforced): a 1M Claude model's default window is the
//     tuned 400000, source "experiment", effective 380000 (2.1.351);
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
	// warnBuffer: the warning level starts this far below the
	// threshold (Claude Code gUs).
	warnBuffer = 20000
	// blockingBuffer: the blocking level is this far below the model's
	// whole window, the answer's room deducted (Claude Code N4r).
	blockingBuffer = 3000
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
	// RaisedFrom is the window in force before it was raised for load
	// (autoCompactRaisedForLoad; 0: not raised); Configured is then the
	// raised window.
	RaisedFrom int64
	// RaisedOver is the compaction threshold of that window: a context
	// of this size is where the raise first changes anything.
	RaisedOver int64
	// AutoWindow is the window "auto" stands for when Claude Code tunes
	// one below the model's window (400k for its 1M models; 0: the
	// whole window), and ModelDefault reports a window Claude Code
	// words as the model's default (Sonnet 4.6, Opus 4.6).
	AutoWindow   int64
	ModelDefault bool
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
	// ManualDisabled: DISABLE_COMPACT refuses manual compaction too.
	ManualDisabled bool
	// PctOverride is CLAUDE_AUTOCOMPACT_PCT_OVERRIDE (0 = unset).
	PctOverride float64
	// Source is Claude Code's name for what decided the window: "env",
	// "settings", "ratio" (sxh's auto_compact_ratio), "experiment" (the
	// window Claude Code tunes for a 1M model, AutoWindow),
	// "model-default" (ModelDefault), "unknown-model" (the model's
	// window is not known: the daemon's default) or "auto" (the
	// provider or the catalog knows the window and nothing lowers it).
	Source string
	// Enforced: compaction runs at the threshold. Claude Code does not
	// enforce the threshold of an "auto" window: it sends the request
	// and compacts when the provider refuses it as too long (reactive
	// compaction). Every other source is enforced: with default
	// windows a session on a 1M Claude model compacts at 367000 tokens
	// (effective window 380000, 2.1.351 live).
	Enforced bool
	// WarnAt is the start of the warning level and Blocking the size at
	// which a request is not sent when no compaction makes room.
	WarnAt   int64
	Blocking int64
}

// Context levels (Claude Code gDt).
const (
	LevelOK      = "ok"
	LevelWarn    = "warn"
	LevelCompact = "compact"
	LevelBlocked = "blocked"
)

// Level is the context level of a context of tokens, and the share of
// the threshold (the effective window when auto-compact is off) left.
func (p compactPolicy) Level(tokens int64) (level string, pctLeft int) {
	e := p.Effective
	if p.Enabled {
		e = p.Threshold
	}
	if e > 0 {
		pctLeft = int(math.Round(float64(e-tokens) / float64(e) * 100))
		if pctLeft < 0 {
			pctLeft = 0
		}
	}
	switch {
	case p.Blocking > 0 && tokens >= p.Blocking:
		return LevelBlocked, pctLeft
	case p.Enabled && p.Threshold > 0 && tokens >= p.Threshold:
		return LevelCompact, pctLeft
	case p.WarnAt > 0 && tokens >= p.WarnAt:
		return LevelWarn, pctLeft
	}
	return LevelOK, 0
}

// envTruthy is Claude Code's truthy environment value.
func envTruthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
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
	env := func(k string) string { v, _ := lookup(k); return v }
	p := compactPolicy{Enabled: m.autoCompactOn(sess.Config, snap)}
	// DISABLE_COMPACT turns every compaction off, DISABLE_AUTO_COMPACT
	// the automatic ones (Claude Code mr()).
	if envTruthy(env("DISABLE_COMPACT")) {
		p.Enabled, p.ManualDisabled = false, true
	}
	if envTruthy(env("DISABLE_AUTO_COMPACT")) {
		p.Enabled = false
	}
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
	// Claude Code tunes a Claude model's window whoever reports the
	// model's own (its table, the provider's model list); a window the
	// user states (config, CLAUDE_CODE_MAX_CONTEXT_TOKENS) stands.
	if cw, ok := providers.ClaudeContextWindows(model); ok && (p.WindowSource == "model" || p.WindowSource == "catalog" || p.WindowSource == "provider") {
		p.ModelDefault = cw.ModelDefault
		if cw.Auto > 0 && cw.Auto < p.Window {
			p.AutoWindow = cw.Auto
		}
	}
	if p.Configured > 0 && p.Configured < window {
		window = p.Configured
	} else if p.ConfiguredSource == "" && p.AutoWindow > 0 {
		window = p.AutoWindow
	}
	// A subagent's definition may lower the window it inherits (Claude
	// Code's autoCompactWindow frontmatter key).
	if n, err := strconv.ParseInt(sess.Config["agent_auto_compact_window"], 10, 64); err == nil && n > 0 && n < window {
		window = n
		p.Configured, p.ConfiguredSource = n, "agent"
	}
	reserve := int64(outputReserveCap)
	if mo := m.maxOutputFor(ctx, provider, model); mo > 0 && mo < reserve {
		reserve = mo
	}
	if r, ok := m.ratioSet(sess.Config); ok {
		p.Ratio = r
	}
	if v, err := strconv.ParseFloat(strings.TrimSpace(env("CLAUDE_AUTOCOMPACT_PCT_OVERRIDE")), 64); err == nil && v > 0 && v <= 100 {
		p.PctOverride = v
	}
	thresholdOf := func(window int64) (effective, threshold int64) {
		effective = window - reserve
		threshold = effective - autoCompactBuffer
		if v := p.PctOverride; v > 0 {
			if t := int64(math.Floor(float64(effective) * v / 100)); t < threshold {
				threshold = t
			}
		}
		if p.Ratio > 0 {
			if v := int64(math.Floor(float64(effective) * p.Ratio)); v < threshold {
				threshold = v
			}
		}
		if threshold <= 0 {
			// A window too small for Claude Code's reserves (no Claude
			// model has one): the share of the window alone decides.
			ratio := p.Ratio
			if ratio <= 0 {
				ratio = m.cfg.EffectiveRatio()
			}
			threshold = Threshold(window, ratio)
		}
		return effective, threshold
	}
	p.Effective, p.Threshold = thresholdOf(window)
	// autoCompactRaisedForLoad (OWN-051, loadraise.go): the window may
	// be raised to fit what loads with every request.
	gate := raiseGate{remote: envTruthy(env("CLAUDE_CODE_REMOTE"))}
	if raised := m.raiseForLoad(&p, snap, sess.ID, model, window, p.Threshold, reserve, gate); raised > 0 {
		p.RaisedFrom, window = window, raised
		p.RaisedOver = p.Threshold
		p.Configured = raised
		p.Effective, p.Threshold = thresholdOf(window)
	}
	// The warning starts 20000 tokens below the threshold (the effective
	// window when auto-compact is off); the blocking limit is the model's
	// whole window, the answer's room and 3000 tokens deducted, or
	// CLAUDE_CODE_BLOCKING_LIMIT_OVERRIDE.
	base := p.Effective
	if p.Enabled {
		base = p.Threshold
	}
	p.WarnAt = base - warnBuffer
	p.Blocking = p.Window - reserve - blockingBuffer
	if n, err := strconv.ParseInt(strings.TrimSpace(env("CLAUDE_CODE_BLOCKING_LIMIT_OVERRIDE")), 10, 64); err == nil && n > 0 {
		p.Blocking = n
	}
	switch {
	case p.ConfiguredSource != "":
		p.Source = p.ConfiguredSource
	case p.Ratio > 0:
		p.Source = "ratio"
	case p.AutoWindow > 0:
		// Claude Code's tuned window of a 1M model (400k). 2.1.351
		// compacts at its threshold with default windows: its log says
		// `level=compact effectiveWindow=380000`, `routing through
		// reactive (thresholdSource=experiment)` (OWN-095).
		p.Source = "experiment"
	case p.ModelDefault:
		p.Source = "model-default"
	case p.WindowSource == "default" && !envTruthy(env("CLAUDE_CODE_DISABLE_UNKNOWN_MODEL_WINDOW_ENFORCEMENT")):
		p.Source = "unknown-model"
	default:
		p.Source = "auto"
	}
	p.Enforced = p.Source != "auto"
	// The background summary is not started unless the settings ask for
	// it: Claude Code 2.1.358 starts none before the threshold under the
	// stub, in print mode and in the terminal, at 150000 of 200000
	// tokens and at 320000 of 400000 (live, probes u1, u2, t1, t8, p1,
	// q2; its gate tengu_amber_rokovoko is not readable in the binary
	// and no flag service answers offline). sxh has no such gate:
	// `precomputeCompactionEnabled: true` stands for it.
	if p.Enabled && boolSetting(snap, settings.KeyPrecomputeCompaction, false) &&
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
