package workers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/domain/worker"
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// ErrNoCapacity is returned when the concurrency bound is exhausted.
var ErrNoCapacity = errors.New("workers: no free capacity")

// ErrUnknownExecution is returned when cancelling an unknown execution.
var ErrUnknownExecution = errors.New("workers: unknown execution")

// Lease is the fencing identity handed to a job.
type Lease struct {
	ExecutionID string
	WorkerID    string
	Token       int64
	TTL         time.Duration
}

// Job is one unit of execution. It must honour ctx cancellation; its
// authoritative writes go through Manager.Validate before commit.
type Job func(ctx context.Context, lease Lease) error

// Config bounds worker behaviour.
type Config struct {
	LeaseTTL          time.Duration
	HeartbeatInterval time.Duration
	MaxConcurrent     int
}

// DefaultConfig matches the documented daemon defaults.
func DefaultConfig() Config {
	return Config{LeaseTTL: 30 * time.Second, HeartbeatInterval: 10 * time.Second, MaxConcurrent: 4}
}

// Manager supervises embedded workers: one per submitted job, each with a
// persisted worker record, a fenced lease and a heartbeat loop.
type Manager struct {
	db     *sqlite.DB
	repos  *sqlite.Repos
	cfg    Config
	logger *slog.Logger
	metric *observability.Registry

	mu   sync.Mutex
	runs map[string]*runHandle
	sem  chan struct{}

	stopped     chan struct{}
	stoppedOnce sync.Once
}

type runHandle struct {
	cancel   context.CancelCauseFunc
	workerID string
	done     chan struct{}
	// started is closed once the job holds a concurrency slot (or was
	// invoked cancelled while still queued).
	started chan struct{}
}

