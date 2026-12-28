package dto

import (
	"time"

	"github.com/sxh-io/sxh/internal/instructions"
	"github.com/sxh-io/sxh/internal/memory"
	"github.com/sxh-io/sxh/internal/outputstyles"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
)

// Results of the workspace area (docs/protocol/workspace.md) and of the
// memory methods (docs/protocol/memory.md).

// FileEntry is one workspace.files entry.
type FileEntry struct {
	Path  string `json:"path"`
	Kind  string `json:"kind"`
	Size  *int64 `json:"size,omitempty"`
	Score int    `json:"score,omitempty"`
}

// WorkspaceFiles is the result of workspace.files.
type WorkspaceFiles struct {
	Files      []FileEntry `json:"files"`
	NextCursor string      `json:"next_cursor,omitempty"`
	Truncated  bool        `json:"truncated"`
	Total      int         `json:"total"`
	Roots      []string    `json:"roots"`
}

// FromFileList converts a file listing.
func FromFileList(r workspace.ListResult, roots []string) *WorkspaceFiles {
	out := &WorkspaceFiles{
		Files: make([]FileEntry, 0, len(r.Files)), NextCursor: r.NextCursor,
		Truncated: r.Truncated, Total: r.Total, Roots: roots,
	}
	if out.Roots == nil {
		out.Roots = []string{}
	}
	for _, f := range r.Files {
		out.Files = append(out.Files, FileEntry{Path: f.Path, Kind: f.Kind, Size: f.Size, Score: f.Score})
	}
	return out
}

// GitStatusEntry is one changed path of workspace.git_status.
type GitStatusEntry struct {
	Path      string `json:"path"`
	OrigPath  string `json:"orig_path,omitempty"`
	Index     string `json:"index"`
	Worktree  string `json:"worktree"`
	Untracked bool   `json:"untracked,omitempty"`
	Unmerged  bool   `json:"unmerged,omitempty"`
}

// GitStatus is the result of workspace.git_status. Ahead and Behind are
// present only when the branch has an upstream.
type GitStatus struct {
	IsRepo    bool             `json:"is_repo"`
	Reason    string           `json:"reason,omitempty"`
	Branch    string           `json:"branch,omitempty"`
	Detached  bool             `json:"detached,omitempty"`
	Head      string           `json:"head,omitempty"`
	Upstream  string           `json:"upstream,omitempty"`
	Ahead     *int             `json:"ahead,omitempty"`
	Behind    *int             `json:"behind,omitempty"`
	Entries   []GitStatusEntry `json:"entries"`
	Truncated bool             `json:"truncated"`
}

// FromGitStatus converts a structured git status.
func FromGitStatus(r workspace.StatusResult) *GitStatus {
	out := &GitStatus{
		IsRepo: r.IsRepo, Reason: r.Reason, Branch: r.Branch, Detached: r.Detached,
		Head: r.Head, Entries: make([]GitStatusEntry, 0, len(r.Entries)), Truncated: r.Truncated,
	}
	if r.HasUpstream {
		ahead, behind := r.Ahead, r.Behind
		out.Upstream, out.Ahead, out.Behind = r.Upstream, &ahead, &behind
	}
	for _, e := range r.Entries {
		out.Entries = append(out.Entries, GitStatusEntry(e))
	}
	return out
}

