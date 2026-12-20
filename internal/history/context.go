package history

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/runtime/agent"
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
	SessionID           string `json:"session_id"`
	Provider            string `json:"provider"`
	Model               string `json:"model"`
	ContextWindow       int64  `json:"context_window"`
	ContextWindowSource string `json:"context_window_source"`
	EstimatedTokens     int64  `json:"estimated_tokens"`
	Estimated           bool   `json:"estimated"`
	// Counted: the figures were counted with the provider's
	// count_tokens (session.context count: true, feature
	// context_count_tokens), as Claude Code 2.1.351's /context does.
	Counted          bool    `json:"counted,omitempty"`
	LastInputTokens  *int64  `json:"last_input_tokens,omitempty"`
	LastInputTurnID  string  `json:"last_input_turn_id,omitempty"`
	Threshold        int64   `json:"threshold"`
	AutoCompact      bool    `json:"auto_compact"`
	AutoCompactRatio float64 `json:"auto_compact_ratio"`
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
	// custom agent types (largest first) and the listed skills (in the
	// listing's order, as Claude Code 2.1.351's /context).
	// ToolSearch: tool definitions are loaded on demand.
	MCPTools   []ContextTool  `json:"mcp_tools,omitempty"`
	Agents     []ContextAgent `json:"agents,omitempty"`
	Skills     []ContextSkill `json:"skills,omitempty"`
	ToolSearch bool           `json:"tool_search,omitempty"`
	// MessageBreakdown splits the conversation by kind and
	// SlashCommands is the listing of the commands the model can run
	// (Claude Code 2.1.351's get_context_usage messageBreakdown and
	// slashCommands; context_messages.go).
	MessageBreakdown *MessageBreakdown  `json:"message_breakdown,omitempty"`
	SlashCommands    SlashCommandsUsage `json:"slash_commands"`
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
//
// The report is kept in the session's SessionState under the key of the
// request preview's inputs (application.PromptKey, PERF-DMN-10), which
// covers every input of the report too (the session's events and items
// carry its usage and compactions), and built again only when it
// changes.
func (m *Module) Context(ctx context.Context, sessionID string) (*ContextReport, error) {
	ctx = application.WithPreviewScope(ctx, sessionID)
	key, ok := m.svc.PromptKey(ctx, sessionID)
	if ok {
		if rep, _ := m.svc.CachedReport(sessionID, key).(*ContextReport); rep != nil {
			if application.VerifyPromptState() {
				fresh, err := m.contextReport(application.WithoutPromptCache(ctx), sessionID)
				if again, ok := m.svc.PromptKey(ctx, sessionID); err == nil && ok && again == key && !sameJSON(rep, fresh) {
					application.PromptStateMismatch("context report", sessionID, rep, fresh)
				}
			}
			cp := *rep
			return &cp, nil
		}
	}
	rep, err := m.contextReport(ctx, sessionID)
	if err != nil || !ok {
		return rep, err
	}
	if again, ok := m.svc.PromptKey(ctx, sessionID); ok && again == key {
		cp := *rep
		m.svc.StoreReport(sessionID, key, &cp)
	}
	return rep, nil
}

func sameJSON(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// contextReport builds a session's context report.
func (m *Module) contextReport(ctx context.Context, sessionID string) (*ContextReport, error) {
	sess, err := m.svc.SessionGet(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	// One preview per call (PERF-DMN-07: it was built twice, here
	// and in contextSize); built anew every time, so every outside input
	// (instructions, skills, tools, settings) counts as before, while the
	// history behind it is read incrementally (HistoryRepo.VisibleTx).
	p, err := m.svc.PreviewRequest(ctx, sessionID)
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
		SlashCommands: slashCommandsUsage(ctxSkills),
	}
	mb := messageBreakdown(p, m.svc.SystemPromptSnapshotOn(ctx, sess))
	rep.MessageBreakdown = &mb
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
