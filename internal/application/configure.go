package application

import (
	"context"
	"errors"
	"fmt"
	"github.com/sxh-io/sxh/internal/settings"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/teammode"
	"github.com/sxh-io/sxh/internal/teams"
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
	// ConfigSystemPromptReplace ("true") makes system_prompt replace the
	// daemon's base instructions instead of preceding them (Claude
	// Code's --system-prompt); ConfigAppendSystemPrompt is added at the
	// end of the system prompt (--append-system-prompt). Feature
	// "system_prompt_flags".
	ConfigSystemPromptReplace = "system_prompt_replace"
	ConfigAppendSystemPrompt  = "append_system_prompt"
	// ConfigBetas is Claude Code's --betas: comma-separated Anthropic
	// beta feature names sent in the anthropic-beta header of the
	// session's requests to Anthropic providers. Feature "session_betas".
	ConfigBetas = "betas"
	// ConfigThinkingDisplay is Claude Code's --thinking-display:
	// "summarized" or "omitted", how a provider returns thinking
	// content. Feature "thinking_display".
	ConfigThinkingDisplay = "thinking_display"
	// ConfigSubagentAppendSystemPrompt is Claude Code's
	// --append-subagent-system-prompt: text added at the end of the
	// system prompt of every subagent below the session, at any depth.
	// Feature "subagent_system_prompt".
	ConfigSubagentAppendSystemPrompt = "subagent_append_system_prompt"
	// ConfigExcludeDynamic ("true") moves the per-machine lines of the
	// system prompt into the first user message (Claude Code's
	// --exclude-dynamic-system-prompt-sections). Feature
	// "exclude_dynamic_sections".
	ConfigExcludeDynamic = "exclude_dynamic_sections"
	// ConfigEntrypoint is how the session is driven: "cli" (the
	// terminal UI, the default) or "sdk-cli" (headless, -p), Claude
	// Code's cc_entrypoint. The system prompt's identity line and session
	// guidance follow it. Feature "session_entrypoint".
	ConfigEntrypoint = "entrypoint"
	// ConfigAgentPrompt ("subagent") marks a session whose system_prompt
	// is a subagent definition's prompt: it is sent in Claude Code's
	// subagent layout. Written at spawn (daemon-managed).
	ConfigAgentPrompt = "agent_prompt"
	// ConfigThinking is the session's thinking switch, Claude Code's
	// Alt+T (set_max_thinking_tokens null|0): "on" or "off" wins over
	// alwaysThinkingEnabled and MAX_THINKING_TOKENS for this session and
	// is never persisted; "" follows them. Feature "thinking_toggle".
	ConfigThinking = "thinking"
	// ConfigUltracode is the session's ultracode switch (Claude Code's
	// /effort ultracode, the effort slider's Tab): "true" or "false"
	// wins over the ultracode setting for this session and is never
	// persisted; "" follows the setting. Turning it on is refused while
	// dynamic workflows are off. Feature "ultracode_toggle".
	ConfigUltracode = "ultracode"
	// ConfigAlwaysDeliver is Claude Code's "Always deliver in this
	// session": messages crossSessionInbound "hold" would park reach the
	// model at once, from the user's other sessions ("local") or from
	// any sender ("anyone"); "" holds them. Feature
	// "session_always_deliver".
	ConfigAlwaysDeliver = "always_deliver"
)

// Values of ConfigEntrypoint and ConfigAgentPrompt.
const (
	EntrypointInteractive = "cli"
	EntrypointHeadless    = "sdk-cli"
	AgentPromptSubagent   = "subagent"
)

// PermissionModeDefault is the only permission mode accepted without a
// registered mode (the permissions workstream registers the others).
const PermissionModeDefault = "default"

// permissionModeManual is Claude Code's alias of the default mode
// (permissions.ModeManualAlias); session.configure and session.create
// take it and store "default".
const permissionModeManual = "manual"

// maxSystemPrompt bounds a configured system prompt.
const maxSystemPrompt = 64 << 10

