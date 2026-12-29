package application

import (
	"context"
	"errors"
	"fmt"
	"github.com/sxh-io/sxh/internal/envx"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/internal/actor/lifecycle"
	"github.com/sxh-io/sxh/internal/actor/mailbox"
	actorruntime "github.com/sxh-io/sxh/internal/actor/runtime"
	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/artifacts"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/permission"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/domain/worker"
	"github.com/sxh-io/sxh/internal/events/dispatcher"
	"github.com/sxh-io/sxh/internal/events/outbox"
	"github.com/sxh-io/sxh/internal/events/subscription"
	"github.com/sxh-io/sxh/internal/fsperm"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/anthropic"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/providers/openai"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workers"
	"github.com/sxh-io/sxh/internal/workspace"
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
	return NewWithOptions(ctx, cfg, logger, Options{})
}

// NewWithOptions is New with extra modules (tests, embedders): Open and
// Start in one call.
func NewWithOptions(ctx context.Context, cfg *config.Config, logger *slog.Logger, opts Options) (*Services, error) {
	s, err := Open(ctx, cfg, logger, opts)
	if err != nil {
		return nil, err
	}
	if err := s.Start(ctx); err != nil {
		_ = s.Close(context.Background())
		return nil, err
	}
	return s, nil
}

// bootPhase is the daemon's two-phase start (PERF-BOOT-11,
// docs/perf/prd-04-startup.md). Open is the Bind phase: storage,
// migrations, the core services and the modules' Init (their seams:
// permission modes, effort levels, the sandbox entry and every other
// value runtime.capabilities reports). Start is the Ready phase:
// recovery, the modules' Recover, resumed turns and the queue drain.
// The daemon binds its sockets between the two; the protocol server
// holds every request that needs Ready until Start has returned
// (internal/server/readygate.go).
type bootPhase struct {
	// opts are Open's options, for Start.
	opts Options
	// started is set when Start begins; done is closed when it returns.
	started atomic.Bool
	done    chan struct{}
	// failed is set when Start returned an error (Close has nothing
	// left to wait for).
	failed atomic.Bool
}

// Open is the Bind phase of the daemon's start (bootPhase): everything
// up to the modules' Init. Nothing is recovered yet: the caller binds
// its sockets, then calls Start, and serves only start-up requests
// (runtime.health answers "starting") until Start returns.
func Open(ctx context.Context, cfg *config.Config, logger *slog.Logger, opts Options) (*Services, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	// A config.json of sxh up to 0.1.27 that is still in place is not
	// read: say so once, with the place its settings have now.
	if note := config.FormerConfigNote(); note != "" {
		logger.Warn(note)
	}
	// Outbound network (proxy, TLS, mTLS) for every request the daemon
	// sends: providers, discovery, MCP, the sandbox proxy's upstream.
	netSettings, err := netx.FromEnv(os.LookupEnv, cfg.Network.NetxConfig())
	if err != nil {
		return nil, fmt.Errorf("network: %w", err)
	}
	network := netx.New(netSettings)
	network.LogWarnings(logger)
	netx.Configure(network)
	if err := ensureDirs(cfg, logger); err != nil {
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

	keys := newKeyStore(opts.KeyStore)
	provReg, err := buildProviders(cfg, keys)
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
	// Tools never write the daemon's own state (PERM-20).
	stateDirs, stateFiles, stateOpen := runtimedir.ProtectedPaths(cfg)
	permSvc.SetDaemonState(permissions.NewDaemonState(stateDirs, stateFiles, stateOpen...))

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

	// Executions end when Close cancels them, after Shutdown, with the
	// cause it chooses (a stop interrupts, a planned restart hands the
	// turn over): not when the caller's context ends. The daemon's
	// context is its signal context, and SIGTERM ended the running turns
	// before Close marked the shutdown, so they read CANCELLED instead
	// of `daemon shutdown` (HUB-03; TestHubDaemonStopReadsStoppedLikeClaudeCode,
	// ci 50459026221).
	execCtx, execCancel := context.WithCancelCause(context.WithoutCancel(ctx))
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
		respawnDelay:   cfg.Workers.RespawnDelay.D(),
		retryPolicy:    retryPolicy(cfg),
		netEnvs:        newNetEnvs(cfg, logger),
		keys:           keys,
		start:          time.Now().UTC(),
		execCtx:        execCtx,
		execCancel:     execCancel,
		shutdownCh:     make(chan struct{}),
		boot:           bootPhase{opts: opts, done: make(chan struct{})},
	}
	s.registerCoreValidators()
	s.RegisterShellEnvProvider(s.childShellEnv)
	// Every settings change clears the credential caches (OWN-101 row 5).
	s.RegisterConfigChangeObserver(s.clearCredentialCaches)
	// Sessions that held keys from their shells before a restart wait
	// briefly for them (sessionkeys.go, OWN-100).
	s.loadSessionKeysMarker()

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
	// Close stops it before closing the database.
	dispCtx, dispCancel := context.WithCancel(ctx)
	s.dispCancel = dispCancel
	go disp.Run(dispCtx)

	// Modules register their seams before recovery. They stay in the
	// Bind phase: runtime.capabilities, answered before Ready, reports
	// what they register (permission modes, effort levels, sandbox).
	if err := s.initModules(opts); err != nil {
		_ = s.Close(context.Background())
		return nil, err
	}
	return s, nil
}

