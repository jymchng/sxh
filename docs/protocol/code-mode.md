# Protocol: Code Mode (experimental)

Area CODEMODE (owner instruction OWN-067). sxh's copy of Claude Code
2.1.346's experimental Code Mode: the model's one tool is `REPL`, a
JavaScript script whose globals call the session's other tools. Each of
those inner calls takes the model's own tool path under its own name:
the mods' `tool.call` hooks, `PreToolUse`, the permission gate with its
prompts, `PostToolUse`. The study is
[docs/cc-parity/code-mode-2.1.346.md](../cc-parity/code-mode-2.1.346.md).

Feature string (`runtime.capabilities.features`):

| Feature | Meaning |
|---|---|
| `code_mode` | `session.code_mode*` methods, the `REPL` and `Poll` tools, `code_mode.script` events, `parent_call_id` on inner calls |

## Turning it on

The switch is the variable `SXH_EXPERIMENTAL_CODE_MODE`, with
`CLAUDE_CODE_EXPERIMENTAL_CODE_MODE` as its twin (`1` on, `0` off):

- It is read from the client's environment (sent with
  `session.code_mode`), the user settings (`~/.sxh/settings.json` and
  Claude Code's `~/.claude/settings.json`), the flag settings
  (`--settings`, profiles) and the managed settings.
- Project and local settings can't set it (it is in the refused list of
  `internal/settings/env_names.go`).
- A `0` in the shell, the user settings, `--settings` or the managed
  settings keeps it off. With `1` only in `--settings` and `0` elsewhere,
  the reason says so.
- Managed settings alone can only keep it off.

The daemon decides per session when the client calls `session.code_mode`
after `session.create` or a resume. Claude Code restarts its process
after the opt-in; sxh does not (deviation O3).

### `session.code_mode`

Params: `{session_id, env?: string|null, interactive?: bool, background?: bool, answer?: "accept"|"decline"}`.

- `env` is the client's own value of the variable (`null` when unset).
- `interactive`: a person can answer the opt-in.
- `background`: a background job (`sxh --bg`), where Code Mode is not
  offered.
- `answer` answers the opt-in. `accept` stores
  `codeModeCaveatsAcceptedV1: true` in `~/.sxh.json`; `decline` keeps
  this session on the ordinary tools.

Result: `{state, reason?, line?, warning?, status?, notice?}`.

- `state` is `on`, `off`, `opt_in` (the opt-in must be asked: call
  again with `answer`), or `""` when nothing asked for Code Mode.
- `reason` is why it is off, as Claude Code words it (for example
  "this launch's tool options (--restricted, --tools, --disallowedTools
  or a deny rule) leave it out").
- `line` is the start-up line; with `warning`, the client draws it as
  `⚠ <line>` in the warning colour.
- `status` is the `/status` value (`on`, `off · <reason>`).
- `notice` is set when a session that ran in Code Mode is resumed
  without it: it moves to the ordinary tools for good.

The decision is stored in the session configuration (set by the daemon
only; `session.configure` refuses them from clients):

| Key | Value |
|---|---|
| `code_mode` | the state |
| `code_mode_reason` | the reason |
| `code_mode_ran` | `1` once a REPL call ran |
| `code_mode_left` | `1` once the session moved to the ordinary tools |

`session.fork` copies them.

Reasons that apply to sxh:

- the tool options leave `REPL` out;
- the variable is not `0` or `1`;
- `1` only in `--settings` with a `0` elsewhere;
- managed settings alone;
- a background job;
- the opt-in was declined;
- `-p` and SDK sessions without an accepted opt-in;
- the answer could not be saved;
- the goja engine self-check failed.

Claude Code's gateway, account, server-flag, HIPAA/ZDR, native-build and
model-family reasons do not apply (owner decisions O1, O2; see
[differences](../differences-from-cc.md)).

## The tools

- `REPL` (`{code, description?, timeout?}`): Claude Code's description
  and schema (`internal/codemode/texts.go`). The model is offered `REPL`
  alone, and also `Poll` in the background lane. Every other tool of the
  session is callable from scripts only. A `FinalToolFilter` does this;
  the system prompt gets a "Code Mode" section with the framing, the
  declarations of the globals and tools, and tips.
- `Poll` (`{}`): waits until a background script ends (at most 10
  minutes) and says what still runs.

A script runs in a goja realm per session (`internal/codemode/repl`).
The realm keeps its globals across calls and is lost when the daemon
restarts: the next script's result says so. Limits:

- own running time: `timeout` (30 s by default, at most 600 s);
- 10 minutes for a waiting script, not counting time at permission
  prompts;
- 2 hours in the background lane;
- 2000 calls, 64 calls at once;
- 16 MiB of call input, 100 levels of nesting, 4096 list items;
- 8 images and 4 PDFs.

The result text is Claude Code's `<repl-output>` record.

## Permissions

- The `REPL` call itself needs no permission. Two exceptions:
  - a settings rule names `REPL`: deny refuses it; ask prompts with the
    description, not the code, and Claude Code's help text as the
    reason;
  - in auto mode, the classifier reviews the code once
    ("script requires classifier review.").
- Inner calls are checked under their own names in every mode.
- Answering an inner prompt:
  - No, or Esc: the script stops, and the turn ends interrupted
    (`user_stopped` in the REPL result data);
  - No with a comment: only that call is refused.
- In auto mode, an inner call the classifier would review runs when the
  values of its input are written out in the reviewed code.
  - Otherwise it is refused. When the person approved the code, it is
    asked instead.
  - A call whose input a PreToolUse hook changed is refused.
  - A script from a response where a hook changed a call does not run.

## Hooks

- Inner calls fire `PreToolUse`, `PostToolUse` and `PermissionRequest`
  under their own names.
- A matcher selects `REPL` or `Poll` only when it spells the whole name
  (`*` and `""` leave them out).
- `PostToolUse` on `REPL` gets the output record as `tool_response`:
  `{code, stdout, stderr, result | error, toolsUsed?}`. An
  `updatedToolOutput` of the same shape replaces the text; any other
  shape is ignored, with Claude Code's note.
- `continue: false` from an inner call's hook refuses the script's
  further calls.
- Hook messages are kept, each once: at most 200 messages and 50 errors
  per script.

## Inner calls on the wire

- Each inner call is stored as a `tool_call` and a `tool_result` item
  with `parent_call_id` (the REPL call). Its id is
  `toolu_cc_<parent>_<n>`.
- It streams as a call of its own: `tool.started` and `agent.progress`
  carry `parent_call_id`.
- Provider history and turn resume skip these items. The model reads
  the REPL result.
- A REPL `tool_result` item carries `code_mode: {code, tools_used,
  label?, cancelled?, eval?, dispatched?}`. The TUI hides the call in the
  conversation, shows a failed script's `label`, and shows a "Code" row
  in ctrl+o.

## The background lane

- In auto and bypassPermissions modes a script still running after the
  dispatch wait (20 s; `SXH_CODE_MODE_DISPATCH_MS` in the daemon's
  environment changes it, for tests) returns `(dispatched #N)` and runs
  on.
- Its outcome arrives as `<event kind="repl-eval" eval="N">…</event>`,
  delivered as a task notification.

Event `code_mode.script` (durable):
`{eval, state: "running"|"ended", description?, snippet?, call_id?, turn_id?, outcome?: "completed"|"failed"|"stopped"}`.
`/tasks` lists running scripts under "Scripts".

- `session.code_mode.scripts {session_id}` → `{scripts: [{id, snippet, age_ms, state}]}`.
- `session.code_mode.stop {session_id, id}` → `{stopped: true}`.
