package usage

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// The per-call observations of the usage module: the prompt-cache
// ledger (cachestate.go) and the attribution of each usage record
// (attribution.go). afterModelCall runs before the loop appends
// usage.recorded, so the record's commit hook finds both.

// eventSkillLoaded is the extensions module's skill.loaded (durable):
// {name, turn_id?, child_session_id?}.
const eventSkillLoaded = "skill.loaded"

// observer is the module's per-session bookkeeping.
type observer struct {
	caches *cacheBook

	mu sync.Mutex
	// sessions caches what a session is (child agent type, workflow).
	sessions map[string]sessionFacts
	// turnSkill is the last skill loaded in a turn; childSkill the skill
	// a forked child session runs.
	turnSkill  map[string]string
	childSkill map[string]string
	// start is the context a session's conversation starts with
	// (Claude Code's startTokens), once its first request was seen.
	start map[string]int64
	// pending holds a call's attribution until its usage.recorded
	// commits, by session.
	pending map[string]sqlite.UsageAttribution
}

type sessionFacts struct {
	agentType string
	subagent  bool
	workflow  bool
	at        time.Time
}

func newObserver(now func() time.Time) *observer {
	return &observer{
		caches: newCacheBook(now), sessions: map[string]sessionFacts{},
		turnSkill: map[string]string{}, childSkill: map[string]string{},
		start: map[string]int64{}, pending: map[string]sqlite.UsageAttribution{},
	}
}

// registerObservers installs the event listeners.
func (m *Module) registerObservers() {
	m.app.OnEvent(event.SessionCompacted, func(_ context.Context, env events.Envelope) {
		// A compaction rebuilds the prefix: the next request's drop is
		// expected (Claude Code's expectDrop), and the conversation
		// starts again from the summary.
		m.obs.caches.expectDrop(env.SessionID)
		m.obs.mu.Lock()
		delete(m.obs.start, env.SessionID)
		m.obs.mu.Unlock()
	})
	m.app.OnEvent(eventSkillLoaded, func(_ context.Context, env events.Envelope) {
		var p struct {
			Name   string `json:"name"`
			TurnID string `json:"turn_id"`
			Child  string `json:"child_session_id"`
		}
		if json.Unmarshal(env.Payload, &p) != nil || p.Name == "" {
			return
		}
		m.obs.mu.Lock()
		defer m.obs.mu.Unlock()
		if p.TurnID != "" {
			m.obs.turnSkill[p.TurnID] = p.Name
		}
		if p.Child != "" {
			m.obs.childSkill[p.Child] = p.Name
		}
	})
}

// facts reads (once) what a session is.
func (m *Module) facts(ctx context.Context, sessionID string) sessionFacts {
	m.obs.mu.Lock()
	f, ok := m.obs.sessions[sessionID]
	m.obs.mu.Unlock()
	if ok {
		return f
	}
	if sess, err := m.app.SessionGet(ctx, sessionID); err == nil {
		f.subagent = sess.Kind == session.KindSubagent || sess.ParentSessionID != "" && sess.Kind != session.KindFork
		if f.subagent {
			f.agentType = sess.Metadata["subagent_type"]
			if f.agentType == "" {
				f.agentType = "general-purpose"
			}
		}
		f.workflow = sess.Metadata["workflow_run_id"] != ""
	}
	m.obs.mu.Lock()
	if len(m.obs.sessions) > 4096 {
		m.obs.sessions = map[string]sessionFacts{}
	}
	m.obs.sessions[sessionID] = f
	m.obs.mu.Unlock()
	return f
}

// observeCall is the AfterModelCall hook: it records the request in the
// session's prompt-cache ledger and works out its attribution.
func (m *Module) observeCall(ctx context.Context, cs *agent.CallState, res *agent.ModelResult) {
	if cs == nil || cs.Request == nil || res == nil || res.Usage == nil || res.Usage.IsZero() {
		return
	}
	now := m.usage.now()
	extra, _ := netx.LookupFor(ctx)("CLAUDE_CODE_EXTRA_BODY")
	m.obs.caches.observe(cs.SessionID, cs.Request, strings.TrimSpace(extra), res.Usage, now)

	f := m.facts(ctx, cs.SessionID)
	a := sqlite.UsageAttribution{
		AgentType: f.agentType, Subagent: f.subagent, Workflow: f.workflow,
		Effort: cs.Request.Effort,
	}
	if st := m.peekTurn(cs.TurnID); st != nil {
		m.mu.Lock()
		a.ScheduleID = st.scheduleID
		m.mu.Unlock()
	}
	m.obs.mu.Lock()
	if s := m.obs.turnSkill[cs.TurnID]; s != "" {
		a.Skill = s
	} else if s := m.obs.childSkill[cs.SessionID]; s != "" {
		a.Skill = s
	}
	m.obs.mu.Unlock()
	a.MCPServer = lastMCPServer(cs.Request.Messages)
	a.Plugin = pluginOf(a.Skill, a.MCPServer)
	a.LargeToolResultTokens = largeToolResultTokens(cs.Request.Messages)

	ctxTokens := res.Usage.InputTokens + res.Usage.CacheReadTokens + res.Usage.CacheWriteTokens
	m.obs.mu.Lock()
	start, known := m.obs.start[cs.SessionID]
	if first := firstPromptBytes(cs.Request.Messages); first >= 0 {
		// The conversation's first request: what it starts with is the
		// context minus the prompt (Claude Code's startTokens).
		s := ctxTokens - int64(float64(first)/2.5)
		if !known || s < start {
			start, known = s, true
			m.obs.start[cs.SessionID] = s
		}
	} else if known && ctxTokens < start {
		start = ctxTokens
		m.obs.start[cs.SessionID] = start
	}
	if known && !f.subagent && start > attrAlwaysOnMin {
		a.AlwaysOnTokens = start
	}
	m.obs.pending[cs.SessionID] = a
	m.obs.mu.Unlock()
}

