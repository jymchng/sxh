// Package workspace provides the session workspace: a root directory plus
// path containment for the file operations that tools perform on behalf of
// the agent, and a small time-bounded git wrapper.
//
// Every session is bound to one workspace root (the workspace_path given to
// session.create). The built-in tools in
// [github.com/sxh-io/sxh/internal/tools/builtin] perform all their file
// access through a [Workspace]. [Workspace.Resolve] rejects a path that
// tries to leave the roots before any filesystem operation happens; the
// file tools instead use [Workspace.Locate], which names where any path
// lands (as written and with its links resolved) and whether it is inside
// the roots, and leave a path outside to the permission gate, as Claude
// Code's file tools do (docs/protocol/permissions.md). The package is part of
// the execution plane: it holds no state beyond the root, never touches the
// database and is not an actor.
//
// # Path containment
//
// [Workspace.Resolve] is the single gate. It accepts a relative path or an
// absolute path that is inside the root, cleans it, and rejects:
//
//   - paths whose cleaned form lies outside the root (absolute paths
//     elsewhere, or "..");
//   - paths whose nearest existing ancestor resolves, after following
//     symlinks, to a location outside the root. Non-existent targets (for
//     example a file about to be created) are therefore checked against
//     their nearest existing ancestor.
//
// The empty path means the root. [Workspace.ReadFile], [Workspace.WriteFile],
// [Workspace.Stat], [Workspace.ListDir] and the git worktree helpers in the
// tools resolve through it. Containment is a check at call time: it does
// not protect against a concurrent process swapping a path for a symlink
// between the check and the use, and it does not confine processes (see
// below).
//
// # File operations
//
//   - [Workspace.ReadFile] reads a file and truncates the result to an
//     optional byte cap.
//   - [Workspace.WriteFile] writes atomically: the data goes to a temporary
//     sibling file that is synced and renamed over the target, so readers
//     never see a partial file; missing parent directories are created.
//   - [Workspace.ListDir] lists one directory, sorted by name, as [Entry]
//     values with slash-separated paths relative to the root.
//   - [Workspace.SearchFiles] returns workspace-relative paths matching a
//     glob. A pattern without "/" matches base names anywhere in the
//     tree; "**" matches across directories. Results are sorted and the
//     .git directory is skipped.
//   - [Workspace.SearchText] searches file contents for a substring or
//     regular expression and returns [TextHit] values. It skips .git,
//     files larger than the per-file cap, symlinks and files that look
//     binary (a NUL byte in the first 8 KiB), and stops at the hit limit
//     (defaults: 200 hits, 1 MiB per file).
//
// # Git
//
// [Git] ([NewGit]) runs the git command line in the workspace root with a
// 30 second timeout per call and a scrubbed environment (no global or
// system git configuration, no terminal prompts, a fixed PATH). It offers
// status, diff, head metadata, add, commit and linked-worktree management.
// Calls run in the caller's goroutine, honour the caller's context and
// never run inside an actor.
//
// For clients (docs/protocol/workspace.md) [Git.StatusEntries] returns a
// structured status (branch, upstream, ahead/behind, porcelain entries)
// and [Git.DiffFull] a diff that also shows untracked files as additions,
// marks binaries and caps the patch text. [CreateSessionWorktree] creates
// a linked worktree for a worktree session, and [RepoKey] names the
// repository a directory belongs to (shared by its linked worktrees).
//
// # Additional roots and file listing
//
// A session may have additional roots ("/add-dir"): [Workspace.SetExtraRoots]
// sets them (canonicalised, redundant ones dropped). An absolute path
// inside an additional root then passes [Workspace.Resolve] like a path
// under the primary root, with the same symlink check; relative paths and
// processes keep using the primary root. [Workspace.ListFiles] lists the
// files of every root for "@" completion: "git ls-files" inside a work
// tree (so .gitignore is honoured), otherwise a capped, time-budgeted walk
// that does not follow symlinks; results are fuzzy-ranked ([FuzzyScore])
// and paged.
//
// # Shell commands
//
// The shell tool only uses [Workspace.Root] as the working directory of the
// command. A shell command is not confined by this package: containment
// applies to the file operations above, not to what an executed program
// does. Controlling shell execution is the job of the permission gate
// ([github.com/sxh-io/sxh/internal/permissions]), which asks for approval by
// default.
//
// # Concurrency
//
// A [Workspace] is safe for concurrent use once configured: call
// [Workspace.SetExtraRoots] before sharing it (the daemon does so while it
// builds a turn's tool registry) and never change it afterwards;
// atomic writes make concurrent writers to the same file last-writer-wins
// without torn contents. [Git] is likewise safe to share, but git itself
// serialises concurrent writers through its own lock files.
//
// # Usage
//
//	ws, err := workspace.New("/work/project") // created if missing
//	if err != nil { ... }
//	if err := ws.WriteFile("notes/todo.txt", []byte("hi")); err != nil { ... }
//	data, err := ws.ReadFile("notes/todo.txt", 1<<20)
//	_, err = ws.ReadFile("../etc/passwd", 0) // error: escapes workspace root
package workspace
