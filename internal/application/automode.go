package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os/user"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/permissions/automode"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/settings"
)

// The auto mode module wires the "auto" permission mode
// (docs/protocol/permissions.md "Auto mode", PERM-23..27): the
// classifier the permissions service asks in place of the user, its
// configuration (auto_mode, the autoMode.* settings keys), the switch
// that turns the mode off, the start mode of interactive sessions and
// the system-prompt section of a session in auto mode.

// AutoModeModuleName is the module's name.
const AutoModeModuleName = "automode"

func init() {
	RegisterModule(AutoModeModuleName, func() Module { return &AutoModeModule{} })
}

// AutoModeModule is the application side of the auto permission mode.
type AutoModeModule struct {
	s *Services
	// complete replaces the model call (tests).
	complete func(ctx context.Context, sess *session.Session, system, user string, maxTokens int) (text, model string, err error)
}

func (*AutoModeModule) Name() string { return AutoModeModuleName }

func (m *AutoModeModule) Init(s *Services) error {
	m.s = s
	s.perms.SetClassifier(m.classify)
	s.perms.SetAutoSettings(m.settings)
	s.RegisterConfigValidator(ConfigPermissionMode, m.validateMode)
	s.AddHooks(&agent.Hooks{ContextBuilders: []agent.ContextBuilder{m.context}})
	return nil
}

func (*AutoModeModule) Recover(context.Context) error { return nil }
func (*AutoModeModule) Close(context.Context) error   { return nil }

func (s *Services) autoMode() *AutoModeModule {
	m, _ := s.Module(AutoModeModuleName).(*AutoModeModule)
	return m
}

// AutoModeInstructions is the system-prompt section of a session in auto
// mode. It makes the points of Claude Code's "Auto Mode Active" reminder.
const AutoModeInstructions = `Auto mode is active. The user chose to let you work without permission prompts: a classifier reviews your tool calls instead, runs the lower-risk ones and blocks the rest.
- Start working right away. Make reasonable assumptions for routine decisions instead of stopping to ask; the user can correct the course at any time.
- Prefer doing the work over planning it. Do not enter plan mode unless the user asks for a plan.
- Auto mode is not a license to destroy. Deleting data, rewriting history, changing shared or production systems and similar hard-to-undo actions still need the user's explicit request.
- Do not send data, code or secrets to places the user did not name.
- When a tool call is blocked, do not work around the block. Continue with what does not depend on it, and tell the user what you needed and why.`

// context adds AutoModeInstructions while the session is in auto mode.
func (m *AutoModeModule) context(ctx context.Context, info agent.TurnInfo) (string, error) {
	mode, _, err := m.s.PermissionMode(ctx, info.SessionID)
	if err != nil || mode != permissions.ModeAuto {
		return "", nil
	}
	return AutoModeInstructions, nil
}

// MetaInteractive marks, in a session's metadata, a session an
// interactive client created (session.create {interactive: true}).
const MetaInteractive = "interactive"

// settings implements permissions.AutoSettingsFunc.
func (m *AutoModeModule) settings(ctx context.Context, sess *session.Session) permissions.AutoSettings {
	c := m.s.cfg
	as := permissions.AutoSettings{ClassifyAllShell: c.AutoMode.ClassifyAllShell}
	if c.Permissions.DisableAutoMode {
		as.Disabled, as.Source = true, "the daemon configuration (permissions.disable_auto_mode)"
	}
	planSetting, defMode := c.AutoMode.PlanUsesAuto(), c.Permissions.DefaultMode
	if sm := m.s.settingsMod(); sm != nil {
		snap := sm.sessionSnapshot(ctx, sess.ID, sess.WorkspacePath)
		if d, scope := snap.String(settings.KeyDisableAuto); d == "disable" && !as.Disabled {
			as.Disabled, as.Source = true, fmt.Sprintf("the %s settings (permissions.disableAutoMode)", scope)
		}
		// Both switches only tighten: any scope turns the stricter
		// behaviour on (Claude Code marks classifyAllShell restrictive
		// and reads useAutoModeDuringPlan as "no scope says false").
		as.ClassifyAllShell = as.ClassifyAllShell || snap.AnyBool(settings.KeyAutoClassifyAll, true)
		planSetting = planSetting && !snap.AnyBool(settings.KeyAutoDuringPlan, false)
		if mode, scope := snap.String(settings.KeyDefaultMode); mode != "" && scope != settings.ScopeSystem {
			defMode = mode
		}
	}
	// Plan mode uses the classifier where auto mode is the way the
	// session works by default: the default mode is auto or plan, or
	// nothing is configured and an interactive client created the
	// session (its built-in start mode is auto).
	autoByDefault := defMode == string(permissions.ModeAuto) || defMode == string(permissions.ModePlan) ||
		(defMode == "" && sess.Metadata[MetaInteractive] == "true")
	as.PlanAuto = planSetting && autoByDefault && !as.Disabled
	return as
}