// ErrStartStopped is Start's error when the daemon was told to stop
// while its Ready phase ran (ctx cancelled: SIGINT or SIGTERM; or
// Shutdown, Close): the stop cut recovery off, which is no failure of
// the start. The caller shuts down as for any stop; the next start
// recovers again.
var ErrStartStopped = errors.New("application: stopped during the start")

// Start is the Ready phase of the daemon's start (bootPhase): recovery,
// the modules' Recover, resumed turns and the queue drain, in today's
// order. It runs once; on an error the caller reports the start-up
// failure and calls Close. A stop during the phase (ctx cancelled,
// Shutdown or Close) cancels it; Start then returns an error wrapping
// ErrStartStopped, whatever the cancelled step reported.
func (s *Services) Start(ctx context.Context) error {
	if !s.boot.started.CompareAndSwap(false, true) {
		return errors.New("application: Start called twice")
	}
	defer close(s.boot.done)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-s.shutdownCh: // Shutdown, Close
			cancel()
		case <-ctx.Done():
		}
	}()
	err := s.ready(ctx)
	if err != nil {
		s.boot.failed.Store(true)
		if ctx.Err() != nil {
			err = fmt.Errorf("%w (%v)", ErrStartStopped, err)
		}
	}
	return err
}

func (s *Services) ready(ctx context.Context) error {
	// Recovery: interrupted executions, stuck outbox rows, stale workers,
	// pending approvals; then module recovery.
	if err := s.Recover(ctx); err != nil {
		return err
	}
	if err := s.recoverModules(ctx); err != nil {
		return err
	}

	// Turns whose execution the restart or crash cut off continue
	// (resume.go).
	s.resumeTurns(ctx)

	// Inputs accepted before a restart are not lost: queued turns of idle
	// sessions start now. Session actors are otherwise spawned lazily on
	// first command.
	s.drainAllQueues(ctx)
	return nil
}

// Starting reports a daemon between Open and the end of a successful
// Start: runtime.health answers "starting".
func (s *Services) Starting() bool {
	if s.boot.done == nil {
		return false // a Services not built by Open (tests)
	}
	select {
	case <-s.boot.done:
		return s.boot.failed.Load()
	default:
		return true
	}
}

// waitStart waits for a Start under way to return, so Close never tears
// down what recovery is still using (a signal during the Ready phase).
func (s *Services) waitStart(ctx context.Context) {
	if s.boot.done == nil || !s.boot.started.Load() {
		return
	}
	select {
	case <-s.boot.done:
	case <-ctx.Done():
	}
}

// ensureDirs creates the state directories private to the daemon's user
// (0700) and tightens the ones an older daemon created with wider modes;
// see internal/fsperm and docs/protocol/transport.md ("Unix socket").
func ensureDirs(cfg *config.Config, logger *slog.Logger) error {
	st := fsperm.State{Private: []string{cfg.DataDir, cfg.Artifacts.Dir}}
	for _, file := range []string{cfg.Database.Path, cfg.Socket.Path} {
		if file != "" && !strings.Contains(file, ":") {
			st.Shared = append(st.Shared, filepath.Dir(file))
		}
	}
	return fsperm.SecureState(logger, st)
}

