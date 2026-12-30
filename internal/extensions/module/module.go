// Package extmodule wires the extension subsystems into the daemon:
// custom commands and skills (internal/extensions), hooks
// (internal/hooks), MCP servers (internal/mcp) and plugins
// (internal/plugins). It registers the "extensions" application module,
// its protocol routes and its capability strings.
//
// Everything a session sees is derived from a per-workspace snapshot:
// user-scope extensions always, project-scope extensions only when the
// workspace is trusted, and nothing at all when the session (config key
// "extensions" = "off") or the daemon (extensions.disabled) turns
// extensions off.
package extmodule

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/extensions/store"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/mcp"
	modevents "github.com/sxh-io/sxh/internal/mods/events"
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/internal/outputstyles"
	"github.com/sxh-io/sxh/internal/plugins"
	"github.com/sxh-io/sxh/internal/plugins/market"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/version"
)

// ModuleName is the application module name.
const ModuleName = "extensions"

// ConfigKey is the session config key that turns extensions off
// ("off") for one session (safe/bare mode). "on" or "" is the default.
const ConfigKey = "extensions"

// ConfigSlashCommands "off" is Claude Code's --disable-slash-commands:
// the session sees no skill and no custom command (user, project or
// plugin); hooks, MCP servers and the rest stay. Feature
// "disable_slash_commands".
const ConfigSlashCommands = "slash_commands"

// snapshotTTL bounds how stale a workspace snapshot may be; edits to
// extension files are picked up within this time without a reload.
const snapshotTTL = 3 * time.Second

// TrustChecker is the contract of the "trust" module (BE-A). It is
// declared here and looked up at runtime so this package does not depend
// on the trust implementation.
type TrustChecker interface {
	Trusted(ctx context.Context, path string) (bool, error)
}

func init() {
	application.RegisterModule(ModuleName, func() application.Module { return New() })
}

// Module is the extensions application module.
type Module struct {
	// looks are the forked /code-review runs that take a second look
	// (review_look.go).
	looks reviewLooks
	// removeNotifier takes the module's Notification-hooks notifier off
	// the mods' list when the daemon closes.
	removeNotifier func()
	// checkedSkills keeps the version of the MCP skill each Skill
	// call's permission check saw (mcp_skill_version.go).
	checkedSkills checkedSkills
	// agentDefs holds the plugin agent definitions of each session tree
	// until /reload-plugins (plugin_agents_cache.go).
	agentDefs agentDefsCache
	// setupContext holds the Setup hooks' context of a session until
	// its next turn (setup_hooks.go).
	setupContext map[string]string
	// hookNotes holds, per session, the hook texts of the turn that ran
	// them, until the turn's model call announces them.
	hookNotes map[string]hookNotes
	// subagentStart holds, per subagent session, the context its
	// SubagentStart hooks gave at its latest start (hooks_subagent.go).
	subagentStart map[string]string
	// asyncNotes holds, per session, what background hooks said for the
	// model's next request; onceDone the once hooks that already ran.
	asyncNotes map[string][]string
	// mcpToldConnecting holds, per session, the MCP servers an earlier
	// request told the model as still connecting
	// (connectingMCPServersNotice): one that ran into the start limit is
	// told as failed from then on (failedMCPServersNotice).
	mcpToldConnecting map[string]map[string]bool
	// mcpReconnectNotes holds, per session and tool name, what to tell
	// the model about a call whose server did not connect again
	// (mcp_reconnect.go).
	mcpReconnectNotes map[string]string
	// mcpDemands holds, per session key and server, the wait between
	// the tries of a failed server the model asked for.
	mcpDemands map[string]*mcpDemand
	// rewakeLimits holds, per main session, the wake limit of
	// asyncRewake hooks; rewakeRepeats drops the repeats of a
	// broken-installation report (hooks_runner.go rewakeNotice).
	rewakeLimits  map[string]*hooks.WakeLimiter
	rewakeRepeats hooks.RepeatGuard
	onceDone      map[string]bool
	// sessionHooks are the hooks of the skills a session invoked
	// (frontmatter hooks, registered for the rest of the session).
	sessionHooks map[string][]hooks.Hook
	// modelBefore is a session's model before a session.configure that
	// changes it; modelNotes the PostModelSwitch output for its next
	// model call (hooks_events.go).
	modelBefore map[string]string
	modelNotes  map[string][]string
	// hookWorktrees are the worktrees WorktreeCreate hooks made.
	hookWorktrees map[string]bool
	// fileWatches are the FileChanged watchers by session.
	fileWatches map[string]*fileWatch
	// skillW watches the skill, command and agent folders of the
	// workspaces with sessions; skillSeen is the fingerprint of each
	// session's lists last told (skills_watch.go); held are the skill
	// (false) and command (true) folders as first read, until the
	// watcher or a reload lets them be read again (skills_hold.go).
	skillW    *skillWatcher
	skillSeen map[string]string
	held      map[bool]map[heldKey]heldLists
	// heldDirs are the agents and output-styles folders held per
	// workspace, keyed by kind, workspace and folder (skills_hold.go).
	heldDirs map[[3]string]any
	app      *application.Services
	cfg      *config.Config
	userDir  string
	runner   *hooks.Runner
	pool     *mcp.Pool

	// PolicyFile is the managed plugin policy file (EXT-14). Empty means
	// plugins.PolicyFileName next to the managed settings file; tests
	// set it before Init.
	PolicyFile string
	// Home is the layout whose global state file (~/.sxh.json) holds the
	// user and local MCP servers and the project's MCP choices. The zero
	// value selects the user's own (none under "go test" unless
	// SXH_CONFIG_DIR is set); tests set it before Init.
	Home sxhhome.Layout
	// SkillWatchPoll makes the skill folder watcher poll instead of
	// using the system's file notifications (tests set it before Init).
	SkillWatchPoll bool
	// ManagedMCPDir holds managed-mcp.json. Empty means the directory of
	// the managed settings file; tests set it before Init.
	ManagedMCPDir string
	// sels caches the dynamic MCP scope sessions inherit (mcp_scopes.go).
	sels map[string]selAnswer
	// stopWatch ends the MCP file watcher.
	stopWatch context.CancelFunc

	mu        sync.Mutex
	snapshots map[string]*snapshot
	// dropped counts the drops of snapshots (invalidate): a snapshot
	// loaded across a drop is returned but not kept, so a load that
	// read the folders or the trust decision before a change cannot
	// outlive it.
	dropped uint64
	// sessions tracks which sessions use a workspace (for workspace
	// level signals such as mcp.status_changed).
	sessions map[string]map[string]bool
	// announced dedupes mcp.server_approval_required per session
	// ("session\x00server\x00fingerprint").
	announced map[string]bool
	// autoUpdate is the start-up plugin auto-update pass per workspace
	// (plugin_autoupdate.go).
	autoUpdate map[string]*autoUpdateState
	// redirects is the last pluginRedirects pass per workspace
	// (plugin_redirects.go).
	redirects map[string]*redirectState
	// toolHolds are, per session, the running hooks that hold its
	// tools (plugin_holds_tools.go).
	toolHolds map[string][]chan struct{}
	// heldPost are, per session, the held PostToolUse runs whose
	// output the loop has not taken yet (plugin_holds_tools.go).
	heldPost map[string][]*heldPostRun
	// pluginMCP is the plugin MCP server set in effect per snapshot key
	// (reload_hold.go: the prompt-cache gate of /reload-plugins).
	pluginMCP map[string]*pluginMCPState
	// mcpWasConnected holds the MCP servers (workspace, name) whose last
	// reported status was connected (the disconnect notice).
	mcpWasConnected map[string]bool
	// mcpOwners maps a session to the session whose stdio MCP processes
	// it uses (its main session: a subagent shares its root's, as in
	// Claude Code's one process).
	mcpOwners map[string]string
	// mcpInflight holds the connections started in the background
	// ("<key>\x00<server>" -> closed when done); the slots bound how
	// many connect at once (mcp_modern.go).
	mcpInflight                   map[string]chan struct{}
	mcpLocalSlots, mcpRemoteSlots chan struct{}
	// startRuns holds, per session, the channel closed when a running
	// RunSessionStart ends.
	startRuns map[string]chan struct{}
	// started marks sessions whose SessionStart hooks ran in this
	// daemon run.
	started map[string]bool
	// ended marks sessions whose SessionEnd hooks ran when their client
	// left (clientExit), until a turn runs in them again.
	ended map[string]bool
	// instrSeen holds, per session, the instruction files already
	// reported to InstructionsLoaded hooks; instrCompacted marks sessions
	// whose next load follows a compaction.
	instrSeen      map[string]map[string]bool
	instrCompacted map[string]bool
	// skillActive holds, per session, the skills with paths that a file
	// of the session activated; skillEffort the effort a loaded skill set
	// for a turn (skills.go).
	skillActive map[string]map[string]bool
	skillEffort map[string]string
	// turnSkills holds, per running turn, what its skills set: the model
	// and the allowed and disallowed tools (skills_turn.go).
	turnSkills map[string]*turnSkill
	// nestedSkills holds, per session, the nested folders whose skills a
	// file of the session brought in (skills_session.go).
	nestedSkills map[string][]string
	// withheld lists, per session, the commands and skills whose
	// allowed-tools were not applied (managed_grants.go).
	withheld map[string][]string
	// sandboxSeen marks the sessions in which the Bash sandbox was seen
	// on; nestedWithheld those whose nested skills were not loaded for
	// it (skills_session.go).
	sandboxSeen, nestedWithheld map[string]bool
	// withheldPersonal: the session and command pairs whose ignored
	// allowed-tools were logged (personal_config.go).
	withheldPersonal map[string]bool
	// loadNoticed: the sessions that were shown the notice of the load
	// check (personal_loadcheck.go).
	loadNoticed map[string]bool
	// seenEvents dedupes listener deliveries by envelope id.
	seenEvents map[string]bool
	seenOrder  []string
	closed     bool
	// auth holds the MCP OAuth sign-ins in progress (mcp_auth.go).
	auth authFlows
	// calls tracks MCP tool calls in flight and MCP tasks (EXT-10,
	// mcp_calls.go); search the deferred-tool state (mcp_toolsearch.go).
	calls  mcpCalls
	search toolSearchState

	// loadMu serializes snapshot rebuilds per daemon (they touch the
	// pool registration).
	loadMu sync.Mutex

	// monitors are the plugin monitors armed per session (BG-20).
	monitors pluginMonitors
}

