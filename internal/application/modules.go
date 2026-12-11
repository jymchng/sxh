package application

import (
	"context"
	"fmt"
	"github.com/sxh-io/sxh/internal/credstore"
	"sort"
	"sync"
)

// Module is an application extension owned by one workstream (hooks,
// MCP, subagents, monitors, schedules, ...). Modules plug into the
// daemon without editing the core files:
//
//   - Init runs once after the core services are assembled and before
//     recovery. Register seams here: tool providers
//     (Services.RegisterToolProvider), config validators
//     (Services.RegisterConfigValidator, RegisterPermissionMode,
//     RegisterEffortLevel), loop hooks (Services.AddHooks), turn-start
//     hooks, event commit hooks (Services.Events().RegisterCommitHook),
//     event listeners (Services.OnEvent) and anything else the module
//     owns. Protocol routes are registered by the module's package with
//     server.RegisterRoutes from init().
//   - Recover runs after core recovery (interrupted turns, cancelled
//     approvals) and before queued turns are drained.
//   - Close runs during shutdown, in reverse initialization order,
//     before the workers and actors stop.
//
// A module failing Init or Recover aborts daemon startup.
//
// Registration pattern (no import cycles): a module lives in its own
// package (e.g. internal/usage), imports application, and registers a
// factory from that package's init():
//
//	func init() { application.RegisterModule("usage", func() application.Module { return &Module{} }) }
//
// The package is linked into the daemon by one blank import in
// internal/modules/all (imported by cmd/sxh-daemon and the test harness).
// application never imports module packages.
type Module interface {
	Name() string
	Init(s *Services) error
	Recover(ctx context.Context) error
	Close(ctx context.Context) error
}

var (
	moduleMu        sync.Mutex
	moduleFactories = map[string]func() Module{}
)

// RegisterModule registers a module factory under its name; call it from
// the module package's init(). Every daemon (application.New) calls the
// factory once, so each daemon instance gets fresh module state.
// Registered modules initialize in name order and must not depend on
// each other's Init order (look peers up lazily with Services.Module).
// It panics on an empty or duplicate name or a nil factory.
func RegisterModule(name string, factory func() Module) {
	if name == "" || factory == nil {
		panic("application: RegisterModule needs a name and a factory")
	}
	moduleMu.Lock()
	defer moduleMu.Unlock()
	if _, dup := moduleFactories[name]; dup {
		panic("application: duplicate module " + name)
	}
	moduleFactories[name] = factory
}

// RegisteredModules lists the names of the registered module factories.
func RegisteredModules() []string {
	moduleMu.Lock()
	defer moduleMu.Unlock()
	out := make([]string, 0, len(moduleFactories))
	for n := range moduleFactories {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Options configures NewWithOptions.
type Options struct {
	// Modules are added after the registered modules (tests, embedders).
	// Tests should pass modules here instead of calling RegisterModule,
	// which is process-global.
	Modules []Module
	// NoRegisteredModules skips the modules registered with
	// RegisterModule (tests that need a bare core).
	NoRegisteredModules bool
	// KeyStore opens the store of `sxh auth set` keys (default
	// credstore.Open; tests pass a fake).
	KeyStore func() *credstore.Store
}

// initModules instantiates and initializes the registered and extra
// modules.
func (s *Services) initModules(opts Options) error {
	var list []Module
	if !opts.NoRegisteredModules {
		for _, name := range RegisteredModules() {
			moduleMu.Lock()
			f := moduleFactories[name]
			moduleMu.Unlock()
			m := f()
			if m == nil {
				continue
			}
			if m.Name() != name {
				return fmt.Errorf("modules: factory %q built module named %q", name, m.Name())
			}
			list = append(list, m)
		}
	}
	extra := opts.Modules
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