// AutoModeAvailable reports whether a session may run in auto mode, and
// what turns it off otherwise.
func (s *Services) AutoModeAvailable(ctx context.Context, sess *session.Session) (bool, string) {
	as := s.perms.AutoSettingsFor(ctx, sess)
	return !as.Disabled, as.Source
}

// validateMode refuses the auto mode where it is turned off.
func (m *AutoModeModule) validateMode(ctx context.Context, c ConfigCheck) error {
	if c.Value != string(permissions.ModeAuto) || c.Session == nil {
		return nil
	}
	if ok, source := m.s.AutoModeAvailable(ctx, c.Session); !ok {
		return NewCodedError(codeDenied, "denied", "auto mode is disabled by "+source)
	}
	return nil
}

// interactiveStartMode returns the permission mode a new session of an
// interactive client starts in when nothing chose one: "auto", as in
// Claude Code, unless a default mode is configured (permissions.default_mode,
// settings permissions.defaultMode) or auto mode is turned off. "" keeps
// the daemon's default.
func (s *Services) interactiveStartMode(ctx context.Context, sess *session.Session) string {
	if s.autoMode() == nil || s.cfg.Permissions.DefaultMode != "" || s.cfg.Permissions.DisableAutoMode ||
		sess.Config[ConfigPermissionMode] != "" || sess.ParentSessionID != "" {
		return ""
	}
	if sm := s.settingsMod(); sm != nil {
		// The session is not stored yet: its flag scope is read from
		// the configuration it is created with.
		snap := sm.store.SnapshotFor(settings.Request{
			Workspace: sess.WorkspacePath, Trusted: sm.trusted(ctx, sess.WorkspacePath),
			Profile: sess.Config[ConfigProfile], Inline: sess.Config[ConfigSettings], Sources: sess.Config[ConfigSettingSources],
		})
		if mode, scope := snap.String(settings.KeyDefaultMode); mode != "" && scope != settings.ScopeSystem {
			return ""
		}
		if d, _ := snap.String(settings.KeyDisableAuto); d == "disable" {
			return ""
		}
	}
	return string(permissions.ModeAuto)
}

// AutoModeRules returns the classifier rules of a session: the
// daemon configuration (auto_mode), replaced list by list by the
// autoMode.* settings of the scopes that may set them.
func (s *Services) AutoModeRules(ctx context.Context, sess *session.Session) automode.Rules {
	c := s.cfg.AutoMode
	r := automode.Rules{Allow: c.Allow, SoftDeny: c.SoftDeny, HardDeny: c.HardDeny, Environment: c.Environment}
	sm := s.settingsMod()
	if sm == nil || sess == nil {
		return r
	}
	snap := sm.sessionSnapshot(ctx, sess.ID, sess.WorkspacePath)
	for key, dst := range map[string]*[]string{
		settings.KeyAutoAllow: &r.Allow, settings.KeyAutoSoftDeny: &r.SoftDeny,
		settings.KeyAutoHardDeny: &r.HardDeny, settings.KeyAutoEnvironment: &r.Environment,
	} {
		if list, set := snap.StringsFrom(key, settings.AutoModeScopes); set {
			*dst = list
		}
	}
	return r
}

// AutoModeView is the auto mode state permission.rules.list reports.
type AutoModeView struct {
	// Available is false when auto mode is turned off; DisabledBy names
	// what turns it off.
	Available  bool
	DisabledBy string
	// ClassifyAllShell and PlanUsesAuto are the effective switches of
	// this session.
	ClassifyAllShell bool
	PlanUsesAuto     bool
	// Rules are the classifier's rule lists in use ("$defaults"
	// resolved); Custom says whether any list is configured.
	Rules  automode.Rules
	Custom bool
	// Provider and Model are the configured classifier model ("" = the
	// session's).
	Provider string
	Model    string
}

