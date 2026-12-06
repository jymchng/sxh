// Package builtin provides the built-in tool set: filesystem tools, shell
// execution and git operations, all confined to the session workspace.
//
// # Tools
//
// [RegisterAll] installs twelve tools into a
// [github.com/sxh-io/sxh/internal/tools.Registry]:
//
//   - read_file (path, optional max_bytes; default cap 512 KiB),
//     write_file (path, content), edit_file (path, old_string, new_string,
//     optional replace_all; fails if old_string is absent; both need a
//     prior read of an existing file, filestate.go),
//     list_directory (path), search_files (glob pattern) and search_text
//     (Claude Code's Grep: pattern, path, glob, type, output_mode, …;
//     grep.go): all go through
//     [github.com/sxh-io/sxh/internal/workspace], which resolves every path
//     inside the session workspace root and rejects escapes before any I/O;
//   - execute_shell (command): runs "/bin/sh -c" in the workspace root via
//     [github.com/sxh-io/sxh/internal/execution] with the timeout and
//     output cap of [ShellConfig]; a non-zero exit code or a timeout yields
//     an error result that still carries the (stdout, then stderr) output
//     and Data["exit_code"] / Data["timed_out"]. The default permission
//     baseline asks for approval before running it (see
//     internal/permissions);
//   - git_status, git_diff, git_commit (message; stages all changes first),
//     create_worktree (name, optional branch; creates
//     .sxh-worktrees/<name> inside the workspace on a new branch, "sxh/<name>"
//     by default) and remove_worktree (name). Worktree names are restricted
//     to ASCII letters, digits, "-", "_" and ".", with no separators or
//     "..".
//
// Two more tools are not part of [RegisterAll]; the daemon's workspace
// module offers them to every session through tool providers because they
// write daemon-owned state rather than the workspace: todo_write
// ([NewTodoWrite]: replaces the session's todo list, at most one item
// in_progress) and memory ([NewMemory]: the memory-tool commands view,
// create, str_replace, insert, delete and rename, confined to the memory
// directories of [github.com/sxh-io/sxh/internal/memory]). Both declare
// the read effect, so they run without approval in every permission mode.
//
// Tool descriptions and input schemas are the contract advertised to the
// model and returned by the tools.list protocol method; every schema is an
// object with additionalProperties false. Inputs are decoded strictly:
// unknown fields and missing required fields make the tool return a Go
// error, which the executor turns into an error result for the model.
// Operational failures (file not found, path escape, git failure) are
// returned as Result{IsError: true} instead.
//
// # Construction
//
// Tools are bound to one workspace, so each session execution gets its own
// registry:
//
//	ws, err := workspace.New(root)
//	if err != nil {
//		return err
//	}
//	reg, err := builtin.RegistryFor(ws, builtin.DefaultShellConfig())
//
// [RegistryFor] is [RegisterAll] over a fresh registry. [Definitions] and
// [DefinitionNames] return the tool descriptors without a real workspace
// (they build a throw-away registry over a temporary directory); the
// daemon uses them for tools.list and runtime.status. They return nil or
// empty if the temporary directory cannot be created. [DefaultShellConfig]
// gives a 60 second timeout and a 1 MiB per-stream output cap.
//
// # Concurrency
//
// The tools hold no mutable state after construction (a workspace root,
// the shell configuration and a git handle), so one registry can serve
// concurrent calls; mutual exclusion on the files themselves is not
// provided, and concurrent writes to the same path are last-writer-wins.
// Permission gating, timeouts and audit events are applied around these
// tools by [github.com/sxh-io/sxh/internal/tools.Executor], not by this
// package.
package builtin