// ConfigCheck is what a ConfigValidator sees: one key of a
// session.configure call plus the whole call, so validators can check
// keys against each other (a model against a provider changed in the
// same call). Everything in it is read-only.
type ConfigCheck struct {
	// Session is the session before the call.
	Session *session.Session
	// Key and Value are the key being validated; Value "" clears the
	// key (back to the daemon default).
	Key   string
	Value string
	// Pending is the full change set of this call (including Key).
	Pending map[string]string
	// Current is the session configuration before the call.
	Current map[string]string
	// ConfirmModelSwitch: the user confirmed this model switch after a
	// PreModelSwitch hook asked (session.configure confirm_model_switch);
	// the hooks do not run again.
	ConfirmModelSwitch bool
	// TypedModel: a user typed the model's name after /model
	// (session.configure typed_model). The default model is then not
	// exempt from availableModels, as in Claude Code.
	TypedModel bool
}

// ConfigureOptions are the options of SessionConfigureWith.
type ConfigureOptions struct {
	// ConfirmModelSwitch: see ConfigCheck.ConfirmModelSwitch.
	ConfirmModelSwitch bool
	// TypedModel: see ConfigCheck.TypedModel.
	TypedModel bool
}

// Effective returns the value key will have after the call: the pending
// value when the call changes it ("" when cleared), else the current one.
func (c ConfigCheck) Effective(key string) string {
	if v, ok := c.Pending[key]; ok {
		return v
	}
	return c.Current[key]
}

// ConfigValidator vets one configuration value of a session.configure
// call; returning an error rejects the whole call (nothing is applied).
type ConfigValidator func(ctx context.Context, c ConfigCheck) error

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

// DefaultEffortLevels are the effort levels accepted out of the box.
// Areas add levels with RegisterEffortLevel and restrict them per model
// with an effort validator (ConfigCheck.Effective(ConfigModel)).
var DefaultEffortLevels = []string{"low", "medium", "high", "xhigh", "max"}

// RegisterEffortLevel makes additional effort levels acceptable for
// session.configure.
func (s *Services) RegisterEffortLevel(levels ...string) {
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	for _, l := range levels {
		if l == "" || s.ext.effortSet[l] {
			continue
		}
		if s.ext.effortSet == nil {
			s.ext.effortSet = map[string]bool{}
		}
		s.ext.effortSet[l] = true
		s.ext.efforts = append(s.ext.efforts, l)
	}
}

// knownEffort reports a registered effort level.
func (s *Services) knownEffort(l string) bool {
	s.ext.mu.RLock()
	defer s.ext.mu.RUnlock()
	return s.ext.effortSet[l]
}

// EffortLevels lists the accepted effort levels in registration order
// (defaults first).
func (s *Services) EffortLevels() []string {
	s.ext.mu.RLock()
	defer s.ext.mu.RUnlock()
	return append([]string(nil), s.ext.efforts...)
}