// AutoModeState returns the auto mode state of a session.
func (s *Services) AutoModeState(ctx context.Context, sess *session.Session) AutoModeView {
	as := s.perms.AutoSettingsFor(ctx, sess)
	rules := s.AutoModeRules(ctx, sess)
	return AutoModeView{
		Available: !as.Disabled && s.autoMode() != nil, DisabledBy: as.Source,
		ClassifyAllShell: as.ClassifyAllShell, PlanUsesAuto: as.PlanAuto,
		Rules: rules.Resolve(), Custom: rules.Custom(),
		Provider: s.cfg.AutoMode.Provider, Model: s.cfg.AutoMode.Model,
	}
}

// classify implements permissions.ClassifyFunc: it reviews one tool call
// with the session's model (or the configured classifier model).
func (m *AutoModeModule) classify(ctx context.Context, req permissions.ClassifyRequest) (permissions.ClassifyResult, error) {
	sess, err := m.s.SessionGet(ctx, req.Check.SessionID)
	if err != nil {
		return permissions.ClassifyResult{}, err
	}
	timeout := m.s.cfg.AutoMode.Timeout.D()
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	history, err := m.transcript(cctx, sess, req.Check.CallID)
	if err != nil {
		return permissions.ClassifyResult{}, fmt.Errorf("auto mode: transcript: %w", err)
	}
	creq := automode.Request{
		Rules: m.s.AutoModeRules(cctx, sess),
		Context: automode.Context{
			User: userName(), WorkingDirs: workingDirs(sess, req.Check.WorkingDirs),
			DenyRules: m.denyRules(cctx, sess), SubAgent: sess.ParentSessionID != "",
		},
		History: history,
		Action:  actionEntry(req.Check.Tool, req.Check.Resource, req.Check.Input, req.Query.Effects),
	}
	start := time.Now()
	res, err := automode.Classify(cctx, func(c context.Context, system, user string, max int) (string, string, error) {
		return m.completeFor(c, sess, system, user, max)
	}, creq)
	if err != nil {
		slog.Warn("auto mode: no verdict", "session_id", sess.ID, "tool", req.Check.Tool, "model", res.Model, "error", err)
		return permissions.ClassifyResult{Model: res.Model, CallFailed: errors.Is(err, automode.ErrCall)}, err
	}
	slog.Debug("auto mode: verdict", "session_id", sess.ID, "tool", req.Check.Tool, "block", res.Block,
		"category", res.Category, "stage", res.Stage, "model", res.Model, "elapsed", time.Since(start))
	return permissions.ClassifyResult{Block: res.Block, Reason: res.Reason, Category: res.Category, Stage: res.Stage, Model: res.Model}, nil
}

// completeFor makes one classifier model call for a session.
func (m *AutoModeModule) completeFor(ctx context.Context, sess *session.Session, system, user string, maxTokens int) (string, string, error) {
	if m.complete != nil {
		return m.complete(ctx, sess, system, user, maxTokens)
	}
	ms, err := m.s.modelSettings(sess)
	if err != nil {
		return "", "", err
	}
	c := m.s.cfg.AutoMode
	if c.Provider != "" {
		prov, err := m.s.provReg.Get(c.Provider)
		if err != nil {
			return "", "", fmt.Errorf("auto_mode.provider: %w", err)
		}
		ms.Provider, ms.ProviderName, ms.Model = prov, c.Provider, m.s.providerModel(c.Provider)
	}
	if c.Model != "" {
		ms.Model = c.Model
	}
	ctx = m.s.WithSessionEnv(ctx, sess) // the project's settings env (NET-23)
	text, err := completeText(ctx, ms.Provider, providers.Request{
		Model: ms.Model, System: system, MaxTokens: maxTokens,
		Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: user}}}},
	})
	return text, ms.Model, err
}

func userName() string {
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return ""
}

func workingDirs(sess *session.Session, dirs []string) []string {
	out := []string{sess.WorkspacePath}
	for _, d := range dirs {
		if d != "" && d != sess.WorkspacePath {
			out = append(out, d)
		}
	}
	return out
}

// denyRules lists the session's settings deny rules as written.
func (m *AutoModeModule) denyRules(ctx context.Context, sess *session.Session) []string {
	rs, _, err := m.s.perms.RuleSetFor(ctx, m.s.db.SQL(), sess.ID, sess.WorkspacePath)
	if err != nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, r := range rs.Settings {
		if r.Effect == permissions.Deny && r.Text != "" && !seen[r.Text] {
			seen[r.Text] = true
			out = append(out, r.Text)
		}
	}
	return out
}

