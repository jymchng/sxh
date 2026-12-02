package runtime

import (
	"log/slog"

	"github.com/sxh-io/sxh/internal/actor/lifecycle"
	"github.com/sxh-io/sxh/internal/actor/mailbox"
	"github.com/sxh-io/sxh/internal/actor/registry"
	"github.com/sxh-io/sxh/internal/observability"
)

// Option configures engine-wide defaults.
type Option func(*Engine)

// WithCapacity sets the default mailbox capacity for spawned actors.
func WithCapacity(n int) Option { return func(e *Engine) { e.capacity = n } }

// WithPolicy sets the default mailbox overflow policy.
func WithPolicy(p mailbox.Policy) Option { return func(e *Engine) { e.policy = p } }

// WithSupervision sets the default supervision policy.
func WithSupervision(s Supervision) Option { return func(e *Engine) { e.supervision = s } }

// WithLogger sets the engine logger.
func WithLogger(l *slog.Logger) Option { return func(e *Engine) { e.logger = l } }

// WithMetrics wires a metrics registry.
func WithMetrics(m *observability.Registry) Option { return func(e *Engine) { e.metrics = m } }

// WithEscalation installs the parent escalation handler.
func WithEscalation(h EscalationHandler) Option { return func(e *Engine) { e.escalation = h } }

// WithLifecycleObserver installs a lifecycle transition observer.
func WithLifecycleObserver(o lifecycle.Observer) Option {
	return func(e *Engine) { e.lifecycleObserver = o }
}

// WithRegistry substitutes a custom registry (tests).
func WithRegistry(r *registry.Registry) Option { return func(e *Engine) { e.registry = r } }

type spawnOpts struct {
	capacity    int
	policy      mailbox.Policy
	supervision Supervision
}

// SpawnOption overrides per-actor defaults.
type SpawnOption func(*spawnOpts)

// WithMailbox overrides the actor's mailbox capacity and policy.
func WithMailbox(capacity int, policy mailbox.Policy) SpawnOption {
	return func(o *spawnOpts) { o.capacity, o.policy = capacity, policy }
}

// WithActorSupervision overrides the actor's supervision policy.
func WithActorSupervision(s Supervision) SpawnOption {
	return func(o *spawnOpts) { o.supervision = s }
}