// New creates the module (one instance per daemon run).
func New() *Module {
	return &Module{
		snapshots:  map[string]*snapshot{},
		sessions:   map[string]map[string]bool{},
		announced:  map[string]bool{},
		mcpOwners:  map[string]string{},
		started:    map[string]bool{},
		seenEvents: map[string]bool{},

		instrSeen:      map[string]map[string]bool{},
		instrCompacted: map[string]bool{},
	}
}

// Name implements application.Module.
func (m *Module) Name() string { return ModuleName }

// resolveUserDir picks the user extension directory: config, then the
// environment, then ~/.sxh (sxhhome.Dir). Under "go test" an unset
// directory means "no user scope" so tests never read (or run hooks
// and plugins from) the developer's real configuration.
func resolveUserDir(cfg *config.Config) string {
	if cfg.Extensions.UserDir != "" {
		return cfg.Extensions.UserDir
	}
	if d := os.Getenv("SXH_EXTENSIONS_USER_DIR"); d != "" && filepath.IsAbs(d) {
		return d
	}
	if testing.Testing() {
		return ""
	}
	return sxhhome.Dir()
}

// A failed personal hook's message is redacted with the daemon's scanner
// (internal/hooks/personal.go). Set once, before any daemon runs: a
// process may run several (tests).
func init() { hooks.RedactSecrets = modevents.Redact }

