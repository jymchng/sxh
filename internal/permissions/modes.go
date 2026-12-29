package permissions

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/sxh-io/sxh/internal/tools"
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

// planDenial is what Claude Code 2.1.358's print mode (-p) tells the
// model about a call plan mode refuses (live, parity run
// oddsettings/mode-plan, permissions.defaultMode "plan"): a Write or an
// Edit "Cannot write to <path> while in plan mode.", a shell command the
// words of auto mode without its check (no classifier request is made in
// such a session). "" for the other tools and outside print mode: sxh's
// PlanDenyReason is told.
func planDenial(q Query) string {
	switch {
	case !q.PrintMode:
	case (q.Tool == "Write" || q.Tool == "Edit") && q.Path != nil && q.Path.Abs != "":
		return "Cannot write to " + q.Path.Abs + " while in plan mode."
	case isShellTool(q.Effects):
		return tools.AutoNoCheckMessage(q.Tool)
	}
	return ""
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

// planModeEnd is Claude Code's "y3t(full)": how a planning turn ends;
// planModeEndSparse its "y3t(sparse)".
const (
	planModeEnd = `At the very end of your turn, once you have asked the user questions and are happy with your final plan file - you should always call ExitPlanMode to indicate to the user that you are done planning.
This is critical - your turn should only end with either using the AskUserQuestion tool OR calling ExitPlanMode. Do not stop unless it's for these 2 reasons

**Important:** Use AskUserQuestion ONLY to clarify requirements or choose between approaches. Use ExitPlanMode to request plan approval. Do NOT ask about plan approval in any other way - no text questions, no AskUserQuestion. Phrases like "Is this plan okay?", "Should I proceed?", "How does this plan look?", "Any changes before we start?", or similar MUST use ExitPlanMode.`
	planModeEndSparse = "End turns with AskUserQuestion (for clarifications) or ExitPlanMode (for plan approval). Never ask about plan approval via text or AskUserQuestion."
	// planModeEndNoExit is how a planning turn ends when the session is
	// not offered ExitPlanMode ("sxh -p" without a prompt tool): Claude
	// Code 2.1.347 gives the plan in the reply instead of having the
	// model look for a tool that is not there (D347-36; live capture of
	// 2.1.351 -p). planModeEndNoExitSparse is its short form.
	planModeEndNoExit       = "### End Your Turn\nIf the user asked for something other than a plan or a change, such as an answer, a review or a text, give just that, in the form they asked for, and make no plan. Otherwise, when the plan is final, give it in your reply. Only the user can end plan mode, by changing the session's permission mode."
	planModeEndNoExitSparse = "When the plan is final, give it in your reply. Only the user can end plan mode, by changing the session's permission mode."
)

// planModeNote and planModeChangeNow are the notes of Claude Code's plan
// workflow; planFileHolds says what the plan file holds. 2.1.347 asks
// more often before planning when the request is unclear: its note is
// one sentence (live capture of 2.1.351, cc-2.1.351/probe-tui, D347-59)
// in place of 2.1.346's "NOTE: At any point in time …".
const (
	planModeNote      = "Ask the user with AskUserQuestion rather than assume what they want."
	planModeChangeNow = "If the user asks you to change something now, even something small or unrelated, do not: plan mode is still on. Add it to the plan."
	planFileHolds     = `What the plan file holds:
- Begin with a **Context** section: explain why this change is being made — the problem or need it addresses, what prompted it, and the intended outcome
- Include only your recommended approach, not all alternatives
- Ensure that the plan file is concise enough to scan quickly, but detailed enough to execute effectively
- Name the critical files to be modified. For changes that repeat a pattern across many files, describe the pattern once and list a few representative paths — do not enumerate every file or line number
- Reference existing functions and utilities you found that should be reused, with their file paths
- Include a verification section describing how to test the changes end-to-end (run the code, use MCP tools, run tests)`
)

// planModeWorkflowBody is Claude Code 2.1.346's default plan workflow
// (capture docs/cc-parity/captures/cc-2.1.346/planmode). 2.1.345 dropped
// the five phases of 2.1.337 (Explore agents, Plan agents, Review, Final
// Plan): the model decides itself whether to use Explore and Plan
// agents.
const planModeWorkflowBody = `Explore the code before you plan.

` + planModeNote + `

` + planModeChangeNow + `

` + planFileHolds

// PlanModeInstructions is Claude Code 2.1.346's full plan-mode reminder
// (plan_mode, reminderType full) with the session's plan file. The
// daemon enforces the restrictions in Check (the plan file is the one
// file the model may write); this text tells the model how to work with
// them.
func PlanModeInstructions(planFile string, exists bool) string {
	return PlanModeInstructionsWith(planFile, exists, "")
}

// PlanModeInstructionsWith is PlanModeInstructions with a custom
// workflow body (Claude Code's --plan-mode-instructions): it replaces
// the default plan phases; the read-only preamble, the plan file
// information and the ExitPlanMode footer stay. "" keeps the default.
func PlanModeInstructionsWith(planFile string, exists bool, workflow string) string {
	return PlanModeInstructionsFor(planFile, exists, workflow, true)
}

// PlanModeInstructionsFor is PlanModeInstructionsWith for a session
// that may not be offered ExitPlanMode (exitOffered false: a
// non-interactive session nobody answers): the ExitPlanMode footer is
// then Claude Code 2.1.347's "End Your Turn" (give the plan in the
// reply).
func PlanModeInstructionsFor(planFile string, exists bool, workflow string, exitOffered bool) string {
	workflow = strings.TrimSpace(workflow)
	end, endHead := planModeEnd, "### Call ExitPlanMode\n"
	if !exitOffered {
		end, endHead = planModeEndNoExit, ""
	}
	if planFile == "" {
		custom := ""
		if workflow != "" {
			custom = "## Plan Workflow\n\n" + workflow + "\n\n"
		}
		return fmt.Sprintf(planModeActive, "") + `

## Where Your Plan Goes:
This session has no plan file. Give your plan to the user as text in your reply, and do not write it to a file.

` + custom + end
	}
	head := fmt.Sprintf(planModeActive, planModeException) + `

## Plan File Info:
` + planFileInfo(planFile, exists, "") + `
You should build your plan incrementally by writing to or editing this file. NOTE that this is the only file you are allowed to edit - other than this you are only allowed to take READ-ONLY actions.

## Plan Workflow

`
	if workflow == "" {
		workflow = planModeWorkflowBody
	}
	return head + workflow + "\n\n" + endHead + end
}

func planFileInfo(planFile string, exists bool, tail string) string {
	if exists {
		return "A plan file already exists at " + planFile + ". You can read it and make incremental edits using the Edit tool" + tail + "."
	}
	return "No plan file exists yet. You should create your plan at " + planFile + " using the Write tool" + tail + "."
}

// PlanModeSparse is Claude Code's short plan-mode reminder, given
// between the full ones (plan_mode, reminderType sparse).
func PlanModeSparse(planFile string, _ bool) string {
	return PlanModeSparseFor(planFile, true)
}

// PlanModeSparseFor is PlanModeSparse for a session that may not be
// offered ExitPlanMode (see PlanModeInstructionsFor).
func PlanModeSparseFor(planFile string, exitOffered bool) string {
	// Claude Code 2.1.346 no longer says "Follow 5-phase workflow."
	// (nor the custom-workflow variant): the phases are gone.
	end := planModeEndSparse
	if !exitOffered {
		end = planModeEndNoExitSparse
	}
	if planFile == "" {
		return "Plan mode still active (see full instructions earlier in conversation). Read-only, and there is no plan file. " + end
	}
	return "Plan mode still active (see full instructions earlier in conversation). Read-only except plan file (" + planFile + "). " + end
}

// PlanModeSubagentFile is Claude Code's plan-mode reminder for a
// subagent that has a plan file of its own (bundle E7i).
func PlanModeSubagentFile(planFile string, exists bool) string {
	return `Plan mode is active. The user indicated that they do not want you to execute yet -- you MUST NOT make any edits, run any non-readonly tools (including changing configs or making commits), or otherwise make any changes to the system. This supercedes any other instructions you have received (for example, to make edits). Instead, you should:

## Plan File Info:
` + planFileInfo(planFile, exists, " if you need to") + `
You should build your plan incrementally by writing to or editing this file. NOTE that this is the only file you are allowed to edit - other than this you are only allowed to take READ-ONLY actions.
Answer the user's query comprehensively, using the AskUserQuestion tool if you need to ask the user clarifying questions. If you do use the AskUserQuestion, make sure to ask all clarifying questions you need to fully understand the user's intent before proceeding.`
}

// PlanModeExit is Claude Code's plan_mode_exit text.
func PlanModeExit(planFile string, exists bool) string {
	t := "## Exited Plan Mode\n\nYou have exited plan mode. You can now make edits, run tools, and take actions."
	if exists && planFile != "" {
		t += " The plan file is located at " + planFile + " if you need to reference it."
	}
	return t
}

// PlanModeReentry is Claude Code's plan_mode_reentry text, given before
// the full reminder when a session goes back to plan mode with a plan
// file from an earlier planning.
func PlanModeReentry(planFile string) string {
	return "## Re-entering Plan Mode\n\nYou are returning to plan mode after having previously exited it. A plan file exists at " + planFile + ` from your previous planning session.

**Before proceeding with any new planning, you should:**
1. Read the existing plan file to understand what was previously planned
2. Evaluate the user's current request against that plan
3. Decide how to proceed:
   - **Different task**: If the user's request is for a different task—even if it's similar or related—start fresh by overwriting the existing plan
   - **Same task, continuing**: If this is explicitly a continuation or refinement of the exact same task, modify the existing plan while cleaning up outdated or irrelevant sections
4. Continue on with the plan process and most importantly you should always edit the plan file one way or the other before calling ExitPlanMode

Treat this as a fresh planning session. Do not assume the existing plan is relevant without evaluating it first.`
}

// EnterPlanModeTool is the tool through which the model asks to enter
// plan mode. It asks the user in every mode but plan mode, and no allow
// rule or grant answers for the user (Claude Code's EnterPlanMode:
// personOnly); dontAsk turns the prompt into a denial.
const EnterPlanModeTool = "EnterPlanMode"

// WorktreeTrustTool is the name under which EnterWorktree asks before it
// uses a worktree of a repository the user has not trusted (Claude Code
// 2.1.341: "Claude Code wants to use a worktree of: ..."). The request's
// resource is the repository; its input is {"path", "repository"}. Yes
// is answered once, and the repository is then recorded as trusted; No
// stops the turn. Every mode asks; dontAsk refuses.
const WorktreeTrustTool = "WorktreeTrust"

// WorktreeTrustTitle is the title of a WorktreeTrust approval.
const WorktreeTrustTitle = "Use a worktree of an untrusted repository"

// EnterPlanModePrompt is the question of an EnterPlanMode approval.
const EnterPlanModePrompt = "Enter plan mode?"

// interactionTools are the tools that are themselves a question to the
// user. They never need an approval of their own (only an explicit deny
// rule blocks them).
var interactionTools = map[string]bool{"AskUserQuestion": true, "ExitPlanMode": true}

var (
	fileEditMu    sync.RWMutex
	fileEditTools = map[string]bool{"Write": true, "Edit": true, "NotebookEdit": true}
)

// RegisterFileEditTool marks a tool as a file edit tool: acceptEdits
// auto-approves it and its resource is checked against the protected
// paths, and Edit(path) rules cover it. The tool must take the file path
// as its resource. The built-ins
// Write, Edit and NotebookEdit are registered.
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