// actionEntry renders a tool call for the classifier: a shell command as
// its text, any other call as its JSON input.
func actionEntry(tool, resource string, input json.RawMessage, effects []string) automode.Entry {
	e := automode.Entry{Tool: tool, Input: resource}
	shell := false
	for _, fx := range effects {
		shell = shell || fx == permissions.EffectClassShell
	}
	if !shell && len(input) > 0 && json.Valid(input) {
		e.Input = string(input)
	}
	return e
}

// autoTranscriptItems bounds the conversation items read for one review.
const autoTranscriptItems = 600

// transcript builds the classifier's view of a session: what the user
// typed and the tool calls the agent made, oldest first, without the
// call under review. The agent's prose and the tool results are left
// out (they are not evidence of what the user wants).
func (m *AutoModeModule) transcript(ctx context.Context, sess *session.Session, callID string) ([]automode.Entry, error) {
	var maxSeq int64
	if err := m.s.db.SQL().QueryRowContext(ctx,
		`SELECT COALESCE(MAX(seq), 0) FROM conversation_items WHERE session_id=?`, sess.ID).Scan(&maxSeq); err != nil {
		return nil, err
	}
	after := max(maxSeq-autoTranscriptItems, 0)
	items, err := m.s.ConversationList(ctx, sess.ID, after, autoTranscriptItems)
	if err != nil {
		return nil, err
	}
	sources := map[string]string{} // turn id -> source
	sourceOf := func(turnID string) string {
		if src, ok := sources[turnID]; ok {
			return src
		}
		src := ""
		if tr, err := m.s.repos.Turns.GetTx(ctx, m.s.db.SQL(), turnID); err == nil {
			src = tr.Metadata[turn.MetaSource]
		}
		sources[turnID] = src
		return src
	}
	var out []automode.Entry
	if after > 0 {
		out = append(out, automode.Entry{Role: automode.RoleMeta, Text: "the earlier part of the session was left out"})
	}
	for _, it := range items {
		var c struct {
			Text      string          `json:"text"`
			CallID    string          `json:"call_id"`
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
			Source    string          `json:"source"`
			Trigger   string          `json:"trigger"`
			Retry     *RetryGrant     `json:"retry"`
			Command   *struct {
				Name string `json:"name"`
				Args string `json:"args"`
			} `json:"slash_command"`
		}
		if json.Unmarshal(it.Content, &c) != nil {
			continue
		}
		switch it.Type {
		case ItemLocalCommand:
			// A retry grant of /permissions is the user's word (only
			// PermissionBlockedRetry writes one); other client command
			// records say nothing about what the agent may do.
			if c.Retry != nil && c.Retry.Text != "" {
				out = append(out, automode.Entry{Role: automode.RoleUser, Text: c.Retry.Text})
			}
		case conversation.UserMessage:
			if c.Trigger == TriggerPermissionRetry && c.Source == SourceSystem && c.Retry != nil {
				out = append(out, automode.Entry{Role: automode.RoleUser, Text: c.Text})
				continue
			}
			text := c.Text
			if c.Command != nil && c.Command.Name != "" {
				text = strings.TrimSpace("/" + c.Command.Name + " " + c.Command.Args)
			}
			if strings.TrimSpace(text) == "" {
				continue
			}
			src := c.Source
			if src == "" {
				src = sourceOf(it.TurnID)
			}
			switch {
			case src != "" && src != SourceUser:
				// A monitor, a schedule, a message of another agent, a
				// task notification: input nobody typed here.
				out = append(out, automode.Entry{Role: automode.RoleMeta, Text: "input from " + src + ", not typed by the user: " + text})
			case sess.ParentSessionID != "":
				out = append(out, automode.Entry{Role: automode.RoleDelegator, Text: text})
			default:
				out = append(out, automode.Entry{Role: automode.RoleUser, Text: text})
			}
		case conversation.ToolCall:
			if c.Name == "" || (callID != "" && c.CallID == callID) {
				continue
			}
			e := automode.Entry{Tool: c.Name, Input: string(c.Arguments)}
			var args struct {
				Command string `json:"command"`
			}
			if c.Name == "execute_shell" && json.Unmarshal(c.Arguments, &args) == nil && args.Command != "" {
				e.Input = args.Command
			}
			out = append(out, e)
		}
	}
	return out, nil
}
