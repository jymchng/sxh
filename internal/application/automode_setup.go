package application

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/automodesetup"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/permissions/automode"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/toolnames"
)

// /auto-mode-setup (Claude Code 2.1.339's "Teach auto mode about your
// environment"): the daemon scans the project, the user's settings and
// the recorded sessions, asks the session's model for a proposal, and
// writes an accepted one to autoMode of the user settings. The engine is
// internal/automodesetup; this file gives it the daemon's parts.

// UsagePurposeAutoModeSetup marks the usage.recorded events of the
// proposal call.
const UsagePurposeAutoModeSetup = "auto_mode_setup"

// AutoModeSetupCommand is the command the "Saved to" line points at.
const AutoModeSetupCommand = "sxh auto-mode config"

// autoSetupRuns holds the cancel function of the scan a session runs.
var autoSetupRuns sync.Map // session id -> context.CancelFunc

// AutoModeSetupStatus says whether the setup can run for a session.
type AutoModeSetupStatus struct {
	// Available: auto mode is not turned off for the session.
	Available bool `json:"available"`
	// HasExisting: the user settings already hold autoMode entries.
	HasExisting bool `json:"has_existing"`
	// Running: a scan of this session is in progress.
	Running bool `json:"running"`
	// HasEnvironment: some settings scope auto mode reads sets
	// autoMode.environment.
	HasEnvironment bool `json:"has_environment"`
}

func (s *Services) userSettingsFile() string {
	if sm := s.settingsMod(); sm != nil {
		return sm.store.Paths().User
	}
	return ""
}

// AutoModeSetupStatus reports the state the setup dialog starts from.
func (s *Services) AutoModeSetupStatus(ctx context.Context, sessionID string) (AutoModeSetupStatus, error) {
	var st AutoModeSetupStatus
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return st, err
	}
	st.Available, _ = s.AutoModeAvailable(ctx, sess)
	_, st.Running = autoSetupRuns.Load(sessionID)
	st.HasEnvironment = len(s.AutoModeRules(ctx, sess).Environment) > 0
	if file := s.userSettingsFile(); file != "" {
		if raw, ok, err := settings.Member(file, "autoMode"); err == nil && ok {
			var block map[string]json.RawMessage
			if json.Unmarshal(raw, &block) == nil {
				for _, k := range []string{"environment", "allow", "soft_deny", "hard_deny"} {
					var list []json.RawMessage
					if json.Unmarshal(block[k], &list) == nil && len(list) > 0 {
						st.HasExisting = true
					}
				}
			}
		}
	}
	return st, nil
}

// AutoModeSetupEnv are the client's environment variables the shell
// history scan looks at.
type AutoModeSetupEnv struct {
	HistFile    string `json:"histfile,omitempty"`
	XDGDataHome string `json:"xdg_data_home,omitempty"`
	AppData     string `json:"appdata,omitempty"`
}

// autoSetupSessions reads the recorded sessions for the scan.
type autoSetupSessions struct{ s *Services }

func (a autoSetupSessions) Sessions(ctx context.Context, dir string, limit int) ([]automodesetup.SessionRef, error) {
	// Subagent sessions repeat their parent's project; ask for more and
	// leave them out.
	list, err := a.s.SessionListFiltered(ctx, SessionFilter{WorkspacePath: dir, Limit: limit * 4})
	if err != nil {
		return nil, err
	}
	var out []automodesetup.SessionRef
	for _, sess := range list {
		if session.Kind(sess.Kind) == session.KindSubagent || len(out) >= limit {
			continue
		}
		out = append(out, automodesetup.SessionRef{ID: sess.ID, Dir: sess.WorkspacePath, Updated: sess.UpdatedAt})
	}
	return out, nil
}