// takeAttribution returns (and forgets) the attribution of a session's
// last call.
func (m *Module) takeAttribution(sessionID string) sqlite.UsageAttribution {
	m.obs.mu.Lock()
	defer m.obs.mu.Unlock()
	a := m.obs.pending[sessionID]
	delete(m.obs.pending, sessionID)
	return a
}

// forgetTurn drops a finished turn's skill.
func (m *Module) forgetTurn(turnID string) {
	m.obs.mu.Lock()
	delete(m.obs.turnSkill, turnID)
	m.obs.mu.Unlock()
}

// lastMCPServer is the server of the last MCP tool call the request
// continues from (the tool calls of the last assistant message).
func lastMCPServer(msgs []providers.Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role != providers.RoleAssistant {
			continue
		}
		server := ""
		for _, u := range msgs[i].ToolUses() {
			if s, ok := mcpServerOf(u.Name); ok {
				server = s
			}
		}
		return server
	}
	return ""
}

// mcpServerOf splits mcp__<server>__<tool>.
func mcpServerOf(tool string) (string, bool) {
	rest, ok := strings.CutPrefix(tool, "mcp__")
	if !ok {
		return "", false
	}
	server, _, ok := strings.Cut(rest, "__")
	return server, ok && server != ""
}

// pluginOf names the plugin of a "<plugin>:<skill>" skill or a
// plugin_<plugin>_<server> MCP server.
func pluginOf(skill, server string) string {
	if p, _, ok := strings.Cut(skill, ":"); ok && p != "" {
		return p
	}
	if rest, ok := strings.CutPrefix(server, "plugin_"); ok {
		if p, _, ok := strings.Cut(rest, "_"); ok && p != "" {
			return p
		}
	}
	return ""
}

// largeToolResultTokens is the estimate (2.5 bytes a token, Claude
// Code's j8l) of the tool results over 10,000 tokens a request carries.
func largeToolResultTokens(msgs []providers.Message) int64 {
	var n int64
	for _, m := range msgs {
		for _, b := range m.Blocks {
			r, ok := b.(providers.ToolResultBlock)
			if !ok {
				continue
			}
			if t := int64(float64(len(r.Content)) / 2.5); t > attrLargeResult {
				n += t
			}
		}
	}
	return n
}

// firstPromptBytes is the size of the opening user message when the
// request is the conversation's first (one message), else -1.
func firstPromptBytes(msgs []providers.Message) int {
	if len(msgs) != 1 || msgs[0].Role != providers.RoleUser {
		return -1
	}
	n := 0
	for _, b := range msgs[0].Blocks {
		if t, ok := b.(providers.TextBlock); ok {
			n += len(t.Text)
		}
	}
	return n
}

// enrichUsage is the usage.recorded commit hook: the call is recorded
// with its attribution, and the payload gains the session's prompt-cache
// state (prompt_cache) and its provider's rate-limit windows
// (rate_limits).
func (m *Module) enrichUsage(ctx context.Context, r sqlite.Runner, sessionID string, payload map[string]any) error {
	payload[attributionKey] = m.takeAttribution(sessionID)
	err := m.usage.EnrichEvent(ctx, r, sessionID, payload)
	delete(payload, attributionKey)
	if err != nil {
		return err
	}
	if pc := m.obs.caches.state(sessionID); pc != nil {
		payload["prompt_cache"] = pc
	}
	if rl := RateLimitWindows(str(payload["provider"])); len(rl) > 0 {
		payload["rate_limits"] = rl
	}
	return nil
}

// attributionKey carries a call's attribution from the module to
// EnrichEvent (removed again before the event is stored).
const attributionKey = "\x00attribution"

// RateLimitWindows is the wire form of a provider's windows ("" = every
// provider's).
func RateLimitWindows(provider string) []dto.RateLimitWindow {
	provs := []string{provider}
	if provider == "" {
		provs = providers.RateLimitProviders()
	}
	var out []dto.RateLimitWindow
	for _, p := range provs {
		for _, l := range providers.RateLimitsFor(p) {
			w := dto.RateLimitWindow{
				Provider: p, Name: l.Name, Label: l.Label(), UsedPercentage: l.UsedPercentage,
				Limit: l.Limit, Remaining: l.Remaining, Status: l.Status, Warning: l.Warning(),
				ObservedAt: l.ObservedAt.Unix(),
			}
			if !l.ResetsAt.IsZero() {
				t := l.ResetsAt.Unix()
				w.ResetsAt = &t
			}
			out = append(out, w)
		}
	}
	return out
}

// PromptCache is a session's prompt-cache state now (nil before its
// first request since the daemon started).
func (m *Module) PromptCache(sessionID string) *dto.PromptCacheState {
	return m.obs.caches.state(sessionID)
}
