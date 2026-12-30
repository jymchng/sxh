package application

import (
	"context"
	"errors"
	"fmt"
	"github.com/sxh-io/sxh/internal/agents"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/actor/message"
	"github.com/sxh-io/sxh/internal/claudemodel"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workers"
	"github.com/sxh-io/sxh/internal/workspace"
)

// AddHooks merges loop hooks into the daemon's hook set; they apply to
// every turn started afterwards. Modules call it from Init. Hooks added
// later run after hooks added earlier.
func (s *Services) AddHooks(h *agent.Hooks) {
	if h == nil {
		return
	}
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.hooks = s.ext.hooks.Merge(h)
}

func (s *Services) hooks() *agent.Hooks {
	s.ext.mu.RLock()
	defer s.ext.mu.RUnlock()
	return s.ext.hooks
}

// ModelSelection is the provider and model a session's next model call
// uses: the session's own configuration, then the "model" of its
// settings files, then the provider's default model. The settings'
// "model" may name a provider ("provider/model", or a model only one
// provider lists): it selects that provider for a session that
// configured none.
func (s *Services) ModelSelection(sess *session.Session) (provider, model string) {
	provider, model, _ = s.modelSelection(sess)
	return provider, model
}

// ConfigModelAlias is the session config key naming the Claude Code
// family alias (sonnet, opus, …) a subagent's model id was chosen by
// (the Agent tool's model, the definition's `model: opus`), so that the
// alias's step down to the family's previous model applies to it too.
const ConfigModelAlias = "model_alias"

// ModelAlias is the Claude Code alias (lower case: "opus", "default",
// "opusplan", …) that chooses the session's model, "" when the model
// is named by an id or is a provider's own default: "default" for the
// anthropic provider set up from the environment when nothing names a
// model, the alias of --model, /model, ANTHROPIC_MODEL or the `model`
// setting, or the alias a subagent was started with
// (ConfigModelAlias).
func (s *Services) ModelAlias(sess *session.Session) string {
	c := s.chooseModel(sess)
	model, byDefault := c.model, c.byDefault
	switch {
	case c.fast != "":
		return c.fast
	case byDefault:
		return "default"
	case claudemodel.IsAlias(model):
		return strings.ToLower(strings.TrimSpace(model))
	}
	if a := strings.ToLower(strings.TrimSpace(sess.Config[ConfigModelAlias])); a != "" && claudemodel.IsAlias(a) {
		return a
	}
	return ""
}

// modelSelection is ModelSelection; byDefault reports the model of
// Claude Code's "default" alias, taken because nothing names a model.
func (s *Services) modelSelection(sess *session.Session) (provider, model string, byDefault bool) {
	c := s.chooseModel(sess)
	return c.provider, c.model, c.byDefault
}

// modelChoice is the model chosen for a session.
type modelChoice struct {
	provider, model string
	// byDefault: Claude Code's "default" alias chose the model.
	byDefault bool
	// refused is the name the settings did not allow (model is what runs
	// instead).
	refused string
	// fast is the alias whose model gave way to fast mode's (fastDefault;
	// "" = none).
	fast string
	// blocked is why no model may run: the settings block the default
	// model and everything it could give way to.
	blocked string
}