// GitDiffFile is the per-file summary of workspace.git_diff.
type GitDiffFile struct {
	Path      string `json:"path"`
	OrigPath  string `json:"orig_path,omitempty"`
	Added     int    `json:"added"`
	Removed   int    `json:"removed"`
	Binary    bool   `json:"binary,omitempty"`
	Untracked bool   `json:"untracked,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

// GitDiff is the result of workspace.git_diff.
type GitDiff struct {
	IsRepo    bool          `json:"is_repo"`
	Reason    string        `json:"reason,omitempty"`
	Base      string        `json:"base,omitempty"`
	Diff      string        `json:"diff"`
	Files     []GitDiffFile `json:"files"`
	Truncated bool          `json:"truncated"`
}

// FromGitDiff converts a diff result.
func FromGitDiff(r workspace.DiffResult) *GitDiff {
	out := &GitDiff{
		IsRepo: r.IsRepo, Reason: r.Reason, Base: r.Base, Diff: r.Diff,
		Files: make([]GitDiffFile, 0, len(r.Files)), Truncated: r.Truncated,
	}
	for _, f := range r.Files {
		out.Files = append(out.Files, GitDiffFile(f))
	}
	return out
}

// WorkspaceRoots is the result of workspace.roots, session.add_dir and
// session.remove_dir. Roots are the additional roots only.
type WorkspaceRoots struct {
	Primary string   `json:"primary"`
	Roots   []string `json:"roots"`
	Added   string   `json:"added,omitempty"`
	Removed string   `json:"removed,omitempty"`
	// Inside, Loads and Included answer session.add_dir of a folder
	// inside the working directory: the folder (absolute, not resolved
	// through links), what loads from it ("skills", "agents"; empty
	// when the session disables both) and whether it was already
	// loaded.
	Inside   string   `json:"inside,omitempty"`
	Loads    []string `json:"loads,omitempty"`
	Included bool     `json:"included,omitempty"`
}

// Worktree describes the git worktree of a worktree session.
type Worktree struct {
	Path          string `json:"path"`
	Name          string `json:"name"`
	Branch        string `json:"branch"`
	RepoRoot      string `json:"repo_root"`
	CreatedBranch bool   `json:"created_branch"`
}

// WorktreeSession is the result of session.create_worktree: the session
// object of session.create plus its worktree.
type WorktreeSession struct {
	*Session
	Worktree Worktree `json:"worktree"`
}

// FromWorktree converts a worktree result.
func FromWorktree(w workspace.WorktreeResult) Worktree {
	return Worktree{Path: w.Path, Name: w.Name, Branch: w.Branch, RepoRoot: w.RepoRoot, CreatedBranch: w.Created}
}

// ShellResult is the result of session.shell.
type ShellResult struct {
	ShellID    string `json:"shell_id"`
	ItemID     string `json:"item_id"`
	ExitCode   int    `json:"exit_code"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	Truncated  bool   `json:"truncated"`
	TimedOut   bool   `json:"timed_out"`
	DurationMS int64  `json:"duration_ms"`
	Deferred   bool   `json:"deferred"`
	// Interrupted: stopped by session.shell_cancel (nothing recorded).
	Interrupted bool `json:"interrupted,omitempty"`
	// ReplyTurnID is the model turn answering the command (respond).
	ReplyTurnID string `json:"reply_turn_id,omitempty"`
	// Background ("user" | "timeout", feature shell_background): the
	// command was moved to the background and runs on as process
	// ProcessID; Stdout is the report the model gets.
	Background string `json:"background,omitempty"`
	ProcessID  string `json:"process_id,omitempty"`
	// OutputFile (feature shell_background): the output was too large to
	// send inline and is saved there, OutputSize UTF-16 units long;
	// Stdout is its preview.
	OutputFile string `json:"output_file,omitempty"`
	OutputSize int64  `json:"output_size,omitempty"`
	// Async (feature shell_async): the command was started by a call
	// with async true and still runs; only ShellID is set.
	Async bool `json:"async,omitempty"`
}

// ShellOutput is the result of session.shell_output (feature
// shell_terminal): a part of the terminal output of a shell job.
type ShellOutput struct {
	ShellID string `json:"shell_id"`
	// State is running, done, failed or stopped; ExitCode and Signal
	// are set once the job ended.
	State    string `json:"state"`
	ExitCode int    `json:"exit_code"`
	Signal   string `json:"signal,omitempty"`
	// Data is the raw output (base64 in JSON) from Offset on; NextOffset
	// is the offset to ask for next. Offset is past the asked offset
	// when older output is no longer kept.
	Data       []byte `json:"data"`
	Offset     int64  `json:"offset"`
	NextOffset int64  `json:"next_offset"`
}

