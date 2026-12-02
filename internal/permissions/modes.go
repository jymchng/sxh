package permissions

import (
	"fmt"
	"sort"
	"sync"
)

// Mode is a session permission mode. It is daemon session state (session
// config key "permission_mode"), changed through session.configure and
// enforced in Service.Check for every tool call.
type Mode string

const (
	// ModeDefault asks according to the rules ("manual").
	ModeDefault Mode = "default"
	// ModeAcceptEdits auto-approves file edit tools and common file
	// commands (mkdir, touch, mv, cp, rm, rmdir) inside the workspace.
	ModeAcceptEdits Mode = "acceptEdits"
	// ModePlan denies every tool that writes or executes, except shell
	// commands on the read-only allow-list (which follow the normal
	// rules). The model leaves it through exit_plan_mode.
	ModePlan Mode = "plan"
	// ModeDontAsk turns every "ask" into a denial: nothing prompts.
	ModeDontAsk Mode = "dontAsk"
	// ModeBypass allows everything except explicit deny rules and
	// protected or critical paths (those still ask).
	ModeBypass Mode = "bypassPermissions"
)

// SessionConfigKey is the session config key holding the mode.
const SessionConfigKey = "permission_mode"

// Modes lists every mode in display order.
func Modes() []Mode {
	return []Mode{ModeDefault, ModeAcceptEdits, ModePlan, ModeDontAsk, ModeBypass}
}

// ParseMode converts a protocol/config string into a Mode. The empty
// string is ModeDefault.
func ParseMode(s string) (Mode, error) {
	switch Mode(s) {
	case "":
		return ModeDefault, nil
	case ModeDefault, ModeAcceptEdits, ModePlan, ModeDontAsk, ModeBypass:
		return Mode(s), nil
	}
	return "", fmt.Errorf("permissions: unknown permission mode %q (accepted: default, acceptEdits, plan, dontAsk, bypassPermissions)", s)
}

// Tool effect classes, as declared by tools.Definition.Effects. They are
// plain strings here so the policy has no dependency on the tools package.
const (
	EffectClassRead    = "read"
	EffectClassWrite   = "write"
	EffectClassShell   = "shell"
	EffectClassNetwork = "network"
	EffectClassAgent   = "agent"
)

const (
	dontAskReason = "dontAsk mode: this action needs approval and prompts are disabled"
	bypassReason  = "bypassPermissions mode"
	acceptReason  = "acceptEdits mode"
)

// PlanDenyReason is the denial reason for a tool blocked by plan mode. It
// names exit_plan_mode so the model knows how to leave plan mode.
func PlanDenyReason(tool string) string {
	return fmt.Sprintf("plan mode: %s is not allowed while planning; present your plan with exit_plan_mode and wait for approval before making changes", tool)
}

// interactionTools are the tools that are themselves a question to the
// user. They never need an approval of their own (only an explicit deny
// rule blocks them).
var interactionTools = map[string]bool{"ask_user_question": true, "exit_plan_mode": true}

var (
	fileEditMu    sync.RWMutex
	fileEditTools = map[string]bool{"write_file": true, "edit_file": true}
)

// RegisterFileEditTool marks a tool as a file edit tool: acceptEdits
// auto-approves it and its resource is checked against the protected
// paths. The tool must take the file path as its resource. The built-ins
// write_file and edit_file are registered.
func RegisterFileEditTool(name string) {
	if name == "" {
		return
	}
	fileEditMu.Lock()
	defer fileEditMu.Unlock()
	fileEditTools[name] = true
}

// FileEditTools lists the registered file edit tools, sorted.
func FileEditTools() []string {
	fileEditMu.RLock()
	defer fileEditMu.RUnlock()
	out := make([]string, 0, len(fileEditTools))
	for n := range fileEditTools {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func isFileEditTool(name string) bool {
	fileEditMu.RLock()
	defer fileEditMu.RUnlock()
	return fileEditTools[name]
}

func hasClass(effects []string, class string) bool {
	for _, e := range effects {
		if e == class {
			return true
		}
	}
	return false
}

// mutates reports whether a tool with these effects can change state: it
// declares write or shell, or declares nothing (an unknown tool is not
// assumed harmless).
func mutates(effects []string) bool {
	if len(effects) == 0 {
		return true
	}
	return hasClass(effects, EffectClassWrite) || hasClass(effects, EffectClassShell)
}

// isShellTool reports whether the tool's resource is a shell command.
func isShellTool(effects []string) bool { return hasClass(effects, EffectClassShell) }
