package application

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/sxh-io/sxh/internal/permissions"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/outputstyles"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workflow"
)

// extensions holds the per-daemon extension registrations made by
// modules during Init. Everything here is safe for concurrent use.
type extensions struct {
	mu            sync.RWMutex
	modules       []Module
	toolProviders []builtin.ToolProvider
	taskStoppers  []builtin.TaskStopper
	monitorHooks  builtin.MonitorHooks
	planFiles     PlanFileFunc
	guideSetup    GuideSetupFunc
	// jobStates reads a session's job state (agents_hubstate.go).
	jobStates         JobStateSource
	agentForker       AgentForker
	sessionBrancher   SessionBrancher
	compactionLookup  CompactionLookup
	modelFallbacks    ModelFallbackFunc
	stopHookInput     StopHookInputFunc
	agentSkillBlocks  func(context.Context, *session.Session) []string
	validators        map[string][]ConfigValidator
	rewriters         []ConfigRewriter
	deferredTools     func(sessionID string) []tools.Definition
	skillSources      func(ctx context.Context, sessionID string) map[string]string
	skillListing      func(ctx context.Context, sessionID, provider, model string) string
	skillWrittenNames func(ctx context.Context, sessionID string) map[string]string
	worktreeHooks     WorktreeHookProvider
	modelRef          ModelRefResolver
	modelCanon        ModelCanonicalizer
	goalApprover      GoalApprover // goals_tools.go
	permModes         map[string]bool
	efforts           []string
	effortSet         map[string]bool
	createChecks      []SessionCreateCheck
	turnStart         []TurnStartHook
	mentionResource   MentionResourceReader // "@server:uri" (mentions.go)
	midTurn           []TurnStartHook       // mid-turn prompt hooks (midturn.go)
	sendNow           sendNowState          // turn.send_now (sendnow.go)
	cancelRestore     sync.Map              // turn id -> client that restores its prompt (cancel_restore.go)
	cancelPutBack     sync.Map              // turn id -> queued turn whose delivered prompt goes back (cancel_putback.go)
	hooks             *agent.Hooks
	attResolvers      []AttachmentResolver
	shellRunner       builtin.ShellRunner
	shellEnv          []ShellEnvProvider    // shell.go
	runners           map[string]TurnRunner // turn kind -> runner (turnkinds.go)
	styleProvs        []OutputStyleProvider
	workflowProvs     []WorkflowProvider
	agentProvs        []AgentProvider
	agentFolders      AgentFolderReader
	styleFolders      StyleFolderReader
	sessionAgentProvs []SessionAgentProvider
	configObs         []ConfigChangeObserver
	trustObs          []func() // RegisterTrustObserver
	configGates       []ConfigChangeGate
	deleteObs         []SessionDeleteObserver // session_delete.go
	detachObs         []DetachObserver        // sessions.go
}

// ConfigChange describes a settings change that applies to one session
// (the content of settings.changed). Scopes and Files are parallel.
type ConfigChange struct {
	SessionID string
	Workspace string
	Scopes    []string
	Files     []string
	// Reason is "file", "update" or "trust".
	Reason string
	// Gated: the change came through settings.update on this session,
	// whose ConfigChange hooks already ran before it was written
	// (ConfigChangeGate); observers do not run them again.
	Gated bool
}

// ConfigChangeGate runs before settings.update writes a change to a
// scope file (ConfigChange hooks, which may veto it as in Claude Code,
// EXT-01). blocked refuses the change; reason says why.
type ConfigChangeGate func(ctx context.Context, c ConfigChange) (blocked bool, reason string)

// RegisterConfigChangeGate adds a gate; every gate must let the change
// through.
func (s *Services) RegisterConfigChangeGate(g ConfigChangeGate) {
	if g == nil {
		return
	}
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.configGates = append(s.ext.configGates, g)
}

