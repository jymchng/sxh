package builtin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/workspace"
)

func schema(props string) json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":` + props + `,"additionalProperties":false}`)
}

// ShellConfig configures Bash.
type ShellConfig struct {
	// Timeout is the default timeout of one command (2m); MaxTimeout the
	// longest a call may ask for through its timeout parameter (10m).
	Timeout    time.Duration
	MaxTimeout time.Duration
	// MaxOutputBytes caps the buffered output per stream (1 MiB);
	// OutputLimit is what the model sees at most (30000 bytes): longer
	// output goes to a file.
	MaxOutputBytes int64
	OutputLimit    int
	ExtraEnv       []string
	// Shell overrides the detected shell when no Env is installed.
	Shell string
	// Env resolves the user's shell, the session's working directory and
	// its environment (see ShellEnv). nil runs in the workspace root.
	Env ShellEnv
	// Runner runs Bash through the daemon's process manager
	// (promotable foreground runs, run_in_background). nil runs the
	// command directly and offers no run_in_background.
	Runner ShellRunner
	// HideSearchTools leaves out Glob and Grep: Claude Code 2.1.337
	// offers them only when its tool list names them (the daemon's
	// tools.opt_in).
	HideSearchTools bool
	// Sandbox, when Enabled, tells the model its commands run inside the
	// command sandbox (the tool description explains the restrictions).
	Sandbox ShellSandbox
	// BackgroundLimit, when set, is how long a background command may
	// run before it is stopped, and BackgroundMax the longest `timeout`
	// a background call may ask for (Claude Code's background time
	// limit of a session nobody watches: -p, SDK). Zero: no limit.
	BackgroundLimit time.Duration
	BackgroundMax   time.Duration
	// NoBackground: background tasks are off in the session (Claude
	// Code's CLAUDE_CODE_DISABLE_BACKGROUND_TASKS): the tool has no
	// run_in_background parameter, ignores one that is sent, and does
	// not block a foreground sleep.
	NoBackground bool
	// Unattended: a session nobody watches (-p, the SDK), whose
	// run_in_background result is Claude Code 2.1.351's print-mode text.
	Unattended bool
	// EndsWithCaller reports a subagent its caller waits for: its
	// background commands end with its final response.
	EndsWithCaller func(ctx context.Context) bool
}

// ShellSandbox describes the command sandbox to the model.
type ShellSandbox struct {
	Enabled bool
	// AllowEscape offers the dangerously_disable_sandbox parameter.
	AllowEscape bool
	// Network describes what sandboxed commands reach ("no network
	// access", "only these hosts: ...").
	Network string
}

// DefaultShellConfig matches the documented daemon defaults.
func DefaultShellConfig() ShellConfig {
	return ShellConfig{Timeout: 2 * time.Minute, MaxTimeout: 10 * time.Minute, MaxOutputBytes: 1 << 20, OutputLimit: DefaultOutputLimit}
}

// RegisterAll installs the complete built-in tool set over the workspace.
func RegisterAll(reg *tools.Registry, ws *workspace.Workspace, cfg ShellConfig) error {
	builtins := []tools.Tool{
		&readFile{ws: ws},
		&writeFile{ws: ws},
		&editFile{ws: ws},
		&notebookEdit{ws: ws},
		&executeShell{ws: ws, cfg: cfg},
	}
	if !cfg.HideSearchTools {
		builtins = append(builtins, &searchFiles{ws: ws}, &searchText{ws: ws})
	}
	for _, t := range builtins {
		if err := reg.Register(t); err != nil {
			return fmt.Errorf("builtin: register %s: %w", t.Definition().Name, err)
		}
	}
	return nil
}

// arg decodes tool input JSON. A parameter dst does not know is passed
// over: the executor refused it already, where the tool does not take
// it (tools.CheckInput).
func arg(input json.RawMessage, dst any) error {
	return json.NewDecoder(bytes.NewReader(input)).Decode(dst)
}