func actorPolicy(cfg *config.Config) (mailbox.Policy, error) {
	return mailbox.ParsePolicy(cfg.Actor.MailboxPolicy)
}

// retryPolicy is Claude Code's model-request retry schedule with the
// configured retry count (network.max_retries, CLAUDE_CODE_MAX_RETRIES).
func retryPolicy(cfg *config.Config) *providers.RetryPolicy {
	return retryPolicyFrom(cfg, os.LookupEnv)
}

// retryPolicyFrom is retryPolicy under lookup (a session's environment).
func retryPolicyFrom(cfg *config.Config, lookup netx.Lookup) *providers.RetryPolicy {
	p := providers.RetryPolicyFromEnv(lookup, cfg.Network.MaxRetries)
	return &p
}

// providerTimeouts resolves a provider's header and stream-idle timeouts
// (providers.ResolveTimeouts).
func providerTimeouts(cfg *config.Config, pc config.ProviderConfig) (header, idle time.Duration) {
	return providerTimeoutsFrom(cfg, pc, os.LookupEnv)
}

// providerTimeoutsFrom is providerTimeouts under lookup.
func providerTimeoutsFrom(cfg *config.Config, pc config.ProviderConfig, lookup netx.Lookup) (header, idle time.Duration) {
	var own, api, idleCfg *time.Duration
	if d := pc.Timeout.D(); d > 0 {
		own = &d
	}
	if cfg.Network.APITimeout != nil {
		d := cfg.Network.APITimeout.D()
		api = &d
	}
	if cfg.Network.StreamIdleTimeout != nil {
		d := cfg.Network.StreamIdleTimeout.D()
		idleCfg = &d
	}
	return providers.ResolveTimeouts(lookup, own, api, idleCfg)
}

func buildProviders(cfg *config.Config, keys *keyStore) (*providers.Registry, error) {
	reg := providers.NewRegistry(cfg.Providers.Default)
	for name, pc := range cfg.Providers.Registry {
		// CLAUDE_CODE_SUBPROCESS_ENV_SCRUB also strips the providers'
		// key variables from subprocess environments.
		envx.AddScrubbed(pc.APIKeyEnv)
		switch pc.Type {
		case "fake":
			// Registered under its configured name (fake.New always
			// answered to "fake"). Unscripted, it echoes the last user
			// message instead of failing, so a bare daemon stays usable.
			f := fake.NewNamed(name, pc.Model)
			f.SetOnExhausted("echo")
			path := pc.ScriptPath
			if path == "" {
				path = os.Getenv(fake.ScriptEnv)
			}
			if path != "" {
				if err := f.SetScriptPath(path); err != nil {
					return nil, fmt.Errorf("providers: fake %s: %w", name, err)
				}
			}
			reg.Register(f)
		case "openai":
			hdr, err := pc.RequestHeaders()
			if err != nil {
				return nil, fmt.Errorf("providers: %s: %w", name, err)
			}
			header, idle := providerTimeouts(cfg, pc)
			reg.Register(openai.New(openai.Options{
				Name: name, BaseURL: pc.BaseURL, APIKey: pc.APIKeyFrom(nil), Key: providerKey(name, pc, keys), Model: pc.Model,
				Timeout: header, IdleTimeout: idle, Header: hdr, FromEnv: providerEnv(cfg, pc), HeaderHelper: providerHeaderHelper(pc),
				CacheControl:   providers.CacheControlPolicy{Force: pc.CacheControl.Ptr(), Models: pc.ModelCacheControl()},
				PromptCacheKey: pc.PromptCacheKey.Ptr(), PromptCacheRetention: pc.PromptCacheRetention,
				MaxTokensField: pc.MaxTokensField,
			}))
		case "anthropic":
			hdr, err := pc.RequestHeaders()
			if err != nil {
				return nil, fmt.Errorf("providers: %s: %w", name, err)
			}
			header, idle := providerTimeouts(cfg, pc)
			opts := anthropic.Options{
				Name: name, BaseURL: pc.BaseURL, APIKey: pc.APIKeyFrom(nil), Key: providerKey(name, pc, keys), Model: pc.Model,
				Timeout: header, IdleTimeout: idle, Header: hdr, FromEnv: providerEnv(cfg, pc), HeaderHelper: providerHeaderHelper(pc),
			}
			if pc.APIKeyHelper != "" {
				opts.BearerHelper = pc.HelperKey // also sent as Authorization: Bearer (Claude Code 2.1.358)
			}
			if g := newGatewayAuth(cfg, keys); g != nil && pc.GatewaySignIn {
				// Company sign-in (inferenceIdpOidc): the identity
				// provider's token is the only credential sent there.
				opts.APIKey, opts.Key, opts.HeaderHelper, opts.BearerHelper = "", g.key(), g.headers, nil
				fromEnv := opts.FromEnv
				opts.FromEnv = func(lookup netx.Lookup) (providers.EnvConfig, error) {
					ec, err := fromEnv(lookup)
					ec.APIKey = ""
					return ec, err
				}
			}
			reg.Register(anthropic.New(opts))
		case config.ProviderTypeUnconfigured:
			// First run without a provider: the daemon serves clients, and
			// every model call fails with the explanation.
			reg.Register(providers.NewUnconfigured(name, config.UnconfiguredMessage()))
		default:
			return nil, fmt.Errorf("providers: unknown type %q for %s", pc.Type, name)
		}
	}
	return reg, nil
}