// gateConfigChange runs the gates in registration order and returns the
// first refusal.
func (s *Services) gateConfigChange(ctx context.Context, c ConfigChange) (bool, string) {
	s.ext.mu.RLock()
	gates := append([]ConfigChangeGate(nil), s.ext.configGates...)
	s.ext.mu.RUnlock()
	for _, g := range gates {
		if blocked, reason := g(ctx, c); blocked {
			return true, reason
		}
	}
	return false, ""
}

// ConfigChangeObserver is told of settings changes (ConfigChange hooks,
// EXT-01). It is called on its own goroutine.
type ConfigChangeObserver func(ctx context.Context, c ConfigChange)

// RegisterConfigChangeObserver adds a settings-change observer.
func (s *Services) RegisterConfigChangeObserver(o ConfigChangeObserver) {
	if o == nil {
		return
	}
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.configObs = append(s.ext.configObs, o)
}

// RegisterTrustObserver adds a function called, on the caller's
// goroutine, when a workspace trust decision is recorded
// (WorkspaceTrustChanged): the extensions module drops the snapshots
// read under the old decision.
func (s *Services) RegisterTrustObserver(fn func()) {
	if fn == nil {
		return
	}
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.trustObs = append(s.ext.trustObs, fn)
}

// notifyConfigChange hands a settings change to the observers, off the
// caller's goroutine (a hook may run for a while).
func (s *Services) notifyConfigChange(c ConfigChange) {
	s.ext.mu.RLock()
	obs := append([]ConfigChangeObserver(nil), s.ext.configObs...)
	s.ext.mu.RUnlock()
	if len(obs) == 0 {
		return
	}
	go func() {
		for _, o := range obs {
			o(context.Background(), c)
		}
	}()
}

// CompactionHooks is implemented by the module that runs PreCompact and
// PostCompact hooks (the "extensions" module). The compaction code looks
// it up with Services.CompactionHooks.
type CompactionHooks interface {
	// RunPreCompact runs before the summary call: it returns the
	// summary instructions with what the hooks added; blocked cancels
	// the compaction.
	RunPreCompact(ctx context.Context, sessionID, turnID, trigger, instructions string) (newInstructions string, blocked bool, reason string)
	// RunPostCompact runs after the compaction item was stored.
	RunPostCompact(ctx context.Context, sessionID, turnID, trigger, summary string)
}

// CompactCore is the engine's compaction beneath the session.compact
// hooks: it summarizes items with the instructions and returns the
// summary as the model reads it.
type CompactCore func(ctx context.Context, items []conversation.Item, instructions string) (summary string, err error)

// CompactMessage is one message of the transcript a session.compact hook
// handed up (SessionCompacted.messages): the compaction's summary, the
// engine's own message kept whole (the items it is made of), or a
// message the hook built from its role, text and tool blocks.
type CompactMessage struct {
	Summary     bool                `json:"summary,omitempty"`
	Items       []string            `json:"items,omitempty"`
	Role        string              `json:"role,omitempty"`
	Text        string              `json:"text,omitempty"`
	ToolUses    []CompactToolUse    `json:"tool_uses,omitempty"`
	ToolResults []CompactToolResult `json:"tool_results,omitempty"`
}

// CompactToolUse is a tool_use block of a message a hook built.
type CompactToolUse struct {
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input,omitempty"`
}

// CompactToolResult is a tool_result block of a message a hook built.
type CompactToolResult struct {
	ToolUseID string `json:"tool_use_id"`
	Text      string `json:"text"`
	IsError   bool   `json:"is_error,omitempty"`
}

// CompactOutcome is what the compaction hooks decided.
type CompactOutcome struct {
	// Skip, when set, vetoes the compaction (the notice's reason).
	Skip string
	// Instructions are the summary instructions core ran with.
	Instructions string
	// CoreRan: core summarized (its summary and usage are the
	// compaction's).
	CoreRan bool
	// Replaced: a hook handed up the transcript in core's place;
	// Messages is what the compacted range becomes.
	Replaced bool
	Messages []CompactMessage
}

