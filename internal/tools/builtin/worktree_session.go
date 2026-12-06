package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/workspace"
)

// enter_worktree and exit_worktree are Claude Code 2.1.336's
// EnterWorktree and ExitWorktree: they move the session (its workspace
// root, its shell working directory and its file-read state) into a git
// worktree and back. create_worktree and remove_worktree stay: they make
// and delete a worktree without moving the session. The application
// implements the move (WorktreeMover); this file holds the definitions,
// Claude Code's texts and the input validation. See
// docs/cc-parity/tool-audit.md §2.13.

// Tool names.
const (
	ToolEnterWorktree = "enter_worktree"
	ToolExitWorktree  = "exit_worktree"
)

// WorktreeDir is where enter_worktree and an isolated task create
// worktrees, below the repository's top level (Claude Code:
// .claude/worktrees/). create_worktree uses the same directory.
const WorktreeDir = worktreesDir

// WorktreeBranchPrefix starts the branch of a worktree that
// enter_worktree or an isolated task creates (Claude Code: the branch of
// worktree <name> is worktree-<name>).
const WorktreeBranchPrefix = "worktree-"

// WorktreeEnter is one validated enter_worktree call: Name or Path (or
// neither: a generated name).
type WorktreeEnter struct {
	Name string
	Path string
}

// WorktreeExit is one validated exit_worktree call.
type WorktreeExit struct {
	Action         string // "keep" or "remove"
	DiscardChanges bool
}

// WorktreeMover moves a session into a worktree and back. ws is the
// workspace of the calling turn's tools: the mover rebases it so that the
// turn's next tool calls act in the new root. The calling session is in
// tools.CallFrom(ctx). A refusal is an IsError result.
type WorktreeMover interface {
	EnterWorktree(ctx context.Context, ws *workspace.Workspace, req WorktreeEnter) (tools.Result, error)
	ExitWorktree(ctx context.Context, ws *workspace.Workspace, req WorktreeExit) (tools.Result, error)
}

// NewWorktreeTools returns enter_worktree and exit_worktree over ws.
func NewWorktreeTools(ws *workspace.Workspace, m WorktreeMover) []tools.Tool {
	return []tools.Tool{&enterWorktree{ws: ws, m: m}, &exitWorktree{ws: ws, m: m}}
}

// enterWorktreeDescription is Claude Code's EnterWorktree prompt for a
// git session, with sxh's names and directory.
const enterWorktreeDescription = "Use this tool ONLY when explicitly instructed to work in a worktree — either by the user directly, or by project instructions (AGENTS.md, CLAUDE.md / memory). This tool creates an isolated git worktree and switches the current session into it.\n\n" +
	"## When to Use\n\n" +
	"- The user explicitly says \"worktree\" (e.g., \"start a worktree\", \"work in a worktree\", \"create a worktree\", \"use a worktree\")\n" +
	"- AGENTS.md, CLAUDE.md or memory instructions direct you to work in a worktree for the current task\n\n" +
	"## When NOT to Use\n\n" +
	"- The user asks to create a branch, switch branches, or work on a different branch — use git commands instead\n" +
	"- The user asks to fix a bug or work on a feature — use normal git workflow unless worktrees are explicitly requested by the user or project instructions\n" +
	"- Never use this tool unless \"worktree\" is explicitly mentioned by the user or in AGENTS.md, CLAUDE.md / memory instructions\n\n" +
	"## Requirements\n\n" +
	"- Must be in a git repository\n" +
	"- Must not already be in a worktree session when creating a new worktree (`name`); switching into another existing worktree via `path` is allowed\n\n" +
	"## Behavior\n\n" +
	"- Creates a new git worktree inside `" + WorktreeDir + "/` of the repository on a new branch (`" + WorktreeBranchPrefix + "<name>`), from the current HEAD\n" +
	"- Switches the session's working directory (its workspace root and shell directory) to the new worktree\n" +
	"- Use exit_worktree to leave the worktree mid-session (keep or remove)\n\n" +
	"## Entering an existing worktree\n\n" +
	"Pass `path` instead of `name` to switch the session into a worktree that already exists (e.g., one you just created with `git worktree add`). The path must appear in `git worktree list` for the current repository; other paths are rejected. exit_worktree will not remove a worktree entered this way; use `action: \"keep\"` to return to the original directory.\n\n" +
	"Switching with `path` also works when the session is already in a worktree (the previous worktree is left on disk, untouched, and only the new one is tracked for exit-time cleanup).\n\n" +
	"## Parameters\n\n" +
	"- `name` (optional): A name for a new worktree. If neither `name` nor `path` is provided, a random name is generated.\n" +
	"- `path` (optional): Path to an existing worktree to enter instead of creating one. Mutually exclusive with `name`."

