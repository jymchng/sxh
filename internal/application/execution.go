package application

import (
	"context"
	"time"

	"github.com/sxh-io/sxh/internal/actor/message"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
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
		model = s.providerModel(provName)
	}
	return agent.ModelSettings{
		Provider: prov, ProviderName: provName, Model: model,
		System: sess.Config[ConfigSystemPrompt], Effort: sess.Config[ConfigEffort],
	}, nil
}

// startExecution hands the agent loop to the worker layer. It returns as
// soon as the execution is registered (worker submission never blocks on
// capacity, B15).
func (s *Services) startExecution(ctx context.Context, sess *session.Session, tr *turn.Turn) error {
	initial, err := s.modelSettings(sess) // fail fast on a bad provider
	if err != nil {
		return err
	}
	ws, err := workspace.New(sess.WorkspacePath)
	if err != nil {
		return err
	}
	ws.SetExtraRoots(ExtraRoots(sess)) // session.add_dir (see workspace.go)
	reg, err := builtin.RegistryForSession(ws, builtin.ShellConfig{
		Timeout:        s.shellTimeout,
		MaxOutputBytes: int64(s.maxOutputBytes),
		Runner:         s.shellRunner(),
	}, builtin.SessionInfo{
		SessionID: sess.ID, TurnID: tr.ID, WorkspacePath: sess.WorkspacePath, Config: sess.Config,
	}, s.toolProviderList()...)
	if err != nil {
		return err
	}
	executor := tools.NewExecutor(reg, s.perms, s.toolTimeout, s.log, s.metrics)
	executor.Audit = s.events.Audit
	executor.Emit = func(sessionID, eventType string, payload map[string]any) {
		s.events.Ephemeral(context.Background(), sessionID, eventType, payload)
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
	loop := agent.New(initial.Provider, initial.ProviderName, reg, executor, s.events, artifactSink{svc: s}, agent.Config{
		MaxIterations: s.maxIterations,
		RetryAttempts: 2,
		RetryBackoff:  300 * time.Millisecond,
		MaxOutput:     s.maxOutputBytes,
		Hooks:         s.hooks(),
		Resolve:       resolve,
	}, s.log)

	job := func(jobCtx context.Context, _ workers.Lease) error {
		final, runErr := loop.Run(jobCtx, agent.TurnRequest{
			SessionID:     sessID,
			TurnID:        tr.ID,
			WorkspacePath: sess.WorkspacePath,
			Model:         initial.Model,
			SystemPrompt:  initial.System,
			Effort:        initial.Effort,
		})
		status := turn.Completed
		errMsg := ""
		result := final
		switch {
		case runErr == nil:
		case jobCtx.Err() != nil && s.shutdown.Load():
			status, errMsg = turn.Interrupted, "daemon shutdown"
		case jobCtx.Err() != nil:
			status, errMsg = turn.Cancelled, "cancelled"
		default:
			status, errMsg = turn.Failed, runErr.Error()
			result = ""
		}
		// Fire-and-forget back to the session actor; never block the worker.
		req := message.NewRequest(msgFinishTurn{TurnID: tr.ID, Status: status, Result: result, Err: errMsg})
		tctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.engine.Tell(tctx, sessionActorID(sessID), req)
		return nil
	}
	return s.workers.Submit(s.execCtx, tr.ID, job)
}
