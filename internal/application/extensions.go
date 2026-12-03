package application

import (
	"context"
	"fmt"
	"sync"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/outputstyles"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// extensions holds the per-daemon extension registrations made by
// modules during Init. Everything here is safe for concurrent use.
type extensions struct {
	mu            sync.RWMutex
	modules       []Module
	toolProviders []builtin.ToolProvider
	validators    map[string][]ConfigValidator
	permModes     map[string]bool
	efforts       []string
	effortSet     map[string]bool
	createChecks  []SessionCreateCheck
	turnStart     []TurnStartHook
	hooks         *agent.Hooks
	attResolvers  []AttachmentResolver
	shellRunner   builtin.ShellRunner
	shellEnv      []ShellEnvProvider    // shell.go
	runners       map[string]TurnRunner // turn kind -> runner (turnkinds.go)
	styleProvs    []OutputStyleProvider
}

// OutputStyleProvider lists the output-style files that plugins enabled
// for a session's workspace provide (EXT-12, EXT-13).
type OutputStyleProvider func(ctx context.Context, sess *session.Session) []outputstyles.PluginFile

// RegisterOutputStyleProvider adds a source of plugin output styles.
func (s *Services) RegisterOutputStyleProvider(p OutputStyleProvider) {
	if p == nil {
		return
	}
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.styleProvs = append(s.ext.styleProvs, p)
}

func (s *Services) pluginOutputStyles(ctx context.Context, sess *session.Session) []outputstyles.PluginFile {
	s.ext.mu.RLock()
	provs := append([]OutputStyleProvider(nil), s.ext.styleProvs...)
	s.ext.mu.RUnlock()
	var out []outputstyles.PluginFile
	for _, p := range provs {
		out = append(out, p(ctx, sess)...)
	}
	return out
}

// SetShellRunner installs the runner execute_shell uses for every
// session registry built afterwards (the process manager: promotable
// foreground runs and run_in_background). nil restores direct runs.
func (s *Services) SetShellRunner(r builtin.ShellRunner) {
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.shellRunner = r
}

func (s *Services) shellRunner() builtin.ShellRunner {
	s.ext.mu.RLock()
	defer s.ext.mu.RUnlock()
	return s.ext.shellRunner
}

// RegisterToolProvider adds a per-daemon tool provider: its tools join
// every session registry built after the call (next turn). Use it for
// tools that need daemon services; stateless tools may use
// builtin.RegisterToolProvider instead.
func (s *Services) RegisterToolProvider(p builtin.ToolProvider) {
	if p == nil {
		return
	}
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.toolProviders = append(s.ext.toolProviders, p)
}

func (s *Services) toolProviderList() []builtin.ToolProvider {
	s.ext.mu.RLock()
	defer s.ext.mu.RUnlock()
	return append([]builtin.ToolProvider(nil), s.ext.toolProviders...)
}

// RunInSession runs fn inside the session's actor: serialized with every
// other command of that session (turn start/finish, configure, queue).
// fn must be fast and must not call back into the same session's actor
// (that would deadlock until the ask timeout).
func (s *Services) RunInSession(ctx context.Context, sessionID string, fn func(ctx context.Context) (any, error)) (any, error) {
	if fn == nil {
		return nil, fmt.Errorf("application: RunInSession requires a function")
	}
	if _, err := s.SessionGet(ctx, sessionID); err != nil {
		return nil, err
	}
	// fn runs on the actor's context: carry the request's caller identity
	// so commit hooks and services see who acts.
	if c, ok := CallerFrom(ctx); ok {
		inner := fn
		fn = func(actx context.Context) (any, error) { return inner(WithCaller(actx, c)) }
	}
	return s.askActor(ctx, sessionID, funcCommand{fn: fn})
}

// Module returns the module registered under name, or nil.
func (s *Services) Module(name string) Module {
	s.ext.mu.RLock()
	defer s.ext.mu.RUnlock()
	for _, m := range s.ext.modules {
		if m.Name() == name {
			return m
		}
	}
	return nil
}

// Events exposes the event service to modules (durable commits with
// NewEvent, ephemeral signals).
func (s *Services) Events() *EventService { return s.events }

// Repos exposes the storage repositories to modules.
func (s *Services) Repos() ReposX { return s.repos }

// DB exposes the database to modules (their own tables come from their
// migrations).
func (s *Services) DB() DBX { return s.db }

// Config exposes the daemon configuration.
func (s *Services) Config() Config { return s.cfg }