func (a autoSetupSessions) Usage(ctx context.Context, id string) (automodesetup.SessionUsage, error) {
	var u automodesetup.SessionUsage
	items, err := a.s.ConversationList(ctx, id, 0, 0)
	if err != nil {
		return u, err
	}
	for _, it := range items {
		switch it.Type {
		case conversation.ToolCall:
			var c struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			var args struct {
				Command string `json:"command"`
			}
			if it.Decode(&c) == nil && toolnames.Current(c.Name) == toolnames.Bash &&
				json.Unmarshal(toolnames.CurrentInput(c.Name, c.Arguments), &args) == nil && args.Command != "" {
				u.Commands = append(u.Commands, args.Command)
			}
		case conversation.ToolResult:
			if strings.Contains(string(it.Content), "auto mode classifier") {
				var c struct {
					Output json.RawMessage `json:"output"`
				}
				if it.Decode(&c) == nil {
					var text string
					if json.Unmarshal(c.Output, &text) != nil {
						text = string(c.Output)
					}
					u.Denials = append(u.Denials, text)
				}
			}
		}
	}
	return u, nil
}

// autoSetupReadDenied returns the check of the permissions.deny rules
// on reads, for the scan's optional sources.
func (s *Services) autoSetupReadDenied(snap *settings.Snapshot, workspace, home string) func(string) bool {
	var rules []permissions.PolicyRule
	if snap != nil {
		rc := permissions.RuleContext{WorkspaceRoot: workspace, Home: home}
		for _, text := range snap.Strings(settings.KeyDeny) {
			rs, err := permissions.ParseRule(text, permissions.Deny, rc)
			if err != nil {
				continue
			}
			for _, r := range rs {
				if ok, _ := path.Match(r.ToolPattern, toolnames.Read); ok {
					rules = append(rules, r)
				}
			}
		}
	}
	return func(p string) bool {
		for _, r := range rules {
			if r.ResourcePattern == "" || r.Match == permissions.MatchPath && permissions.MatchPathRule(r.ResourcePattern, workspace, p) {
				return true
			}
		}
		return false
	}
}

func autoSetupRuleParts(rule string) (kind, content string) {
	tool, spec, err := permissions.SplitRule(rule)
	if err != nil {
		return "", ""
	}
	switch tool {
	case toolnames.Bash:
		return "bash", spec
	case "PowerShell":
		return "powershell", spec
	case toolnames.Read:
		return "read", spec
	}
	return "", ""
}

func (s *Services) autoSetupDeps(ctx context.Context, sess *session.Session, env AutoModeSetupEnv) automodesetup.Deps {
	home, _ := os.UserHomeDir()
	var snap *settings.Snapshot
	classifyAll := s.cfg.AutoMode.ClassifyAllShell
	if sm := s.settingsMod(); sm != nil {
		snap = sm.sessionSnapshot(ctx, sess.ID, sess.WorkspacePath)
		if v, set := snap.Bool(settings.KeyAutoClassifyAll); set && v {
			classifyAll = true
		}
	}
	rc := permissions.RuleContext{WorkspaceRoot: sess.WorkspacePath, Home: home}
	def := automode.Defaults()
	offline := false
	if v := strings.ToLower(strings.TrimSpace(envx.Get("SXH_DISABLE_NONESSENTIAL_TRAFFIC"))); v != "" && v != "0" && v != "false" && v != "no" && v != "off" {
		offline = true
	}
	return automodesetup.Deps{
		Home: home, ConfigHome: sxhhome.Dir(),
		HistFile: env.HistFile, XDGDataHome: env.XDGDataHome, AppData: env.AppData,
		UserSettingsPath:   s.userSettingsFile(),
		ProjectSettingsDir: settings.ProjectDir,
		ReadDenied:         s.autoSetupReadDenied(snap, sess.WorkspacePath, home),
		Sessions:           autoSetupSessions{s},
		Shipped:            automodesetup.RuleDefaults{Allow: def.Allow, SoftDeny: def.SoftDeny, HardDeny: def.HardDeny, Environment: def.Environment},
		Bypassing: func(rule string) bool {
			rs, err := permissions.ParseRule(rule, permissions.Allow, rc)
			if err != nil {
				return false
			}
			for _, r := range rs {
				if permissions.OffInAutoMode(r, false) {
					return true
				}
			}
			return false
		},
		RuleParts:        autoSetupRuleParts,
		ClassifyAllShell: classifyAll,
		NoExternalCalls:  offline,
	}
}

