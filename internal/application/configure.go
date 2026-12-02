package application

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
)

// Session configuration keys settable through session.configure. They
// are stored in the session's config map and read by the agent loop
// before every model call, so a change applies from the next model call
// of a running turn.
const (
	ConfigPermissionMode = "permission_mode"
	ConfigProvider       = "provider"
	ConfigModel          = "model"
	ConfigEffort         = "effort"
	ConfigSystemPrompt   = "system_prompt"
)

// PermissionModeDefault is the only permission mode accepted without a
// registered mode (the permissions workstream registers the others).
const PermissionModeDefault = "default"

// maxSystemPrompt bounds a configured system prompt.
const maxSystemPrompt = 64 << 10

// ConfigValidator vets one configuration value for a session; returning
// an error rejects the whole session.configure call. value is "" when
// the key is being cleared (back to the daemon default).
type ConfigValidator func(ctx context.Context, sess *session.Session, value string) error

// RegisterConfigValidator adds a validator for a configuration key
// (all validators of a key must accept). Registering a validator for a
// new key makes that key settable through session.configure.
func (s *Services) RegisterConfigValidator(key string, v ConfigValidator) {
	if key == "" || v == nil {
		return
	}
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	if s.ext.validators == nil {
		s.ext.validators = map[string][]ConfigValidator{}
	}
	s.ext.validators[key] = append(s.ext.validators[key], v)
}

// RegisterPermissionMode makes a permission mode acceptable for
// session.configure (default is always accepted).
func (s *Services) RegisterPermissionMode(mode string) {
	if mode == "" {
		return
	}
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	if s.ext.permModes == nil {
		s.ext.permModes = map[string]bool{}
	}
	s.ext.permModes[mode] = true
}

// PermissionModes lists the accepted permission modes.
func (s *Services) PermissionModes() []string {
	s.ext.mu.RLock()
	defer s.ext.mu.RUnlock()
	out := []string{PermissionModeDefault}
	for m := range s.ext.permModes {
		if m != PermissionModeDefault {
			out = append(out, m)
		}
	}
	sort.Strings(out[1:])
	return out
}

// registerCoreValidators installs the built-in validators of the core
// configuration keys.
func (s *Services) registerCoreValidators() {
	s.RegisterConfigValidator(ConfigPermissionMode, func(_ context.Context, _ *session.Session, v string) error {
		if v == "" || v == PermissionModeDefault {
			return nil
		}
		s.ext.mu.RLock()
		ok := s.ext.permModes[v]
		s.ext.mu.RUnlock()
		if !ok {
			return fmt.Errorf("unknown permission_mode %q (accepted: %s)", v, strings.Join(s.PermissionModes(), ", "))
		}
		return nil
	})
	s.RegisterConfigValidator(ConfigProvider, func(_ context.Context, _ *session.Session, v string) error {
		if v == "" {
			return nil
		}
		if _, err := s.provReg.Get(v); err != nil {
			return fmt.Errorf("unknown provider %q (configured: %s)", v, strings.Join(s.provReg.Names(), ", "))
		}
		return nil
	})
	s.RegisterConfigValidator(ConfigModel, func(_ context.Context, _ *session.Session, v string) error {
		if len(v) > 256 || strings.ContainsAny(v, "\n\r\t") {
			return fmt.Errorf("invalid model name")
		}
		return nil
	})
	s.RegisterConfigValidator(ConfigEffort, func(_ context.Context, _ *session.Session, v string) error {
		switch v {
		case "", "low", "medium", "high", "max":
			return nil
		}
		return fmt.Errorf("effort must be low|medium|high|max")
	})
	s.RegisterConfigValidator(ConfigSystemPrompt, func(_ context.Context, _ *session.Session, v string) error {
		if len(v) > maxSystemPrompt {
			return fmt.Errorf("system_prompt exceeds %d bytes", maxSystemPrompt)
		}
		return nil
	})
}

// SessionConfigure applies configuration changes to a session: every key
// must have a registered validator and every validator must accept. An
// empty value clears the key. The change is durable
// (session.config_changed {session_id, changed, by}) and takes effect
// from the next model call. Unchanged values are ignored; when nothing
// changes no event is written.
func (s *Services) SessionConfigure(ctx context.Context, sessionID string, changes map[string]string, by string) (*session.Session, error) {
	if len(changes) == 0 {
		return nil, fmt.Errorf("session.configure: no changes")
	}
	if _, err := s.SessionGet(ctx, sessionID); err != nil {
		return nil, err
	}
	if _, err := s.askActor(ctx, sessionID, cmdConfigure{changes: changes, by: by}); err != nil {
		return nil, err
	}
	return s.SessionGet(ctx, sessionID)
}

// ErrInvalidConfig marks a rejected configuration value.
var ErrInvalidConfig = errors.New("application: invalid configuration")

type cmdConfigure struct {
	changes map[string]string
	by      string
}

func (cmdConfigure) Type() string { return "session/configure" }

func (c cmdConfigure) run(ctx context.Context, a *sessionActor) (any, error) {
	s := a.svc
	sess, err := a.loadSession(ctx)
	if err != nil {
		return nil, err
	}
	if sess.Status.Terminal() {
		return nil, fmt.Errorf("%w: session %s is %s", ErrConflict, sess.ID, sess.Status)
	}
	keys := make([]string, 0, len(c.changes))
	for k := range c.changes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	s.ext.mu.RLock()
	validators := make(map[string][]ConfigValidator, len(keys))
	for _, k := range keys {
		validators[k] = s.ext.validators[k]
	}
	s.ext.mu.RUnlock()
	for _, k := range keys {
		vs := validators[k]
		if len(vs) == 0 {
			return nil, fmt.Errorf("%w: unknown configuration key %q", ErrInvalidConfig, k)
		}
		for _, v := range vs {
			if err := v(ctx, sess, c.changes[k]); err != nil {
				return nil, fmt.Errorf("%w: %s: %v", ErrInvalidConfig, k, err)
			}
		}
	}
	changed := map[string]any{}
	for _, k := range keys {
		v := c.changes[k]
		if sess.Config[k] == v {
			continue
		}
		if v == "" {
			if _, ok := sess.Config[k]; !ok {
				continue
			}
			delete(sess.Config, k)
		} else {
			sess.Config[k] = v
		}
		changed[k] = v
	}
	if len(changed) == 0 {
		return nil, nil
	}
	sess.Touch()
	by := c.by
	if by == "" {
		by = "system"
	}
	_, err = s.events.Commit(ctx, sess.ID, func(tx *sqlTx) error {
		return s.repos.Sessions.UpdateTx(ctx, tx, sess)
	}, evm(event.SessionConfigChanged, map[string]any{"session_id": sess.ID, "changed": changed, "by": by}))
	return nil, err
}
