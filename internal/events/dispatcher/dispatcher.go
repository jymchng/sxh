// Package dispatcher publishes pending outbox entries to the live
// subscription bus and marks them delivered. The durable event log remains
// authoritative even if live delivery fails: entries that cannot be
// delivered are retried with exponential backoff, and after MaxAttempts
// they move to the dead state (terminal-failure visibility) without ever
// being removed from the log.
package dispatcher

import (
	"context"
	"log/slog"
	"math/rand"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/events/outbox"
	"github.com/sxh-io/sxh/internal/events/subscription"
	"github.com/sxh-io/sxh/internal/observability"
)

// Config controls dispatch behaviour.
type Config struct {
	BatchSize      int
	Interval       time.Duration // poll interval when idle
	MaxAttempts    int
	BackoffInitial time.Duration
	BackoffMax     time.Duration
}

// DefaultConfig returns the documented daemon defaults.
func DefaultConfig() Config {
	return Config{
		BatchSize:      64,
		Interval:       50 * time.Millisecond,
		MaxAttempts:    8,
		BackoffInitial: 200 * time.Millisecond,
		BackoffMax:     30 * time.Second,
	}
}

// publishFunc abstracts live publication (overridden in failure tests).
type publishFunc func(sessionID string, env events.Envelope) error

// Dispatcher drives outbox delivery.
type Dispatcher struct {
	store   outbox.Store
	bus     *subscription.Bus
	cfg     Config
	logger  *slog.Logger
	metric  *observability.Registry
	publish publishFunc

	wake     chan struct{}
	stopOnce sync.Once
	stopped  chan struct{}
	running  atomic.Bool
}

// New builds a dispatcher over the given outbox store and bus.
func New(store outbox.Store, bus *subscription.Bus, cfg Config, logger *slog.Logger, m *observability.Registry) *Dispatcher {
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = 64
	}
	if cfg.Interval <= 0 {
		cfg.Interval = 50 * time.Millisecond
	}
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = 8
	}
	if cfg.BackoffInitial <= 0 {
		cfg.BackoffInitial = 200 * time.Millisecond
	}
	if cfg.BackoffMax <= 0 {
		cfg.BackoffMax = 30 * time.Second
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Dispatcher{
		store:  store,
		bus:    bus,
		cfg:    cfg,
		logger: logger,
		metric: m,
		publish: func(sessionID string, env events.Envelope) error {
			bus.Publish(sessionID, subscription.All, env)
			return nil
		},
		wake:    make(chan struct{}, 1),
		stopped: make(chan struct{}),
	}
}

// SetPublishFn overrides live publication (test injection).
func (d *Dispatcher) SetPublishFn(fn publishFunc) { d.publish = fn }

// Run drives the dispatch loop until ctx is cancelled. It is normally
// started once per daemon in its own goroutine.
func (d *Dispatcher) Run(ctx context.Context) {
	if !d.running.CompareAndSwap(false, true) {
		return
	}
	defer d.stopOnce.Do(func() { close(d.stopped) })
	ticker := time.NewTicker(d.cfg.Interval)
	defer ticker.Stop()
	for {
		d.deliverBatch(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-d.wake:
		}
	}
}

// Wake nudges the dispatcher to attempt an immediate batch (called after a
// commit that enqueued outbox rows).
func (d *Dispatcher) Wake() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// Done reports dispatcher termination.
func (d *Dispatcher) Done() <-chan struct{} { return d.stopped }

// Running reports whether the dispatch loop has been started.
func (d *Dispatcher) Running() bool { return d.running.Load() }

func (d *Dispatcher) deliverBatch(ctx context.Context) {
	deliveries, err := d.store.ClaimBatch(ctx, d.cfg.BatchSize)
	if err != nil {
		if ctx.Err() == nil {
			d.logger.Warn("outbox claim failed", "err", err)
			d.count("sxh_outbox_claim_failures_total", 1)
		}
		return
	}
	if len(deliveries) == 0 {
		return
	}
	var deliveredIDs []string
	for _, dl := range deliveries {
		env := dl.Envelope
		if err := d.publish(env.SessionID, env); err != nil {
			d.handleFailure(ctx, dl, err)
			continue
		}
		deliveredIDs = append(deliveredIDs, dl.OutboxID)
		d.count("sxh_outbox_delivered_total", 1)
	}
	if len(deliveredIDs) > 0 {
		if err := d.store.MarkDelivered(ctx, deliveredIDs, time.Now().UTC()); err != nil {
			d.logger.Error("outbox mark delivered failed", "count", len(deliveredIDs), "err", err)
		}
	}
}

func (d *Dispatcher) handleFailure(ctx context.Context, dl outbox.Delivery, cause error) {
	if ctx.Err() != nil {
		return
	}
	if dl.Attempts >= d.cfg.MaxAttempts {
		if err := d.store.MarkDead(ctx, dl.OutboxID, cause.Error()); err != nil {
			d.logger.Error("outbox mark dead failed", "id", dl.OutboxID, "err", err)
		}
		d.count("sxh_outbox_dead_total", 1)
		d.logger.Error("outbox entry dead-lettered", "id", dl.OutboxID, "attempts", dl.Attempts, "err", cause)
		return
	}
	next := time.Now().UTC().Add(d.backoff(dl.Attempts))
	if err := d.store.MarkFailed(ctx, dl.OutboxID, next, cause.Error()); err != nil {
		d.logger.Error("outbox mark failed failed", "id", dl.OutboxID, "err", err)
	}
	d.count("sxh_outbox_retries_total", 1)
}

// backoff returns the retry delay after attempt n (1-based): exponential
// growth with jitter, capped at BackoffMax.
func (d *Dispatcher) backoff(attempt int) time.Duration {
	delay := d.cfg.BackoffInitial
	for i := 1; i < attempt && delay < d.cfg.BackoffMax; i++ {
		delay *= 2
	}
	if delay > d.cfg.BackoffMax {
		delay = d.cfg.BackoffMax
	}
	half := delay / 2
	jitter := time.Duration(rand.Int63n(int64(half) + 1))
	return half + jitter
}

func (d *Dispatcher) count(name string, v float64) {
	if d.metric != nil {
		d.metric.AddCounter(name, v)
	}
}
