package history

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/settings"
)

// Context windows. The history area looks a model's context window up in
// this order: a registered WindowSource (the models workstream can
// register its catalog), the configuration
// providers.registry.<p>.models[] {id, context_window, aliases} (read
// defensively through JSON, so it works whether or not the config struct
// has that field yet), then history.default_context_window.

// WindowSource reports a model's context window in tokens.
type WindowSource func(provider, model string) (tokens int64, ok bool)

var (
	windowMu      sync.RWMutex
	windowSources []WindowSource
)

// RegisterWindowSource adds a context-window source (call from init()).
func RegisterWindowSource(f WindowSource) {
	if f == nil {
		return
	}
	windowMu.Lock()
	defer windowMu.Unlock()
	windowSources = append(windowSources, f)
}

func lookupWindowSource(provider, model string) (int64, bool) {
	windowMu.RLock()
	defer windowMu.RUnlock()
	for _, f := range windowSources {
		if w, ok := f(provider, model); ok && w > 0 {
			return w, true
		}
	}
	return 0, false
}

// configuredWindow reads providers.registry.<p>.models[] from a provider
// config value of any shape.
func configuredWindow(providerConfig any, model string) int64 {
	raw, err := json.Marshal(providerConfig)
	if err != nil {
		return 0
	}
	var pc struct {
		Models []struct {
			ID            string   `json:"id"`
			ContextWindow int64    `json:"context_window"`
			Aliases       []string `json:"aliases"`
		} `json:"models"`
	}
	if json.Unmarshal(raw, &pc) != nil {
		return 0
	}
	for _, m := range pc.Models {
		if m.ID == model {
			return m.ContextWindow
		}
		for _, a := range m.Aliases {
			if a == model {
				return m.ContextWindow
			}
		}
	}
	return 0
}

// ContextReport is the session.context result.
type ContextReport struct {
	SessionID           string  `json:"session_id"`
	Provider            string  `json:"provider"`
	Model               string  `json:"model"`
	ContextWindow       int64   `json:"context_window"`
	ContextWindowSource string  `json:"context_window_source"`
	EstimatedTokens     int64   `json:"estimated_tokens"`
	Estimated           bool    `json:"estimated"`
	LastInputTokens     *int64  `json:"last_input_tokens,omitempty"`
	LastInputTurnID     string  `json:"last_input_turn_id,omitempty"`
	Threshold           int64   `json:"threshold"`
	AutoCompact         bool    `json:"auto_compact"`
	AutoCompactRatio    float64 `json:"auto_compact_ratio"`
	// AutoCompactWindow is the auto-compact window in force (absent when
	// none is configured) and AutoCompactWindowSource where it comes
	// from ("env" or "settings").
	AutoCompactWindow       int64  `json:"auto_compact_window,omitempty"`
	AutoCompactWindowSource string `json:"auto_compact_window_source,omitempty"`
	// AutoCompactAutoWindow is the window "auto" stands for when it is
	// below the model's window (Claude Code: "auto (400k tokens)"), and
	// ContextWindowModelDefault a model window Claude Code words as
	// "default for this model" (feature context_auto_window).
	AutoCompactAutoWindow int64 `json:"auto_compact_auto_window,omitempty"`
	// LoadRaise is present while the auto-compact window is raised to
	// fit what loads with every request (autoCompactRaisedForLoad,
	// Claude Code's loadRaise): from the window in force to the raised
	// one (feature context_load_raise).
	LoadRaise                 *LoadRaise `json:"load_raise,omitempty"`
	ContextWindowModelDefault bool       `json:"context_window_model_default,omitempty"`
	// EffectiveWindow is the window compaction is computed against: the
	// context window (or the smaller auto-compact window) minus the
	// room kept for the answer.
	EffectiveWindow int64 `json:"effective_window"`
	// Level is Claude Code's context level of the next request: "ok",
	// "warn" (from WarnAt), "compact" (at the threshold, auto-compact
	// on) or "blocked" (at BlockingLimit); PercentLeft the share of the
	// threshold (the effective window when auto-compact is off) left.
	Level       string `json:"level"`
	PercentLeft int    `json:"percent_left"`
	WarnAt      int64  `json:"warn_at"`
	// BlockingLimit is the size at which a request is not sent when no
	// compaction makes room.
	BlockingLimit int64 `json:"blocking_limit"`
	// Enforced: automatic compaction runs at the threshold; false when
	// it waits for the provider to refuse a request as too long
	// (reactive compaction, the model's window being known).
	// ThresholdSource says what decided: "env", "settings", "ratio",
	// "unknown-model" or "auto".
	Enforced        bool   `json:"enforced"`
	ThresholdSource string `json:"threshold_source"`
	// CompactDisabled: DISABLE_COMPACT refuses session.compact.
	CompactDisabled bool `json:"compact_disabled,omitempty"`
	// ContextTokens is the size Level is computed from: the last call's
	// reported size plus the estimate of what followed it.
	ContextTokens int64     `json:"context_tokens"`
	Breakdown     Breakdown `json:"breakdown"`
	Items         int       `json:"items"`
	Compactions   int       `json:"compactions"`
	// The details of Claude Code's /context sections (feature
	// context_categories): the MCP tools (loaded and deferred), the
	// custom agent types and the listed skills, largest first.
	// ToolSearch: tool definitions are loaded on demand.
	MCPTools   []ContextTool  `json:"mcp_tools,omitempty"`
	Agents     []ContextAgent `json:"agents,omitempty"`
	Skills     []ContextSkill `json:"skills,omitempty"`
	ToolSearch bool           `json:"tool_search,omitempty"`
}