// chooseModel resolves a session's model under the settings that
// restrict the models (modelRule).
func (s *Services) chooseModel(sess *session.Session) modelChoice {
	provider, model := sess.Config[ConfigProvider], sess.Config[ConfigModel]
	c := modelChoice{}
	rule := s.modelRule(sess)
	useDefault := false // the settings refused the session's own model
	saved := false      // the user settings' alias opus names the model
	if rule != nil && model != "" {
		prov := provider
		if prov == "" {
			prov = s.provReg.DefaultName()
		}
		if strings.EqualFold(strings.TrimSpace(model), "default") {
			model, useDefault = "", true
		} else if m, ok := rule.named(prov, model); !ok || m != model {
			c.refused, model, useDefault = model, m, !ok
		}
	}
	if model == "" && !useDefault {
		// Claude Code's order below /model and --model (the session's
		// own model): ANTHROPIC_MODEL, the model setting, then
		// ANTHROPIC_DEFAULT_MODEL; each from the session's environment
		// (the settings' env over the daemon's own), SXH_ names first.
		lookup := s.sessionLookup(context.Background(), sess)
		env := func(name string) string {
			v, _ := lookup(name)
			if v = strings.TrimSpace(v); v == "default" || v == "inherit" {
				return ""
			}
			return v
		}
		// ANTHROPIC_DEFAULT_MODEL moves the default model; it does not
		// apply when the settings choose the default from their list,
		// and one they refuse is left out without a notice.
		for i, ref := range []string{env("ANTHROPIC_MODEL"), s.settingsDefault(sess, ConfigModel), env("ANTHROPIC_DEFAULT_MODEL")} {
			if ref == "" || i == 2 && rule != nil && rule.snap.DefaultModelEnforced() {
				continue
			}
			p, m := s.resolveModelRef(context.Background(), provider, ref)
			if rule != nil {
				prov := p
				if prov == "" {
					prov = s.provReg.DefaultName()
				}
				if use, ok := rule.named(prov, m); !ok || use != m {
					if i < 2 {
						c.refused = ref
					}
					if m = use; !ok {
						// availableModels or deniedModels refuse it: the
						// provider's default model applies.
						p = ""
					}
				}
			}
			saved = i == 1 && s.savedOpus(sess, ref)
			switch {
			case p == "" && m == "":
			case provider == "":
				provider, model = p, m
			case p == provider:
				model = m
			}
			// A model of another provider than the one the session
			// chose does not apply: that provider's default does.
			break
		}
	}
	pinned := provider != ""
	if !pinned {
		provider = s.provReg.DefaultName()
	}
	if model == "" {
		model, c.byDefault = s.unrestrictedDefault(sess, provider)
		if rule != nil {
			p, m, blocked := rule.defaultModel(provider, pinned)
			c.byDefault = c.byDefault && p == provider && m == model
			provider, model, c.blocked = p, m, blocked
		}
	}
	if c.blocked == "" && (c.byDefault || saved) {
		if id, ok := s.fastDefault(sess, rule, provider, model); ok {
			c.fast, model = "opus", id
			if c.byDefault {
				c.fast = "default"
			}
		}
	}
	c.provider, c.model = provider, model
	return c
}

// unrestrictedDefault is a provider's default model before the settings
// that restrict the models; byDefault: Claude Code's "default" alias.
func (s *Services) unrestrictedDefault(sess *session.Session, provider string) (model string, byDefault bool) {
	if s.claudeDefault(provider) {
		// The provider set up from the environment: Claude Code's
		// "default" (opus[1m], ANTHROPIC_DEFAULT_OPUS_MODEL from the
		// session's environment).
		if id, ok := claudemodel.ResolveAlias("default", false, s.sessionLookup(context.Background(), sess)); ok {
			return id, true
		}
	}
	return s.providerModel(provider), false
}

// claudeDefault reports the anthropic provider sxh set up from the
// environment, whose default model is Claude Code's "default" alias
// (usage.BuildCatalog's ClaudeDefault).
func (s *Services) claudeDefault(provider string) bool {
	if s.cfg == nil || !s.cfg.Providers.Detected {
		return false
	}
	pc, ok := s.cfg.Providers.Registry[provider]
	return ok && pc.Type == "anthropic" && pc.Model == config.DefaultAnthropicModel && len(pc.Models) == 0
}

// ModelRefResolver finds the provider and model a reference names
// ("provider/model", an alias, a model id), trying current first (""
// = the default provider).
type ModelRefResolver func(ctx context.Context, current, ref string) (provider, model string)

// SetModelRefResolver installs the resolver (the models area's
// catalog). Without one a reference is a model name of the current
// provider.
func (s *Services) SetModelRefResolver(r ModelRefResolver) {
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.modelRef = r
}

// ModelCanonicalizer maps a model name of a provider (an alias such as
// "sonnet", or an id) to the id the provider is called with; a name it
// does not know is returned as it is.
type ModelCanonicalizer func(ctx context.Context, provider, model string) string

// SetModelCanonicalizer installs the canonicalizer (the models area's
// catalog). Claude Code keeps an alias in the settings (so "sonnet"
// follows the newest Sonnet) and sends the model id on every request;
// sxh keeps the alias in the session's configuration and resolves it in
// modelSettings, so every request the daemon builds (turns, compaction,
// /btw, summaries) names the id.
func (s *Services) SetModelCanonicalizer(c ModelCanonicalizer) {
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.modelCanon = c
}

