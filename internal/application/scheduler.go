package application

import (
	"context"
	"fmt"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/scheduler"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
)

// SchedulerModuleName is the module owning schedules and wake-ups
// (BE-E1, docs/protocol/schedules.md).
const SchedulerModuleName = "scheduler"

func init() {
	RegisterModule(SchedulerModuleName, func() Module { return &SchedulerModule{} })
}

// SchedulerModule wires the scheduler (internal/scheduler) into the
// daemon: durable schedules through EventService.Commit, fires through
// EnqueueInput, the schedule_wakeup tool and the scheduler goroutine.
type SchedulerModule struct {
	s   *Services
	svc *scheduler.Service
}

// Name implements Module.
func (m *SchedulerModule) Name() string { return SchedulerModuleName }

// Service returns the scheduler (nil before Init).
func (m *SchedulerModule) Service() *scheduler.Service { return m.svc }

// SchedulerOf returns the daemon's scheduler, or nil when the module is
// not loaded.
func SchedulerOf(s *Services) *scheduler.Service {
	if sm, ok := s.Module(SchedulerModuleName).(*SchedulerModule); ok {
		return sm.svc
	}
	return nil
}

// Init implements Module.
func (m *SchedulerModule) Init(s *Services) error {
	m.s = s
	c := s.cfg.Schedules
	svc, err := scheduler.New(scheduler.Config{
		Tick: c.Tick.D(), MinInterval: c.MinInterval.D(), DefaultExpiry: c.DefaultExpiry.D(),
		MaxPerSession: c.MaxPerSession, MaxWakeup: c.MaxWakeup.D(),
	}, scheduler.Deps{
		Store: schedStore{s}, Enqueue: func(ctx context.Context, sessionID, input, source string, meta map[string]string) (string, error) {
			id, err := s.enqueueTurnID(ctx, sessionID, input, source, meta)
			if err != nil && s.ShuttingDown() {
				// The run is given back; Recover treats it as missed.
				return "", fmt.Errorf("%w: %v", scheduler.ErrShuttingDown, err)
			}
			return id, err
		},
		TurnQueued: s.turnQueued,
		Notice:     s.holdNotice, Logger: s.log,
	})
	if err != nil {
		return err
	}
	m.svc = svc
	s.RegisterToolProvider(func(_ *workspace.Workspace, info builtin.SessionInfo) ([]tools.Tool, error) {
		return builtin.ScheduleTools(svc, info, builtin.ScheduleToolOptions{BackgroundAgents: s.runningBackgroundAgents}), nil
	})
	for _, typ := range []string{event.SessionArchived, event.SessionTerminated} {
		s.OnEvent(typ, func(ctx context.Context, env events.Envelope) {
			svc.DeleteSession(ctx, env.SessionID)
		})
	}
	return nil
}

// Recover implements Module: missed runs are skipped (never fired at
// startup), then the scheduler goroutine starts.
func (m *SchedulerModule) Recover(ctx context.Context) error {
	if err := m.svc.Recover(ctx); err != nil {
		return err
	}
	m.svc.Run()
	return nil
}

// Close implements Module.
func (m *SchedulerModule) Close(ctx context.Context) error { return m.svc.Close(ctx) }
