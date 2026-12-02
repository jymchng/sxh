package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/sxh-io/sxh/internal/actor/lifecycle"
	"github.com/sxh-io/sxh/internal/actor/mailbox"
	actorruntime "github.com/sxh-io/sxh/internal/actor/runtime"
	"github.com/sxh-io/sxh/internal/artifacts"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/domain/permission"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/domain/worker"
	"github.com/sxh-io/sxh/internal/events/dispatcher"
	"github.com/sxh-io/sxh/internal/events/outbox"
	"github.com/sxh-io/sxh/internal/events/subscription"
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/anthropic"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/providers/openai"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workers"
)

// Concrete aliases keep the Services struct signatures readable.
type (
	Config       = *config.Config
	LoggerX      = *slog.Logger
	MetricsX     = *observability.Registry
	DBX          = *sqlite.DB
	ReposX       = *sqlite.Repos
	EngineX      = *actorruntime.Engine
	BusX         = *subscription.Bus
	DispatcherX  = *dispatcher.Dispatcher
	ProvRegX     = *providers.Registry
	PermsX       = *permissions.Service
	ArtsX        = *artifacts.Store
	eventStoreX  = *sqlite.EventStore
	outboxStatsX = outbox.Stats
)

// New assembles the full daemon: storage, event system, actor engine,
// providers, tools, permissions, workers and artifacts. Recovery runs as
// part of startup; no daemon component accepts work before it returns.
func New(ctx context.Context, cfg *config.Config, logger *slog.Logger) (*Services, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if err := ensureDirs(cfg); err != nil {
		return nil, err
	}
	db, err := sqlite.Open(ctx, cfg.Database.Path, cfg.Database.BusyTimeout.D(), cfg.Database.MaxConns)
	if err != nil {
		return nil, err
	}
	if _, err := sqlite.Migrate(ctx, db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	repos := sqlite.NewRepos(db)

	metrics := observability.NewRegistry()
	bus := subscription.NewBus()
	disp := dispatcher.New(repos.Outbox, bus, dispatcher.DefaultConfig(), logger, metrics)
	events := NewEventService(db, repos, bus, disp, logger)

	mailboxPolicy, err := actorPolicy(cfg)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	engine := actorruntime.NewEngine(
		actorruntime.WithLogger(logger),
		actorruntime.WithMetrics(metrics),
		actorruntime.WithCapacity(cfg.Actor.MailboxCapacity),
		actorruntime.WithPolicy(mailboxPolicy),
		actorruntime.WithSupervision(actorruntime.Supervision{
			MaxRestarts:    cfg.Actor.Supervision.MaxRestarts,
			Window:         cfg.Actor.Supervision.RestartWindow.D(),
			BackoffInitial: cfg.Actor.Supervision.BackoffInitial.D(),
			BackoffMax:     cfg.Actor.Supervision.BackoffMax.D(),
			Action:         actorruntime.FailureRestart,
		}),
	)

	provReg, err := buildProviders(cfg)
	if err != nil {
		_ = engine.Shutdown(context.Background())
		_ = db.Close()
		return nil, err
	}

	engineCfg := config.Permissions{
		DefaultEffect: cfg.Permissions.DefaultEffect,
		Rules:         cfg.Permissions.Rules,
	}
	permEngine, err := permissions.NewEngine(engineCfg)
	if err != nil {
		_ = engine.Shutdown(context.Background())
		_ = db.Close()
		return nil, err
	}
	permSvc := permissions.NewService(permEngine, db, repos, events.PermSink(), cfg.Workers.ApprovalWaitTimeout.D())
	// The turn-state hook is wired after Services exists (below).

	artStore, err := artifacts.New(cfg.Artifacts.Dir, repos, cfg.Artifacts.MaxBytes)
	if err != nil {
		_ = engine.Shutdown(context.Background())
		_ = db.Close()
		return nil, err
	}

	workerCfg := workers.Config{
		LeaseTTL:          cfg.Workers.LeaseTTL.D(),
		HeartbeatInterval: cfg.Workers.HeartbeatInterval.D(),
		MaxConcurrent:     cfg.Workers.Embedded,
	}
	workerMgr := workers.NewManager(db, repos, workerCfg, logger, metrics)

	execCtx, execCancel := context.WithCancel(ctx)
	s := &Services{
		cfg:            cfg,
		log:            logger,
		metrics:        metrics,
		db:             db,
		repos:          repos,
		engine:         engine,
		bus:            bus,
		dispatch:       disp,
		events:         events,
		provReg:        provReg,
		workers:        workerMgr,
		perms:          permSvc,
		arts:           artStore,
		toolTimeout:    cfg.Tools.ShellTimeout.D(),
		shellTimeout:   cfg.Tools.ShellTimeout.D(),
		maxOutputBytes: cfg.Tools.MaxOutputBytes,
		maxIterations:  cfg.Workers.MaxTurnIterations,
		start:          time.Now().UTC(),
		execCtx:        execCtx,
		execCancel:     execCancel,
	}

	permSvc.SetTurnHook(func(sessionID, turnID string, to turn.Status) error {
		return s.transitionTurnForApproval(sessionID, turnID, to)
	})

	// System actor: daemon-level lifecycle ownership.
	if _, err := engine.Spawn("system", "system", func() (actorruntime.Actor, error) {
		return &systemActor{svc: s}, nil
	}); err != nil {
		_ = s.Close(context.Background())
		return nil, err
	}

	// Outbox dispatcher: publishes committed events to live subscribers.
	go disp.Run(ctx)

	// Recovery: interrupted executions, stuck outbox rows, stale workers,
	// pending approvals.
	if err := s.Recover(ctx); err != nil {
		_ = s.Close(context.Background())
		return nil, err
	}

	// Session actors for active sessions are spawned lazily on first
	// command; nothing else to warm up here.
	return s, nil
}

func ensureDirs(cfg *config.Config) error {
	for _, dir := range []string{cfg.DataDir, cfg.Artifacts.Dir} {
		if dir == "" {
			continue
		}
		if err := mkdirAll(dir); err != nil {
			return err
		}
	}
	return nil
}

func actorPolicy(cfg *config.Config) (mailbox.Policy, error) {
	return mailbox.ParsePolicy(cfg.Actor.MailboxPolicy)
}

func buildProviders(cfg *config.Config) (*providers.Registry, error) {
	reg := providers.NewRegistry(cfg.Providers.Default)
	for name, pc := range cfg.Providers.Registry {
		switch pc.Type {
		case "fake":
			reg.Register(fake.New(pc.Model))
		case "openai":
			reg.Register(openai.New(openai.Options{
				Name: name, BaseURL: pc.BaseURL, APIKey: envOr(pc.APIKeyEnv), Model: pc.Model,
				Timeout: pc.Timeout.D(),
			}))
		case "anthropic":
			reg.Register(anthropic.New(anthropic.Options{
				Name: name, BaseURL: pc.BaseURL, APIKey: envOr(pc.APIKeyEnv), Model: pc.Model,
				Timeout: pc.Timeout.D(),
			}))
		default:
			return nil, fmt.Errorf("providers: unknown type %q for %s", pc.Type, name)
		}
	}
	return reg, nil
}

// Close performs the graceful-shutdown sequence: stop accepting new work,
// drain workers, stop actors, flush the dispatcher, close storage.
func (s *Services) Close(ctx context.Context) error {
	s.Shutdown()
	// Approvals survive restarts: waiting executions must not cancel
	// their durable approval records on the way out.
	s.perms.SetShutdown(true)
	// Stop accepting job work first: running executions observe the
	// cancellation and report INTERRUPTED through their actors.
	s.execCancel()
	var firstErr error
	record := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	// Stop workers first: they may still be writing through the actors.
	s.workers.Stop(ctx)
	// Stop the actor engine (session actors drain their mailboxes).
	record(s.engine.Shutdown(ctx))
	// Give the dispatcher a moment to flush pending outbox rows.
	if s.dispatch.Running() {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			st, err := s.repos.Outbox.Stats(ctx)
			if err == nil && st.Pending == 0 && st.Delivering == 0 {
				break
			}
			select {
			case <-ctx.Done():
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	s.bus.Close()
	record(s.db.Close())
	return firstErr
}

// Recover restores durable consistency after a restart:
//   - outbox rows stuck in delivering are re-queued;
//   - active turns (RUNNING/PENDING) are marked INTERRUPTED — external
//     operations are never blindly re-run (see docs/architecture.md);
//   - turns waiting for approval keep their approvals alive;
//   - workers left BUSY are marked FAILED (their executions interrupted);
//   - expired leases are dropped; pending approvals are republished.
func (s *Services) Recover(ctx context.Context) error {
	if n, err := s.repos.Outbox.ResetDelivering(ctx); err != nil {
		return fmt.Errorf("recovery: reset outbox: %w", err)
	} else if n > 0 {
		s.log.Info("recovery: requeued outbox rows", "count", n)
	}

	active, err := s.repos.Turns.ActiveTx(ctx, s.db.SQL())
	if err != nil {
		return fmt.Errorf("recovery: active turns: %w", err)
	}
	for _, tr := range active {
		if tr.Status == turn.WaitingForApproval {
			continue // approvals survive restarts (see perms.Recover)
		}
		if err := tr.Transition(turn.Interrupted); err != nil {
			continue
		}
		s.log.Warn("recovery: turn interrupted", "turn", tr.ID, "session", tr.SessionID)
		if _, err := s.events.Commit(ctx, tr.SessionID, func(tx *sqlTx) error {
			return s.repos.Turns.UpdateTx(ctx, tx, tr)
		}, turnFinishedEvent(tr)); err != nil {
			return err
		}
	}

	busyWorkers, err := s.repos.Workers.BusyTx(ctx, s.db.SQL())
	if err != nil {
		return fmt.Errorf("recovery: busy workers: %w", err)
	}
	for _, w := range busyWorkers {
		_ = w.Transition(worker.Failed)
		w.LastError = "daemon restart"
		if err := s.db.WithTx(ctx, func(tx *sqlTx) error {
			return s.repos.Workers.UpsertTx(ctx, tx, w)
		}); err != nil {
			return err
		}
	}

	if expired, err := s.repos.Leases.ExpiredTx(ctx, s.db.SQL()); err == nil {
		for _, exe := range expired {
			_, _ = s.repos.Leases.ReleaseTx(ctx, s.db.SQL(), exe, 0)
		}
	} else {
		return fmt.Errorf("recovery: expired leases: %w", err)
	}

	if err := s.perms.Recover(ctx); err != nil {
		return fmt.Errorf("recovery: approvals: %w", err)
	}

	if err := s.db.WithTx(ctx, func(tx *sqlTx) error {
		_, err := s.repos.Idempotency.DeleteExpiredTx(ctx, tx)
		return err
	}); err != nil {
		return fmt.Errorf("recovery: idempotency cleanup: %w", err)
	}

	s.log.Info("recovery complete")
	return nil
}

// ---- runtime surface (protocol: runtime.*) ----

// RuntimeHealth reports basic daemon health.
func (s *Services) RuntimeHealth(ctx context.Context) (map[string]any, error) {
	dbOK := s.db.Ping(ctx) == nil
	status := "ok"
	if !dbOK || s.ShuttingDown() {
		status = "degraded"
	}
	return map[string]any{
		"status":    status,
		"version":   versionString(),
		"uptime_ms": s.Uptime().Milliseconds(),
		"database":  dbOK,
	}, nil
}

// RuntimeStatus reports detailed operational state.
func (s *Services) RuntimeStatus(ctx context.Context) (map[string]any, error) {
	health, _ := s.RuntimeHealth(ctx)
	byStatus, _ := s.repos.Sessions.CountByStatusTx(ctx, s.db.SQL())
	activeTurns, _ := s.repos.Turns.ActiveTx(ctx, s.db.SQL())
	ws, _ := s.repos.Workers.ListTx(ctx, s.db.SQL())
	outbox, _ := s.repos.Outbox.Stats(ctx)
	activeWorkers := 0
	for _, w := range ws {
		if w.Status == worker.Busy || w.Status == worker.Idle {
			activeWorkers++
		}
	}
	policy := map[string]any{
		"default_effect": string(s.perms.Engine().DefaultEffect()),
		"rules":          len(s.perms.Engine().Rules()),
	}
	var actorCount int
	for _, rec := range s.engine.Registry().List() {
		if rec.State == lifecycle.Running || rec.State == lifecycle.Restarting {
			actorCount++
		}
	}
	return map[string]any{
		"health":             health,
		"sessions_by_status": byStatus,
		"active_turns":       len(activeTurns),
		"workers_total":      len(ws),
		"workers_active":     activeWorkers,
		"outbox":             outbox,
		"bus_subscribers":    s.bus.TotalSubscribers(),
		"ephemeral_dropped":  s.bus.Dropped(),
		"providers":          s.provReg.Names(),
		"tools":              builtin.DefinitionNames(),
		"actors_running":     actorCount,
		"permission_policy":  policy,
	}, nil
}

// ApprovalsList lists approvals (optionally filtered).
func (s *Services) ApprovalsList(ctx context.Context, sessionID, state string) ([]*permission.Request, error) {
	return s.perms.List(ctx, sessionID, state)
}

// ApprovalGet loads one approval.
func (s *Services) ApprovalGet(ctx context.Context, id string) (*permission.Request, error) {
	p, err := s.perms.Get(ctx, id)
	if err != nil {
		return nil, ErrNotFound
	}
	return p, nil
}

// ApprovalDecide applies an authorised decision.
func (s *Services) ApprovalDecide(ctx context.Context, id, approver string, approved bool, note string) (*permission.Request, error) {
	p, err := s.perms.Decide(ctx, id, approver, approved, note)
	if err != nil {
		if errors.Is(err, permissions.ErrUnknownApproval) {
			return nil, ErrNotFound
		}
		if errors.Is(err, permissions.ErrAlreadyResolved) {
			return nil, fmt.Errorf("%w: %v", ErrConflict, err)
		}
		return nil, err
	}
	return p, nil
}

// WorkersList lists worker records.
func (s *Services) WorkersList(ctx context.Context) ([]*worker.Worker, error) {
	return s.repos.Workers.ListTx(ctx, s.db.SQL())
}

// WorkerGet loads one worker.
func (s *Services) WorkerGet(ctx context.Context, id string) (*worker.Worker, error) {
	w, err := s.repos.Workers.GetTx(ctx, s.db.SQL(), id)
	if err != nil {
		return nil, ErrNotFound
	}
	return w, nil
}

// ExecutionCancel cancels a running execution by ID.
func (s *Services) ExecutionCancel(_ context.Context, executionID string) (bool, error) {
	return s.workers.Cancel(executionID), nil
}

// ToolsDefinitions lists tool descriptors.
func (s *Services) ToolsDefinitions() []tools.Definition { return builtin.Definitions() }

// ToolDefinition returns one tool descriptor.
func (s *Services) ToolDefinition(name string) (tools.Definition, bool) {
	for _, d := range s.ToolsDefinitions() {
		if d.Name == name {
			return d, true
		}
	}
	return tools.Definition{}, false
}

// AttachmentFor resolves a client's active role on a session.
func (s *Services) AttachmentFor(ctx context.Context, sessionID, clientID string) (*attachment.Attachment, error) {
	atts, err := s.repos.Attachments.ActiveBySessionTx(ctx, s.db.SQL(), sessionID)
	if err != nil {
		return nil, err
	}
	for _, a := range atts {
		if a.ClientID == clientID {
			return a, nil
		}
	}
	return nil, ErrNotFound
}

var _ = attachment.Observer