// CanonicalModel is the model id a session's model setting names on
// provider: an alias (sonnet, opus, haiku, fable) resolved as for the
// session's own model, else the catalog's canonical id.
func (s *Services) CanonicalModel(ctx context.Context, provider, model string) string {
	return s.canonicalModel(ctx, provider, model)
}

func (s *Services) canonicalModel(ctx context.Context, provider, model string) string {
	s.ext.mu.RLock()
	c := s.ext.modelCanon
	s.ext.mu.RUnlock()
	if model == "" {
		return model
	}
	// Claude Code's aliases (sonnet, best, opusplan, sonnet[1m]…): the
	// provider's own alias, else on an anthropic provider
	// ANTHROPIC_DEFAULT_<FAMILY>_MODEL or Claude Code's table, as for a
	// subagent's model (aliasModel). "default" is the provider's default.
	if claudemodel.IsAlias(model) && !strings.EqualFold(strings.TrimSpace(model), "default") {
		if id := s.aliasModel(ctx, provider, strings.ToLower(strings.TrimSpace(model))); id != "" {
			return id
		}
	}
	if c == nil {
		return model
	}
	if id := c(ctx, provider, model); id != "" {
		return id
	}
	return model
}

func (s *Services) resolveModelRef(ctx context.Context, current, ref string) (provider, model string) {
	s.ext.mu.RLock()
	r := s.ext.modelRef
	s.ext.mu.RUnlock()
	if r == nil {
		if current == "" {
			current = s.provReg.DefaultName()
		}
		return current, ref
	}
	return r(ctx, current, ref)
}

// modelSettings resolves the provider, model, system prompt and effort a
// session's next model call uses.
func (s *Services) modelSettings(sess *session.Session) (agent.ModelSettings, error) {
	ms, err := s.modelSettingsNoCache(sess)
	if err != nil {
		return ms, err
	}
	ms.Cache = s.PromptCache(context.Background(), sess, ms.Model)
	return ms, nil
}

// modelSettingsNoCache is modelSettings without the prompt cache use.
func (s *Services) modelSettingsNoCache(sess *session.Session) (agent.ModelSettings, error) {
	// The main-thread agent (setting "agent", agents_main.go) brings its
	// model, effort and a system prompt that replaces the base one.
	sess, agentPrompt := s.withMainAgent(sess)
	choice := s.chooseModel(sess)
	if choice.blocked != "" {
		return agent.ModelSettings{}, NewCodedError(codeInvalidParams, choice.blocked, nil)
	}
	provName, model := choice.provider, choice.model
	raw := model
	model = s.canonicalModel(context.Background(), provName, model)
	if claudemodel.ModeDependent(raw) && s.inPlanMode(sess) {
		// Claude Code 2.1.351 builds the turn's prompt for the model plan
		// mode calls (opusplan: opus; haiku: sonnet): the environment's
		// model line, the model's sections and reminders (parity
		// model/opusplan-plan, model/haiku-plan). usage moves each call
		// with the mode (planModel).
		if id := s.aliasModelFor(context.Background(), provName, strings.ToLower(strings.TrimSpace(raw)), true); id != "" {
			if id = s.AllowedPlanModel(sess, provName, raw, id); id != "" {
				model = id
			}
		}
	}
	prov, err := s.provReg.Get(provName)
	if err != nil {
		return agent.ModelSettings{}, err
	}
	system, replace := sess.Config[ConfigSystemPrompt], sess.Config[ConfigSystemPromptReplace] == "true"
	if agentPrompt != "" {
		system, replace = agentPrompt, true
	}
	style, styled := s.activeOutputStyle(context.Background(), sess.ID)
	styled = styled && strings.TrimSpace(style.Prompt) != "" // not the default
	maxTokens, assumed := s.outputLimit(sess, provName, model)
	// Simple mode (CLAUDE_CODE_SIMPLE, --bare): Claude Code's bare prompt.
	bare, place := s.simpleMode(context.Background(), sess.ID), ""
	if bare {
		place = barePlace(sess)
	}
	return agent.ModelSettings{
		Bare: bare, BarePlace: place,
		MaxTokens: maxTokens, OutputLimitAssumed: assumed, ChildAgent: sess.Kind == session.KindSubagent,
		Provider: prov, ProviderName: provName, Model: model,
		System: system, SystemReplace: replace,
		Subagent:     sess.Config[ConfigAgentPrompt] == AgentPromptSubagent && !replace,
		Headless:     sess.Config[ConfigEntrypoint] == EntrypointHeadless,
		Workflow:     sess.Metadata[MetaWorkflowRunID] != "" && !s.headlessTree(sess),
		AutoMode:     s.classifierMode(context.Background(), sess) != "",
		Teammate:     sess.Config[ConfigTeammate] != "",
		OutputStyle:  styled,
		SystemAppend: joinAppend(sess.Config[ConfigAppendSystemPrompt], s.subagentAppend(sess)), Effort: s.settingsEffort(sess, model), // settings files: effortLevel, modelSettings, maxEffortLevel, language
		Betas: splitList(sess.Config[ConfigBetas]), ThinkingDisplay: sess.Config[ConfigThinkingDisplay],
		ExcludeDynamic: sess.Config[ConfigExcludeDynamic] == "true",
		Speed:          s.fastSpeed(sess, prov, model),
	}, nil
}

