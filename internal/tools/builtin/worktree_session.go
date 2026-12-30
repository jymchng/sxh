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

// enterWorktreeEdits turn Claude Code's EnterWorktree text into sxh's:
// the folder of the worktrees. A session goes on in the
// daemon when its terminal closes, so nobody is asked then what becomes
// of its worktree.
var enterWorktreeEdits = []string{
	".claude/worktrees/", worktreesDir + "/",
	".claude/worktrees/", worktreesDir + "/",
	" On session exit, if still in the worktree, the user will be prompted to keep or remove it", "",
}

type enterWorktree struct {
	ws *workspace.Workspace
	m  WorktreeMover
}

func (t *enterWorktree) Definition() tools.Definition {
	return tools.Definition{
		Name:        ToolEnterWorktree,
		Description: ClaudeCodeDescription(ToolEnterWorktree, enterWorktreeEdits...),
		InputSchema: ClaudeCodeSchema(ToolEnterWorktree),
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

// Claude Code 2.1.358 refuses these inputs in its schema, so the model
// reads them as validation issues (live, tests/parity/told/auto-worktree).
const nameAndPathError = "InputValidationError: [\n  {\n    \"code\": \"custom\",\n    \"path\": [],\n    \"message\": \"" + nameAndPath + "\"\n  }\n]"

// worktreeNameIssue is the validation issue of a name EnterWorktree
// refuses.
func worktreeNameIssue(msg string) string {
	q, _ := json.Marshal(msg)
	s := strings.NewReplacer(`\u003c`, "<", `\u003e`, ">", `\u0026`, "&").Replace(string(q))
	return "InputValidationError: [\n  {\n    \"code\": \"custom\",\n    \"message\": " + s + ",\n    \"path\": [\n      \"name\"\n    ]\n  }\n]"
}

// worktreeInputIssue is what is wrong with EnterWorktree's input, "" for
// nothing: a name that is no name (an empty one too), and a name and a
// path together, both said when both are so (Claude Code 2.1.358, live,
// 2026-12-30).
func worktreeInputIssue(name *string, path string) string {
	issue := ""
	if name != nil {
		if msg := WorktreeNameError(*name); msg != "" {
			issue = worktreeNameIssue(msg)
		}
	}
	if name == nil || *name == "" || path == "" {
		return issue
	}
	if issue == "" {
		return nameAndPathError
	}
	return strings.TrimSuffix(issue, "\n]") + ",\n" + strings.TrimPrefix(nameAndPathError, "InputValidationError: [\n")
}

// Validate implements tools.Validator: a call that cannot work is refused
// before the user is asked about it (Claude Code 2.1.354, D354-80).
func (t *enterWorktree) Validate(ctx context.Context, input json.RawMessage) string {
	r, ok := t.m.(worktreeRefuser)
	if !ok {
		return ""
	}
	var in struct {
		Name *string
		Path string
	}
	if arg(input, &in) != nil {
		return ""
	}
	req := WorktreeEnter{Path: strings.TrimSpace(in.Path)}
	if in.Name != nil {
		req.Name = *in.Name
	}
	if issue := worktreeInputIssue(in.Name, req.Path); issue != "" {
		return issue
	}
	return r.RefuseEnterWorktree(ctx, req)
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
	if issue := worktreeInputIssue(in.Name, req.Path); issue != "" {
		return tools.Result{Output: issue, IsError: true}, nil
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
		Description: ClaudeCodeDescription(ToolExitWorktree),
		InputSchema: ClaudeCodeSchema(ToolExitWorktree),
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