// Init implements application.Module.
func (m *Module) Init(s *application.Services) error {
	m.app = s
	m.cfg = s.Config()
	m.userDir = resolveUserDir(m.cfg)
	m.runner = &hooks.Runner{}
	m.runner.Warn = func(msg string) { m.app.Logger().Warn(msg) }
	// The home store (when loaded) names a session's transcript and the
	// file a SessionStart hook exports variables to.
	m.runner.TranscriptPath = func(ctx context.Context, sessionID string) string {
		if hs, ok := s.Module("homestore").(interface {
			TranscriptPath(context.Context, string) string
		}); ok {
			return hs.TranscriptPath(ctx, sessionID)
		}
		return ""
	}
	m.runner.EnvFile = func(sessionID, event string, n int) string {
		if hs, ok := s.Module("homestore").(interface {
			HookEnvFile(sessionID, event string, n int) string
		}); ok {
			return hs.HookEnvFile(sessionID, event, n)
		}
		return ""
	}
	m.wireRunner(s)
	m.removeNotifier = hooks.AddNotifier(m.notifyFromPlugin) // mods: $.ui.notify runs the Notification hooks
	if m.PolicyFile == "" {
		if managed := settings.ResolvePaths().Managed; managed != "" {
			m.PolicyFile = filepath.Join(filepath.Dir(managed), plugins.PolicyFileName)
		}
	}
	if !m.Home.Valid() && config.GlobalStatePath() != "" {
		m.Home = sxhhome.Default()
	}
	if m.ManagedMCPDir == "" {
		if managed := settings.ResolvePaths().Managed; managed != "" {
			m.ManagedMCPDir = filepath.Dir(managed)
		}
	}
	m.registerMCPConfig(s)
	wctx, stop := context.WithCancel(context.Background())
	m.stopWatch = stop
	go m.watchMCPFiles(wctx)
	m.pool = mcp.NewPool(mcp.PoolOptions{
		Self:           mcp.ClientInfo{Name: "sxh", Version: version.Version},
		StartupTimeout: m.cfg.MCP.StartupTimeout.D(),
		CallTimeout:    m.cfg.MCP.CallTimeout.D(),
		Tokens:         m.tokenStore(),
		// Remote servers of a workspace use its settings env's network
		// (proxy, CA, mTLS; NET-23).
		ClientFor:      func(ws string) *http.Client { return s.WorkspaceNetwork(ws).Client(0) },
		OnChange:       m.onMCPChange,
		OnRequest:      m.onMCPRequest,
		OnNotification: m.onMCPNotification,
		LogDir:         m.mcpLogDir(),
		// disableDirectMcpSkills of the managed settings (2.1.353).
		SkillsOff: func(ws string) bool {
			v, _ := m.mcpSettings(context.Background(), mcp.WorkspaceDir(ws))
			return v.DirectSkillsOff
		},
		// Each session's stdio servers run with its variables.
		SessionEnv: func(sessionID string) []string {
			if sessionID != "" {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				if env := s.ChildEnv(ctx, sessionID, envx.PlaceMCP); env != nil {
					return env
				}
			}
			return envx.SessionEnv(envx.PlaceMCP, envx.SessionVars{Version: version.Version})
		},
	})

	s.RegisterConfigValidator(ConfigKey, func(_ context.Context, c application.ConfigCheck) error {
		switch c.Value {
		case "", "on", "off":
			return nil
		}
		return application.NewCodedError(-32602, "invalid params", `extensions must be "on" or "off"`)
	})
	s.RegisterConfigValidator(ConfigSlashCommands, func(_ context.Context, c application.ConfigCheck) error {
		switch c.Value {
		case "", "on", "off":
			return nil
		}
		return application.NewCodedError(-32602, "invalid params", `slash_commands must be "on" or "off"`)
	})
	s.RegisterConfigValidator(ConfigPermissionPromptTool, validatePromptTool)
	s.SetGuideSetup(m.guideSetup)
	s.RegisterConfigValidator(ConfigMCPChannels, validateChannels)
	s.RegisterConfigRewriter(personDirsRewriter)
	s.RegisterConfigValidator(ConfigPluginDirsPerson, validatePersonDirs)
	for _, key := range []string{ConfigPluginDirs, ConfigPluginDirsNoMCP} {
		s.RegisterConfigValidator(key, func(_ context.Context, c application.ConfigCheck) error {
			if err := validatePluginDirs(c.Value); err != nil {
				return application.NewCodedError(-32602, "invalid params", err.Error())
			}
			return nil
		})
	}
	m.registerSideloadGate(s)
	s.AddHooks(m.holdsToolsHooks()) // before the hooks: tools wait first
	s.AddHooks(m.loopHooks())
	m.registerIDE(s) // ide_editor.go
	// A subagent's preloaded skills (its definition's skills key).
	s.SetAgentSkillBlocks(m.agentSkillBlocks)
	s.RegisterDeferredTools(m.search.deferredDefs)
	s.RegisterPromptInput(m.promptInput) // promptstate.go
	m.agentDefs.onChange = m.promptChanged
	s.RegisterSkillSources(m.skillSources)
	s.RegisterSkillWrittenNames(m.skillWrittenNames)
	s.RegisterSkillListing(func(ctx context.Context, sessionID, provider, model string) string {
		text, _ := m.skillContext(ctx, agent.TurnInfo{SessionID: sessionID, ProviderName: provider, Model: model})
		return text
	})
	s.SetTurnRules(m.turnRules)
	s.SetCommandTrust(m.commandTrust) // managed_grants.go
	s.SetCommandHeld(m.commandHeld)   // personal_config.go
	s.SetUserInteraction(m.needsUser)
	// A deleted session's MCP event subscriptions end without a notice.
	s.RegisterSessionDeleteObserver(func(_ context.Context, sess *session.Session) {
		m.eventsDropSession(sess.ID)
		m.mu.Lock()
		delete(m.withheld, sess.ID)
		m.mu.Unlock()
	})
	s.SetCommandDescriber(func(ctx context.Context, sessionID, name string) string {
		if snap := m.sessionView(ctx, sessionID); snap != nil && !snap.off {
			if sk, ok := snap.skill(name); ok {
				menu := ""
				if isBundled(sk) {
					menu = bundledMenu[sk.Name].menu
				}
				return cmp.Or(sk.MenuDescription, menu, sk.Description)
			}
			if c, ok := snap.command(name); ok {
				return c.Description
			}
		}
		if name == "insights" || name == "team-onboarding" {
			for _, c := range guideTail {
				if c.Name == name {
					return c.Description
				}
			}
		}
		return ""
	})
	s.AddHooks(&agent.Hooks{
		// Deferral runs after every other filter: only the tools the
		// model may use are deferred and announced.
		FinalToolFilters: []agent.ToolFilter{m.filterDeferred, m.filterOversizedSchemas},
		ToolFilters:      []agent.ToolFilter{m.filterNobodyAnswers},
		UnavailableFuncs: []func(context.Context, agent.TurnInfo, string, json.RawMessage) string{m.reconnectText, m.notLoadedText},
		NoCaseHint:       deferredBuiltin,
		ListingFilters:   []agent.ToolFilter{m.filterListedSearch},
		UnavailableData:  []func(context.Context, agent.TurnInfo, string, json.RawMessage) map[string]any{m.notLoadedData},
		LateTools:        []func(context.Context, agent.TurnInfo, string, json.RawMessage) (tools.Definition, bool){m.notLoadedRuns, m.reconnectRuns},
		AfterToolCall:    []func(context.Context, *agent.ToolCallInfo, *tools.Result){m.notLoadedFailed},
		BeforeModelCall:  []func(context.Context, *agent.CallState) error{m.attachDeferred},
		Notices: []agent.Notice{
			{Kind: deferredSectionKind, Order: agent.NoticeOrderDeferred, Build: m.deferredNotice},
			// The connecting notice first: the failed one reads what
			// it told in earlier requests.
			{Kind: noticeConnectingMCPServers, Order: failedMCPServersOrder, Build: m.connectingMCPServersNotice},
			{Kind: noticeFailedMCPServers, Order: failedMCPServersOrder, Build: m.failedMCPServersNotice},
			{Kind: noticeMCPInstructions, Order: agent.NoticeOrderMCPInstructions, Build: m.mcpInstructionsNotice},
			{Kind: noticeUnavailableMCPTools, Order: agent.NoticeOrderUnavailableMCPTools, Build: m.unavailableMCPToolsNotice},
			{Kind: "invoked_skills", Order: agent.NoticeOrderInvokedSkills, Build: m.invokedSkillsNotice},
			{Kind: "unloaded_tools", Order: agent.NoticeOrderUnloadedTools, Build: m.unloadedToolsNotice},
		},
	})
	s.RegisterTurnStartHook(m.onTurnStart)
	s.RegisterTurnStartHook(m.holdsToolsTurnStart)
	// "@server:uri" in a prompt attaches the resource (COMP-18).
	// Claude Code reads only a resource the server lists.
	s.RegisterMentionResourceReader(func(ctx context.Context, sessionID, server, uri string, denied func() bool) (application.MentionResource, bool) {
		list, err := m.MCPResources(ctx, sessionID, server)
		if err != nil {
			return application.MentionResource{}, false
		}
		name, listed := "", false
		for _, r := range list.Resources {
			if r.Server == server && r.URI == uri {
				name, listed = r.Name, true
				break
			}
		}
		if !listed {
			return application.MentionResource{}, false
		}
		if denied != nil && denied() {
			return application.MentionResource{Name: name, Denied: true}, true
		}
		res, err := m.MCPReadResource(ctx, sessionID, server, uri)
		if err != nil {
			return application.MentionResource{}, false
		}
		var out []application.MentionContent
		for _, c := range res.Contents {
			out = append(out, application.MentionContent{Text: c.Text, Binary: c.Text == "" && c.Blob != "", MimeType: c.MimeType})
		}
		return application.MentionResource{Name: name, Contents: out}, true
	})
	s.RegisterMidTurnPromptHook(m.onMidTurnPrompt)
	s.RegisterToolProvider(m.toolProvider)
	s.RegisterTaskStopper(m.stopTask)
	s.RegisterOutputStyleProvider(m.pluginOutputStyles)
	s.RegisterAgentProvider(m.pluginAgents)
	s.RegisterWorkflowProvider(m.pluginWorkflows)
	s.RegisterAgentFolderReader(m.heldAgents)
	s.RegisterStyleFolderReader(m.heldStyles)
	s.RegisterSessionAgentProvider(m.sessionPluginAgents)
	s.OnEvent("permission.requested", m.onPermissionRequested)
	s.OnEvent("interaction.requested", m.onInteractionRequested)
	s.OnEvent(event.SubagentCompleted, m.onSubagentCompleted)
	s.OnEvent(event.SubagentAttention, m.onSubagentAttention)
	s.OnEvent(event.SessionArchived, m.onSessionArchived)
	// A session's own stdio MCP processes end with it, and when no
	// client is attached and no turn runs (Claude Code's end with its
	// process: the terminal closed, the -p run finished).
	for _, typ := range []string{event.SessionArchived, event.SessionTerminated, event.SessionCompleted, event.SessionFailed} {
		s.OnEvent(typ, func(_ context.Context, env events.Envelope) { m.dropSessionMCP(env.SessionID) })
	}
	s.RegisterDetachObserver(func(ctx context.Context, sessionID, _ string) { m.idleSessionMCP(ctx, sessionID) })
	for _, typ := range []string{event.TurnCompleted, event.TurnFailed, event.TurnCancelled, event.TurnInterrupted} {
		s.OnEvent(typ, func(ctx context.Context, env events.Envelope) { m.idleSessionMCP(ctx, env.SessionID) })
	}
	s.OnEvent(EventSkillLoaded, m.onSkillLoaded)
	for _, typ := range []string{event.SessionArchived, event.SessionTerminated} {
		s.OnEvent(typ, func(_ context.Context, env events.Envelope) { observability.DisableSessionDebug(env.SessionID) }) // /debug's log
	}
	s.OnEvent(event.SessionCompacted, m.onSessionCompacted)
	s.OnEvent(event.InstructionsLoaded, m.onInstructionsLoaded)
	s.OnEvent(event.SessionConfigChanged, m.postModelSwitch)
	s.OnEvent(event.SessionConfigChanged, m.dropSelection)
	s.RegisterWorktreeHookProvider(m.worktreeHookFor)
	m.registerFileHooks(s.OnEvent)
	s.RegisterConfigValidator(application.ConfigModel, m.preModelSwitch)
	s.RegisterConfigChangeObserver(m.onConfigChange)
	s.RegisterConfigChangeGate(m.gateConfigChange)
	// A trust decision changes which project extensions load (load):
	// the snapshots read under the old decision are dropped at once,
	// not after snapshotTTL.
	s.RegisterTrustObserver(func() { m.invalidate("") })
	return nil
}