// startExecution hands the turn to the worker layer: the agent loop for
// ordinary turns, the registered TurnRunner for other kinds (compaction,
// ...). It returns as soon as the execution is registered (worker
// submission never blocks on capacity, B15).
func (s *Services) startExecution(ctx context.Context, sess *session.Session, tr *turn.Turn) error {
	return s.startExecutionWith(ctx, sess, tr, false, "")
}

// startExecutionWith is startExecution; resume continues a turn whose
// execution was lost (resume.go, agent.TurnRequest.Resume), with
// resumePrompt after its progress (agent.TurnRequest.ResumePrompt).
func (s *Services) startExecutionWith(ctx context.Context, sess *session.Session, tr *turn.Turn, resume bool, resumePrompt string) error {
	initial, err := s.modelSettings(sess) // fail fast on a bad provider
	if err != nil {
		return err
	}
	sessID := sess.ID
	// The session's environment: its project's settings "env" applies to
	// the model and discovery requests of the execution (netenv.go).
	env := s.SessionNetEnv(ctx, sess)
	if kind := tr.Kind(); kind != turn.KindAgent {
		runner := s.turnRunner(kind)
		if runner == nil {
			return fmt.Errorf("turn: no runner for turn kind %q", kind)
		}
		run := TurnRun{
			SessionID: sessID, TurnID: tr.ID, WorkspacePath: sess.WorkspacePath, Input: tr.Input,
			Meta: copyMeta(tr.Metadata), Settings: initial,
		}
		return s.workers.Submit(s.execCtx, tr.ID, func(jobCtx context.Context, _ workers.Lease) error {
			jobCtx = s.withConversationID(netx.WithEnv(jobCtx, env), sess)
			result, runErr := runner(jobCtx, run)
			s.reportTurnEnd(jobCtx, sessID, tr.ID, result, runErr)
			return nil
		})
	}

	loop, err := s.newLoop(sess, tr.ID, initial, env)
	if err != nil {
		return err
	}
	job := func(jobCtx context.Context, _ workers.Lease) error {
		jobCtx = s.withConversationID(netx.WithEnv(jobCtx, env), sess)
		if !resume {
			s.withdrawRefused(jobCtx, sess, tr, initial.Model)
		}
		if s.conversationEnded(jobCtx, sessID) {
			// The model ended this conversation: no request is sent.
			s.reportTurnEnd(jobCtx, sessID, tr.ID, "", errConversationEnded)
			return nil
		}
		final, runErr := loop.Run(jobCtx, agent.TurnRequest{
			SessionID:     sessID,
			TurnID:        tr.ID,
			WorkspacePath: sess.WorkspacePath,
			Model:         initial.Model,
			SystemPrompt:  initial.System,
			Effort:        initial.Effort,
			Resume:        resume,
			ResumePrompt:  resumePrompt,
			RunLimit:      runLimitOf(tr.Metadata),
		})
		if runErr == nil && s.conversationEnded(jobCtx, sessID) {
			runErr = errConversationEnded // EndConversation's second call
		}
		s.reportTurnEnd(jobCtx, sessID, tr.ID, final, runErr)
		return nil
	}
	return s.workers.Submit(s.execCtx, tr.ID, job)
}