// LoadRaise is a raised auto-compact window (ContextReport.LoadRaise).
type LoadRaise struct {
	FromWindow int64 `json:"from_window"`
	ToWindow   int64 `json:"to_window"`
}

// ContextTool is one MCP tool of the context report.
type ContextTool struct {
	Name   string `json:"name"`
	Server string `json:"server"`
	Tokens int64  `json:"tokens"`
	// Loaded: its definition is sent with the next request.
	Loaded bool `json:"loaded"`
}

// ContextAgent is one custom agent type (Source: project, user, plugin…).
type ContextAgent struct {
	Name   string `json:"name"`
	Source string `json:"source"`
	Tokens int64  `json:"tokens"`
}

// ContextSkill is one skill of the skills listing.
type ContextSkill struct {
	Name string `json:"name"`
	// Source is the skill's scope: project, user, bundled ("" unknown).
	Source string `json:"source,omitempty"`
	Tokens int64  `json:"tokens"`
}

// Context reports the session's context accounting: an estimate of the
// next request split by origin, the last provider-reported input size and
// the automatic compaction threshold.
func (m *Module) Context(ctx context.Context, sessionID string) (*ContextReport, error) {
	sess, err := m.svc.SessionGet(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	p, err := m.contextPreview(ctx, sess)
	if err != nil {
		return nil, err
	}
	b := breakdownOf(p)
	var mcpTools []ContextTool
	var ctxAgents []ContextAgent
	var ctxSkills []ContextSkill
	deferred := m.svc.DeferredTools(sessionID)
	m.categorize(ctx, sess, p, deferred, &b, &mcpTools, &ctxAgents, &ctxSkills)
	if len(ctxSkills) > 0 {
		src := m.svc.SkillSources(ctx, sessionID)
		for i := range ctxSkills {
			ctxSkills[i].Source = src[ctxSkills[i].Name]
		}
	}
	pol := m.policyFor(ctx, sess, p.ProviderName, p.Model)
	rep := &ContextReport{
		SessionID: sessionID, Provider: p.ProviderName, Model: p.Model,
		ContextWindow: pol.Window, ContextWindowSource: pol.WindowSource,
		EstimatedTokens: b.Total(), Estimated: true,
		Threshold: pol.Threshold, AutoCompact: pol.Enabled, AutoCompactRatio: pol.Ratio,
		AutoCompactWindow: pol.Configured, AutoCompactWindowSource: pol.ConfiguredSource,
		AutoCompactAutoWindow: pol.AutoWindow, ContextWindowModelDefault: pol.ModelDefault,
		EffectiveWindow: pol.Effective,
		Breakdown:       b, Items: len(p.Items),
		WarnAt: pol.WarnAt, BlockingLimit: pol.Blocking,
		Enforced: pol.Enforced, ThresholdSource: pol.Source, CompactDisabled: pol.ManualDisabled,
		MCPTools: mcpTools, Agents: ctxAgents, Skills: ctxSkills, ToolSearch: len(deferred) > 0,
	}
	if pol.RaisedFrom > 0 {
		rep.LoadRaise = &LoadRaise{FromWindow: pol.RaisedFrom, ToWindow: pol.Configured}
	}
	for _, it := range p.Items {
		if it.Type == ItemCompaction {
			rep.Compactions++
		}
	}
	if n, tid, ok := m.lastRealInput(ctx, sessionID); ok {
		rep.LastInputTokens, rep.LastInputTurnID = &n, tid
	}
	cur, _ := m.contextSizeOf(sessionID, p)
	rep.Level, rep.PercentLeft = pol.Level(cur)
	rep.ContextTokens = cur
	return rep, nil
}

// PERF-DMN-07: session.context built the whole next request (twice) at
// every call. The request preview is now kept per session and reused
// while nothing it is built from changed in the session: its row
// (configuration, model), its visible history (the newest item, and
// rewinds or rewritten items), its settings snapshot. A change outside
// the session (an instructions file, a skill, an MCP server) shows at
// the session's next change, at the latest after contextMaxAge, as the
// estimate of the last model call updated by what was appended since.
// The footer's level and percentage come from the same preview as
// before (contextSizeOf), so they do not change.
const contextMaxAge = 10 * time.Second

type contextStamp struct {
	version  int64
	seq      int64
	histGen  uint64
	settings *settings.Snapshot
}

type contextEntry struct {
	stamp contextStamp
	at    time.Time
	p     *agent.Preview
}

// contextPreviewFresh, when set (tests), makes every session.context
// build its preview anew.
var contextPreviewFresh bool

func (m *Module) contextStampOf(ctx context.Context, sess *session.Session) (contextStamp, bool) {
	gen := m.svc.DB().HistoryGeneration()
	seq, err := m.hist.LatestVisibleSeqTx(ctx, m.svc.DB().SQL(), sess.ID)
	if err != nil {
		return contextStamp{}, false
	}
	return contextStamp{version: sess.Version, seq: seq, histGen: gen, settings: m.sessionSettings(ctx, sess.ID)}, true
}

// contextPreview returns the session's request preview for
// session.context: the kept one while its stamp holds, else a new one.
func (m *Module) contextPreview(ctx context.Context, sess *session.Session) (*agent.Preview, error) {
	st, ok := m.contextStampOf(ctx, sess)
	if ok && !contextPreviewFresh {
		m.mu.Lock()
		e := m.ctxPreviews[sess.ID]
		m.mu.Unlock()
		if e != nil && e.stamp == st && time.Since(e.at) < contextMaxAge {
			return e.p, nil
		}
	}
	at := time.Now()
	p, err := m.svc.PreviewRequest(ctx, sess.ID)
	if err != nil || !ok {
		return p, err
	}
	// Kept only when nothing changed while it was built.
	cur, err := m.svc.SessionGet(ctx, sess.ID)
	if err != nil {
		return p, nil
	}
	if st2, ok := m.contextStampOf(ctx, cur); ok && st2 == st {
		m.mu.Lock()
		if m.ctxPreviews == nil || len(m.ctxPreviews) > 256 {
			m.ctxPreviews = map[string]*contextEntry{}
		}
		m.ctxPreviews[sess.ID] = &contextEntry{stamp: st, at: at, p: p}
		m.mu.Unlock()
	}
	return p, nil
}

// breakdownOf attributes the estimate of a request preview.
func breakdownOf(p *agent.Preview) Breakdown {
	var b Breakdown
	for _, part := range p.SystemParts {
		n := EstimateText(part.Text)
		switch part.Kind {
		case "instructions":
			b.Instructions += n
		case "memory":
			b.Memory += n
		default:
			b.System += n
		}
	}
	b.Tools = EstimateTools(p.Tools)
	summary := SummaryTokens(p.Items)
	b.Messages = EstimateMessages(p.Messages) - summary
	if b.Messages < 0 {
		b.Messages = 0
	}
	b.CompactionSummary = summary
	return b
}