// CompactRewriter runs a compaction through the session.compact hooks
// (Claude Code's contract, d.ts SessionCompactResult): core runs where
// the hooks call next(e) (the PreCompact hooks, then the summary), and a
// hook may skip the compaction or hand up what the transcript becomes.
type CompactRewriter interface {
	RunCompact(ctx context.Context, sessionID, turnID, trigger, instructions string, items []conversation.Item, core CompactCore) (CompactOutcome, error)
}

// CompactionHooks returns the registered compaction hooks (nil when no
// module provides them).
func (s *Services) CompactionHooks() CompactionHooks {
	s.ext.mu.RLock()
	defer s.ext.mu.RUnlock()
	for _, m := range s.ext.modules {
		if h, ok := m.(CompactionHooks); ok {
			return modsCompaction{s: s, next: h} // mods: session.compact first
		}
	}
	return modsCompaction{s: s}
}

// SideAgentHooks is implemented by the module that runs SubagentStop
// hooks (the "extensions" module) for the internal side agents of a
// session: side questions, prompt suggestions and recaps.
type SideAgentHooks interface {
	RunSideAgentStop(ctx context.Context, sessionID, agentID, lastMessage string)
}

// SideAgentHooks returns the registered side-agent hooks (nil when no
// module provides them).
func (s *Services) SideAgentHooks() SideAgentHooks {
	s.ext.mu.RLock()
	defer s.ext.mu.RUnlock()
	for _, m := range s.ext.modules {
		if h, ok := m.(SideAgentHooks); ok {
			return h
		}
	}
	return nil
}

// PermissionRequestHooks is implemented by the module that runs
// PermissionRequest hooks (the "extensions" module). Where no prompt is
// raised (permissions.denyInsteadOfPrompting) the permission gate asks
// them before it denies a call.
type PermissionRequestHooks interface {
	// RunPermissionRequest runs the hooks of one call; decided reports
	// whether a hook answered.
	RunPermissionRequest(ctx context.Context, sessionID, turnID, tool string, input json.RawMessage) (decided, approved bool, reason string)
}