// autoSetupModels returns the models of the proposal call: the model of
// auto mode's own checks when one is configured, then the session's.
func (s *Services) autoSetupModels(sess *session.Session) ([]agent.ModelSettings, error) {
	own, err := s.modelSettings(sess)
	if err != nil {
		return nil, err
	}
	ms := own
	c := s.cfg.AutoMode
	if c.Provider != "" {
		if prov, err := s.provReg.Get(c.Provider); err == nil {
			ms.Provider, ms.ProviderName, ms.Model = prov, c.Provider, s.providerModel(c.Provider)
		}
	}
	if c.Model != "" {
		ms.Model = c.Model
	}
	if ms.ProviderName != own.ProviderName || ms.Model != own.Model {
		return []agent.ModelSettings{ms, own}, nil
	}
	return []agent.ModelSettings{own}, nil
}

// autoSetupCall makes the proposal call on one model.
func (s *Services) autoSetupCall(ctx context.Context, sess *session.Session, ms agent.ModelSettings, dedicated bool, req automodesetup.ModelRequest) (automodesetup.ModelReply, error) {
	start := time.Now()
	pr := providers.Request{Model: ms.Model, System: req.System, MaxTokens: req.MaxTokens + automodesetup.ThinkingHeadroom, OutputSchema: json.RawMessage(req.Schema)}
	if dedicated {
		// The model of auto mode's checks answers without thinking.
		pr.MaxTokens, pr.Thinking = req.MaxTokens, providers.ThinkingDisabled
	}
	for _, m := range req.Messages {
		role := providers.RoleUser
		if m.Role == "assistant" {
			role = providers.RoleAssistant
		}
		pr.Messages = append(pr.Messages, providers.Message{Role: role, Blocks: []providers.ContentBlock{providers.TextBlock{Text: m.Content}}})
	}
	stream, err := ms.Provider.CreateResponse(ctx, pr)
	if err != nil {
		return automodesetup.ModelReply{}, err
	}
	defer stream.Close()
	var text strings.Builder
	var usage *providers.Usage
	var reply automodesetup.ModelReply
	done := false
	for !done {
		ev, err := stream.Next(ctx)
		if errors.Is(err, providers.ErrStreamClosed) || errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return reply, err
		}
		if ev.Usage != nil {
			usage = ev.Usage
		}
		switch ev.Kind {
		case providers.EventDelta:
			text.WriteString(ev.Delta)
		case providers.EventMessageComplete:
			if ev.Message != nil {
				text.Reset()
				text.WriteString(ev.Message.Text())
				reply.StopReason = ev.Message.StopReason
			}
			done = true
		case providers.EventError:
			return reply, ev.Err
		}
	}
	reply.Text = text.String()
	if usage != nil && !usage.IsZero() {
		_ = s.Events().Durable(context.WithoutCancel(ctx), sess.ID, event.UsageRecorded, map[string]any{
			"turn_id": "", "iteration": 0, "provider": ms.ProviderName, "model": ms.Model,
			"input_tokens": usage.InputTokens, "output_tokens": usage.OutputTokens,
			"cache_read_tokens": usage.CacheReadTokens, "cache_write_tokens": usage.CacheWriteTokens, "cache_write_1h_tokens": usage.CacheWrite1hTokens,
			"duration_ms": time.Since(start).Milliseconds(), "stop_reason": reply.StopReason, "purpose": UsagePurposeAutoModeSetup,
		})
	}
	return reply, nil
}

// autoSetupProposeHook replaces the scan and the model call (tests).
var autoSetupProposeHook func(ctx context.Context, sess *session.Session, a automodesetup.Answers) (*automodesetup.Proposal, error)