// newLoop builds the agent loop of one session execution: the session's
// tool registry, an executor publishing live tool events, and the loop
// hooks (core steering first, then the modules' hooks).
// env is the session's environment (nil = the daemon's), whose
// variables set the retry schedule.
func (s *Services) newLoop(sess *session.Session, turnID string, initial agent.ModelSettings, env *netx.Env) (*agent.Loop, error) {
	reg, executor, err := s.sessionExecutor(sess, turnID)
	if err != nil {
		return nil, err
	}

	sessID := sess.ID
	// The resolver re-reads the session before every model call, so
	// session.configure applies from the next model call of a running
	// turn.
	resolve := func(rctx context.Context) (agent.ModelSettings, error) {
		cur, err := s.repos.Sessions.GetTx(rctx, s.db.SQL(), sessID)
		if err != nil {
			return agent.ModelSettings{}, err
		}
		return s.modelSettings(cur)
	}
	var maxTurns uint64
	if n, err := strconv.ParseUint(sess.Config[ConfigAgentMaxTurns], 10, 64); err == nil {
		maxTurns = n // the agent definition's maxTurns
	}
	return agent.New(initial.Provider, initial.ProviderName, reg, executor, s.events, artifactSink{svc: s}, agent.Config{
		MaxIterations:  s.maxIterations,
		MaxTurns:       maxTurns,
		Retry:          s.retryPolicyFor(netx.WithEnv(context.Background(), env)),
		MaxOutput:      s.maxOutputBytes,
		Hooks:          s.loopHooks(),
		Resolve:        resolve,
		Messages:       &s.sessionState(sessID).Messages,
		ModelName:      s.shortModelName,
		NoRefusalRetry: env != nil && env.Lookup() != nil && providers.EnvTruthy(env.Lookup(), agent.EnvDisableRefusalRetry),
		CallScope: func(ctx context.Context, info agent.TurnInfo) context.Context {
			return s.withCallScope(ctx, info.SessionID)
		},
	}, s.log), nil
}

// reportTurnEnd maps how an execution ended onto the turn's terminal
// status and tells the session actor (fire-and-forget: a worker never
// blocks on the actor).
func (s *Services) reportTurnEnd(jobCtx context.Context, sessID, turnID, final string, runErr error) {
	s.endCallScope(sessID) // between turns, reads work everything out again
	status := turn.Completed
	errMsg, code, retryable := "", "", false
	var apiErr *providers.APIErrorMessage
	result := final
	switch {
	case runErr == nil:
	case jobCtx.Err() != nil && s.shutdown.Load():
		// A planned restart hands the turn to the next daemon, which
		// resumes it (resume.go); a stop interrupts it.
		if s.handover.Load() && s.suspendTurn(sessID, turnID) {
			return
		}
		status, errMsg = turn.Interrupted, agents.InterruptedByShutdown
	case jobCtx.Err() != nil || errors.Is(runErr, agent.ErrInterrupted):
		status, errMsg = turn.Cancelled, "cancelled"
	case errors.Is(runErr, agent.ErrRunLimit):
		// The run's turn limit (runlimit.go): ended, nothing interrupted.
		status, errMsg, result = turn.Cancelled, ReasonMaxTurns, ""
	default:
		status, errMsg = turn.Failed, runErr.Error()
		code, retryable = ClassifyTurnError(runErr)
		if pe, ok := providers.AsError(runErr); ok && pe.Refusal != nil {
			pe.Refusal.ModelName = s.shortModelName(pe.Provider, pe.Model)
			s.addressRefusal(jobCtx, sessID, pe.Refusal)
		}
		if m, ok := providers.DescribeAPIErrorFor(runErr, s.modelDisplay); ok {
			apiErr = &m
		}
		if errors.Is(runErr, errConversationEnded) {
			apiErr, errMsg, code, retryable = conversationEndedMessage(), TextConversationEnded, APIErrorConversationEnded, false
		}
		result = ""
	}
	req := message.NewRequest(msgFinishTurn{TurnID: turnID, Status: status, Result: result, Err: errMsg, Code: code, Retryable: retryable, APIError: apiErr})
	tctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = s.engine.Tell(tctx, sessionActorID(sessID), req)
}

