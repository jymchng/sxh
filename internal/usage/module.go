package usage

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/sxh-io/sxh/internal/claudemodel"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
)

// ModuleName is the module's registration name.
const ModuleName = "usage"

// TurnEffortKey is the turn metadata key carrying a per-turn effort
// override (turn.submit {effort}).
const TurnEffortKey = "effort"

// resolveTimeout bounds catalog lookups that may wait for model
// discovery on the model-call path.
const resolveTimeout = 2 * time.Second

func init() {
	application.RegisterModule(ModuleName, func() application.Module { return &Module{} })
}

// Module wires models, effort, fallback and usage accounting into the
// daemon: the model catalog, session.configure validators, the agent
// loop hooks, the usage.recorded commit hook and the line-change ledger.
type Module struct {
	app     *application.Services
	cfg     *config.Config
	catalog *providers.Catalog
	usage   *Service

	mu    sync.Mutex
	turns map[string]*turnState
	// steps: what each session knows about its alias's newest model
	// (stepMemory); guarded by mu.
	steps map[string]*stepMemory
	obs   *observer
}

// turnState is the per-turn bookkeeping of the hooks.
type turnState struct {
	effortLoaded bool
	effort       string // per-turn override ("" = session setting)
	// scheduleID is the schedule that started the turn (turn metadata
	// schedule_id), read with the effort.
	scheduleID string
	// fbs is the overload bookkeeping of each step of the fallback
	// chain, chain its targets as last resolved (for usage attribution).
	fbs   []*providers.FallbackState
	chain []fbTarget
	// lines holds the derivable line deltas of successful file-writing
	// tool calls by call id until their tool_result item is committed.
	lines map[string]lineDelta
}

type lineDelta struct {
	tool           string
	known          bool
	added, removed int64
}

// Name implements application.Module.
func (m *Module) Name() string { return ModuleName }

// Catalog returns the model catalog.
func (m *Module) Catalog() *providers.Catalog { return m.catalog }

// Usage returns the usage service.
func (m *Module) Usage() *Service { return m.usage }

// Init implements application.Module.
func (m *Module) Init(s *application.Services) error {
	m.app = s
	m.cfg = s.Config()
	m.turns = map[string]*turnState{}
	m.catalog = BuildCatalogWithKeys(m.cfg, nil, s.DiscoveryKey)
	m.usage = New(s.DB().SQL(), m.managedPricer(newPriceTable(m.cfg).lookup))
	m.obs = newObserver(func() time.Time { return m.usage.now() })
	m.registerObservers()
	m.registerMetrics()

	s.Events().RegisterCommitHook(event.UsageRecorded, m.enrichUsage)
	s.Events().RegisterCommitHook(event.MessageCreated, m.recordLines)
	s.RegisterConfigRewriter(m.rewriteModelRef)
	s.RegisterConfigRewriter(m.rewriteFastMode)
	s.SetModelRefResolver(func(ctx context.Context, current, ref string) (string, string) {
		ctx, cancel := context.WithTimeout(ctx, resolveTimeout)
		defer cancel()
		return m.catalog.ResolveRef(ctx, current, ref)
	})
	s.SetModelCanonicalizer(func(ctx context.Context, provider, model string) string {
		ctx, cancel := context.WithTimeout(ctx, resolveTimeout)
		defer cancel()
		if info, known, _ := m.catalog.Resolve(ctx, provider, model); known && info.ID != "" {
			return info.ID
		}
		return model
	})
	s.SetModelFallbacks(m.sessionFallbacks)
	s.RegisterConfigValidator(application.ConfigProvider, m.validateProvider)
	s.RegisterConfigValidator(application.ConfigModel, m.validateModel)
	s.AddHooks(&agent.Hooks{
		BeforeModelCall: []func(context.Context, *agent.CallState) error{m.beforeModelCall},
		AfterModelCall:  []func(context.Context, *agent.CallState, *agent.ModelResult){m.afterModelCall, m.observeCall},
		AfterToolCall:   []func(context.Context, *agent.ToolCallInfo, *tools.Result){m.afterToolCall},
		OnTurnEnd:       []func(context.Context, agent.TurnEnd){m.onTurnEnd},
	})
	return nil
}

// Recover implements application.Module.
func (m *Module) Recover(context.Context) error { return nil }

// Close implements application.Module.
func (m *Module) Close(context.Context) error { return nil }

// FromServices returns the module of a daemon (nil when not loaded).
func FromServices(s *application.Services) *Module {
	if s == nil {
		return nil
	}
	m, _ := s.Module(ModuleName).(*Module)
	return m
}

// ---- session.configure validators ----

func (m *Module) defaultProvider(p string) string {
	if p == "" {
		return m.catalog.DefaultProvider()
	}
	return p
}