// Close performs the graceful-shutdown sequence: stop accepting new work,
// drain workers, stop actors, flush the dispatcher, close storage.
func (s *Services) Close(ctx context.Context) error {
	// Shutdown first: it cancels a Ready phase under way (Start), whose
	// end Close then waits for.
	s.Shutdown()
	s.waitStart(ctx)
	// Approvals survive restarts: waiting executions must not cancel
	// their durable approval records on the way out.
	s.perms.SetShutdown(true)
	// Stop accepting job work first: running executions observe the
	// cancellation and report INTERRUPTED through their actors.
	// A planned restart's cause reaches the tool calls it cuts off, so
	// their results say so (resume.go).
	if s.handover.Load() {
		s.execCancel(errHandover)
	} else {
		s.execCancel(nil)
	}
	var firstErr error
	record := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	// Modules first (reverse order): they may submit work or hold
	// goroutines that use the core services.
	record(s.closeModules(ctx))
	// Stop workers next: they may still be writing through the actors.
	s.workers.Stop(ctx)
	// Stop the actor engine (session actors drain their mailboxes).
	record(s.engine.Shutdown(ctx))
	// A stop (not a planned restart) interrupts the turns that ran: each
	// worker reports it through its session actor, and a report that
	// did not land before the actors stopped would leave the turn
	// RUNNING, which the next daemon takes for a crash and resumes.
	if !s.handover.Load() {
		record(s.interruptLeftoverTurns(ctx))
	}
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
	// Stop the dispatcher and wait for it: a query still in flight would
	// otherwise hold a connection past db.Close, and SQLite's final
	// checkpoint would write the database after Close returned.
	if s.dispCancel != nil {
		s.dispCancel()
		if s.dispatch.Running() {
			select {
			case <-s.dispatch.Done():
			case <-ctx.Done():
			}
		}
	}
	// Event listeners stop after the last delivery attempt.
	s.events.closeListeners(ctx)
	s.bus.Close()
	record(s.db.Close())
	return firstErr
}

// interruptLeftoverTurns marks the agent turns still RUNNING or
// WAITING_FOR_APPROVAL when a stop has drained the session actors as
// INTERRUPTED by the daemon's shutdown, as reportTurnEnd would have:
// the agents view then reads them `stopped`, as Claude Code's
// `claude daemon stop` ends its background sessions (HUB-03). The next
// daemon frees their sessions (recoverSessions).
func (s *Services) interruptLeftoverTurns(ctx context.Context) error {
	active, err := s.repos.Turns.ActiveTx(ctx, s.db.SQL())
	if err != nil {
		return fmt.Errorf("stop: active turns: %w", err)
	}
	for _, tr := range active {
		if tr.Kind() != turn.KindAgent || (tr.Status != turn.Running && tr.Status != turn.WaitingForApproval) {
			continue
		}
		if err := tr.Transition(turn.Interrupted); err != nil {
			continue
		}
		tr.Error = agents.InterruptedByShutdown
		if _, err := s.events.Commit(ctx, tr.SessionID, func(tx *sqlTx) error {
			return s.repos.Turns.UpdateTx(ctx, tx, tr)
		}, turnFinishedEvent(tr)); err != nil {
			return fmt.Errorf("stop: interrupt turn %s: %w", tr.ID, err)
		}
		s.log.Info("stop: turn interrupted", "turn", tr.ID, "session", tr.SessionID)
	}
	return nil
}