// Recover implements application.Module. Extension state is derived
// from files and from migration-0013 rows on demand, so there is nothing
// to replay.
func (m *Module) Recover(context.Context) error { return nil }

// Close implements application.Module: stops every MCP server.
func (m *Module) Close(context.Context) error {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	if m.removeNotifier != nil {
		m.removeNotifier()
	}
	m.closeSkillWatch()
	m.stopAllTasks()
	if m.stopWatch != nil {
		m.stopWatch()
	}
	if m.pool != nil {
		m.pool.Close()
	}
	return nil
}

// TrustModuleName is the application module that decides workspace
// trust (BE-A).
const TrustModuleName = "trust"

// trusted reports whether project-scope extensions of path may load.
// The "trust" module decides. When the daemon has no trust module (or
// it does not implement TrustChecker), or the check fails, the
// workspace is untrusted: project files can run code, so the safe
// default is not to load them.
func (m *Module) trusted(ctx context.Context, path string) bool {
	tm := m.app.Module(TrustModuleName)
	if tm == nil {
		return false
	}
	tc, ok := tm.(TrustChecker)
	if !ok {
		m.app.Logger().Warn("extensions: trust module does not implement Trusted; treating workspaces as untrusted")
		return false
	}
	trusted, err := tc.Trusted(ctx, path)
	if err != nil {
		m.app.Logger().Warn("extensions: trust check failed; treating workspace as untrusted", "path", path, "err", err)
		return false
	}
	return trusted
}

// Approval states of an MCP server.
const (
	approvalApproved    = "approved"
	approvalPending     = "pending"
	approvalDenied      = "denied"
	approvalNotRequired = "not_required"
)

// serverEntry is one MCP server definition with its gate state.
type serverEntry struct {
	cfg mcp.ServerConfig
	// approval is one of the approval* constants (project servers need
	// one; other scopes are approvalNotRequired).
	approval string
	// enabled is false when the definition or the workspace switch
	// (mcp.set_enabled) turns the server off.
	enabled bool
	// gate is "" (may run), "pending_approval", "denied" or "disabled".
	gate string
}

func newServerEntry(c mcp.ServerConfig, approval string, enabled bool) serverEntry {
	e := serverEntry{cfg: c, approval: approval, enabled: enabled}
	switch {
	case !enabled:
		e.gate = "disabled"
	case approval == approvalPending:
		e.gate = "pending_approval"
	case approval == approvalDenied:
		e.gate = "denied"
	}
	return e
}

// pluginEntry is one discovered plugin with its enablement.
type pluginEntry struct {
	p *plugins.Plugin
	// status is "enabled", "disabled", "changed" (enabled for a
	// different content digest) or "blocked" (enabled, refused by the
	// managed plugin policy).
	status string
	// person: a session plugin of a directory that a person named on
	// the command line at a terminal (ConfigPluginDirsPerson).
	person bool
}