// PermissionRequestHooks returns the registered PermissionRequest hooks
// runner (nil when no module provides one).
func (s *Services) PermissionRequestHooks() PermissionRequestHooks {
	s.ext.mu.RLock()
	defer s.ext.mu.RUnlock()
	for _, m := range s.ext.modules {
		if h, ok := m.(PermissionRequestHooks); ok {
			return h
		}
	}
	return nil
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

// WorkflowProvider lists the named workflows that plugins enabled for
// a session's workspace provide ("<plugin>:<name>", Claude Code
// 2.1.353's plugin `workflows` key).
type WorkflowProvider func(ctx context.Context, sessionID, workspaceRoot string) []workflow.Named

// RegisterWorkflowProvider adds a source of plugin workflows.
func (s *Services) RegisterWorkflowProvider(p WorkflowProvider) {
	if p == nil {
		return
	}
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.workflowProvs = append(s.ext.workflowProvs, p)
}

func (s *Services) pluginWorkflows(ctx context.Context, sessionID, ws string) []workflow.Named {
	s.ext.mu.RLock()
	provs := append([]WorkflowProvider(nil), s.ext.workflowProvs...)
	s.ext.mu.RUnlock()
	var out []workflow.Named
	for _, p := range provs {
		out = append(out, p(ctx, sessionID, ws)...)
	}
	return out
}

// AgentProvider lists the agent definitions that plugins enabled for a
// workspace provide ("<plugin>:<name>", source "plugin"; EXT-13), as
// the session reads them (sessionID "" = read now): Claude Code keeps a
// plugin's agent files as read at the session's start until
// /reload-plugins (OWN-059).
type AgentProvider func(ctx context.Context, sessionID, workspaceRoot string) []agents.Definition

// RegisterAgentProvider adds a source of plugin agent definitions. They
// rank below project and user definitions and above nothing: a name a
// file or built-in definition already has is shadowed.
func (s *Services) RegisterAgentProvider(p AgentProvider) {
	if p == nil {
		return
	}
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.agentProvs = append(s.ext.agentProvs, p)
}

// AgentFolderReader reads one agents folder of a workspace's sessions
// (the managed, user, project and added-directory folders) through
// read, or returns it as held: the extensions module keeps each folder
// as first read until its skill watcher accepts a change,
// extensions.reload, or the workspace's last session ends, as Claude
// Code caches its agent definitions (OWN-064). key names the folder.
type AgentFolderReader func(workspace, key string, read func() ([]agents.Definition, []agents.Diagnostic)) ([]agents.Definition, []agents.Diagnostic)

// RegisterAgentFolderReader sets the AgentFolderReader (one at most).
func (s *Services) RegisterAgentFolderReader(r AgentFolderReader) {
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.agentFolders = r
}

// agentLoader is the agents.Loader of a workspace: through the
// registered AgentFolderReader, else from disk.
func (s *Services) agentLoader(workspace string) agents.Loader {
	s.ext.mu.RLock()
	r := s.ext.agentFolders
	s.ext.mu.RUnlock()
	if r == nil || workspace == "" {
		return nil
	}
	return func(dir, source, root string) ([]agents.Definition, []agents.Diagnostic) {
		return r(workspace, dir+"\x00"+source+"\x00"+root, func() ([]agents.Definition, []agents.Diagnostic) {
			return agents.LoadDir(dir, source, root)
		})
	}
}

// StyleFolderReader reads one output-styles folder of a workspace's
// sessions through read, or returns it as held (the extensions module
// holds each folder as first read until the workspace's last session
// ends, as Claude Code keeps its output styles for the process' life).
type StyleFolderReader func(workspace, key string, read func() ([]outputstyles.Style, []outputstyles.Problem)) ([]outputstyles.Style, []outputstyles.Problem)

// RegisterStyleFolderReader sets the StyleFolderReader (one at most).
func (s *Services) RegisterStyleFolderReader(r StyleFolderReader) {
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.styleFolders = r
}

// styleLoader is the outputstyles.Loader of a workspace.
func (s *Services) styleLoader(workspace string) outputstyles.Loader {
	s.ext.mu.RLock()
	r := s.ext.styleFolders
	s.ext.mu.RUnlock()
	if r == nil || workspace == "" {
		return nil
	}
	return func(dir, source string) ([]outputstyles.Style, []outputstyles.Problem) {
		return r(workspace, dir+"\x00"+source, func() ([]outputstyles.Style, []outputstyles.Problem) {
			return outputstyles.LoadDir(dir, source)
		})
	}
}

// withPluginAgents adds the plugin definitions to a discovered set.
// SessionAgentProvider is a source of agent definitions of one session
// (the agents of its --plugin-dir plugins).
type SessionAgentProvider func(ctx context.Context, sessionID, workspaceRoot string) []agents.Definition

// RegisterSessionAgentProvider adds a SessionAgentProvider.
func (s *Services) RegisterSessionAgentProvider(p SessionAgentProvider) {
	if p == nil {
		return
	}
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.sessionAgentProvs = append(s.ext.sessionAgentProvs, p)
}

// withSessionAgents puts the session providers' definitions over set.
func (s *Services) withSessionAgents(ctx context.Context, sessionID, workspaceRoot string, set agents.Set) agents.Set {
	s.ext.mu.RLock()
	provs := append([]SessionAgentProvider(nil), s.ext.sessionAgentProvs...)
	s.ext.mu.RUnlock()
	for _, p := range provs {
		if defs := p(ctx, sessionID, workspaceRoot); len(defs) > 0 {
			set = agents.Overlay(set, defs)
		}
	}
	return set
}

func (s *Services) withPluginAgents(ctx context.Context, sessionID, workspaceRoot string, set agents.Set) agents.Set {
	s.ext.mu.RLock()
	provs := append([]AgentProvider(nil), s.ext.agentProvs...)
	s.ext.mu.RUnlock()
	added := false
	for _, p := range provs {
		for _, d := range p(ctx, sessionID, workspaceRoot) {
			if old, dup := set.Get(d.Name); dup {
				if old.Source != agents.SourceBuiltin {
					set.Shadowed = append(set.Shadowed, d)
					continue
				}
				// Claude Code ranks plugin agents above the built-ins.
				for i := range set.Definitions {
					if set.Definitions[i].Name == d.Name {
						set.Shadowed = append(set.Shadowed, old)
						set.Definitions[i] = d
					}
				}
				continue
			}
			set.Definitions = append(set.Definitions, d)
			added = true
		}
	}
	if added {
		agents.SortDefinitions(set.Definitions)
	}
	return set
}

// SetShellRunner installs the runner Bash uses for every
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

// RegisterTaskStopper adds a stopper that the TaskStop tool tries for an
// id that names no background command or monitor of the session (MCP
// tasks, background agents).
func (s *Services) RegisterTaskStopper(f builtin.TaskStopper) {
	if f == nil {
		return
	}
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.taskStoppers = append(s.ext.taskStoppers, f)
}

// CompactionLookup gives the latest compaction in a session's view: its
// item id and when it was made ("" when the view has none).
type CompactionLookup func(ctx context.Context, sessionID string) (id string, at time.Time)

// SetCompactionLookup installs the history module's CompactionLookup.
func (s *Services) SetCompactionLookup(f CompactionLookup) {
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.compactionLookup = f
}

// LatestCompaction is the latest compaction in a session's view ("" when
// none, or without the history module).
func (s *Services) LatestCompaction(ctx context.Context, sessionID string) (string, time.Time) {
	s.ext.mu.RLock()
	f := s.ext.compactionLookup
	s.ext.mu.RUnlock()
	if f == nil {
		return "", time.Time{}
	}
	return f(ctx, sessionID)
}

// PlanFile is the session's plan file and whether it exists.
func (s *Services) PlanFile(sessionID string) (string, bool) { return s.planFileOf(sessionID) }

// AgentForker copies the conversation of a session, as it stands when
// its tool call callID runs, into another session (the Agent tool's
// subagent_type "fork").
type AgentForker func(ctx context.Context, src, dst, callID string) error

// ForkExtra is a message a client-started fork gets after the copied
// conversation (Claude Code's extraMessages: /btw's question and answer).
type ForkExtra struct {
	Role string `json:"role"` // "user" or "assistant"
	Text string `json:"text"`
}

type forkExtrasKey struct{}

// WithForkExtras makes the next fork copy append extras.
func WithForkExtras(ctx context.Context, extras []ForkExtra) context.Context {
	return context.WithValue(ctx, forkExtrasKey{}, extras)
}

// ForkExtrasFrom returns the messages a fork copy appends.
func ForkExtrasFrom(ctx context.Context) []ForkExtra {
	x, _ := ctx.Value(forkExtrasKey{}).([]ForkExtra)
	return x
}

// SetAgentForker installs the conversation copy behind subagent_type
// "fork" (the history module).
func (s *Services) SetAgentForker(f AgentForker) {
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.agentForker = f
}

// SessionBrancher copies a session's conversation through one item into
// a new session and returns its id (the history module's fork).
type SessionBrancher func(ctx context.Context, sessionID, atItemID string) (string, error)

// SetSessionBrancher installs the fork behind $.session.load's branch.
func (s *Services) SetSessionBrancher(f SessionBrancher) {
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.sessionBrancher = f
}

func (s *Services) sessionBrancherFn() SessionBrancher {
	s.ext.mu.RLock()
	defer s.ext.mu.RUnlock()
	return s.ext.sessionBrancher
}

func (s *Services) agentForkerFn() AgentForker {
	s.ext.mu.RLock()
	defer s.ext.mu.RUnlock()
	return s.ext.agentForker
}

// PlanFileFunc returns the plan file of a session and whether it exists
// ("" when plan files are unavailable).
type PlanFileFunc func(sessionID string) (path string, exists bool)

// SetPlanFiles installs the plan file lookup: the plan-mode instructions
// name the file, and the permission gate lets the model write it in plan
// mode.
func (s *Services) SetPlanFiles(f PlanFileFunc) {
	s.ext.mu.Lock()
	s.ext.planFiles = f
	s.ext.mu.Unlock()
	if s.perms != nil && f != nil {
		s.perms.SetPlanFiles(func(id string) string { p, _ := f(id); return p })
	}
}

func (s *Services) planFileOf(sessionID string) (string, bool) {
	s.ext.mu.RLock()
	f := s.ext.planFiles
	s.ext.mu.RUnlock()
	if f == nil {
		return "", false
	}
	return f(sessionID)
}

// RegisterMonitorPromptSuffix adds a function whose text is appended to
// the Monitor tool's description for a session ("" when its feature is
// off for the session).
func (s *Services) RegisterMonitorPromptSuffix(fn func(sessionID string) string) {
	if fn == nil {
		return
	}
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.monitorHooks.Suffixes = append(s.ext.monitorHooks.Suffixes, fn)
}

// RegisterMonitorEndsWithCaller adds a check of whether a session's
// monitors end with its final response.
func (s *Services) RegisterMonitorEndsWithCaller(fn func(ctx context.Context, sessionID string) bool) {
	if fn == nil {
		return
	}
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.monitorHooks.EndsWithCaller = append(s.ext.monitorHooks.EndsWithCaller, fn)
}

// monitorHookList returns the daemon's additions to the Monitor tool.
func (s *Services) monitorHookList() builtin.MonitorHooks {
	shell := s.shellMod() // takes the lock itself: never under it
	s.ext.mu.RLock()
	defer s.ext.mu.RUnlock()
	h := s.ext.monitorHooks
	out := builtin.MonitorHooks{Suffixes: slices.Clone(h.Suffixes), EndsWithCaller: slices.Clone(h.EndsWithCaller), SingleShot: s.printSingleShot}
	if shell != nil {
		out.Shell = shell // the model's Monitor commands run as Bash's (sandbox.go)
	}
	return out
}

func (s *Services) taskStopperList() []builtin.TaskStopper {
	s.ext.mu.RLock()
	defer s.ext.mu.RUnlock()
	return append([]builtin.TaskStopper(nil), s.ext.taskStoppers...)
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

// RunSessionTool runs one tool call for a session outside the agent
// loop, through the same registry, permission gate, audit events and
// sandbox as a call made by the model: a call the session's rules do
// not allow waits for an approval or is denied. turnID and callID may
// be empty (a call made for a client request rather than within a
// turn). The extensions module uses it for the shell expansions of
// commands and skills (EXT-04).
func (s *Services) RunSessionTool(ctx context.Context, sessionID, turnID, callID, requestedBy, name string, input json.RawMessage) (tools.Result, error) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return tools.Result{}, err
	}
	_, executor, err := s.sessionExecutor(sess, turnID)
	if err != nil {
		return tools.Result{}, err
	}
	return executor.ExecuteCall(ctx, tools.Call{
		SessionID: sessionID, TurnID: turnID, CallID: callID, RequestedBy: requestedBy, Name: name, Input: input,
	})
}