// RegistryFor builds a fresh tool registry over one workspace. Tools are
// workspace-bound by construction, so each session execution gets its own
// registry; the definitions are identical for every session. It includes
// the tools of every globally registered ToolProvider.
func RegistryFor(ws *workspace.Workspace, cfg ShellConfig) (*tools.Registry, error) {
	return RegistryForSession(ws, cfg, SessionInfo{WorkspacePath: ws.Root()})
}

// SessionInfo describes the session a registry is built for. Providers
// must tolerate empty fields (tools.list builds a registry with no
// session).
type SessionInfo struct {
	SessionID     string
	TurnID        string
	WorkspacePath string
	Config        map[string]string
}

// ToolProvider contributes tools to a session's registry. It runs once per
// turn when the registry is built; returning an error fails the turn
// start. Tools needing daemon services capture them when the provider is
// created (per-daemon providers are passed to RegistryForSession by the
// application; see Services.RegisterToolProvider).
type ToolProvider func(ws *workspace.Workspace, info SessionInfo) ([]tools.Tool, error)

var (
	providersMu   sync.RWMutex
	toolProviders []namedProvider
)

type namedProvider struct {
	name string
	fn   ToolProvider
}

// RegisterToolProvider adds a process-wide ToolProvider for stateless
// tools (call it from an init() in tools/builtin/<area>.go). Registering
// a name twice replaces the earlier provider.
func RegisterToolProvider(name string, p ToolProvider) {
	if name == "" || p == nil {
		return
	}
	providersMu.Lock()
	defer providersMu.Unlock()
	for i, np := range toolProviders {
		if np.name == name {
			toolProviders[i].fn = p
			return
		}
	}
	toolProviders = append(toolProviders, namedProvider{name: name, fn: p})
}

// RegistryForSession builds a registry with the built-ins, the globally
// registered providers and any extra (per-daemon) providers. Duplicate
// tool names fail the build.
func RegistryForSession(ws *workspace.Workspace, cfg ShellConfig, info SessionInfo, extra ...ToolProvider) (*tools.Registry, error) {
	reg := tools.NewRegistry()
	if err := RegisterAll(reg, ws, cfg); err != nil {
		return nil, err
	}
	providersMu.RLock()
	all := make([]ToolProvider, 0, len(toolProviders)+len(extra))
	for _, np := range toolProviders {
		all = append(all, np.fn)
	}
	providersMu.RUnlock()
	all = append(all, extra...)
	for _, p := range all {
		if p == nil {
			continue
		}
		list, err := p(ws, info)
		if err != nil {
			return nil, fmt.Errorf("builtin: tool provider: %w", err)
		}
		for _, t := range list {
			if err := reg.Register(t); err != nil {
				return nil, fmt.Errorf("builtin: register %s: %w", t.Definition().Name, err)
			}
		}
	}
	RegisterClaudeCodeAliases(reg)
	return reg, nil
}

// Definitions returns the tool descriptors without binding a session
// workspace (protocol: tools.list): built-ins, global providers and the
// given extra providers.
func Definitions(extra ...ToolProvider) []tools.Definition {
	return DefinitionsWith(DefaultShellConfig(), extra...)
}

// DefinitionsWith is Definitions with a shell configuration (the search
// tools' opt-in, the background runner).
func DefinitionsWith(cfg ShellConfig, extra ...ToolProvider) []tools.Definition {
	tmp, err := os.MkdirTemp("", "sxh-defs-*")
	if err != nil {
		return nil
	}
	defer os.RemoveAll(tmp)
	ws, err := workspace.New(tmp)
	if err != nil {
		return nil
	}
	reg, err := RegistryForSession(ws, cfg, SessionInfo{}, extra...)
	if err != nil {
		return nil
	}
	return reg.List()
}

// DefinitionNames lists built-in tool names.
func DefinitionNames() []string {
	out := []string{}
	for _, d := range Definitions() {
		out = append(out, d.Name)
	}
	return out
}
