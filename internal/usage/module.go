package usage

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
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
}

// turnState is the per-turn bookkeeping of the hooks.
type turnState struct {
	effortLoaded bool
	effort       string // per-turn override ("" = session setting)
	fb           *providers.FallbackState
	// fallback target once resolved (for usage attribution).
	fbProvider string
	fbModel    string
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
	m.catalog = BuildCatalog(m.cfg, nil)
	m.usage = New(s.DB().SQL(), newPriceTable(m.cfg).lookup)

	s.Events().RegisterCommitHook(event.UsageRecorded, m.usage.EnrichEvent)
	s.Events().RegisterCommitHook(event.MessageCreated, m.recordLines)
	s.RegisterConfigRewriter(m.rewriteModelRef)
	s.SetModelRefResolver(func(ctx context.Context, current, ref string) (string, string) {
		ctx, cancel := context.WithTimeout(ctx, resolveTimeout)
		defer cancel()
		return m.catalog.ResolveRef(ctx, current, ref)
	})
	s.RegisterConfigValidator(application.ConfigProvider, m.validateProvider)
	s.RegisterConfigValidator(application.ConfigModel, m.validateModel)
	s.AddHooks(&agent.Hooks{
		BeforeModelCall: []func(context.Context, *agent.CallState) error{m.beforeModelCall},
		AfterModelCall:  []func(context.Context, *agent.CallState, *agent.ModelResult){m.afterModelCall},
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
	info, _, _ := m.catalog.Resolve(rctx, prov, raw)
	out := dto.SessionModel{
		Provider: prov, Model: info.ID, Effort: cfg[application.ConfigEffort],
		EffortApplies: info.SupportsEffort, ContextWindow: info.ContextWindow,
		MaxOutput: info.MaxOutput, Priced: info.Priced(),
	}
	if raw != "" && raw != info.ID {
		out.Configured = raw
	}
	return out
}

// effortFor maps the wanted effort onto a model: cleared for models that
// take none, then rewritten by the provider's effort_map.
func (m *Module) effortFor(provider string, info providers.ModelInfo, want string) string {
	if want == "" || !info.SupportsEffort {
		return ""
	}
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
		st = &turnState{fb: &providers.FallbackState{}, lines: map[string]lineDelta{}}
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
	if tr, err := m.app.Repos().Turns.GetTx(ctx, m.app.DB().SQL(), turnID); err == nil {
		effort = tr.Metadata[TurnEffortKey]
	}
	m.mu.Lock()
	st.effortLoaded, st.effort = true, effort
	m.mu.Unlock()
	return effort
}

// beforeModelCall resolves aliases to canonical model ids, applies the
// per-turn effort override and the model's effort capability, selects
// the thinking mode, and installs the fallback model.
func (m *Module) beforeModelCall(ctx context.Context, cs *agent.CallState) error {
	st := m.turn(cs.TurnID)
	want := cs.Request.Effort
	if e := m.turnEffort(ctx, st, cs.TurnID); e != "" {
		want = e
	}
	rctx, cancel := context.WithTimeout(ctx, resolveTimeout)
	info, _, _ := m.catalog.Resolve(rctx, cs.ProviderName, cs.Request.Model)
	cancel()
	m.apply(cs, cs.ProviderName, info, want)

	fbProv, fbInfo, ok := m.catalog.Fallback(ctx, cs.ProviderName)
	if !ok || (fbProv == cs.ProviderName && fbInfo.ID == info.ID) {
		return nil
	}
	fb, err := m.app.Providers().Get(fbProv)
	if err != nil {
		return nil
	}
	m.mu.Lock()
	st.fbProvider, st.fbModel = fbProv, fbInfo.ID
	m.mu.Unlock()
	if st.fb.Active() {
		// The fallback took over earlier in this turn.
		cs.Provider = fb
		m.apply(cs, fbProv, fbInfo, want)
		return nil
	}
	from := dto.ModelRef{Provider: cs.ProviderName, Model: info.ID}
	to := dto.ModelRef{Provider: fbProv, Model: fbInfo.ID}
	sessionID, turnID, iteration := cs.SessionID, cs.TurnID, cs.Iteration
	evCtx := context.WithoutCancel(ctx)
	cs.Provider = &providers.WithFallback{
		Primary:  cs.Provider,
		Fallback: fb,
		State:    st.fb,
		Rewrite: func(req *providers.Request) {
			req.Model = fbInfo.ID
			req.Effort = m.effortFor(fbProv, fbInfo, want)
			req.Thinking = fbInfo.ThinkingMode
		},
		OnSwitch: func(cause error) {
			kind := ""
			if pe, ok := providers.AsError(cause); ok {
				kind = string(pe.Kind)
			}
			_ = m.app.Events().Durable(evCtx, sessionID, event.ModelFallback, map[string]any{
				"turn_id": turnID, "iteration": iteration, "from": from, "to": to,
				"reason": providers.Sanitize(cause.Error(), 512), "error_kind": kind,
			})
		},
	}
	return nil
}

// apply writes a resolved model selection into the call.
func (m *Module) apply(cs *agent.CallState, provider string, info providers.ModelInfo, want string) {
	cs.ProviderName = provider
	cs.Request.Model = info.ID
	cs.Model = info.ID
	cs.Request.Effort = m.effortFor(provider, info, want)
	cs.Request.Thinking = info.ThinkingMode
}

// afterModelCall attributes a response served by the fallback model to
// that model (usage.recorded reads the call's provider and model).
func (m *Module) afterModelCall(_ context.Context, cs *agent.CallState, _ *agent.ModelResult) {
	st := m.peekTurn(cs.TurnID)
	if st == nil || !st.fb.Active() {
		return
	}
	if _, wrapped := cs.Provider.(*providers.WithFallback); !wrapped {
		return // already selected the fallback directly
	}
	m.mu.Lock()
	prov, model := st.fbProvider, st.fbModel
	m.mu.Unlock()
	if prov != "" {
		cs.ProviderName, cs.Request.Model, cs.Model = prov, model, model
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
}

// deriveLines computes the line delta of a file-writing tool call when
// it is derivable from the call alone. ok=false: not a file-writing
// tool. known=false: a write whose delta is unknown (write_file
// overwrites content the call does not show; replace_all replaces an
// unknown number of occurrences).
func deriveLines(tool string, input json.RawMessage) (lineDelta, bool) {
	switch tool {
	case "edit_file":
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
	case "write_file":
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