// SkillModel maps a skill's frontmatter "model" onto the session's
// provider, as a subagent's model choice is: an alias ("haiku",
// "sonnet", "opus") to a model id, "inherit" and "" to "" (the session's
// model), any other name unchanged. A model the settings do not allow
// gives way to an allowed one of its family, else to the session's
// (modelRule.skill).
func (s *Services) SkillModel(ctx context.Context, sessionID, choice string) string {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return ""
	}
	id := s.agentModel(ctx, sess, sess.Config, choice)
	if rule := s.modelRule(sess); rule != nil && id != "" {
		prov, _ := s.ModelSelection(sess)
		choice = strings.TrimSpace(choice)
		want := s.canonicalModel(ctx, prov, id)
		if use := rule.skill(prov, choice, want); use != want {
			return use
		}
	}
	return id
}

// CommandDescriber returns the description of a skill of a session ("":
// not a skill, or it has none).
type CommandDescriber func(ctx context.Context, sessionID, name string) string

// SetCommandDescriber installs the source of the skill descriptions the
// session title request reads.
func (s *Services) SetCommandDescriber(f CommandDescriber) {
	s.describerMu.Lock()
	s.describer = f
	s.describerMu.Unlock()
}

func (s *Services) commandDescription(ctx context.Context, sessionID, name string) string {
	s.describerMu.Lock()
	f := s.describer
	s.describerMu.Unlock()
	if f == nil {
		return ""
	}
	return strings.TrimSpace(f(ctx, sessionID, name))
}