// snapshot is everything the extensions of one workspace provide.
type snapshot struct {
	workspace string
	// key is the pool key of the snapshot's MCP servers: the workspace,
	// or a variant of it for sessions with a dynamic scope
	// (mcp.WorkspaceKey).
	key      string
	loadedAt time.Time
	// off is true when extensions are disabled (session or daemon).
	off     bool
	trusted bool
	// reduced is the session's reduced mode (application.ReducedBare:
	// user and project skills and commands are not listed).
	reduced string
	// offCommands are the commands of the user's and the project's
	// folders that skillOverrides turns off: not in commands, kept to
	// answer their names and to list them in /skills.
	offCommands []extensions.Command
	// managedHooks: only managed plugins' hooks may run in the
	// snapshot's sessions, with managed pluginRedirects set
	// (mcpSel.managedHooks, plugin_redirects.go snapMarket).
	managedHooks bool
	// noSlash is true with slash_commands "off": no skill, bundled ones
	// included (Claude Code's --disable-slash-commands).
	noSlash bool

	commands []extensions.Command
	skills   []extensions.Skill
	hooks    []hooks.Hook
	// hooksOff is why the session's settings stop hooks ("" = they do
	// not; "settings" = disableAllHooks, "managed" = disableAllHooks of
	// the managed settings); hooksManagedOnly is allowManagedHooksOnly;
	// hooksConfigured counts the hooks before that filtering.
	hooksOff         string
	hooksManagedOnly bool
	hooksConfigured  int
	// heldHooks are the UserPromptSubmit hooks that hold the tools
	// instead of the prompt (plugin_holds_tools.go); they are not in
	// hooks.
	heldHooks []hooks.Hook
	// heldPost names the PostToolUse hooks that set holdsTools
	// (heldPostKey): they stay in hooks, and their rewrite of a tool's
	// output is dropped.
	heldPost map[string]bool
	servers  []serverEntry
	plugins  []pluginEntry
	problems []extensions.Problem
	// pluginErrors counts the plugin load problems (discovery, policy):
	// Claude Code's "N errors during load" of /reload-plugins.
	pluginErrors int

	// held is set when the snapshot keeps the plugin MCP servers that
	// were in effect instead of the ones on disk (reload_hold.go).
	held *heldReload

	// noShell is set in a session's view when disableSkillShellExecution
	// is on (settings_policy.go).
	noShell bool

	// fp is the fingerprint of the loaded content (promptstate.go).
	fp string
}

// loadedSkills counts the skills read from disk (not the bundled ones).
func (s *snapshot) loadedSkills() int {
	n := 0
	for _, sk := range s.skills {
		if !sk.Bundled() {
			n++
		}
	}
	return n
}

func (s *snapshot) skill(name string) (extensions.Skill, bool) {
	for _, sk := range s.skills {
		if sk.Name == name {
			return sk, true
		}
	}
	for _, sk := range s.skills {
		if slices.Contains(sk.Aliases, name) {
			return sk, true
		}
	}
	return extensions.Skill{}, false
}

func (s *snapshot) command(name string) (extensions.Command, bool) {
	for _, c := range s.commands {
		if c.Name == name {
			return c, true
		}
	}
	return extensions.Command{}, false
}

func (s *snapshot) server(name string) (serverEntry, bool) {
	for _, e := range s.servers {
		if e.cfg.Name == name {
			return e, true
		}
	}
	return serverEntry{}, false
}

// extensionsOff reports whether a session config turns extensions off.
func (m *Module) extensionsOff(sessionConfig map[string]string) bool {
	return m.cfg.Extensions.Disabled || sessionConfig[ConfigKey] == "off"
}

// viewFor returns the snapshot a session sees.
func (m *Module) viewFor(ctx context.Context, sessionID, workspace string, sessionConfig map[string]string, force bool) *snapshot {
	if m.extensionsOff(sessionConfig) {
		return &snapshot{workspace: workspace, key: workspace, off: true}
	}
	// --project-config-root: the project extensions come from that
	// directory.
	own := workspace
	workspace = m.app.ConfigRoot(ctx, sessionID, workspace)
	sel := m.selection(ctx, sessionID, sessionConfig)
	sel.configRoot = workspace != own
	key := mcp.WorkspaceKey(workspace, sel.variant())
	owner := ""
	if sessionID != "" {
		owner = m.mcpOwner(ctx, sessionID)
		var left []string
		m.mu.Lock()
		// A session whose dynamic scope changed leaves its old variant.
		for k, ids := range m.sessions {
			if k != key && ids[sessionID] && mcp.WorkspaceDir(k) == workspace {
				delete(ids, sessionID)
				if owner == sessionID {
					left = append(left, k)
				}
			}
		}
		if m.sessions[key] == nil {
			m.sessions[key] = map[string]bool{}
		}
		m.sessions[key][sessionID] = true
		m.mu.Unlock()
		m.ensureSkillWatch(workspace, sessionID, sel.configRoot) // skills_watch.go
		m.applyRedirectsOnce(ctx, workspace)                     // plugin_redirects.go
		m.autoUpdateOnce(ctx, sessionID, workspace)              // plugin_autoupdate.go
		for _, k := range left {
			// Its stdio processes of the old set end.
			m.pool.DropSessionKey(mcp.SessionKey(k, owner))
		}
	}
	snap := m.snapshotFor(ctx, workspace, sel, force)
	if owner != "" {
		// The session's view reaches the pool through its own key: its
		// stdio servers run as processes of its own (mcp.SessionKey).
		c := *snap
		c.key = mcp.SessionKey(snap.key, owner)
		snap = &c
		// MCP_TIMEOUT and MCP_TOOL_TIMEOUT of the shell the session was
		// started from (mcp_session_env.go).
		m.applySessionMCPEnv(ctx, owner, c.key)
	}
	if sessionID != "" {
		m.announceApprovals(ctx, sessionID, snap)
	}
	// The steps below read the session's settings once between them.
	vctx := m.withViewSettings(ctx, sessionID)
	snap = m.withSessionSkills(vctx, sessionID, snap, sessionConfig)
	snap = m.withMCPSkills(snap)
	snap = m.withBundledSkills(vctx, sessionID, snap)
	// A subagent's frontmatter hooks come with its session's hooks
	// (hooks_frontmatter.go), from its definition.
	snap = m.withSessionHooks(ctx, sessionID, snap)
	snap = m.withSessionSettings(vctx, sessionID, snap)
	snap = m.withWorkflows(vctx, sessionID, snap)
	snap = m.withBundled(vctx, sessionID, snap)
	// Last: allowManagedPermissionRulesOnly takes the allowed-tools of
	// every command and skill the steps above listed, but the trusted
	// ones (managed_grants.go).
	snap = m.withManagedGrants(vctx, sessionID, snap)
	if sessionConfig[ConfigSlashCommands] == "off" {
		// A copy: the snapshot is shared by the workspace's sessions.
		c := *snap
		c.skills, c.commands, c.noSlash = nil, nil, true
		return &c
	}
	return snap
}