// rewriteModelRef lets session.configure {model} name a provider: a
// "provider/model" reference, or an id or alias only another provider
// lists, becomes the provider and model keys of the call. A call that
// sets the provider itself is left as it is.
func (m *Module) rewriteModelRef(ctx context.Context, sess *session.Session, changes map[string]string) {
	ref, ok := changes[application.ConfigModel]
	if _, both := changes[application.ConfigProvider]; !ok || both || ref == "" {
		return
	}
	if sess != nil {
		ctx = m.app.WithSessionEnv(ctx, sess)
	}
	ctx, cancel := context.WithTimeout(ctx, resolveTimeout+time.Second)
	defer cancel()
	current := ""
	if sess != nil {
		current = sess.Config[application.ConfigProvider]
	}
	effective := m.defaultProvider(current)
	p, model := m.catalog.ResolveRef(ctx, effective, ref)
	changes[application.ConfigModel] = model
	if p != effective {
		changes[application.ConfigProvider] = p
	}
}

// validateModel checks the model against the effective provider's list
// (when that list is authoritative).
func (m *Module) validateModel(ctx context.Context, c application.ConfigCheck) error {
	if c.Value == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, resolveTimeout+time.Second)
	defer cancel()
	if claudemodel.IsOpusPlan(c.Value) {
		return m.validateOpusPlan(ctx, m.defaultProvider(c.Effective(application.ConfigProvider)), c.Value)
	}
	return m.catalog.Validate(ctx, m.defaultProvider(c.Effective(application.ConfigProvider)), c.Value)
}

// validateProvider rejects a provider switch that leaves a model
// configured which the new provider does not offer.
func (m *Module) validateProvider(ctx context.Context, c application.ConfigCheck) error {
	if c.Value == "" {
		return nil
	}
	if _, changing := c.Pending[application.ConfigModel]; changing {
		return nil // validateModel checks the pair
	}
	model := c.Current[application.ConfigModel]
	if model == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, resolveTimeout+time.Second)
	defer cancel()
	if err := m.catalog.Validate(ctx, c.Value, model); err != nil {
		return fmt.Errorf("%w; set model together with provider, or clear model to use the provider's default", err)
	}
	return nil
}

// ---- effective selection ----

// SessionModel resolves a session's effective provider, model and effort.
func (m *Module) SessionModel(ctx context.Context, cfg map[string]string) dto.SessionModel {
	prov := m.defaultProvider(cfg[application.ConfigProvider])
	raw := cfg[application.ConfigModel]
	rctx, cancel := context.WithTimeout(ctx, resolveTimeout)
	defer cancel()
	// An alias is shown as its model (opusplan as the execution model).
	info, _, _ := m.catalog.Resolve(rctx, prov, raw)
	out := dto.SessionModel{
		Provider: prov, Model: info.ID, Effort: cfg[application.ConfigEffort],
		EffortApplies: info.SupportsEffort, ContextWindow: info.ContextWindow,
		MaxOutput: info.MaxOutput, Priced: info.Priced(),
	}
	if raw != "" && raw != info.ID {
		out.Configured = raw
	}
	out.PerTurnEffort = m.perTurnEffort(prov, info.ID)
	if out.ContextWindow == 0 && m.cfg != nil {
		out.AssumedContextWindow = m.cfg.History.EffectiveContextWindow()
	}
	return out
}

// effortFor maps the wanted effort onto a model: cleared for models that
// take none, then rewritten by the provider's effort_map.
func (m *Module) effortFor(provider string, info providers.ModelInfo, want string) string {
	if want == "" || !info.SupportsEffort {
		return ""
	}
	// A level the model does not take is silently downgraded (Claude
	// Code's yzn: max and xhigh become high).
	want = providers.DowngradeEffort(info.ID, want)
	if pc, ok := m.cfg.Providers.Registry[provider]; ok {
		if v, mapped := pc.EffortMap[want]; mapped {
			return v
		}
	}
	return want
}

// ---- loop hooks ----

func (m *Module) turn(turnID string) *turnState {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, ok := m.turns[turnID]
	if !ok {
		st = &turnState{lines: map[string]lineDelta{}}
		m.turns[turnID] = st
	}
	return st
}

func (m *Module) peekTurn(turnID string) *turnState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.turns[turnID]
}