func copyMeta(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// sessionExecutor builds the tool registry of a session and the
// executor that runs its tools behind the permission gate, with audit
// events and live output.
func (s *Services) sessionExecutor(sess *session.Session, turnID string) (*tools.Registry, *tools.Executor, error) {
	ws, err := workspace.Wrap(sess.WorkspacePath)
	if err != nil {
		return nil, nil, err
	}
	ws.SetExtraRoots(ExtraRoots(sess)) // session.add_dir (see workspace.go)
	ws.SetShared(s.sharedFolder(context.Background(), sess))
	reg, err := builtin.RegistryForSession(ws, builtin.ShellConfig{
		Timeout:        s.shellTimeout,
		MaxOutputBytes: int64(s.maxOutputBytes),
		ExtraEnv:       s.settingsEnv(sess), // settings files: "env"
		Runner:         s.shellRunner(),
		// Glob and Grep only on opt-in, as Claude Code 2.1.337.
		HideSearchTools: !s.searchToolsOffered(context.Background(), sess),
	}, builtin.SessionInfo{
		SessionID: sess.ID, TurnID: turnID, WorkspacePath: sess.WorkspacePath, Config: sess.Config,
	}, s.toolProviderList()...)
	if err != nil {
		return nil, nil, err
	}
	builtin.ConfigureShell(reg, func(c *builtin.ShellConfig) { s.configureShell(c, sess.ID) }) // user shell, cwd, launch env, limits and sandbox (shell.go)
	if n := s.bashOutputLimit(sess.ID); n > 0 {
		// bashOutputMaxChars of the session's settings wins over the
		// daemon's tools.shell_output_limit.
		builtin.ConfigureShell(reg, func(c *builtin.ShellConfig) { c.OutputLimit = n })
	}
	builtin.SetSessionFiles(reg, s.sessionFile) // Read of background logs and saved output
	builtin.SetMemoryFiles(reg, s.memoryFile)   // Write does not overwrite an unread memory (D347-20)
	builtin.SetWriteLimit(reg, s.refuseWrite)   // a worktree's session writes there (write_limit.go)
	executor := tools.NewExecutor(reg, s.perms, s.toolTimeout, s.log, s.metrics)
	executor.Audit = s.events.Audit
	executor.Emit = func(sessionID, eventType string, payload map[string]any) {
		s.events.Ephemeral(context.Background(), sessionID, eventType, payload)
	}
	return reg, executor, nil
}

// subagentAppend is the text Claude Code's --append-subagent-system-prompt
// adds to a subagent's system prompt: the nearest ancestor's
// subagent_append_system_prompt, for subagents at any depth.
func (s *Services) subagentAppend(sess *session.Session) string {
	if sess == nil || sess.Kind != session.KindSubagent {
		return ""
	}
	id := sess.ParentSessionID
	for depth := 0; id != "" && depth < 16; depth++ {
		parent, err := s.repos.Sessions.GetTx(context.Background(), s.db.SQL(), id)
		if err != nil {
			return ""
		}
		if v := parent.Config[ConfigSubagentAppendSystemPrompt]; v != "" {
			return v
		}
		id = parent.ParentSessionID
	}
	return ""
}

// joinAppend joins the texts appended to a system prompt.
func joinAppend(parts ...string) string {
	var out []string
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "\n\n")
}

// autoModeOn reports whether a session is in auto permission mode.
func (s *Services) autoModeOn(sess *session.Session) bool {
	if s.perms == nil {
		return false
	}
	m, _ := s.perms.ModeOf(context.Background(), s.db.SQL(), sess)
	return m == permissions.ModeAuto
}

// classifierMode is the permission mode of a session whose requests
// carry the auto mode classifier's context, "" of any other: auto, and
// plan while useAutoModeDuringPlan is on (Claude Code 2.1.354 under
// --permission-mode plan, -p and terminal, every model; live, zsys).
func (s *Services) classifierMode(ctx context.Context, sess *session.Session) permissions.Mode {
	switch {
	case s.autoModeOn(sess):
		return permissions.ModeAuto
	case s.inPlanMode(sess) && s.autoDuringPlan(ctx, sess):
		return permissions.ModePlan
	}
	return ""
}

// inPlanMode reports a session whose permission mode is plan.
func (s *Services) inPlanMode(sess *session.Session) bool {
	if s.perms == nil || s.db == nil {
		return false
	}
	m, _ := s.perms.ModeOf(context.Background(), s.db.SQL(), sess)
	return m == permissions.ModePlan
}