// registerCoreValidators installs the built-in validators of the core
// configuration keys.
func (s *Services) registerCoreValidators() {
	s.RegisterEffortLevel(DefaultEffortLevels...)
	s.RegisterConfigValidator(ConfigPermissionMode, func(_ context.Context, c ConfigCheck) error {
		v := c.Value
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
	s.RegisterConfigValidator(ConfigProvider, func(_ context.Context, c ConfigCheck) error {
		if c.Value == "" {
			return nil
		}
		if _, err := s.provReg.Get(c.Value); err != nil {
			return fmt.Errorf("unknown provider %q (configured: %s)", c.Value, strings.Join(s.provReg.Names(), ", "))
		}
		return nil
	})
	s.RegisterConfigValidator(ConfigModel, func(_ context.Context, c ConfigCheck) error {
		if len(c.Value) > 256 || strings.ContainsAny(c.Value, "\n\r\t") {
			return fmt.Errorf("invalid model name")
		}
		return nil
	})
	s.RegisterConfigValidator(ConfigEffort, func(_ context.Context, c ConfigCheck) error {
		if c.Value == "" {
			return nil
		}
		s.ext.mu.RLock()
		ok := s.ext.effortSet[c.Value]
		s.ext.mu.RUnlock()
		if !ok {
			return fmt.Errorf("unknown effort %q (accepted: %s)", c.Value, strings.Join(s.EffortLevels(), "|"))
		}
		return nil
	})
	s.RegisterConfigValidator(ConfigSystemPrompt, func(_ context.Context, c ConfigCheck) error {
		if len(c.Value) > maxSystemPrompt {
			return fmt.Errorf("system_prompt exceeds %d bytes", maxSystemPrompt)
		}
		return nil
	})
	s.RegisterConfigValidator(ConfigAppendSystemPrompt, func(_ context.Context, c ConfigCheck) error {
		if len(c.Value) > maxSystemPrompt {
			return fmt.Errorf("append_system_prompt exceeds %d bytes", maxSystemPrompt)
		}
		return nil
	})
	s.RegisterConfigValidator(ConfigFastMode, validateFastMode)
	s.RegisterConfigValidator(ConfigFastModeModel, func(_ context.Context, c ConfigCheck) error {
		if len(c.Value) > 256 {
			return fmt.Errorf("fast_mode_model exceeds 256 bytes")
		}
		return nil
	})
	s.RegisterConfigValidator(ConfigBetas, func(_ context.Context, c ConfigCheck) error {
		if len(c.Value) > 4096 {
			return fmt.Errorf("betas exceeds 4096 bytes")
		}
		for _, b := range splitList(c.Value) {
			for _, r := range b {
				if !(r == '-' || r == '_' || r == '.' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
					return fmt.Errorf("betas: %q is not a beta name", b)
				}
			}
		}
		return nil
	})
	s.RegisterConfigValidator(ConfigSubagentAppendSystemPrompt, func(_ context.Context, c ConfigCheck) error {
		if len(c.Value) > maxSystemPrompt {
			return fmt.Errorf("subagent_append_system_prompt exceeds %d bytes", maxSystemPrompt)
		}
		return nil
	})
	s.RegisterConfigValidator(ConfigExcludeDynamic, func(_ context.Context, c ConfigCheck) error {
		switch c.Value {
		case "", "true", "false":
			return nil
		}
		return fmt.Errorf(`exclude_dynamic_sections must be "true" or "false"`)
	})
	s.RegisterConfigValidator(ConfigRestrictPersonal, validateRestrictPersonal)
	s.RegisterConfigValidator(ConfigPersonalConfigFix, validatePersonalFix)
	s.RegisterConfigValidator(ConfigPersonalHooksOff, validatePersonalHooksOff)
	s.RegisterConfigValidator(ConfigEntrypoint, func(_ context.Context, c ConfigCheck) error {
		switch c.Value {
		case "", EntrypointInteractive, EntrypointHeadless:
			return nil
		}
		return fmt.Errorf(`entrypoint must be "cli" or "sdk-cli"`)
	})
	s.RegisterConfigValidator(ConfigThinkingDisplay, func(_ context.Context, c ConfigCheck) error {
		switch c.Value {
		case "", "summarized", "omitted", "highlights", "updates":
			// "updates": set by the launcher for -p with stream-json
			// output (Claude Code's display there).
			return nil
		}
		return fmt.Errorf(`thinking_display must be "summarized", "omitted" or "highlights"`)
	})
	s.RegisterConfigValidator(ConfigThinking, func(_ context.Context, c ConfigCheck) error {
		switch c.Value {
		case "", "on", "off":
			return nil
		}
		return fmt.Errorf(`thinking must be "on" or "off"`)
	})
	s.RegisterConfigValidator(ConfigUltracode, func(ctx context.Context, c ConfigCheck) error {
		switch c.Value {
		case "", "false":
			return nil
		case "true":
			if m := s.Workflows(); m != nil && c.Session != nil {
				if m.workflowsOff(m.s.sessionSettings(ctx, c.Session.ID, c.Session.WorkspacePath)) != "" {
					return fmt.Errorf("Ultracode needs dynamic workflows turned on (see /config)")
				}
			}
			return nil
		}
		return fmt.Errorf(`ultracode must be "true" or "false"`)
	})
	s.RegisterConfigValidator(ConfigAlwaysDeliver, func(_ context.Context, c ConfigCheck) error {
		switch c.Value {
		case "", "local", "anyone":
			return nil
		}
		return fmt.Errorf(`always_deliver must be "local" or "anyone"`)
	})
	s.RegisterConfigValidator(ConfigBackground, func(_ context.Context, c ConfigCheck) error {
		switch c.Value {
		case "", "true", "false":
			return nil
		}
		return fmt.Errorf(`background must be "true" or "false"`)
	})
	s.RegisterConfigValidator(ConfigBgIsolation, func(_ context.Context, c ConfigCheck) error {
		switch c.Value {
		case "", "worktree", "none":
			return nil
		}
		return fmt.Errorf(`bg_isolation must be "worktree" or "none"`)
	})
	s.RegisterConfigValidator(ConfigAPIKeyFingerprint, func(_ context.Context, c ConfigCheck) error {
		// Clients may only clear it (--allow-account-switch); the
		// next turn records the current key's.
		if c.Value != "" {
			return fmt.Errorf("api_key_fp can only be cleared")
		}
		return nil
	})
	s.RegisterConfigValidator(ConfigSystemPromptReplace, func(_ context.Context, c ConfigCheck) error {
		switch c.Value {
		case "", "true", "false":
			return nil
		}
		return fmt.Errorf(`system_prompt_replace must be "true" or "false"`)
	})
}

// SessionConfigure applies configuration changes to a session: every key
// must have a registered validator and every validator must accept. An
// empty value clears the key. The change is durable
// (session.config_changed {session_id, changed, by}) and takes effect
// from the next model call. Unchanged values are ignored; when nothing
// changes no event is written.
func (s *Services) SessionConfigure(ctx context.Context, sessionID string, changes map[string]string, by string) (*session.Session, error) {
	return s.SessionConfigureWith(ctx, sessionID, changes, by, ConfigureOptions{})
}

// daemonConfigKeys are the session config keys only sxh-daemon writes
// after a session's creation (sessionConfigureDaemon).
var daemonConfigKeys = map[string]bool{teammode.KeyOwn: true, teammode.KeyPicked: true, teammode.KeyLead: true}

// sessionConfigureDaemon is SessionConfigure for sxh-daemon's own
// changes: the daemon-managed keys are accepted; the other keys are
// validated as a client's.
func (s *Services) sessionConfigureDaemon(ctx context.Context, sessionID string, changes map[string]string, by string) error {
	if len(changes) == 0 {
		return nil
	}
	_, err := s.askActor(ctx, sessionID, cmdConfigure{changes: changes, by: by, daemon: true})
	return err
}

// SessionConfigureWith is SessionConfigure with options.
func (s *Services) SessionConfigureWith(ctx context.Context, sessionID string, changes map[string]string, by string, opts ConfigureOptions) (*session.Session, error) {
	if len(changes) == 0 {
		return nil, fmt.Errorf("session.configure: no changes")
	}
	if changes[ConfigPermissionMode] == permissionModeManual {
		// Claude Code's second name of the default mode.
		normal := make(map[string]string, len(changes))
		for k, v := range changes {
			normal[k] = v
		}
		normal[ConfigPermissionMode] = PermissionModeDefault
		changes = normal
	}
	before, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	changes = s.rewriteConfig(ctx, before, changes)
	cmd := cmdConfigure{changes: changes, by: by, confirm: opts.ConfirmModelSwitch, typed: opts.TypedModel}
	cmd.caller, cmd.hasCaller = CallerFrom(ctx)
	if _, err := s.askActor(ctx, sessionID, cmd); err != nil {
		return nil, err
	}
	after, err := s.SessionGet(ctx, sessionID)
	if err == nil {
		s.flagScopeChanged(ctx, before, after, by) // settings.changed (profiles.go)
	}
	return after, err
}

// ConfigRewriter completes the change set of a session.configure call
// before it is validated: a model reference that names a provider
// ("provider/model") becomes the two keys. It may add and change keys of
// changes, a private copy.
type ConfigRewriter func(ctx context.Context, sess *session.Session, changes map[string]string)

// RegisterConfigRewriter adds a rewriter; they run in registration order.
func (s *Services) RegisterConfigRewriter(r ConfigRewriter) {
	if r == nil {
		return
	}
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.rewriters = append(s.ext.rewriters, r)
}

func (s *Services) rewriteConfig(ctx context.Context, sess *session.Session, changes map[string]string) map[string]string {
	s.ext.mu.RLock()
	rs := append([]ConfigRewriter(nil), s.ext.rewriters...)
	s.ext.mu.RUnlock()
	if len(rs) == 0 {
		return changes
	}
	out := make(map[string]string, len(changes)+1)
	for k, v := range changes {
		out[k] = v
	}
	for _, r := range rs {
		r(ctx, sess, out)
	}
	return out
}

// ConfigKeys lists the configuration keys accepted by session.configure
// (every key with a registered validator), sorted.
func (s *Services) ConfigKeys() []string {
	s.ext.mu.RLock()
	defer s.ext.mu.RUnlock()
	out := make([]string, 0, len(s.ext.validators))
	for k := range s.ext.validators {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ErrInvalidConfig marks a rejected configuration value.
var ErrInvalidConfig = errors.New("application: invalid configuration")

type cmdConfigure struct {
	changes map[string]string
	by      string
	confirm bool
	typed   bool // the model was typed after /model
	// caller travels with the command: validators run on the session
	// actor, whose context does not carry the request's values.
	caller    Caller
	hasCaller bool
	// daemon: sxh-daemon's own change; it may write the daemon-managed
	// keys (daemonConfigKeys), which no client can set.
	daemon bool
}

func (cmdConfigure) Type() string { return "session/configure" }

func (c cmdConfigure) run(ctx context.Context, a *sessionActor) (any, error) {
	s := a.svc
	if c.hasCaller {
		ctx = WithCaller(ctx, c.caller)
	}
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
	// Validators get copies: a validator cannot alter the call or the
	// session through the maps it is shown.
	pending := make(map[string]string, len(c.changes))
	for k, v := range c.changes {
		pending[k] = v
	}
	current := make(map[string]string, len(sess.Config))
	for k, v := range sess.Config {
		current[k] = v
	}
	for _, k := range keys {
		vs := validators[k]
		if c.daemon && daemonConfigKeys[k] {
			continue
		}
		if len(vs) == 0 {
			return nil, fmt.Errorf("%w: unknown configuration key %q", ErrInvalidConfig, k)
		}
		check := ConfigCheck{Session: sess, Key: k, Value: c.changes[k], Pending: pending, Current: current, ConfirmModelSwitch: c.confirm, TypedModel: c.typed}
		for _, v := range vs {
			if err := v(ctx, check); err != nil {
				// %w twice: callers detect ErrInvalidConfig, and a
				// validator's CodedError keeps its protocol code.
				return nil, fmt.Errorf("%w: %s: %w", ErrInvalidConfig, k, err)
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
		if k == ConfigSettings || k == ConfigManagedSettings {
			// The event is durable and readable by observers: variable
			// names only (as shell.env_changed).
			changed[k], _ = settings.RedactEnv(v)
		}
	}
	if _, model := changed[ConfigModel]; model && sess.Config[ConfigPermissionMode] == string(permissions.ModeAuto) && s.autoStartNotForModel(ctx, sess) {
		// The new model has no auto mode: the session goes on in manual
		// mode (Claude Code 2.1.358, live: --model claude-haiku-4-5
		// starts in manual mode).
		sess.Config[ConfigPermissionMode] = string(permissions.ModeDefault)
		changed[ConfigPermissionMode] = string(permissions.ModeDefault)
	}
	if mode, ok := changed[ConfigPermissionMode].(string); ok && sess.Config[ConfigTeammate] != "" && c.by != teams.LeadName {
		// A teammate's mode a person (or the teammate) changes becomes
		// its own mode; the mode in force may be its lead's
		// (agents_team_mode.go).
		mode = teammateModePicked(sess.Config, current[ConfigPermissionMode], mode, changed)
	}
	if mode, ok := changed[ConfigPermissionMode].(string); ok && mode != "" {
		if parsed, err := permissions.ParseMode(mode); err == nil {
			permissions.ModeSideEffects(sess.Config, parsed, c.by, changed)
			permissions.NotePlanExit(sess.Config, current[ConfigPermissionMode], parsed, changed)
		}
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
	if m := s.settingsMod(); m != nil && err == nil {
		m.selectionSaved(changed)
	}
	return nil, err
}

// splitList splits a comma- or space-separated list, dropping empty
// entries.
func splitList(v string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
		out = append(out, f)
	}
	return out
}