// view resolves a session and returns its snapshot.
func (m *Module) view(ctx context.Context, sessionID string, force bool) (*snapshot, error) {
	sess, err := m.app.SessionGet(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	return m.viewFor(ctx, sess.ID, sess.WorkspacePath, sess.Config, force), nil
}

// invalidate drops the cached snapshot of a workspace ("" = all).
func (m *Module) invalidate(workspace string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dropped++
	if workspace == "" {
		m.snapshots = map[string]*snapshot{}
		return
	}
	for k := range m.snapshots {
		if mcp.WorkspaceDir(k) == workspace {
			delete(m.snapshots, k)
		}
	}
}

// snapshotFor returns the snapshot of a workspace for a dynamic MCP
// scope (the zero mcpSel: the workspace's own server set).
func (m *Module) snapshotFor(ctx context.Context, workspace string, sel mcpSel, force bool) *snapshot {
	key := workspace
	if v := sel.variant(); v != "" {
		key = mcp.WorkspaceKey(workspace, v)
	}
	return m.snapshotKeyed(ctx, workspace, key, sel, force)
}

func (m *Module) snapshotKeyed(ctx context.Context, wsPath, workspace string, sel mcpSel, force bool) *snapshot {
	m.mu.Lock()
	cached := m.snapshots[workspace]
	m.mu.Unlock()
	if cached != nil && !force && time.Since(cached.loadedAt) < snapshotTTL {
		return cached
	}
	m.loadMu.Lock()
	defer m.loadMu.Unlock()
	if !force {
		m.mu.Lock()
		cached = m.snapshots[workspace]
		m.mu.Unlock()
		if cached != nil && time.Since(cached.loadedAt) < snapshotTTL {
			return cached
		}
	}
	if force {
		// An explicit reload (/reload-skills, /reload-plugins): the
		// folders are read again, with no ConfigChange gate, as Claude
		// Code's /reload-skills.
		m.dropHeld(wsPath)
	}
	m.mu.Lock()
	dropped := m.dropped
	m.mu.Unlock()
	snap := m.load(ctx, wsPath, sel)
	snap.key = workspace
	m.holdPluginMCP(workspace, snap, force) // the /reload-plugins prompt-cache gate
	snap.fp = snap.fingerprint()
	m.mu.Lock()
	kept := !m.closed && m.dropped == dropped
	if kept {
		m.snapshots[workspace] = snap
	}
	m.mu.Unlock()
	if kept {
		m.syncPool(workspace, snap) // a dropped one: the next load syncs
	}
	return snap
}

// load builds the snapshot of a workspace from disk, the daemon
// configuration and the stored decisions.
func (m *Module) load(ctx context.Context, workspace string, sel mcpSel) *snapshot {
	snap := &snapshot{workspace: workspace, key: workspace, loadedAt: time.Now()}
	// Claude Code 2.1.337 trusts the folder of a non-interactive run
	// (Sg: print mode skips the trust dialog), so its project hooks,
	// skills, commands, plugins and .mcp.json load; with
	// --ignore-persisted-trust it reads the folder as untrusted whatever
	// was recorded (uve, J_).
	snap.trusted = workspace != "" && !sel.trustIgnored() && (sel.runTrusted() || m.trusted(ctx, workspace))
	log := m.app.Logger()
	db := m.app.DB().SQL()
	_ = log
	problem := func(path, msg string) {
		snap.problems = append(snap.problems, extensions.Problem{Path: path, Message: msg})
	}
	// A settings file that sets both extraKnownMarketplaces and its
	// alias additionalMarketplaces: Claude Code's warning.
	aliasProject := ""
	if snap.trusted {
		aliasProject = workspace
	}
	for _, p := range market.NewFileSettings(aliasProject).AliasIgnored() {
		problem(p, market.ExtraKnownAliasWarning)
	}

	// --- plugins (decides which plugin components join below) ---
	type scoped struct {
		parent, scope, key string
	}
	// Which sources load (Claude Code 2.1.339, live): --setting-sources
	// also decides whose skills, commands, plugins and hooks load; safe
	// mode loads none of the user's or the project's; bare mode loads no
	// installed plugin and no hook, and keeps skills and commands out of
	// the lists (they still run as /name).
	snap.reduced = sel.reduced
	snap.managedHooks = sel.managedHooks
	safe, bare := sel.reduced == application.ReducedSafe, sel.reduced == application.ReducedBare
	fromUser := !sel.noUserSettings && !safe
	fromProject := snap.trusted && !sel.noProjectSettings && !safe
	var pluginDirs []scoped
	if fromProject && !bare {
		pluginDirs = append(pluginDirs, scoped{filepath.Join(workspace, ".sxh", "plugins"), plugins.ScopeProject, workspace})
	}
	if m.userDir != "" && fromUser && !bare {
		pluginDirs = append(pluginDirs, scoped{plugins.UserPluginsDir(m.userDir), plugins.ScopeUser, store.UserScope})
	}
	var enabled []*plugins.Plugin
	seenPlugin := map[string]bool{}
	policy := plugins.LoadPolicy(m.PolicyFile)
	if policy.Err != "" {
		problem(policy.Source, "managed plugin policy: "+policy.Err+" (no plugin is loaded until it is fixed)")
	}
	for _, d := range pluginDirs {
		list, probs := plugins.Discover(d.parent, d.scope)
		for _, p := range probs {
			problem(p.Path, p.Message)
		}
		snap.pluginErrors += len(probs)
		states, err := store.PluginStates(ctx, db, d.key)
		if err != nil {
			log.Warn("extensions: plugin states", "err", err)
		}
		for _, p := range list {
			e := pluginEntry{p: p, status: "disabled"}
			if st, ok := states[p.Name]; ok && st.Enabled {
				if st.Digest == p.Digest {
					e.status = "enabled"
				} else {
					e.status = "changed"
				}
			}
			if e.status == "enabled" {
				// The managed policy also covers plugins enabled before
				// it was written: they stop loading.
				if ok, reason := policy.Check(p.Name, p.Digest); !ok {
					e.status = "blocked"
					problem(p.Dir, reason)
					snap.pluginErrors++
				}
			}
			if seenPlugin[p.Name] && e.status == "enabled" {
				// A project plugin with the same name as a user plugin:
				// the first (project) one wins.
				e.status = "disabled"
				problem(p.Dir, "plugin "+p.Name+" is shadowed by a plugin of the same name in another scope")
			}
			if e.status == "enabled" {
				seenPlugin[p.Name] = true
				enabled = append(enabled, p)
			}
			snap.plugins = append(snap.plugins, e)
		}
	}
	// Plugins installed from a marketplace (Claude Code's
	// installed_plugins.json), on where enabledPlugins says so.
	enabled = append(enabled, m.loadMarketPlugins(snap, workspace, policy, seenPlugin, problem)...)
	// The session's own plugins (--plugin-dir): enabled for the session
	// only, and over the installed plugins of the same name.
	if !safe {
		enabled = m.sessionPlugins(snap, sel, enabled, problem)
	}

	// --- commands and skills ---
	// Claude Code 2.1.337's order, first wins: the user's folders, then
	// the project's (managed, user, project, additional; legacy commands
	// after every skill: invocables).
	// Skills: the managed folder first (Claude Code's policy skills),
	// and the project's folders from the workspace up to the root of its
	// repository. --setting-sources decides the user and project folders.
	var cmdRoots []extensions.Root
	if fromUser {
		cmdRoots = extensions.UserCommandRoots(m.userDir)
	}
	skillRoots := m.skillRootsOf(workspace, fromUser, fromProject, !sel.configRoot)
	if fromProject {
		cmdRoots = append(cmdRoots, extensions.ProjectCommandRootsOf(workspace, !sel.configRoot)...)
	}
	if fromProject && !sel.runTrusted() {
		// Folders above the workspace that are not trusted (a
		// repository not trusted, its folder trusted on its own).
		m.markUntrusted(ctx, workspace, skillRoots)
		m.markUntrusted(ctx, workspace, cmdRoots)
	}
	// A folder of a skills directory with .claude-plugin/plugin.json is
	// the plugin "<name>@skills-dir", loaded without an install.
	for _, dir := range extensions.SkillsDirPlugins(m.skillsDirRoots(skillRoots, sel.restrictPersonal)) {
		p, err := plugins.Load(dir, plugins.ScopeUser)
		if err != nil {
			problem(dir, err.Error())
			snap.pluginErrors++
			continue
		}
		p.Marketplace = plugins.SkillsDirMarketplace
		if mk := m.marketFor(workspace, snap.trusted); mk != nil && !mk.Enabled(p.ID()) {
			// `plugin disable <name>@skills-dir`: enabledPlugins false.
			snap.plugins = append(snap.plugins, pluginEntry{p: p, status: "disabled"})
			continue
		}
		if seenPlugin[p.Name] {
			problem(dir, "plugin "+p.Name+" is shadowed by a plugin of the same name in another scope")
			continue
		}
		if ok, reason := policy.Check(p.Name, p.Digest); !ok {
			problem(p.Dir, reason)
			snap.pluginErrors++
			snap.plugins = append(snap.plugins, pluginEntry{p: p, status: "blocked"})
			continue
		}
		seenPlugin[p.Name] = true
		enabled = append(enabled, p)
		snap.plugins = append(snap.plugins, pluginEntry{p: p, status: "enabled"})
	}
	// A plugin whose dependencies are unmet does not load.
	enabled = dropUnsatisfied(snap, enabled, problem)
	var probs []extensions.Problem
	// The folders as first read while the workspace is watched
	// (skills_hold.go).
	snap.commands, probs = m.heldCommands(workspace, cmdRoots)
	snap.problems = append(snap.problems, probs...)
	snap.skills, probs = m.heldSkills(workspace, skillRoots)
	snap.problems = append(snap.problems, probs...)
	for _, p := range enabled {
		// Plugin components are already namespaced "<plugin>:<name>", so
		// they cannot collide with unnamespaced ones.
		snap.commands = append(snap.commands, p.Commands...)
		snap.skills = append(snap.skills, p.Skills...)
		for _, msg := range p.Problems {
			problem(p.Dir, msg)
		}
	}
	sort.SliceStable(snap.commands, func(i, j int) bool { return snap.commands[i].Name < snap.commands[j].Name })
	sort.SliceStable(snap.skills, func(i, j int) bool { return snap.skills[i].Name < snap.skills[j].Name })

	// --- hooks: user config, trusted project settings, enabled plugins ---
	if fromUser && !bare {
		snap.hooks = personalHooks(hooks.FromConfig(m.cfg.Hooks.ByEvent(), "user", "config:hooks"), sel.restrictPersonal)
	}
	// Settings files (docs/config.md), lowest scope first: user, then the
	// project and local files of a trusted workspace, then managed. A
	// source left out of setting_sources brings no hooks; safe mode keeps
	// the managed file's alone, and bare mode runs none.
	var settingsFiles []struct{ path, scope string }
	if fromUser && !bare {
		settingsFiles = append(settingsFiles, struct{ path, scope string }{settings.ResolvePaths().User, "user"})
	}
	if fromProject && !bare {
		settingsFiles = append(settingsFiles, struct{ path, scope string }{hooks.ProjectSettingsPath(workspace), "project"})
	}
	if snap.trusted && !safe && !bare && !sel.noLocalSettings {
		settingsFiles = append(settingsFiles, struct{ path, scope string }{settings.LocalPath(workspace), "local"})
	}
	if bare {
		settingsFiles = nil
	}
	if !bare {
		settingsFiles = append(settingsFiles, struct{ path, scope string }{settings.ResolvePaths().Managed, "managed"})
	}
	for _, f := range settingsFiles {
		if f.path == "" {
			continue
		}
		list, warnings, err := hooks.LoadSettingsFile(f.path, f.scope)
		if err != nil {
			problem(f.path, err.Error())
		}
		for _, w := range warnings {
			problem(f.path, w)
		}
		if f.scope == "user" {
			list = personalHooks(list, sel.restrictPersonal)
		}
		snap.hooks = append(snap.hooks, list...)
	}
	// Bare mode runs the hooks of managed plugins alone (Claude Code
	// 2.1.353 --bare: "the hooks of your organization's managed plugins
	// are unaffected").
	managedPlugin := func(p *plugins.Plugin) bool {
		return p.Marketplace != "" && (&market.Market{Settings: market.NewFileSettings("")}).ManagedEnabled(p.ID())
	}
	var pluginConfigs map[string]any
	if len(enabled) > 0 {
		pluginConfigs = m.pluginConfigs(ctx, workspace)
	}
	for _, p := range enabled {
		if !bare || managedPlugin(p) {
			var options map[string]string
			if len(p.Hooks) > 0 {
				options = plugins.HookOptions(p, pluginConfigs)
			}
			for _, h := range p.Hooks {
				h.PluginMarketplace = p.Marketplace
				h.Options = options
				if holdsToolsHook(p, h) {
					// OWN-032: plugin_holds_tools.go.
					snap.heldHooks = append(snap.heldHooks, h)
					continue
				}
				if holdsToolsPostHook(p, h) {
					if snap.heldPost == nil {
						snap.heldPost = map[string]bool{}
					}
					snap.heldPost[heldPostKey(h)] = true
				}
				snap.hooks = append(snap.hooks, h)
			}
		}
	}

	// --- MCP servers (mcp_scopes.go) ---
	m.loadServers(ctx, snap, sel, enabled)
	sort.SliceStable(snap.servers, func(i, j int) bool { return snap.servers[i].cfg.Name < snap.servers[j].cfg.Name })
	return snap
}

// counts summarises a snapshot (extensions.reload result).
func (s *snapshot) counts() map[string]int {
	out := map[string]int{
		"commands": len(s.commands), "skills": s.loadedSkills(), "hooks": len(s.hooks) + len(s.heldHooks),
		"mcp_servers": len(s.servers), "plugins": 0, "agents": 0,
		"output_styles": 0, "themes": 0, "problems": len(s.problems),
	}
	// Claude Code's /reload-plugins counts the enabled plugins'
	// components: skills (commands and skills), hooks, MCP servers, LSP
	// servers (sxh plugins have none), and the plugin load errors.
	out["plugin_skills"], out["plugin_hooks"], out["plugin_mcp_servers"], out["plugin_lsp_servers"] = 0, 0, 0, 0
	out["plugin_errors"] = s.pluginErrors
	for _, e := range s.plugins {
		if e.status != "enabled" {
			continue
		}
		out["plugin_skills"] += len(e.p.Commands) + len(e.p.Skills)
		out["plugin_hooks"] += len(e.p.Hooks)
		out["plugin_mcp_servers"] += len(e.p.MCPServers)
		out["plugin_errors"] += len(e.p.Problems)
		out["plugins"]++
		out["agents"] += len(e.p.Agents)
		out["output_styles"] += len(e.p.OutputStyles)
		out["themes"] += len(e.p.Themes)
	}
	return out
}

// sessionsOf lists the sessions known to use a workspace: every one for
// a workspace path, those of one MCP server set for a variant key
// (mcp.WorkspaceKey).
func (m *Module) sessionsOf(workspace string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	exact := mcp.WorkspaceDir(workspace) != workspace
	for key, ids := range m.sessions {
		if key != workspace && (exact || mcp.WorkspaceDir(key) != workspace) {
			continue
		}
		for id := range ids {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

// sessionsOfKey lists the sessions of exactly one MCP server set; for a
// session key (mcp.SessionKey), the sessions of the set that use that
// session's processes.
func (m *Module) sessionsOfKey(key string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	owner := mcp.KeySession(key)
	base := mcp.BaseKey(key)
	out := make([]string, 0, len(m.sessions[base]))
	for id := range m.sessions[base] {
		if owner == "" || id == owner || m.mcpOwners[id] == owner {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

// mcpOwner is the session whose stdio MCP processes sessionID uses: its
// main session (cached).
func (m *Module) mcpOwner(ctx context.Context, sessionID string) string {
	m.mu.Lock()
	owner, ok := m.mcpOwners[sessionID]
	m.mu.Unlock()
	if ok {
		return owner
	}
	owner = m.app.SessionRoot(ctx, sessionID)
	if owner == "" {
		owner = sessionID
	}
	m.mu.Lock()
	m.mcpOwners[sessionID] = owner
	m.mu.Unlock()
	return owner
}

// idleSessionMCP stops the stdio MCP processes a session's tree started
// when no client is attached to it and none of its sessions runs a turn
// or waits for a call moved to the background:
// in Claude Code they live as long as the process, which ends when its
// terminal closes or its -p run finishes. The next use starts them again
// with the same session variables.
func (m *Module) idleSessionMCP(ctx context.Context, sessionID string) {
	if sessionID == "" || m.pool == nil {
		return
	}
	owner := m.mcpOwner(ctx, sessionID)
	if len(m.pool.SessionStates(owner)) == 0 {
		return // no process of its own
	}
	tree := []string{owner}
	m.mu.Lock()
	for id, o := range m.mcpOwners {
		if o == owner && id != owner {
			tree = append(tree, id)
		}
	}
	m.mu.Unlock()
	for _, id := range tree {
		if atts, err := m.app.SessionAttachments(ctx, id); err != nil || len(atts) > 0 {
			return
		}
		if sess, err := m.app.SessionGet(ctx, id); err == nil && sess.CurrentTurnID != "" && !sess.Status.Terminal() {
			return
		}
	}
	// A call moved to the background is work of the session too: its
	// server stays until it answered (a -p run with an input stream
	// detaches after each turn, and Claude Code 2.1.358 delivers such a
	// call's result in a later turn of the stream; live, parity run
	// oddend/mcp-earlier-sdk).
	if m.calls.runningIn(tree) {
		return
	}
	m.pool.DropSession(owner)
}

// dropSessionMCP stops the stdio MCP processes of a session that ended
// (a subagent's are its main session's: nothing to stop).
func (m *Module) dropSessionMCP(sessionID string) {
	if sessionID != "" {
		// Its plugin agents are read again if it runs again, as a new
		// Claude Code process reads them (plugin_agents_cache.go).
		m.agentDefs.drop(sessionID)
		m.dropSkillWatch(sessionID)
	}
	if sessionID == "" || m.pool == nil {
		return
	}
	m.mu.Lock()
	for id, owner := range m.mcpOwners {
		if id == sessionID || owner == sessionID {
			delete(m.mcpOwners, id)
		}
	}
	for k := range m.mcpWasConnected {
		if strings.Contains(k, "\x01"+sessionID+"\x00") { // mcp.SessionKey + "\x00" + server
			delete(m.mcpWasConnected, k)
		}
	}
	delete(m.mcpToldConnecting, sessionID)
	m.mu.Unlock()
	m.pool.DropSession(sessionID)
}

// firstSeen records an event id and reports whether it is new
// (listeners may be delivered the same envelope twice).
func (m *Module) firstSeen(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.seenEvents[id] {
		return false
	}
	m.seenEvents[id] = true
	m.seenOrder = append(m.seenOrder, id)
	if len(m.seenOrder) > 4096 {
		delete(m.seenEvents, m.seenOrder[0])
		m.seenOrder = m.seenOrder[1:]
	}
	return true
}

// pluginOutputStyles lists the output-style files of the plugins
// enabled for a session's workspace ("<plugin>:<name>" styles, EXT-12).
func (m *Module) pluginOutputStyles(ctx context.Context, sess *session.Session) []outputstyles.PluginFile {
	if sess == nil {
		return nil
	}
	snap := m.viewFor(ctx, "", sess.WorkspacePath, sess.Config, false)
	if snap.off {
		return nil
	}
	var out []outputstyles.PluginFile
	for _, e := range snap.plugins {
		if e.status != "enabled" {
			continue
		}
		for _, c := range e.p.OutputStyles {
			out = append(out, outputstyles.PluginFile{Plugin: e.p.Name, Path: c.Path})
		}
	}
	return out
}

// markUntrusted sets Root.Untrusted on the project roots of folders
// above workspace that the session does not trust (Claude Code 2.1.341:
// skills and commands higher up in an untrusted repository load, but
// cannot run shell commands, pre-approve tools or set hooks).
func (m *Module) markUntrusted(ctx context.Context, workspace string, roots []extensions.Root) {
	known := map[string]bool{}
	for i, r := range roots {
		if r.Scope != extensions.ScopeProject {
			continue
		}
		folder := filepath.Dir(filepath.Dir(r.Dir)) // <folder>/.claude/skills
		if folder == workspace {
			continue
		}
		t, ok := known[folder]
		if !ok {
			t = m.trusted(ctx, folder)
			known[folder] = t
		}
		if !t {
			roots[i].Untrusted = folder
		}
	}
}

// skillRoots are the skills directories of a workspace: the managed
// folder, the user's, and (trusted) the project's from the workspace up
// to the root of its repository.
func (m *Module) skillRoots(workspace string, trusted bool) []extensions.Root {
	return m.skillRootsFrom(workspace, true, trusted)
}

// skillRootsFrom is skillRoots with the user's and the project's folders
// switched by the setting sources of the session.
func (m *Module) skillRootsFrom(workspace string, user, project bool) []extensions.Root {
	return m.skillRootsOf(workspace, user, project, true)
}

// skillRootsOf is skillRootsFrom; worktreeFallback false leaves out the
// main checkout's folders of a linked git worktree.
func (m *Module) skillRootsOf(workspace string, user, project, worktreeFallback bool) []extensions.Root {
	roots := extensions.ManagedSkillRoots(settings.ResolvePaths().Managed)
	if user {
		roots = append(roots, extensions.UserSkillRoots(m.userDir)...)
	}
	if project && workspace != "" {
		roots = append(roots, extensions.ProjectSkillRootsOf(workspace, worktreeFallback)...)
	}
	return roots
}

// mcpLogDir is the root of the MCP servers' JSONL logs, ~/.sxh/cache
// (Claude Code: ~/.cache/claude-cli-nodejs); "" without a home.
func (m *Module) mcpLogDir() string {
	if !m.Home.Valid() {
		return ""
	}
	return m.Home.Join(sxhhome.CacheDir)
}