// turnEffort returns the turn's effort override, read once per turn
// from the turn metadata.
func (m *Module) turnEffort(ctx context.Context, st *turnState, turnID string) string {
	m.mu.Lock()
	loaded, effort := st.effortLoaded, st.effort
	m.mu.Unlock()
	if loaded {
		return effort
	}
	schedule := ""
	if tr, err := m.app.Repos().Turns.GetTx(ctx, m.app.DB().SQL(), turnID); err == nil {
		effort = tr.Metadata[TurnEffortKey]
		schedule = tr.Metadata["schedule_id"]
	}
	m.mu.Lock()
	st.effortLoaded, st.effort, st.scheduleID = true, effort, schedule
	m.mu.Unlock()
	return effort
}

// beforeModelCall resolves aliases to canonical model ids, applies the
// per-turn effort override, the model's effort capability and the
// session's thinking switch, and installs the fallback chain.
func (m *Module) beforeModelCall(ctx context.Context, cs *agent.CallState) error {
	st := m.turn(cs.TurnID)
	snap, info, want, think := m.selection(ctx, cs, m.turnEffort(ctx, st, cs.TurnID))
	m.apply(cs, cs.ProviderName, info, want, think)
	m.installFallback(ctx, cs, st, snap, info, want, think)
	return nil
}

// selection resolves the model, effort and thinking of a call of the
// session: turnEffort, when set, is the turn's own effort override.
func (m *Module) selection(ctx context.Context, cs *agent.CallState, turnEffort string) (*settings.Snapshot, providers.ModelInfo, string, thinking) {
	want := cs.Request.Effort
	snap, _ := m.app.SettingsForSession(ctx, cs.SessionID)
	if e, set := envEffortFor(ctx); set {
		// CLAUDE_CODE_EFFORT_LEVEL wins over the session's effort and the
		// settings ("auto"/"unset": the model's default), under
		// maxEffortLevel.
		want = e
		if e != "" && snap != nil {
			want = snap.Effort(cs.Request.Model, e)
		}
		if e == "" && snap != nil {
			// "auto" and "unset" ask for the model's default: a
			// default above maxEffortLevel is capped too (Claude Code
			// 2.1.346, D346-23).
			want = capDefaultEffort(cs.Request.Model, snap.MaxEffort(cs.Request.Model))
		}
	}
	if turnEffort != "" {
		want = turnEffort
	}
	if snap != nil {
		// lockedEffortLevel (managed) fixes the effort, under
		// maxEffortLevel; the model's nearest level is taken in apply.
		if l := snap.LockedEffort(); l != "" {
			want = snap.Effort(cs.Request.Model, l)
		}
	}
	rctx, cancel := context.WithTimeout(ctx, resolveTimeout)
	// The plan model of opusplan (and haiku's) in plan mode.
	model := m.planModel(rctx, cs.SessionID, cs.ProviderName, cs.Request.Model)
	info, _, _ := m.catalog.Resolve(rctx, cs.ProviderName, model)
	cancel()
	if !info.SupportsEffort && alwaysEffort(netx.LookupFor(ctx), info) {
		info.SupportsEffort = true
	}
	return snap, info, want, m.thinkingFor(ctx, cs.SessionID, snap)
}

// ShapeForkRequest gives a request that forks the session's
// conversation (a compaction) the model, effort and thinking the
// session's own calls get, as Claude Code sends its compaction with the
// conversation's thinking and output_config. req.Model and req.Effort
// are the session's.
func (m *Module) ShapeForkRequest(ctx context.Context, sessionID, provider string, req *providers.Request) {
	cs := &agent.CallState{TurnInfo: agent.TurnInfo{SessionID: sessionID, ProviderName: provider, Model: req.Model}, Request: req}
	_, info, want, think := m.selection(ctx, cs, "")
	m.apply(cs, provider, info, want, think)
}

// apply writes a resolved model selection into the call.
func (m *Module) apply(cs *agent.CallState, provider string, info providers.ModelInfo, want string, think thinking) {
	cs.ProviderName = provider
	cs.Request.Model = info.ID
	cs.Model = info.ID
	cs.Request.Effort = m.effortFor(provider, info, want)
	cs.Request.Thinking = info.ThinkingMode
	cs.Request.ThinkingAlways = false
	think.applyTo(cs.Request, info)
}

// afterModelCall attributes a response served by a fallback model to
// that model (usage.recorded reads the call's provider and model).
func (m *Module) afterModelCall(_ context.Context, cs *agent.CallState, res *agent.ModelResult) {
	st := m.peekTurn(cs.TurnID)
	if st == nil {
		return
	}
	m.mu.Lock()
	var served fbTarget
	steps := activeSteps(st.fbs)
	if steps > 0 && steps <= len(st.chain) {
		served = st.chain[steps-1]
	}
	m.mu.Unlock()
	switch {
	case res == nil || cs.Request == nil:
	case steps == 0:
		// The call's own model answered (stepMemory).
		m.noteAnswered(cs.SessionID, cs.ProviderName, cs.Request.Model)
	case served.provider != "":
		// A model stepped down to counts too: its own later refusal is
		// the turn's error (capture cc-2.1.354/models56-step-down).
		m.noteAnswered(cs.SessionID, served.provider, served.info.ID)
	}
	if _, wrapped := cs.Provider.(*providers.WithFallback); !wrapped {
		return // already selected the fallback directly
	}
	m.mu.Lock()
	var t fbTarget
	if d := activeSteps(st.fbs); d > 0 && d <= len(st.chain) {
		t = st.chain[d-1]
	}
	m.mu.Unlock()
	if t.provider != "" {
		cs.ProviderName, cs.Request.Model, cs.Model = t.provider, t.info.ID, t.info.ID
	}
}