// Recover restores durable consistency after a restart:
//   - outbox rows stuck in delivering are re-queued;
//   - an agent turn that was RUNNING or WAITING_FOR_APPROVAL is kept
//     RUNNING to be resumed after module recovery (resume.go, ARCH-18),
//     unless crashes already made it resume MaxTurnResumes times (then
//     INTERRUPTED with a notice); every other turn that occupied an
//     execution slot is marked INTERRUPTED — external operations are
//     never blindly re-run (B3/B4); its session's current_turn_id is
//     cleared and an ACTIVE session returns to IDLE;
//   - pending approvals are CANCELLED (permission.cancelled) by the
//     permissions service, since nothing waits for them any more;
//   - workers left BUSY are marked FAILED; expired leases are dropped.
//
// QUEUED turns are kept; Start drains them after recovery.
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
	// Calls whose approval is still pending never started: a resumed
	// turn runs them again (resume.go). Read before the permission
	// service cancels those approvals below.
	waiting := map[string]map[string]bool{}
	if pending, err := s.repos.Approvals.PendingTx(ctx, s.db.SQL()); err == nil {
		for _, p := range pending {
			if p.CallID == "" {
				continue
			}
			if waiting[p.TurnID] == nil {
				waiting[p.TurnID] = map[string]bool{}
			}
			waiting[p.TurnID][p.CallID] = true
		}
	}
	for _, tr := range active {
		if !tr.Status.Active() {
			continue
		}
		// A turn of a planned restart, or of a crash, is resumed
		// (ARCH-18) unless a crash loop exhausted its resumes.
		if handled, err := s.recoverResumable(ctx, tr, waiting[tr.ID]); err != nil {
			return fmt.Errorf("recovery: resume turn %s: %w", tr.ID, err)
		} else if handled {
			continue
		}
		if err := tr.Transition(turn.Interrupted); err != nil {
			continue
		}
		tr.Error = "daemon restart"
		s.log.Warn("recovery: turn interrupted", "turn", tr.ID, "session", tr.SessionID)
		if _, err := s.events.Commit(ctx, tr.SessionID, func(tx *sqlTx) error {
			return s.repos.Turns.UpdateTx(ctx, tx, tr)
		}, turnFinishedEvent(tr)); err != nil {
			return err
		}
	}
	if err := s.recoverSessions(ctx); err != nil {
		return err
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

// recoverSessions frees sessions whose current turn no longer occupies
// the execution slot (interrupted above, or finished without the session
// being updated before a crash): current_turn_id is cleared and ACTIVE
// sessions go back to IDLE.
func (s *Services) recoverSessions(ctx context.Context) error {
	list, err := s.repos.Sessions.ListFilteredTx(ctx, s.db.SQL(), sqlite.SessionFilter{
		Statuses: []string{session.Active.String(), session.Paused.String(), session.Idle.String(), session.Interrupted.String(), session.Created.String()},
	})
	if err != nil {
		return fmt.Errorf("recovery: sessions: %w", err)
	}
	for _, sess := range list {
		if sess.CurrentTurnID == "" && sess.Status != session.Active {
			continue
		}
		if sess.CurrentTurnID != "" {
			if cur, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), sess.CurrentTurnID); err == nil && cur.Status.Active() {
				continue // cannot happen after the turn pass above; defensive
			}
		}
		sess.CurrentTurnID = ""
		if sess.Status == session.Active {
			if err := sess.Transition(session.Idle); err != nil {
				return err
			}
		} else {
			sess.Touch()
		}
		s.log.Warn("recovery: session freed", "session", sess.ID, "status", sess.Status)
		if _, err := s.events.Commit(ctx, sess.ID, func(tx *sqlTx) error {
			return s.repos.Sessions.UpdateTx(ctx, tx, sess)
		}, sessionStatusEvent(sess, event.SessionUpdated)); err != nil {
			return err
		}
	}
	return nil
}

// ---- runtime surface (protocol: runtime.*) ----