// NewManager builds a manager.
func NewManager(db *sqlite.DB, repos *sqlite.Repos, cfg Config, logger *slog.Logger, m *observability.Registry) *Manager {
	if cfg.LeaseTTL <= 0 {
		cfg = DefaultConfig()
	}
	if cfg.HeartbeatInterval <= 0 {
		cfg.HeartbeatInterval = cfg.LeaseTTL / 3
	}
	if cfg.MaxConcurrent <= 0 {
		cfg.MaxConcurrent = 4
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Manager{
		db:      db,
		repos:   repos,
		cfg:     cfg,
		logger:  logger,
		metric:  m,
		runs:    map[string]*runHandle{},
		sem:     make(chan struct{}, cfg.MaxConcurrent),
		stopped: make(chan struct{}),
	}
}

// Submit acquires a fenced lease for executionID and runs the job on a
// dedicated worker goroutine. It never blocks on the concurrency bound
// (B15): it returns as soon as the worker record and the lease are
// persisted (or with an error). The job goroutine then waits for a free
// slot; the lease heartbeat runs from the start, so a queued execution
// keeps its lease. An execution cancelled while still queued (Cancel,
// Stop, or ctx) is invoked with an already-cancelled context so it reports
// its outcome through its normal path. Job outcomes are reported by the
// job itself through events and durable state.
func (m *Manager) Submit(ctx context.Context, executionID string, job Job) error {
	select {
	case <-m.stopped:
		return fmt.Errorf("workers: manager stopped")
	default:
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// Every execution gets its own worker identity and record.
	w := worker.New("embedded")
	if err := w.Transition(worker.Busy); err != nil {
		return err
	}
	w.CurrentExecution = executionID
	if err := m.db.WithTx(ctx, func(tx *sqlite.Tx) error {
		return m.repos.Workers.UpsertTx(ctx, tx, w)
	}); err != nil {
		return fmt.Errorf("workers: register worker: %w", err)
	}

	token, err := m.repos.Leases.AcquireTx(ctx, m.db.SQL(), executionID, w.ID, m.cfg.LeaseTTL)
	if err != nil {
		_ = m.markWorker(ctx, w, worker.Failed, err.Error())
		if errors.Is(err, sqlite.ErrLeaseHeld) {
			return fmt.Errorf("workers: submit %s: %w", executionID, ErrNoCapacity)
		}
		return fmt.Errorf("workers: submit %s: %w", executionID, err)
	}
	lease := Lease{ExecutionID: executionID, WorkerID: w.ID, Token: token, TTL: m.cfg.LeaseTTL}

	jobCtx, cancelCause := context.WithCancelCause(ctx)
	cancel := func() { cancelCause(nil) }
	handle := &runHandle{cancel: cancelCause, workerID: w.ID, done: make(chan struct{}), started: make(chan struct{})}
	m.mu.Lock()
	m.runs[executionID] = handle
	select {
	case <-m.stopped:
		// Stop ran between the entry check and registration: the job
		// still runs (cancelled) so its owner observes the outcome.
		cancel()
	default:
	}
	m.mu.Unlock()

	go func() {
		acquired := false
		defer func() {
			cancel()
			if acquired {
				<-m.sem
			}
			m.mu.Lock()
			if m.runs[executionID] == handle {
				delete(m.runs, executionID)
			}
			m.mu.Unlock()
			close(handle.done)
		}()
		// Heartbeat loop: renew the lease (also while queued); losing it
		// cancels the job.
		hbCtx, hbCancel := context.WithCancel(jobCtx)
		defer hbCancel()
		go heartbeat(hbCtx, m, executionID, w.ID, token)

		// Wait for a concurrency slot. A cancellation while queued still
		// invokes the job (with the cancelled context) so the owner sees
		// a normal, prompt completion instead of a silently dropped job.
		select {
		case m.sem <- struct{}{}:
			acquired = true
			// Stop cancels the handles one by one: the running job it
			// cancelled first can free this slot before this job's own
			// cancel lands. A job that gets a slot after Stop began is
			// still a queued job Stop cancels (B15).
			select {
			case <-m.stopped:
				cancel()
			default:
			}
		case <-jobCtx.Done():
		}
		close(handle.started)

		runErr := job(jobCtx, lease)
		if runErr != nil && jobCtx.Err() == nil {
			m.logger.Warn("worker job failed", "execution", executionID, "worker", w.ID, "err", runErr)
			_ = m.markWorker(jobCtx, w, worker.Failed, runErr.Error())
		}
		// Release the lease with OUR token only; stale tokens cannot
		// release newer leases (checked in SQL).
		ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel2()
		if ok, _ := m.repos.Leases.ReleaseTx(ctx2, m.db.SQL(), executionID, token); ok {
			_ = m.markWorker(ctx2, w, worker.Idle, "")
		}
		if runErr == nil {
			_ = m.markWorker(ctx2, w, worker.Idle, "")
		}
		if m.metric != nil {
			m.metric.IncCounter("sxh_worker_jobs_total")
		}
	}()
	return nil
}

func heartbeat(ctx context.Context, m *Manager, executionID, workerID string, token int64) {
	t := time.NewTicker(m.cfg.HeartbeatInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			ok, err := m.repos.Leases.RenewTx(cctx, m.db.SQL(), executionID, token, m.cfg.LeaseTTL)
			cancel()
			if err != nil {
				continue // transient: next tick retries
			}
			if !ok {
				// Lease expired or was taken over: this worker must stop
				// mutating state immediately.
				m.logger.Warn("lease lost, cancelling job", "execution", executionID, "worker", workerID)
				if m.metric != nil {
					m.metric.IncCounter("sxh_worker_lease_losses_total")
				}
				m.Cancel(executionID)
				return
			}
		}
	}
}

func (m *Manager) markWorker(ctx context.Context, w *worker.Worker, to worker.Status, lastErr string) error {
	if err := w.Transition(to); err != nil {
		return err
	}
	w.LastError = lastErr
	if to == worker.Idle || to == worker.Failed {
		w.Heartbeat()
		w.CurrentExecution = ""
	}
	// Detached context: worker bookkeeping must survive caller cancellation.
	cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return m.db.WithTx(cctx, func(tx *sqlite.Tx) error {
		return m.repos.Workers.UpsertTx(cctx, tx, w)
	})
}

// Cancel cancels a running execution.
func (m *Manager) Cancel(executionID string) bool { return m.CancelCause(executionID, nil) }

// CancelCause cancels a running execution with a cause, which the job
// reads with context.Cause (nil: context.Canceled).
func (m *Manager) CancelCause(executionID string, cause error) bool {
	m.mu.Lock()
	h, ok := m.runs[executionID]
	m.mu.Unlock()
	if !ok {
		return false
	}
	h.cancel(cause)
	return true
}

// Running reports whether the execution is known to the manager (running
// or queued for a concurrency slot).
func (m *Manager) Running(executionID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.runs[executionID]
	return ok
}

// Queued reports whether the execution is waiting for a concurrency slot.
func (m *Manager) Queued(executionID string) bool {
	m.mu.Lock()
	h, ok := m.runs[executionID]
	m.mu.Unlock()
	if !ok {
		return false
	}
	select {
	case <-h.started:
		return false
	default:
		return true
	}
}

// ActiveCount returns the number of submitted, unfinished executions
// (running plus queued).
func (m *Manager) ActiveCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.runs)
}

// QueuedCount returns the number of executions waiting for a slot.
func (m *Manager) QueuedCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, h := range m.runs {
		select {
		case <-h.started:
		default:
			n++
		}
	}
	return n
}

// Validate is the fencing check for authoritative writes: it must be
// called inside the same transaction as the write itself.
func (m *Manager) Validate(ctx context.Context, r sqlite.Runner, executionID string, token int64) (bool, error) {
	return m.repos.Leases.ValidTx(ctx, r, executionID, token)
}

// Stop rejects new submissions, cancels every running and queued
// execution (queued jobs are invoked with a cancelled context) and waits
// for the goroutines to release their resources or ctx to expire.
func (m *Manager) Stop(ctx context.Context) {
	m.stoppedOnce.Do(func() { close(m.stopped) })
	m.mu.Lock()
	handles := make([]*runHandle, 0, len(m.runs))
	for _, h := range m.runs {
		handles = append(handles, h)
	}
	m.mu.Unlock()
	for _, h := range handles {
		h.cancel(nil)
	}
	for _, h := range handles {
		select {
		case <-h.done:
		case <-ctx.Done():
			return
		}
	}
}
