# Tool development guide

Tools are the agent's hands: named capabilities with typed JSON inputs,
executed under permission gating, timeouts and audit events.

## Interface

```go
type Tool interface {
    Definition() Definition
    Execute(ctx context.Context, input json.RawMessage) (Result, error)
}

type Definition struct {
    Name, Description string
    InputSchema       json.RawMessage // JSON Schema object
}

type Result struct {
    Output   string         // model-facing text
    Data     map[string]any // structured metadata for events/UI
    IsError  bool           // surfaced as an error result to the model
    Duration time.Duration
}
```

Rules: honour `ctx` cancellation; return quickly; never trust input
(paths go through `workspace.Resolve`, names through `safeName`); report
failure as `Result{IsError:true}` so the model can adapt — return a Go
error only for aborting the turn (the executor converts errors into
error results anyway).

## Executor guarantees (`internal/tools/executor.go`)

1. Unknown tools become error results (the turn continues).
2. Optional `Gate` authorises before execution — allow/deny decide
   immediately, `ask` blocks on the durable approval workflow until a
   decision, timeout or cancellation.
3. Every execution emits `tool.execution.started` / `completed` /
   `failed` durable events (the `Audit` hook, wired to the event service).
4. Timeouts cancel the tool context and produce a timed-out error result.
5. Latency and counters land in the metrics registry.

## Built-in tools

| Tool | Notes |
|---|---|
| `read_file` | Claude Code's Read: numbered lines (`N\t<line>`), `offset`/`limit`, its size and token limits and texts, `allow_large`; images as image blocks, PDFs (`pages`), notebooks as cells with outputs ([read-glob-notebook](cc-parity/read-glob-notebook.md)) |
| `write_file` | atomic (temp + rename), creates parents, keeps an overwritten file's mode, writes a symbolic link's target; an existing file must have been read first and be unchanged since ([edit-grep](cc-parity/edit-grep.md)) |
| `edit_file` | exact substring replace, optional replace_all; the file must have been read first; Claude Code's refusals |
| `list_directory` | sorted entries |
| `search_files` | Claude Code's Glob: `pattern` below `path` (default: the workspace root), hidden and ignored files included, sorted by modification time, at most 100 with a truncation note, `No files found` |
| `notebook_edit` | Claude Code's NotebookEdit: `replace`, `insert` or `delete` one cell of a `.ipynb` (`cell_id`, `new_source`, `cell_type`, `edit_mode`); needs a prior `read_file` of the notebook |
| `search_text` | Claude Code's Grep: regex `pattern` below `path`, `glob`/`type`, output modes, context lines, `head_limit`/`offset`, ripgrep's ignore rules |
| `execute_shell` | the user's shell with its snapshot, a working directory that carries over, per-call `timeout`, `description`, process group, output saved to a file past 30000 bytes — `ask` by default ([shell](protocol/shell.md)) |
| `web_fetch` | Claude Code's WebFetch: fetches `url` (http upgraded to https, same-host redirects followed, others returned), HTML to Markdown, a small model answers `prompt`; `offset` reads on through long pages; 15-minute cache; a domain safety check first (`web.fetch.skip_preflight` turns it off); per-host permission, documentation hosts preapproved ([web-tools](cc-parity/web-tools.md)) |
| `web_search` | Claude Code's WebSearch: `query`, `allowed_domains`/`blocked_domains`; runs on an Anthropic provider's server-side search or a configured backend, absent when there is none ([configuration](daemon-settings.md#web)) |
| `git_status` / `git_diff` / `git_commit` | porcelain/stat/commit; the descriptions point at `execute_shell` for other git work (Claude Code has no git tools) |
| `create_worktree` / `remove_worktree` | managed under `.sxh-worktrees/`; the session does not move (unlike Claude Code's EnterWorktree) |
| `enter_worktree` / `exit_worktree` | Claude Code's EnterWorktree/ExitWorktree: create (`name`) or enter (`path`) a worktree under `<repo>/.sxh-worktrees/` and **move the session** into it (workspace root, shell cwd, file-read state); `exit_worktree` `keep` or `remove` (refused with uncommitted work unless `discard_changes`) moves it back ([workspace](protocol/workspace.md#worktrees-the-session-moves-into-worktree_tools)) |

Every model-facing tool is compared with its Claude Code 2.1.336 counterpart
in [tool-audit](cc-parity/tool-audit.md): schemas, texts, limits and the
Claude Code names that reach sxh tools as call aliases
(`internal/tools/builtin/aliases.go`, never listed to the model) and as
permission rule names (`internal/permissions/rulesyntax.go`).

The file tools take any path, as Claude Code's do: relative to the
workspace root, absolute, or `~/…`. A path inside the working directories
(the workspace root and its additional roots) is used as is; a path outside
them, or one whose symbolic links lead outside them, goes through the
permission gate, which asks, allows or denies it by mode and rules
([Paths outside the working directories](protocol/permissions.md#paths-outside-the-working-directories)).
The tool reports the path it would touch (`tools.PathScoper`: the path as
written, absolute, with links resolved, and whether it is outside) before the
gate decides, so the decision covers where links land. A tool run without a
gate keeps to the workspace (`..`, absolute paths outside and symlink exits
are rejected before any I/O). `create_worktree`, `remove_worktree`, the git
tools and the client file APIs (`workspace.*`) stay inside the workspace.

## Adding a tool

1. Implement `tools.Tool` (usually in `internal/tools/builtin`).
2. Register in `builtin.RegisterAll` — definitions for `tools.list`
   derive from the registry, so docs stay in sync automatically.
3. Add tests: happy path, invalid input, a path outside the working
   directories (implement `tools.PathScoper` for a tool that takes a
   path), timeout.
4. Add a permissions rule if the tool mutates the workspace — default
   baseline ships `execute_shell` as `ask`.

Oversized outputs: the agent loop spills outputs beyond
`max_output_bytes` into the artifact store and shows the model a
truncated excerpt plus the artifact reference; event payloads carry the
reference, never the bytes.
