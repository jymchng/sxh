// Package workers implements the execution-plane worker layer: fenced
// leases, embedded workers and job supervision. Every authoritative write
// performed by a worker must pass the fencing check (Validate); expired or
// superseded workers can never mutate durable state.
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
	cancel   context.CancelFunc
	workerID string
	done     chan struct{}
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
// dedicated worker goroutine. It returns immediately; job outcomes are
// reported by the job itself through events and durable state.
func (m *Manager) Submit(ctx context.Context, executionID string, job Job) error {
	select {
	case <-m.stopped:
		return fmt.Errorf("workers: manager stopped")
	default:
	}
	select {
	case m.sem <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	release := func() { <-m.sem }

	// Every execution gets its own worker identity and record.
	w := worker.New("embedded")
	if err := w.Transition(worker.Busy); err != nil {
		release()
		return err
	}
	if err := m.db.WithTx(ctx, func(tx *sqlite.Tx) error {
		if err := m.repos.Workers.UpsertTx(ctx, tx, w); err != nil {
			return err
		}
		return nil
	}); err != nil {
		release()
		return fmt.Errorf("workers: register worker: %w", err)
	}

	token, err := m.repos.Leases.AcquireTx(ctx, m.db.SQL(), executionID, w.ID, m.cfg.LeaseTTL)
	if err != nil {
		release()
		_ = m.markWorker(ctx, w, worker.Failed, err.Error())
		if errors.Is(err, sqlite.ErrLeaseHeld) {
			return fmt.Errorf("workers: submit %s: %w", executionID, ErrNoCapacity)
		}
		return fmt.Errorf("workers: submit %s: %w", executionID, err)
	}
	lease := Lease{ExecutionID: executionID, WorkerID: w.ID, Token: token, TTL: m.cfg.LeaseTTL}

	jobCtx, cancel := context.WithCancel(ctx)
	handle := &runHandle{cancel: cancel, workerID: w.ID, done: make(chan struct{})}
	m.mu.Lock()
	m.runs[executionID] = handle
	m.mu.Unlock()

	go func() {
		defer func() {
			cancel()
			release()
			m.mu.Lock()
			delete(m.runs, executionID)
			m.mu.Unlock()
			close(handle.done)
		}()
		// Heartbeat loop: renew the lease; losing it cancels the job.
		hbCtx, hbCancel := context.WithCancel(jobCtx)
		defer hbCancel()
		go heartbeat(hbCtx, m, executionID, w.ID, token)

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
	}
	// Detached context: worker bookkeeping must survive caller cancellation.
	cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return m.db.WithTx(cctx, func(tx *sqlite.Tx) error {
		return m.repos.Workers.UpsertTx(cctx, tx, w)
	})
}

// Cancel cancels a running execution.
func (m *Manager) Cancel(executionID string) bool {
	m.mu.Lock()
	h, ok := m.runs[executionID]
	m.mu.Unlock()
	if !ok {
		return false
	}
	h.cancel()
	return true
}

// Running reports whether the execution is running.
func (m *Manager) Running(executionID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.runs[executionID]
	return ok
}

// ActiveCount returns the number of running executions.
func (m *Manager) ActiveCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.runs)
}

// Validate is the fencing check for authoritative writes: it must be
// called inside the same transaction as the write itself.
func (m *Manager) Validate(ctx context.Context, r sqlite.Runner, executionID string, token int64) (bool, error) {
	return m.repos.Leases.ValidTx(ctx, r, executionID, token)
}

// Stop cancels every running execution and waits for the goroutines to
// release their resources.
func (m *Manager) Stop(ctx context.Context) {
	m.mu.Lock()
	handles := make([]*runHandle, 0, len(m.runs))
	for _, h := range m.runs {
		handles = append(handles, h)
	}
	m.mu.Unlock()
	for _, h := range handles {
		h.cancel()
	}
	for _, h := range handles {
		select {
		case <-h.done:
		case <-ctx.Done():
			return
		}
	}
	m.stoppedOnce.Do(func() { close(m.stopped) })
}
