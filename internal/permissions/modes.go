package permissions

import (
	"fmt"
	"sort"
	"strings"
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
	// ModeBypass allows everything, as Claude Code's bypassPermissions:
	// deny rules still deny, ask rules of the settings files still ask,
	// and the removal of a critical path is still confirmed. Writes to
	// protected paths (.git, .claude, …) run without a prompt.
	ModeBypass Mode = "bypassPermissions"
	// ModeAuto replaces the permission prompt with a model classifier
	// (Claude Code's auto mode, automode.go): what acceptEdits allows and
	// read-only commands run at once, deny and ask rules keep their
	// meaning, and every other call that would ask is reviewed by the
	// classifier, which allows or blocks it.
	ModeAuto Mode = "auto"
)

// SessionConfigKey is the session config key holding the mode.
const SessionConfigKey = "permission_mode"

// Modes lists every mode in display order.
func Modes() []Mode {
	return []Mode{ModeDefault, ModeAcceptEdits, ModePlan, ModeDontAsk, ModeBypass, ModeAuto}
}

// ModeManualAlias is Claude Code's second name of the default mode
// ("manual": its footer reads "manual mode on", and --permission-mode
// and defaultMode take the word).
const ModeManualAlias = "manual"

// ParseMode converts a protocol/config string into a Mode. The empty
// string and "manual" are ModeDefault.
func ParseMode(s string) (Mode, error) {
	switch Mode(s) {
	case "", ModeManualAlias:
		return ModeDefault, nil
	case ModeDefault, ModeAcceptEdits, ModePlan, ModeDontAsk, ModeBypass, ModeAuto:
		return Mode(s), nil
	}
	return "", fmt.Errorf("permissions: unknown permission mode %q (accepted: default, acceptEdits, plan, dontAsk, bypassPermissions, auto)", s)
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
	// autoFastReason: auto mode ran the call without the classifier.
	autoFastReason = "auto mode"
)

// PlanDenyReason is the denial reason for a tool blocked by plan mode. It
// names exit_plan_mode so the model knows how to leave plan mode.
func PlanDenyReason(tool string) string {
	return fmt.Sprintf("plan mode: %s is not allowed while planning; present your plan with exit_plan_mode and wait for approval before making changes", tool)
}

// PlanModeInstructions is the system-prompt section added to every model
// call while a session is in plan mode. The daemon enforces the
// restrictions in Check; this text tells the model how to work with them.
const PlanModeInstructions = planModePreamble + "\n" + planModeWorkflow + "\n" + planModeFooter

// The parts of PlanModeInstructions: the read-only preamble and the
// exit_plan_mode footer are always sent; the workflow between them is
// what Claude Code's --plan-mode-instructions replaces.
const (
	planModePreamble = `Plan mode is active. The user wants you to plan before making any change.
- Do not create, edit or delete files, do not run commands that change anything, and do not commit. The daemon denies such tool calls while plan mode is on.`
	planModeWorkflow = `- Explore and read freely: read files, list and search them, and run read-only shell commands.
- When something is unclear, ask the user with ask_user_question.`
	planModeFooter = `- When your plan is ready, call exit_plan_mode with the complete plan in Markdown. The user reviews it and may edit it. Implement only after it is approved, and follow the approved version.`
)

// PlanModeInstructionsWith is PlanModeInstructions with a custom
// workflow body (Claude Code's --plan-mode-instructions); "" keeps the
// default one.
func PlanModeInstructionsWith(workflow string) string {
	if strings.TrimSpace(workflow) == "" {
		return PlanModeInstructions
	}
	return planModePreamble + "\n" + strings.TrimSpace(workflow) + "\n" + planModeFooter
}

// EnterPlanModeTool is the tool through which the model asks to enter
// plan mode. It asks the user in every mode but plan mode, and no allow
// rule or grant answers for the user (Claude Code's EnterPlanMode:
// personOnly); dontAsk turns the prompt into a denial.
const EnterPlanModeTool = "enter_plan_mode"

// EnterPlanModePrompt is the question of an enter_plan_mode approval.
const EnterPlanModePrompt = "Enter plan mode?"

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
