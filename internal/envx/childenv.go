package envx

import (
	"strconv"
	"strings"
)

// Place is where a session starts a child process. Claude Code 2.1.341
// sets a different set of variables in each (captured live, 2026-12-10).
type Place int

const (
	// PlaceBash: the model's shell commands (Bash, monitors, the user's
	// "!" commands).
	PlaceBash Place = iota
	// PlaceHook: command hooks.
	PlaceHook
	// PlaceMCP: stdio MCP servers.
	PlaceMCP
	// PlaceStatusLine: the statusLine command (run by the terminal UI).
	PlaceStatusLine
)

// Values of CLAUDE_CODE_ENTRYPOINT (SXH_ENTRYPOINT).
const (
	EntrypointCLI    = "cli"     // an interactive session
	EntrypointSDKCLI = "sdk-cli" // print mode (-p) and SDK sessions
)

// SessionVars are the facts about a session its child processes are told.
type SessionVars struct {
	// SessionID is the session ("" leaves CLAUDE_CODE_SESSION_ID and
	// CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS out).
	SessionID string
	// Entrypoint is EntrypointCLI or EntrypointSDKCLI ("" leaves it out).
	Entrypoint string
	// Attended: a person drives the session.
	Attended bool
	// Effort is the effective effort level ("" leaves CLAUDE_EFFORT out;
	// hooks pass it only when the event carries one).
	Effort string
	// ProjectDir is the workspace root ("" leaves CLAUDE_PROJECT_DIR out).
	ProjectDir string
	// PID is the process id of sxh-daemon (0 leaves CLAUDE_PID out).
	PID int
	// ExecPath is the sxh binary (Bash only; "" leaves it out).
	ExecPath string
	// Version is sxh's version (internal/version).
	Version string
}

// AIAgent is the value of AI_AGENT: Claude Code sets
// "claude-code_<version with dots as dashes>_agent" in its Bash commands
// and "..._harness" in hooks, MCP servers and the statusLine; sxh names
// itself (docs/differences-from-cc.md).
func AIAgent(place Place, version string) string {
	role := "harness"
	if place == PlaceBash {
		role = "agent"
	}
	return "sxh_" + strings.ReplaceAll(version, ".", "-") + "_" + role
}

// SessionEnv returns the KEY=VALUE entries a session gives the child
// processes it starts at place, as Claude Code 2.1.341 does: every
// Claude Code name with its SXH_ alias or counterpart, plus AI_AGENT and
// SXH_VERSION (an sxh addition).
//
//	variable                              bash hook mcp statusLine
//	CLAUDE_CODE_SESSION_ID                 x    x    x    x
//	CLAUDECODE (SXHCODE)                   x    x    x    x
//	CLAUDE_CODE_ENTRYPOINT                 x    x    x    x
//	AI_AGENT, SXH_VERSION                  x    x    x    x
//	CLAUDE_CODE_CHILD_SESSION              x    x         x
//	CLAUDE_CODE_SESSION_ATTENDED           x    x         x
//	CLAUDE_PID                             x    x         x
//	CLAUDE_EFFORT                          x   (x)        x
//	CLAUDE_PROJECT_DIR                          x    x    x
//	CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS              x
//	CLAUDE_CODE_EXECPATH, GIT_EDITOR=true  x
//	COREPACK_ENABLE_AUTO_PIN=0,            x    x    x    x
//	NoDefaultCurrentDirectoryInExePath=1
func SessionEnv(place Place, v SessionVars) []string {
	var env []string
	pair := func(name, value string) { env = append(env, Pair(name, value)...) }
	notMCP := place != PlaceMCP
	if v.SessionID != "" {
		pair("CLAUDE_CODE_SESSION_ID", v.SessionID)
	}
	env = append(env, "CLAUDECODE=1", "SXHCODE=1")
	if v.Entrypoint != "" {
		pair("CLAUDE_CODE_ENTRYPOINT", v.Entrypoint)
	}
	env = append(env, "AI_AGENT="+AIAgent(place, v.Version), "SXH_VERSION="+v.Version)
	if notMCP {
		pair("CLAUDE_CODE_CHILD_SESSION", "1")
		attended := "0"
		if v.Attended {
			attended = "1"
		}
		pair("CLAUDE_CODE_SESSION_ATTENDED", attended)
		if v.PID > 0 {
			pair("CLAUDE_PID", strconv.Itoa(v.PID))
		}
		if v.Effort != "" {
			pair("CLAUDE_EFFORT", v.Effort)
		}
	}
	if place != PlaceBash && v.ProjectDir != "" {
		pair("CLAUDE_PROJECT_DIR", v.ProjectDir)
	}
	if place == PlaceMCP && v.SessionID != "" {
		pair("CLAUDE_CODE_LAUNCHED_BY_SESSION_IDS", v.SessionID)
	}
	if place == PlaceBash {
		if v.ExecPath != "" {
			pair("CLAUDE_CODE_EXECPATH", v.ExecPath)
		}
		env = append(env, "GIT_EDITOR=true")
	}
	env = append(env, "COREPACK_ENABLE_AUTO_PIN=0", "NoDefaultCurrentDirectoryInExePath=1")
	return env
}