// SetTurnRules installs the source of the rules a turn's skills add
// while it runs (permissions.TurnRulesFunc).
func (s *Services) SetTurnRules(f permissions.TurnRulesFunc) { s.perms.SetTurnRules(f) }

// SetUserInteraction installs the source of the tools that always need
// the user (MCP tools marked requiresUserInteraction).
func (s *Services) SetUserInteraction(f permissions.UserInteractionFunc) {
	s.perms.SetUserInteraction(f)
}

// RunSubagent runs a subagent for the tool call in ctx (tools.CallFrom),
// exactly as the task tool does: the child session is spawned under the
// calling session and, unless req.Background, its result is returned.
// The extensions module uses it for "context: fork" skills (EXT-04).
func (s *Services) RunSubagent(ctx context.Context, req builtin.TaskRequest) (tools.Result, error) {
	m, _ := s.Module(AgentsModuleName).(*AgentsModule)
	if m == nil {
		return tools.Result{Output: "subagents are not available in this daemon", IsError: true}, nil
	}
	return m.runTask(ctx, req)
}

// RegisterDeferredTools sets the source of a session's deferred tool
// definitions (tool search): the definitions its last request left to be
// loaded on demand. session.context reports them (Claude Code's "MCP
// tools (deferred)" and "System tools (deferred)").
func (s *Services) RegisterDeferredTools(fn func(sessionID string) []tools.Definition) {
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.deferredTools = fn
}