const enterWorktreeSchema = `{"type":"object","properties":{` +
	`"name":{"type":"string","description":"Optional name for a new worktree. Each \"/\"-separated segment may contain only letters, digits, dots, underscores, and dashes; max 64 chars total. A random name is generated if not provided. Mutually exclusive with ` + "`path`" + `."},` +
	`"path":{"type":"string","description":"Path to an existing worktree to switch into instead of creating a new one. Must appear in ` + "`git worktree list`" + ` for the current repo. Mutually exclusive with ` + "`name`" + `."}` +
	`},"additionalProperties":false}`

// exitWorktreeDescription is Claude Code's ExitWorktree prompt for a git
// session, with sxh's names.
const exitWorktreeDescription = "Exit a worktree session created by enter_worktree and return the session to the original working directory.\n\n" +
	"## Scope\n\n" +
	"This tool ONLY operates on worktrees created by enter_worktree in this session. It will NOT touch:\n" +
	"- Worktrees you created manually with `git worktree add`\n" +
	"- Worktrees from a previous session (even if created by enter_worktree then)\n" +
	"- The directory you're in if enter_worktree was never called\n\n" +
	"If called outside an enter_worktree session, the tool is a **no-op**: it reports that no worktree session is active and takes no action. Filesystem state is unchanged.\n\n" +
	"## When to Use\n\n" +
	"- The user explicitly asks to \"exit the worktree\", \"leave the worktree\", \"go back\", or otherwise end the worktree session\n" +
	"- Do NOT call this proactively — only when the user asks\n\n" +
	"## Parameters\n\n" +
	"- `action` (required): `\"keep\"` or `\"remove\"`\n" +
	"  - `\"keep\"` — leave the worktree directory and branch intact on disk. Use this if the user wants to come back to the work later, or if there are changes to preserve.\n" +
	"  - `\"remove\"` — delete the worktree directory, and its branch too unless git refuses the delete. Use this for a clean exit when the work is done or abandoned.\n" +
	"- `discard_changes` (optional, default false): only meaningful with `action: \"remove\"`. If the worktree has uncommitted files or commits not on the original branch, the tool will REFUSE to remove it unless this is set to `true`. If the tool returns an error listing changes, confirm with the user before re-invoking with `discard_changes: true`.\n\n" +
	"## Behavior\n\n" +
	"- Restores the session's working directory to where it was before enter_worktree\n" +
	"- Clears CWD-dependent state (file-read state; the system prompt and instruction files are loaded from the original directory from the next turn on)\n" +
	"- Once exited, enter_worktree can be called again to create a fresh worktree"

const exitWorktreeSchema = `{"type":"object","properties":{` +
	`"action":{"type":"string","enum":["keep","remove"],"description":"\"keep\" leaves the worktree and branch on disk; \"remove\" deletes the worktree and, unless git refuses, its branch."},` +
	`"discard_changes":{"type":"boolean","description":"Required true when action is \"remove\" and the worktree has uncommitted files or unmerged commits. The tool will refuse and list them otherwise."}` +
	`},"required":["action"],"additionalProperties":false}`

type enterWorktree struct {
	ws *workspace.Workspace
	m  WorktreeMover
}

func (t *enterWorktree) Definition() tools.Definition {
	return tools.Definition{
		Name:        ToolEnterWorktree,
		Description: enterWorktreeDescription,
		InputSchema: json.RawMessage(enterWorktreeSchema),
		Effects:     []tools.Effect{tools.EffectWrite},
		ResourceKey: "name",
	}
}

