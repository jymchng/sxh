package application

import (
	"cmp"
	"context"
	"fmt"
	"time"

	"github.com/sxh-io/sxh/internal/actor/message"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/netx"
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
	provName := sess.Config[ConfigProvider]
	if provName == "" {
		provName = s.provReg.DefaultName()
	}
	prov, err := s.provReg.Get(provName)
	if err != nil {
		return agent.ModelSettings{}, err
	}
	model := sess.Config[ConfigModel]
	if model == "" {
		model = s.settingsDefault(sess, ConfigModel) // settings files: "model"
	}
	if model == "" {
		model = s.providerModel(provName)
	}
	return agent.ModelSettings{
		Provider: prov, ProviderName: provName, Model: model,
		System: sess.Config[ConfigSystemPrompt], Effort: cmp.Or(sess.Config[ConfigEffort], s.settingsDefault(sess, ConfigEffort)), // settings files: "effortLevel"
	}, nil
}

// startExecution hands the turn to the worker layer: the agent loop for
// ordinary turns, the registered TurnRunner for other kinds (compaction,
// ...). It returns as soon as the execution is registered (worker
// submission never blocks on capacity, B15).
func (s *Services) startExecution(ctx context.Context, sess *session.Session, tr *turn.Turn) error {
	return s.startExecutionWith(ctx, sess, tr, false)
}

// startExecutionWith is startExecution; resume continues a turn whose
// execution was lost (resume.go, agent.TurnRequest.Resume).
func (s *Services) startExecutionWith(ctx context.Context, sess *session.Session, tr *turn.Turn, resume bool) error {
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
			jobCtx = netx.WithEnv(jobCtx, env)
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
		jobCtx = netx.WithEnv(jobCtx, env)
		final, runErr := loop.Run(jobCtx, agent.TurnRequest{
			SessionID:     sessID,
			TurnID:        tr.ID,
			WorkspacePath: sess.WorkspacePath,
			Model:         initial.Model,
			SystemPrompt:  initial.System,
			Effort:        initial.Effort,
			Resume:        resume,
		})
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
	return agent.New(initial.Provider, initial.ProviderName, reg, executor, s.events, artifactSink{svc: s}, agent.Config{
		MaxIterations: s.maxIterations,
		Retry:         s.retryPolicyFor(netx.WithEnv(context.Background(), env)),
		MaxOutput:     s.maxOutputBytes,
		Hooks:         s.loopHooks(),
		Resolve:       resolve,
	}, s.log), nil
}

// reportTurnEnd maps how an execution ended onto the turn's terminal
// status and tells the session actor (fire-and-forget: a worker never
// blocks on the actor).
func (s *Services) reportTurnEnd(jobCtx context.Context, sessID, turnID, final string, runErr error) {
	status := turn.Completed
	errMsg, code, retryable := "", "", false
	result := final
	switch {
	case runErr == nil:
	case jobCtx.Err() != nil && s.shutdown.Load():
		// A planned restart hands the turn to the next daemon, which
		// resumes it (resume.go); a stop interrupts it.
		if s.handover.Load() && s.suspendTurn(sessID, turnID) {
			return
		}
		status, errMsg = turn.Interrupted, "daemon shutdown"
	case jobCtx.Err() != nil:
		status, errMsg = turn.Cancelled, "cancelled"
	default:
		status, errMsg = turn.Failed, runErr.Error()
		code, retryable = ClassifyTurnError(runErr)
		result = ""
	}
	req := message.NewRequest(msgFinishTurn{TurnID: turnID, Status: status, Result: result, Err: errMsg, Code: code, Retryable: retryable})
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
	ws, err := workspace.New(sess.WorkspacePath)
	if err != nil {
		return nil, nil, err
	}
	ws.SetExtraRoots(ExtraRoots(sess)) // session.add_dir (see workspace.go)
	reg, err := builtin.RegistryForSession(ws, builtin.ShellConfig{
		Timeout:        s.shellTimeout,
		MaxOutputBytes: int64(s.maxOutputBytes),
		ExtraEnv:       s.settingsEnv(sess), // settings files: "env"
		Runner:         s.shellRunner(),
		// Glob and Grep only on opt-in, as Claude Code 2.1.337.
		HideSearchTools: !s.cfg.Tools.SearchToolsOn(),
	}, builtin.SessionInfo{
		SessionID: sess.ID, TurnID: turnID, WorkspacePath: sess.WorkspacePath, Config: sess.Config,
	}, s.toolProviderList()...)
	if err != nil {
		return nil, nil, err
	}
	builtin.ConfigureShell(reg, s.configureShell) // user shell, cwd, launch env and limits (shell.go)
	builtin.SetSessionFiles(reg, s.sessionFile)   // Read of background logs and saved output
	executor := tools.NewExecutor(reg, s.perms, s.toolTimeout, s.log, s.metrics)
	executor.Audit = s.events.Audit
	executor.Emit = func(sessionID, eventType string, payload map[string]any) {
		s.events.Ephemeral(context.Background(), sessionID, eventType, payload)
	}
	return reg, executor, nil
}