// DeferredTools returns the session's deferred tool definitions (nil
// when tool search is off or no request was built yet).
func (s *Services) DeferredTools(sessionID string) []tools.Definition {
	s.ext.mu.RLock()
	fn := s.ext.deferredTools
	s.ext.mu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn(sessionID)
}

// RegisterSkillSources sets the source of a session's skill sources: the
// scope of each skill by name ("project", "user", "bundled", "plugin").
// session.context groups its Skills section by them.
func (s *Services) RegisterSkillSources(fn func(ctx context.Context, sessionID string) map[string]string) {
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.skillSources = fn
}

// RegisterSkillListing sets the source of a session's skill listing:
// the text of the "skills" notice its next request would announce in
// full (session.context counts the skills before the first listing, as
// Claude Code's /context does).
func (s *Services) RegisterSkillListing(fn func(ctx context.Context, sessionID, provider, model string) string) {
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.skillListing = fn
}

// SkillListing returns the session's full skill listing ("" when none).
func (s *Services) SkillListing(ctx context.Context, sessionID, provider, model string) string {
	s.ext.mu.RLock()
	fn := s.ext.skillListing
	s.ext.mu.RUnlock()
	if fn == nil {
		return ""
	}
	return fn(ctx, sessionID, provider, model)
}

// RegisterSkillWrittenNames sets the source of the frontmatter names of
// a session's skills, by the name each is run by (only the skills whose
// frontmatter names them otherwise): the unknown-command note names a
// skill as its file does.
func (s *Services) RegisterSkillWrittenNames(fn func(ctx context.Context, sessionID string) map[string]string) {
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.skillWrittenNames = fn
}

func (s *Services) skillWrittenNames(ctx context.Context, sessionID string) map[string]string {
	s.ext.mu.RLock()
	fn := s.ext.skillWrittenNames
	s.ext.mu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn(ctx, sessionID)
}

// SkillSources returns the scope of the session's skills by name.
func (s *Services) SkillSources(ctx context.Context, sessionID string) map[string]string {
	s.ext.mu.RLock()
	fn := s.ext.skillSources
	s.ext.mu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn(ctx, sessionID)
}
