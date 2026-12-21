package daemonlink

import (
	"sort"
	"sync"
)

// Capabilities is the decoded runtime.capabilities result.
type Capabilities struct {
	ProtocolVersion string
	Version         string
	Methods         map[string]bool
	Features        map[string]bool
	Roles           []string
	// Runtime is where the daemon's socket lives and how the directory
	// was chosen (feature runtime_dir; zero from older daemons).
	Runtime RuntimeDir
}

// RuntimeDir is the "runtime" object of runtime.capabilities.
type RuntimeDir struct {
	Dir     string           `json:"dir"`
	Source  string           `json:"source"`
	Socket  string           `json:"socket"`
	Refused []RuntimeRefusal `json:"refused"`
}

// RuntimeRefusal is a runtime directory the daemon would not use.
type RuntimeRefusal struct {
	Dir    string `json:"dir"`
	Source string `json:"source"`
	Reason string `json:"reason"`
}

// Gate is a UI feature gate (design §7.4). Each gate is satisfied by a
// runtime.capabilities feature string or, for daemons that ship the
// method before advertising the feature, by the presence of its method.
type Gate string

// Gates and the capability strings they check (feature first, then
// method). Surfaces whose gate is closed render their honest unavailable
// form naming the missing capability.
const (
	GateTurnQueue        Gate = "turn_queue"        // feature turn_queue | method turn.queue.list
	GateSteer            Gate = "turn_steer"        // feature turn_steer | method turn.steer
	GateQueueMidTurn     Gate = "queue_mid_turn"    // feature queue_mid_turn (queued prompts taken at tool boundaries)
	GateSessionConfigure Gate = "session_configure" // feature session_configure | method session.configure
	GatePermissionModes  Gate = "permission_modes"  // feature permission_modes
	GateGrantScopes      Gate = "permission_grants" // feature permission_grants | method permission.rules.list
	GateInteractions     Gate = "interactions"      // feature interactions | method interaction.answer (questions, plan approval)
	GateUsage            Gate = "usage"             // feature usage | method session.usage
	GateModelSwitch      Gate = "model_switch"      // feature model_switch | method model.list
	GateCompaction       Gate = "compaction"        // feature compaction | method session.compact
	GateContext          Gate = "context"           // feature context | method session.context
	GateRewind           Gate = "rewind"            // feature rewind | method session.rewind
	GateFork             Gate = "fork"              // feature fork | method session.fork
	GateExport           Gate = "export"            // feature export | method session.export
	GateTodos            Gate = "todos"             // feature todos | method session.todos
	GateTasks            Gate = "tasks"             // feature tasks | method session.tasks
	GateSubAgents        Gate = "subagents"         // feature subagents | method session.tree
	GateProcesses        Gate = "processes"         // feature processes | method process.list
	GateShell            Gate = "user_shell"        // feature user_shell | method session.shell
	GateFileList         Gate = "workspace_files"   // feature workspace_files | method workspace.files
	GateGit              Gate = "workspace_git"     // feature workspace_git | method workspace.git_diff
	// GateGitRepos: workspace.git_diff takes `repo` and lists `repos`
	// (the /diff panel's tabs).
	GateGitRepos     Gate = "workspace_git_repos" // feature workspace_git_repos
	GateInstructions Gate = "instructions"        // feature instructions | method instructions.list
	GateMemory       Gate = "memory"              // feature memory | method memory.list
	GateCommands     Gate = "commands"            // feature commands | method commands.list
	GateMCP          Gate = "mcp"                 // feature mcp | method mcp.list
	GateHooks        Gate = "hooks"               // feature hooks | method hooks.list
	GateSnapshot     Gate = "session_snapshot"    // feature session_snapshot | method session.snapshot
	GateToolOutput   Gate = "tool_output"         // feature tool_output (live tool.output events)
	GateThinking     Gate = "thinking"            // feature thinking (reasoning deltas)
	GateSchedules    Gate = "schedules"           // feature schedules | method schedule.list
	GateMessaging    Gate = "messaging"           // feature messaging | method session.send_message
)

// gateMethods maps gates to the method whose presence also opens them.
var gateMethods = map[Gate]string{
	GateTurnQueue:        "turn.queue.list",
	GateSteer:            "turn.steer",
	GateSessionConfigure: "session.configure",
	GateGrantScopes:      "permission.rules.list",
	GateInteractions:     "interaction.answer",
	GateUsage:            "session.usage",
	GateModelSwitch:      "model.list",
	GateCompaction:       "session.compact",
	GateContext:          "session.context",
	GateRewind:           "session.rewind",
	GateFork:             "session.fork",
	GateExport:           "session.export",
	GateTodos:            "session.todos",
	GateTasks:            "session.tasks",
	GateSubAgents:        "session.tree",
	GateProcesses:        "process.list",
	GateShell:            "session.shell",
	GateFileList:         "workspace.files",
	GateGit:              "workspace.git_diff",
	GateInstructions:     "instructions.list",
	GateMemory:           "memory.list",
	GateCommands:         "commands.list",
	GateMCP:              "mcp.list",
	GateHooks:            "hooks.list",
	GateSnapshot:         "session.snapshot",
	GateSchedules:        "schedule.list",
	GateMessaging:        "session.send_message",
}

var (
	gateMu      sync.RWMutex
	gateExtra   = map[Gate][]string{} // extra methods per gate
	gateAliases = map[Gate][]string{} // extra feature strings per gate
)

// RegisterGate lets a feature file declare (or extend) a gate without
// editing this file: the gate opens when the daemon advertises any of the
// feature strings in aliases, the gate's own name, or serves any of
// methods. Call it from init().
func RegisterGate(g Gate, methods []string, aliases ...string) {
	gateMu.Lock()
	defer gateMu.Unlock()
	gateExtra[g] = append(gateExtra[g], methods...)
	gateAliases[g] = append(gateAliases[g], aliases...)
}

// Gate reports whether the daemon supports a gated surface.
func (c Capabilities) Gate(g Gate) bool {
	if c.Features[string(g)] {
		return true
	}
	if m, ok := gateMethods[g]; ok && c.Methods[m] {
		return true
	}
	gateMu.RLock()
	defer gateMu.RUnlock()
	for _, f := range gateAliases[g] {
		if c.Features[f] {
			return true
		}
	}
	for _, m := range gateExtra[g] {
		if c.Methods[m] {
			return true
		}
	}
	return false
}

// HasMethod reports whether the daemon serves a method.
func (c Capabilities) HasMethod(m string) bool { return c.Methods[m] }

// Requirement describes what a gate needs, for unavailable reasons:
// "needs daemon support (turn_queue)".
func (g Gate) Requirement() string {
	if m, ok := gateMethods[g]; ok {
		return string(g) + " / " + m
	}
	return string(g)
}

// FeatureList returns the advertised features sorted (for /status).
func (c Capabilities) FeatureList() []string {
	out := make([]string, 0, len(c.Features))
	for f := range c.Features {
		out = append(out, f)
	}
	sort.Strings(out)
	return out
}

// CapabilitiesFrom builds Capabilities from lists (tests, FakeLink).
func CapabilitiesFrom(version string, methods, features []string) Capabilities {
	c := Capabilities{Version: version, ProtocolVersion: "1.0", Methods: map[string]bool{}, Features: map[string]bool{}}
	for _, m := range methods {
		c.Methods[m] = true
	}
	for _, f := range features {
		c.Features[f] = true
	}
	return c
}