// TodoItem is one entry of a todo list.
type TodoItem struct {
	ID         string `json:"id"`
	Content    string `json:"content"`
	ActiveForm string `json:"active_form"`
	Status     string `json:"status"`
}

// FromTodos converts a todo list (never nil).
func FromTodos(list []builtin.TodoItem) []TodoItem {
	out := make([]TodoItem, 0, len(list))
	for _, t := range list {
		out = append(out, TodoItem(t))
	}
	return out
}

// SessionTodos is the result of session.todos. A session without a list
// has only an empty Todos.
type SessionTodos struct {
	Todos     []TodoItem `json:"todos"`
	ItemID    string     `json:"item_id,omitempty"`
	TurnID    string     `json:"turn_id,omitempty"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
}

// InstructionFile is one instruction file of instructions.list.
type InstructionFile struct {
	Path       string   `json:"path"`
	Scope      string   `json:"scope"`
	Bytes      int      `json:"bytes"`
	Loaded     bool     `json:"loaded"`
	ImportedBy string   `json:"imported_by,omitempty"`
	Globs      []string `json:"globs,omitempty"`
	OnDemand   bool     `json:"on_demand,omitempty"`
	Truncated  bool     `json:"truncated,omitempty"`
}

// InstructionDiagnostic is a skipped or cut instruction file.
type InstructionDiagnostic struct {
	Path       string `json:"path"`
	Code       string `json:"code"`
	Message    string `json:"message"`
	ImportedBy string `json:"imported_by,omitempty"`
}

// Instructions is the result of instructions.list.
type Instructions struct {
	Files       []InstructionFile       `json:"files"`
	Diagnostics []InstructionDiagnostic `json:"diagnostics"`
	TotalBytes  int                     `json:"total_bytes"`
	// BudgetBytes caps TotalBytes; BudgetSource is "context_window" (20%
	// of the model's window), "config" or "default".
	BudgetBytes  int    `json:"budget_bytes"`
	BudgetSource string `json:"budget_source,omitempty"`
}

// FromInstructions converts an instruction bundle: the loaded files in
// prompt order, then the on-demand files that are not activated.
func FromInstructions(b instructions.Bundle) *Instructions {
	out := &Instructions{
		Files:       make([]InstructionFile, 0, len(b.Files)+len(b.Available)),
		Diagnostics: make([]InstructionDiagnostic, 0, len(b.Diagnostics)),
		TotalBytes:  b.TotalBytes(),
		BudgetBytes: b.BudgetBytes, BudgetSource: b.BudgetSource,
	}
	conv := func(f instructions.File, loaded bool) InstructionFile {
		return InstructionFile{
			Path: f.Path, Scope: string(f.Scope), Bytes: f.Bytes, Loaded: loaded, ImportedBy: f.ImportedBy,
			Globs: f.Globs, OnDemand: f.OnDemand, Truncated: f.Truncated,
		}
	}
	for _, f := range b.Files {
		out.Files = append(out.Files, conv(f, true))
	}
	for _, f := range b.Available {
		out.Files = append(out.Files, conv(f, false))
	}
	for _, d := range b.Diagnostics {
		out.Diagnostics = append(out.Diagnostics, InstructionDiagnostic(d))
	}
	return out
}

// InitPrompt is the result of instructions.init_prompt.
type InitPrompt struct {
	Prompt string `json:"prompt"`
	Target string `json:"target"`
	Exists bool   `json:"exists"`
}

// OutputStyle is one entry of output_style.list.
type OutputStyle struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source"`
	Path        string `json:"path,omitempty"`
	// Plugin is the providing plugin (source "plugin").
	Plugin string `json:"plugin,omitempty"`
	// KeepCodingInstructions: the style keeps the coding-agent identity
	// of the system prompt (frontmatter keep-coding-instructions).
	KeepCodingInstructions bool `json:"keep_coding_instructions"`
}

