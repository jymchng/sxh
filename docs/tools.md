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

## Built-in tools (workspace-confined)

| Tool | Notes |
|---|---|
| `read_file` | byte-capped reads |
| `write_file` | atomic (temp + rename), creates parents |
| `edit_file` | exact substring replace, optional replace_all |
| `list_directory` | sorted entries |
| `search_files` | glob (`**` recursion supported) |
| `search_text` | substring or regex, glob filter, caps, binary skip |
| `execute_shell` | the user's shell with its snapshot, a working directory that carries over, per-call `timeout`, `description`, process group, output saved to a file past 30000 bytes — `ask` by default ([shell](protocol/shell.md)) |
| `git_status` / `git_diff` / `git_commit` | porcelain/stat/commit |
| `create_worktree` / `remove_worktree` | managed under `.sxh-worktrees/` |

Every filesystem path resolves inside the session workspace; escapes
(`..`, absolute paths outside, symlink exits) are rejected before any
I/O. **(PRD normative)**

## Adding a tool

1. Implement `tools.Tool` (usually in `internal/tools/builtin`).
2. Register in `builtin.RegisterAll` — definitions for `tools.list`
   derive from the registry, so docs stay in sync automatically.
3. Add tests: happy path, invalid input, escape attempt, timeout.
4. Add a permissions rule if the tool mutates the workspace — default
   baseline ships `execute_shell` as `ask`.

Oversized outputs: the agent loop spills outputs beyond
`max_output_bytes` into the artifact store and shows the model a
truncated excerpt plus the artifact reference; event payloads carry the
reference, never the bytes.