// afterToolCall derives the line delta of successful file edits.
func (m *Module) afterToolCall(_ context.Context, call *agent.ToolCallInfo, res *tools.Result) {
	if res == nil || res.IsError || call.CallID == "" {
		return
	}
	d, ok := deriveLines(call.Name, call.Input)
	if !ok {
		return
	}
	st := m.turn(call.TurnID)
	m.mu.Lock()
	st.lines[call.CallID] = d
	m.mu.Unlock()
}

func (m *Module) onTurnEnd(_ context.Context, end agent.TurnEnd) {
	m.mu.Lock()
	delete(m.turns, end.TurnID)
	m.mu.Unlock()
	m.forgetTurn(end.TurnID)
}

// deriveLines computes the line delta of a file-writing tool call when
// it is derivable from the call alone. ok=false: not a file-writing
// tool. known=false: a write whose delta is unknown (Write
// overwrites content the call does not show; replace_all replaces an
// unknown number of occurrences).
func deriveLines(tool string, input json.RawMessage) (lineDelta, bool) {
	switch tool {
	case "Edit":
		var a struct {
			OldString  string `json:"old_string"`
			NewString  string `json:"new_string"`
			ReplaceAll bool   `json:"replace_all"`
		}
		if json.Unmarshal(input, &a) != nil || a.ReplaceAll {
			return lineDelta{tool: tool}, true
		}
		added, removed := LineDelta(a.OldString, a.NewString)
		return lineDelta{tool: tool, known: true, added: added, removed: removed}, true
	case "Write":
		return lineDelta{tool: tool}, true
	}
	return lineDelta{}, false
}

// recordLines is the message.created commit hook: when the committed
// item is the tool_result of a call with a recorded delta, the delta is
// stored in the same transaction.
func (m *Module) recordLines(ctx context.Context, r sqlite.Runner, sessionID string, payload map[string]any) error {
	if str(payload["type"]) != "tool_result" {
		return nil
	}
	st := m.peekTurn(str(payload["turn_id"]))
	if st == nil {
		return nil
	}
	m.mu.Lock()
	empty := len(st.lines) == 0
	m.mu.Unlock()
	if empty {
		return nil
	}
	it, err := m.app.Repos().Items.GetTx(ctx, r, str(payload["item_id"]))
	if err != nil {
		return nil // not ours to fail the transaction over
	}
	var content struct {
		CallID string `json:"call_id"`
	}
	if json.Unmarshal(it.Content, &content) != nil || content.CallID == "" {
		return nil
	}
	m.mu.Lock()
	d, ok := st.lines[content.CallID]
	m.mu.Unlock()
	if !ok {
		return nil
	}
	return m.usage.RecordLinesTx(ctx, r, sessionID, str(payload["turn_id"]), content.CallID, d.tool, d.known, d.added, d.removed)
}

// CacheWritePerMTok is a model's prompt cache write price per million
// tokens (application.LastResponseUsage).
func (m *Module) CacheWritePerMTok(ctx context.Context, provider, model string) float64 {
	return m.usage.CacheWritePerMTok(ctx, provider, model)
}

// fillDefaultMaxTokens sets each row's default output limit: the
// max_tokens the model's calls send when CLAUDE_CODE_MAX_OUTPUT_TOKENS
// is unset (providers.ModelOutputLimit with the limit the catalog
// states), which Claude Code 2.1.351 reports as modelUsage
// maxOutputTokens whatever the variable says.
func (m *Module) fillDefaultMaxTokens(ctx context.Context, rows []dto.ModelUsage) {
	for i := range rows {
		served := 0
		if m.catalog != nil {
			rctx, cancel := context.WithTimeout(ctx, resolveTimeout)
			if info, known, _ := m.catalog.Resolve(rctx, rows[i].Provider, rows[i].Model); known {
				served = info.MaxOutput
			}
			cancel()
		}
		rows[i].DefaultMaxTokens = providers.ModelOutputLimit(rows[i].Model, served).Default
	}
}
