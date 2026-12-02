package application

import (
	"context"
	"fmt"
)

// Module is an application extension owned by one workstream (hooks,
// MCP, subagents, monitors, schedules, ...). Modules plug into the
// daemon without editing the core files:
//
//   - Init runs once after the core services are assembled and before
//     recovery. Register seams here: tool providers
//     (Services.RegisterToolProvider), config validators
//     (Services.RegisterConfigValidator, RegisterPermissionMode), loop
//     hooks, protocol routes (server.RegisterRoutes from the server
//     package) and anything else the module owns.
//   - Recover runs after core recovery (interrupted turns, cancelled
//     approvals) and before queued turns are drained.
//   - Close runs during shutdown, in reverse registration order, before
//     the workers and actors stop.
//
// A module failing Init or Recover aborts daemon startup.
type Module interface {
	Name() string
	Init(s *Services) error
	Recover(ctx context.Context) error
	Close(ctx context.Context) error
}

// modules is the built-in module list. APPEND-ONLY: each workstream adds
// exactly one line (its constructor) at the end; never reorder or remove
// entries of other workstreams. Order is initialization order.
var modules = []func() Module{
	// e.g. func() Module { return hooks.NewModule() },
}

// Options configures NewWithOptions.
type Options struct {
	// Modules are added after the built-in modules (tests, embedders).
	Modules []Module
}

// initModules instantiates and initializes the built-in and extra
// modules.
func (s *Services) initModules(extra []Module) error {
	list := make([]Module, 0, len(modules)+len(extra))
	for _, f := range modules {
		list = append(list, f())
	}
	list = append(list, extra...)
	seen := map[string]bool{}
	for _, m := range list {
		if m == nil {
			continue
		}
		name := m.Name()
		if name == "" || seen[name] {
			return fmt.Errorf("modules: invalid or duplicate module name %q", name)
		}
		seen[name] = true
		if err := m.Init(s); err != nil {
			return fmt.Errorf("modules: init %s: %w", name, err)
		}
		s.ext.mu.Lock()
		s.ext.modules = append(s.ext.modules, m)
		s.ext.mu.Unlock()
	}
	return nil
}

func (s *Services) moduleList() []Module {
	s.ext.mu.RLock()
	defer s.ext.mu.RUnlock()
	return append([]Module(nil), s.ext.modules...)
}

func (s *Services) recoverModules(ctx context.Context) error {
	for _, m := range s.moduleList() {
		if err := m.Recover(ctx); err != nil {
			return fmt.Errorf("modules: recover %s: %w", m.Name(), err)
		}
	}
	return nil
}

func (s *Services) closeModules(ctx context.Context) error {
	list := s.moduleList()
	var firstErr error
	for i := len(list) - 1; i >= 0; i-- {
		if err := list[i].Close(ctx); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("modules: close %s: %w", list[i].Name(), err)
		}
	}
	return firstErr
}
