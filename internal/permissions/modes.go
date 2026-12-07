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
	// rules). The model leaves it through ExitPlanMode.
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
// names ExitPlanMode so the model knows how to leave plan mode.
func PlanDenyReason(tool string) string {
	return fmt.Sprintf("plan mode: %s is not allowed while planning; present your plan with ExitPlanMode and wait for approval before making changes", tool)
}

// planModeActive is Claude Code's opening of the plan-mode
// instructions; planModeException its plan-file exception.
const (
	planModeActive    = "Plan mode is active. The user indicated that they do not want you to execute yet -- you MUST NOT make any edits%s, run any non-readonly tools (including changing configs or making commits), or otherwise make any changes to the system. This supercedes any other instructions you have received."
	planModeException = " (with the exception of the plan file mentioned below)"
)

// PlanModeSubagentInstructions is Claude Code 2.1.337's plan-mode text
// for a subagent of a session in plan mode.
var PlanModeSubagentInstructions = fmt.Sprintf(planModeActive, "") + " Answer the query you were given comprehensively in your final message, and do not write a plan or anything else to a file."

// planModeEnd is Claude Code's "y3t(full)": how a planning turn ends.
const planModeEnd = `At the very end of your turn, once you have asked the user questions and are happy with your final plan file - you should always call ExitPlanMode to indicate to the user that you are done planning.
This is critical - your turn should only end with either using the AskUserQuestion tool OR calling ExitPlanMode. Do not stop unless it's for these 2 reasons
**Important:** Use AskUserQuestion ONLY to clarify requirements or choose between approaches. Use ExitPlanMode to request plan approval. Do NOT ask about plan approval in any other way - no text questions, no AskUserQuestion. Phrases like "Is this plan okay?", "Should I proceed?", "How does this plan look?", "Any changes before we start?", or similar MUST use ExitPlanMode.`

// PlanModeInstructions is the system-prompt section added to every model
// call while a session is in plan mode: Claude Code 2.1.337's plan-mode
// reminder with the session's plan file. The daemon enforces the
// restrictions in Check (the plan file is the one file the model may
// write); this text tells the model how to work with them.
func PlanModeInstructions(planFile string, exists bool) string {
	return PlanModeInstructionsWith(planFile, exists, "")
}

// PlanModeInstructionsWith is PlanModeInstructions with a custom
// workflow body (Claude Code's --plan-mode-instructions): it replaces
// the default plan phases; the read-only preamble, the plan file
// information and the ExitPlanMode footer stay. "" keeps the default.
func PlanModeInstructionsWith(planFile string, exists bool, workflow string) string {
	workflow = strings.TrimSpace(workflow)
	if planFile == "" {
		custom := ""
		if workflow != "" {
			custom = "## Plan Workflow\n" + workflow + "\n"
		}
		return fmt.Sprintf(planModeActive, "") + `
## Where Your Plan Goes:
This session has no plan file. Give your plan to the user as text in your reply, and do not write it to a file.
` + custom + planModeEnd
	}
	info := "No plan file exists yet. You should create your plan at " + planFile + " using the Write tool."
	if exists {
		info = "A plan file already exists at " + planFile + ". You can read it and make incremental edits using the Edit tool."
	}
	head := fmt.Sprintf(planModeActive, planModeException) + `
## Plan File Info:
` + info + `
You should build your plan incrementally by writing to or editing this file. NOTE that this is the only file you are allowed to edit - other than this you are only allowed to take READ-ONLY actions.`
	if workflow != "" {
		return head + `
## Plan Workflow
` + workflow + `
` + planModeEnd
	}
	return head + `
## Plan Workflow
### Phase 4: Final Plan
Goal: Write your final plan to the plan file (the only file you can edit).
- Begin with a **Context** section: explain why this change is being made — the problem or need it addresses, what prompted it, and the intended outcome
- Include only your recommended approach, not all alternatives
- Ensure that the plan file is concise enough to scan quickly, but detailed enough to execute effectively
- Name the critical files to be modified. For changes that repeat a pattern across many files, describe the pattern once and list a few representative paths — do not enumerate every file or line number
- Reference existing functions and utilities you found that should be reused, with their file paths
- Include a verification section describing how to test the changes end-to-end (run the code, use MCP tools, run tests)
### Phase 5: Call ExitPlanMode
` + planModeEnd + `
NOTE: At any point in time through this workflow you should feel free to ask the user questions or clarifications using the AskUserQuestion tool. Don't make large assumptions about user intent. The goal is to present a well researched plan to the user, and tie any loose ends before implementation begins.`
}

// EnterPlanModeTool is the tool through which the model asks to enter
// plan mode. It asks the user in every mode but plan mode, and no allow
// rule or grant answers for the user (Claude Code's EnterPlanMode:
// personOnly); dontAsk turns the prompt into a denial.
const EnterPlanModeTool = "EnterPlanMode"

// EnterPlanModePrompt is the question of an EnterPlanMode approval.
const EnterPlanModePrompt = "Enter plan mode?"

// interactionTools are the tools that are themselves a question to the
// user. They never need an approval of their own (only an explicit deny
// rule blocks them).
var interactionTools = map[string]bool{"AskUserQuestion": true, "ExitPlanMode": true}

var (
	fileEditMu    sync.RWMutex
	fileEditTools = map[string]bool{"Write": true, "Edit": true}
)

// RegisterFileEditTool marks a tool as a file edit tool: acceptEdits
// auto-approves it and its resource is checked against the protected
// paths. The tool must take the file path as its resource. The built-ins
// Write and Edit are registered.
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
