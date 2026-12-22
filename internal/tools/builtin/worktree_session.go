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

// EnterWorktree and ExitWorktree are Claude Code 2.1.336's
// EnterWorktree and ExitWorktree: they move the session (its workspace
// root, its shell working directory and its file-read state) into a git
// worktree and back. The application
// implements the move (WorktreeMover); this file holds the definitions,
// Claude Code's texts and the input validation. See
// docs/cc-parity/tool-audit.md §2.13.

// Tool names.
const (
	ToolEnterWorktree = "EnterWorktree"
	ToolExitWorktree  = "ExitWorktree"
)

// WorktreeDir is where EnterWorktree and an isolated task create
// worktrees, below the repository's top level (Claude Code:
// .claude/worktrees/).
const WorktreeDir = worktreesDir

// WorktreeBranchPrefix starts the branch of a worktree that
// EnterWorktree or an isolated task creates (Claude Code: the branch of
// worktree <name> is worktree-<name>).
const WorktreeBranchPrefix = "worktree-"

// WorktreeEnter is one validated EnterWorktree call: Name or Path (or
// neither: a generated name).
type WorktreeEnter struct {
	Name string
	Path string
}

// WorktreeExit is one validated ExitWorktree call.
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

// NewWorktreeTools returns EnterWorktree and ExitWorktree over ws.
func NewWorktreeTools(ws *workspace.Workspace, m WorktreeMover) []tools.Tool {
	return []tools.Tool{&enterWorktree{ws: ws, m: m}, &exitWorktree{ws: ws, m: m}}
}

// enterWorktreeEdits turn Claude Code 2.1.337's EnterWorktree text and
// schema into sxh's: its directory and setting name, and no sentences
// about what sxh lacks (WorktreeCreate hooks, pinned agents, the
// exit-time prompt). Worktrees of a repository nested in the launch
// directory are entered as in Claude Code, after the trust question.
var enterWorktreeEdits = []string{
	"- Must be in a git repository, OR have WorktreeCreate/WorktreeRemove hooks configured in settings.json", "- Must be in a git repository",
	"- In a git repository: creates a new git worktree inside `.claude/worktrees/` on a new branch. The base ref is governed by the `worktree.baseRef` setting",
	"- Creates a new git worktree inside `" + worktreesDir + "/` of the repository on a new branch (`worktree-<name>`). The base ref is governed by the `worktree.base_ref` setting",
	"\n- Outside a git repository: delegates to WorktreeCreate/WorktreeRemove hooks for VCS-agnostic isolation", "",
	" On session exit, if still in the worktree, the user will be prompted to keep or remove it", "",
	", and from agents whose working directory was pinned at launch (subagent isolation or explicit cwd). In both cases the target must be a worktree under `.claude/worktrees/` of the same repository, and from a pinned agent the switch only affects this agent, not the parent session. After a further switch, previously-visited worktrees are no longer writable — re-issue EnterWorktree with `path` to return to one.",
	".",
}

var enterWorktreeSchemaEdits = []string{}

// exitWorktreeEdits: sxh has no worktree hooks or task guard, and keeps
// no cwd caches beyond the file-read state. The tmux sentence stays: a
// session opened with `sxh -w --tmux` has a tmux session (TERM-24).
var exitWorktreeEdits = []string{
	"and its branch too unless a hook made the worktree or git refuses the delete", "and its branch too unless git refuses the delete",
	" The tool also refuses while a task may be running in the worktree: wait for the task, or ask the user before stopping it, then call the tool again, or use `keep`.", "",
	"- Clears CWD-dependent caches (system prompt sections, memory files, plans directory) so the session state reflects the original directory",
	"- Clears CWD-dependent state (file-read state; the system prompt and instruction files are loaded from the original directory from the next turn on)",
}

var exitWorktreeSchemaEdits = []string{
	"unless a hook made it or git refuses", "unless git refuses",
	" It also removes the worktree under any task still running there, so set it only after the user has confirmed.", "",
}

type enterWorktree struct {
	ws *workspace.Workspace
	m  WorktreeMover
}

func (t *enterWorktree) Definition() tools.Definition {
	return tools.Definition{
		Name:        ToolEnterWorktree,
		Description: ClaudeCodeDescription(ToolEnterWorktree, enterWorktreeEdits...),
		InputSchema: ClaudeCodeSchema(ToolEnterWorktree, enterWorktreeSchemaEdits...),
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

// worktreeRefuser is a WorktreeMover that can say, before anybody is
// asked, why EnterWorktree cannot work here.
type worktreeRefuser interface {
	RefuseEnterWorktree(ctx context.Context, req WorktreeEnter) string
}

const nameAndPath = "Provide at most one of `name` or `path`, not both."

// Validate implements tools.Validator: a call that cannot work is refused
// before the user is asked about it (Claude Code 2.1.354, D354-80).
func (t *enterWorktree) Validate(ctx context.Context, input json.RawMessage) string {
	r, ok := t.m.(worktreeRefuser)
	if !ok {
		return ""
	}
	var in struct{ Name, Path string }
	if arg(input, &in) != nil {
		return ""
	}
	if in.Name != "" && strings.TrimSpace(in.Path) != "" {
		return nameAndPath
	}
	return r.RefuseEnterWorktree(ctx, WorktreeEnter{Name: in.Name, Path: strings.TrimSpace(in.Path)})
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
		return tools.Result{Output: nameAndPath, IsError: true}, nil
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
		Description: ClaudeCodeDescription(ToolExitWorktree, exitWorktreeEdits...),
		InputSchema: ClaudeCodeSchema(ToolExitWorktree, exitWorktreeSchemaEdits...),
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

// Validate implements tools.Validator.
func (t *exitWorktree) Validate(ctx context.Context, _ json.RawMessage) string {
	if r, ok := t.m.(interface {
		RefuseExitWorktree(ctx context.Context) string
	}); ok {
		return r.RefuseExitWorktree(ctx)
	}
	return ""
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