// AutoModeSetupPropose runs the scan and the proposal call for a
// session. It blocks until the proposal is ready, the run fails (a
// *automodesetup.Failure) or AutoModeSetupCancel stops it (Failure code
// "aborted"). One run per session: a second is a conflict.
func (s *Services) AutoModeSetupPropose(ctx context.Context, sessionID string, a automodesetup.Answers, env AutoModeSetupEnv) (*automodesetup.Proposal, error) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if !oneOfString(a.Posture, automodesetup.Postures) || !oneOfString(a.Scope, automodesetup.Scopes) || !oneOfString(a.Depth, automodesetup.Depths) {
		return nil, invalidParams("posture, scope or depth is not one of the setup answers")
	}
	if ok, source := s.AutoModeAvailable(ctx, sess); !ok {
		return nil, NewCodedError(codeDenied, "denied", "auto mode is disabled by "+source)
	}
	// The scan outlives the request that started it only until its
	// answer: a client that went away cancels it.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if _, running := autoSetupRuns.LoadOrStore(sessionID, context.CancelFunc(cancel)); running {
		return nil, NewCodedError(codeConflict, "auto_mode_setup_running", nil)
	}
	defer autoSetupRuns.Delete(sessionID)
	if autoSetupProposeHook != nil {
		return autoSetupProposeHook(ctx, sess, a)
	}
	models, err := s.autoSetupModels(sess)
	opts := automodesetup.ProposeOptions{Answers: a, Dir: sess.WorkspacePath, Deps: s.autoSetupDeps(ctx, sess, env)}
	if err == nil {
		callCtx := s.WithSessionEnv(ctx, sess)
		opts.Attempts = len(models)
		opts.Call = func(_ context.Context, attempt int, req automodesetup.ModelRequest) (automodesetup.ModelReply, error) {
			ms := models[min(attempt, len(models)-1)]
			reply, err := s.autoSetupCall(callCtx, sess, ms, len(models) > 1 && attempt == 0, req)
			if err != nil && ctx.Err() == nil {
				slog.Warn("auto-mode setup: the model call failed", "session_id", sess.ID, "model", ms.Model, "error", err)
			}
			return reply, err
		}
	}
	return automodesetup.Propose(ctx, opts)
}

// AutoModeSetupCancel stops the scan of a session; false when none runs.
func (s *Services) AutoModeSetupCancel(sessionID string) bool {
	if c, ok := autoSetupRuns.Load(sessionID); ok {
		c.(context.CancelFunc)()
		return true
	}
	return false
}

func oneOfString(s string, list []string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// AutoModeSetupWrite saves an accepted proposal, or removes rules from
// permissions.allow, in the user settings. The error is a
// *automodesetup.WriteError when the write is refused.
func (s *Services) AutoModeSetupWrite(ctx context.Context, sessionID string, in automodesetup.WriteInput) (automodesetup.WriteResult, error) {
	var none automodesetup.WriteResult
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return none, err
	}
	file := s.userSettingsFile()
	if file == "" {
		return none, &automodesetup.WriteError{Code: "no_user_settings_path", Message: "Could not resolve the user settings file path."}
	}
	broken := &automodesetup.WriteError{Code: "settings_file_invalid", Message: "The settings file at " + file + " contains invalid JSON — fix or remove it, then re-run setup."}
	current := map[string]any{}
	for _, name := range []string{"autoMode", "permissions"} {
		raw, ok, err := settings.Member(file, name)
		if err != nil {
			return none, broken
		}
		if ok {
			var v any
			if json.Unmarshal(raw, &v) == nil {
				current[name] = v
			}
		}
	}
	// The effective allow list replaces the shipped rules when it has
	// entries and no "$defaults".
	replaces := false
	if allow := s.AutoModeRules(ctx, sess).Allow; len(allow) > 0 {
		replaces = !automode.HasDefaults(allow)
	}
	patch, res, err := automodesetup.Plan(in, current, replaces)
	if err != nil {
		return none, err
	}
	res.FilePath = file
	set := func(key string, value any) error {
		raw, err := json.Marshal(value)
		if err != nil {
			return err
		}
		_, _, err = s.SettingsUpdate(ctx, SettingsUpdateRequest{SessionID: sessionID, Scope: string(settings.ScopeUser), Key: key, Op: string(settings.OpSet), Value: raw, By: "auto-mode-setup"})
		return err
	}
	failed := func(err error) error {
		slog.Error("auto-mode setup: the settings write failed", "file", file, "error", err)
		if errors.Is(err, settings.ErrBrokenFile) || errors.Is(err, ErrConflict) {
			return broken
		}
		return &automodesetup.WriteError{Code: "write_failed", Message: "Could not write " + file + " — check file permissions and disk space (run with --debug for the underlying error)."}
	}
	for _, name := range []string{"environment", "allow", "soft_deny", "hard_deny"} {
		if list, ok := patch.AutoMode[name]; ok {
			if err := set("autoMode."+name, list); err != nil {
				return none, failed(err)
			}
		}
	}
	if patch.Removal {
		if err := set(settings.KeyAllow, patch.PermissionsAllow); err != nil {
			return none, failed(err)
		}
	}
	return res, nil
}