// OutputStyleProblem is a style file that was skipped.
type OutputStyleProblem struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// OutputStyles is the result of output_style.list.
type OutputStyles struct {
	Styles         []OutputStyle `json:"styles"`
	Current        string        `json:"current"`
	CurrentMissing bool          `json:"current_missing,omitempty"`
	// CurrentAsked is the current style's name as the session or the
	// settings file wrote it ("terse" for the style "Terse"); empty
	// when neither names one.
	CurrentAsked string               `json:"current_asked,omitempty"`
	Problems     []OutputStyleProblem `json:"problems"`
}

// FromOutputStyles converts a style listing.
func FromOutputStyles(styles []outputstyles.Style, problems []outputstyles.Problem, current string, missing bool) *OutputStyles {
	out := &OutputStyles{
		Styles: make([]OutputStyle, 0, len(styles)), Current: current, CurrentMissing: missing,
		Problems: make([]OutputStyleProblem, 0, len(problems)),
	}
	for _, s := range styles {
		out.Styles = append(out.Styles, OutputStyle{
			Name: s.Name, Description: s.Description, Source: s.Source, Path: s.Path,
			Plugin: s.Plugin, KeepCodingInstructions: s.KeepCodingInstructions,
		})
	}
	for _, p := range problems {
		out.Problems = append(out.Problems, OutputStyleProblem(p))
	}
	return out
}

// MemoryEntry describes one memory file.
type MemoryEntry struct {
	Scope      string    `json:"scope"`
	Path       string    `json:"path"`
	Bytes      int64     `json:"bytes"`
	ModifiedAt time.Time `json:"modified_at"`
}

// FromMemoryEntry converts a memory entry.
func FromMemoryEntry(e memory.Entry) MemoryEntry {
	return MemoryEntry{Scope: e.Scope, Path: e.Path, Bytes: e.Bytes, ModifiedAt: e.ModifiedAt.UTC()}
}

// MemoryList is the result of memory.list.
type MemoryList struct {
	Entries   []MemoryEntry     `json:"entries"`
	Roots     map[string]string `json:"roots"`
	IndexFile string            `json:"index_file"`
	// IndexOver (feature memory_index_over) names, by scope, the load
	// limit the scope's index file is over: "lines" or "size".
	IndexOver map[string]string `json:"index_over,omitempty"`
}

// FromMemoryList converts a memory listing (files only).
func FromMemoryList(entries []memory.Entry, roots map[string]string) *MemoryList {
	out := &MemoryList{Entries: make([]MemoryEntry, 0, len(entries)), Roots: roots, IndexFile: memory.IndexFile}
	for _, e := range entries {
		if !e.Dir {
			out.Entries = append(out.Entries, FromMemoryEntry(e))
		}
	}
	return out
}

// MemoryFile is the result of memory.get.
type MemoryFile struct {
	Scope      string    `json:"scope"`
	Path       string    `json:"path"`
	Content    string    `json:"content"`
	Bytes      int64     `json:"bytes"`
	ModifiedAt time.Time `json:"modified_at"`
}

// MemoryPut is the result of memory.put.
type MemoryPut struct {
	Entry   MemoryEntry `json:"entry"`
	Created bool        `json:"created"`
}

// MemoryDelete is the result of memory.delete.
type MemoryDelete struct {
	Deleted []string `json:"deleted"`
}

// MemoryRemember is the result of memory.remember.
type MemoryRemember struct {
	Scope string      `json:"scope"`
	Path  string      `json:"path"`
	Line  string      `json:"line"`
	Entry MemoryEntry `json:"entry"`
	// Saved is false for a check; NearDuplicates are the index lines
	// similar to the note, found before it was saved (MEM-14).
	Saved          bool     `json:"saved"`
	NearDuplicates []string `json:"near_duplicates"`
}