// Summary implements the approval summary.
func (t *enterWorktree) Summary(input json.RawMessage) string {
	var in struct{ Name, Path string }
	_ = json.Unmarshal(input, &in)
	switch {
	case in.Path != "":
		return "enter the worktree at " + in.Path + " (moves the session's working directory there)"
	case in.Name != "":
		return "create worktree " + in.Name + " and move the session into it"
	}
	return "create a worktree and move the session into it"
}

func (t *enterWorktree) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var in struct {
		Name *string `json:"name"`
		Path *string `json:"path"`
	}
	if err := arg(input, &in); err != nil {
		return tools.Result{Output: "invalid input: " + err.Error(), IsError: true}, nil
	}
	var req WorktreeEnter
	if in.Name != nil {
		req.Name = *in.Name
	}
	if in.Path != nil {
		req.Path = strings.TrimSpace(*in.Path)
	}
	if req.Name != "" && req.Path != "" {
		return tools.Result{Output: "Provide at most one of `name` or `path`, not both.", IsError: true}, nil
	}
	if in.Name != nil && req.Path == "" {
		if msg := WorktreeNameError(req.Name); msg != "" {
			return tools.Result{Output: msg, IsError: true}, nil
		}
	}
	if t.m == nil {
		return tools.Result{Output: "worktree sessions are not available in this daemon", IsError: true}, nil
	}
	return t.m.EnterWorktree(ctx, t.ws, req)
}

type exitWorktree struct {
	ws *workspace.Workspace
	m  WorktreeMover
}

func (t *exitWorktree) Definition() tools.Definition {
	return tools.Definition{
		Name:        ToolExitWorktree,
		Description: exitWorktreeDescription,
		InputSchema: json.RawMessage(exitWorktreeSchema),
		Effects:     []tools.Effect{tools.EffectWrite},
		ResourceKey: "action",
	}
}

// Summary implements the approval summary.
func (t *exitWorktree) Summary(input json.RawMessage) string {
	var in struct {
		Action         string `json:"action"`
		DiscardChanges bool   `json:"discard_changes"`
	}
	_ = json.Unmarshal(input, &in)
	if in.Action == "remove" && in.DiscardChanges {
		return "remove the worktree and discard any work in it"
	}
	if in.Action == "remove" {
		return "leave the worktree and remove it"
	}
	return "leave the worktree and keep it"
}

func (t *exitWorktree) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var in struct {
		Action         string `json:"action"`
		DiscardChanges bool   `json:"discard_changes"`
	}
	if err := arg(input, &in); err != nil {
		return tools.Result{Output: "invalid input: " + err.Error(), IsError: true}, nil
	}
	if in.Action != "keep" && in.Action != "remove" {
		return tools.Result{Output: `action must be "keep" or "remove"`, IsError: true}, nil
	}
	if t.m == nil {
		return tools.Result{Output: "worktree sessions are not available in this daemon", IsError: true}, nil
	}
	return t.m.ExitWorktree(ctx, t.ws, WorktreeExit{Action: in.Action, DiscardChanges: in.DiscardChanges})
}

// worktreeSegment is Claude Code's segment rule.
var worktreeSegment = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

// WorktreeNameMax is the longest worktree name (Claude Code: 64).
const WorktreeNameMax = 64

// WorktreeNameError validates a worktree name with Claude Code's rules
// and texts; "" means valid.
func WorktreeNameError(name string) string {
	if len(name) > WorktreeNameMax {
		return fmt.Sprintf("Invalid worktree name: must be %d characters or fewer (got %d)", WorktreeNameMax, len(name))
	}
	for _, s := range strings.Split(name, "/") {
		if s == "." || s == ".." {
			return fmt.Sprintf(`Invalid worktree name %q: must not contain "." or ".." path segments`, name)
		}
		if strings.EqualFold(s, ".git") {
			return fmt.Sprintf(`Invalid worktree name %q: %q is a reserved git directory name`, name, s)
		}
		if !worktreeSegment.MatchString(s) {
			return fmt.Sprintf(`Invalid worktree name %q: each "/"-separated segment must be non-empty and contain only letters, digits, dots, underscores, and dashes`, name)
		}
	}
	return ""
}