// RuntimeHealth reports basic daemon health.
func (s *Services) RuntimeHealth(ctx context.Context) (map[string]any, error) {
	dbOK := s.db.Ping(ctx) == nil
	status := "ok"
	if !dbOK || s.ShuttingDown() {
		status = "degraded"
	} else if s.Starting() {
		// Between the Bind and Ready phases (PERF-BOOT-11): the daemon
		// answers start-up requests and holds the others.
		status = "starting"
	}
	out := map[string]any{
		"status":    status,
		"version":   versionString(),
		"uptime_ms": s.Uptime().Milliseconds(),
		"database":  dbOK,
	}
	// The binary it runs (OWN-101): a client restarts a daemon whose
	// executable was replaced since it started.
	if b := CurrentDaemonBuild(); b.ID != "" {
		out["build_id"] = b.ID
		out["executable"] = b.Executable
	}
	return out, nil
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
func (s *Services) ToolsDefinitions() []tools.Definition {
	cfg := builtin.DefaultShellConfig()
	cfg.HideSearchTools = !s.cfg.Tools.SearchToolsOn()
	cfg.Runner = s.shellRunner()
	return builtin.DefinitionsWith(cfg, s.toolProviderList()...)
}

// SessionToolsDefinitions lists the tools the session is offered: the
// catalogue narrowed by the session's own restrictions (--tools,
// --disallowedTools, its agent definition, permission deny rules), as
// Claude Code's system/init lists them.
func (s *Services) SessionToolsDefinitions(ctx context.Context, sessionID string) []tools.Definition {
	return s.sessionToolsDefinitions(ctx, agent.TurnInfo{SessionID: sessionID})
}

// sessionToolsDefinitions is SessionToolsDefinitions for a turn: the
// filters read the settings of info's workspace, the snapshot the turn's
// call scope already holds (PERF-DMN-11).
func (s *Services) sessionToolsDefinitions(ctx context.Context, info agent.TurnInfo) []tools.Definition {
	defs := s.ToolsDefinitions()
	if h := s.hooks(); h != nil {
		for _, f := range h.ToolFilters {
			defs = f(ctx, info, defs)
		}
	}
	return defs
}

// SessionToolsListing is tools.list with a session: the tools of the
// session's own registry (the per-session tools too: Workflow, ToolSearch,
// Skill, the connected MCP servers' tools), narrowed as
// SessionToolsDefinitions narrows them, deferred tools included, as
// Claude Code 2.1.351's system/init lists them (captured: ToolSearch and
// Workflow are in its list). A session that cannot be read gets
// SessionToolsDefinitions.
func (s *Services) SessionToolsListing(ctx context.Context, sessionID string) []tools.Definition {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return s.SessionToolsDefinitions(ctx, sessionID)
	}
	ws, err := workspace.Wrap(sess.WorkspacePath)
	if err != nil {
		return s.SessionToolsDefinitions(ctx, sessionID)
	}
	ws.SetExtraRoots(ExtraRoots(sess))
	cfg := builtin.DefaultShellConfig()
	cfg.HideSearchTools = !s.searchToolsOffered(ctx, sess)
	cfg.Runner = s.shellRunner()
	reg, err := builtin.RegistryForSession(ws, cfg, builtin.SessionInfo{
		SessionID: sess.ID, WorkspacePath: sess.WorkspacePath, Config: sess.Config,
	}, s.toolProviderList()...)
	if err != nil {
		return s.SessionToolsDefinitions(ctx, sessionID)
	}
	defs := reg.List()
	if h := s.hooks(); h != nil {
		info := agent.TurnInfo{SessionID: sessionID, WorkspacePath: sess.WorkspacePath}
		for _, f := range h.ToolFilters {
			defs = f(ctx, info, defs)
		}
		for _, f := range h.ListingFilters {
			defs = f(ctx, info, defs)
		}
	}
	return defs
}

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
	var direct *attachment.Attachment
	for _, a := range atts {
		if a.ClientID == clientID {
			direct = a
			break
		}
	}
	// Registered resolvers may derive an attachment (see
	// RegisterAttachmentResolver); the stronger of the two applies, so a
	// weak direct attachment never hides a stronger derived one.
	if a := s.resolveAttachment(ctx, sessionID, clientID); a != nil && (direct == nil || a.Role.Level() > direct.Role.Level()) {
		return a, nil
	}
	if direct != nil {
		return direct, nil
	}
	return nil, ErrNotFound
}

var _ = attachment.Observer
