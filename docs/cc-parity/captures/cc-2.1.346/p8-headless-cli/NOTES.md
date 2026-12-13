# Claude Code 2.1.346: headless output and CLI entry probes (gap wave P8)

Live probes of 2026-12-13 with the 2.1.346 binary, a scratch copy of the
onboarded home (`env -i HOME=<copy> CLAUDE_CONFIG_DIR=<copy>/.claude`),
the parity stub as `ANTHROPIC_BASE_URL` and a dummy key. Paths below are
placeholders; no capture file is kept, the texts are quoted here.

## `--mcp-config` with entries that are not valid

Command: `claude -p hi --output-format stream-json --verbose --mcp-config bad.json`
with the servers `good` (stdio), `badtype` (`type: "carrier-pigeon"`),
`urlonly` (`url` only), `invalid` (`command: 42`), `empty` (`{}`),
`claude-in-chrome` and `ide` (both valid stdio entries).

The run goes on and exits 0. `system/init` has `mcp_servers` without the
skipped entries (`ide` is loaded: the name is not reserved) and:

```json
"mcp_server_errors": [
  {"name":"badtype","type":"unknown_type","message":"Skipped — unknown MCP server type \"carrier-pigeon\" for server \"badtype\""},
  {"name":"urlonly","type":"url_missing_type","message":"Skipped — MCP server \"urlonly\" has a \"url\" but no \"type\"; add \"type\": \"http\" (or \"sse\" / \"ws\") to this entry"},
  {"name":"invalid","type":"invalid_config","message":"Skipped — invalid MCP server config for \"invalid\": command: expected string, received number"},
  {"name":"empty","type":"invalid_config","message":"Skipped — invalid MCP server config for \"empty\": command: expected string, received undefined"},
  {"name":"claude-in-chrome","type":"reserved_name","message":"\"claude-in-chrome\" is a reserved MCP server name and was not loaded"}
]
```

With only valid entries the key `mcp_server_errors` is absent.

## A working directory deleted between two turns

Command: `claude -p --input-format stream-json --output-format stream-json --verbose`
in `/tmp/scratch/wdel`; one user message, then the folder is removed,
then a second user message. Before the second turn's `system/init`:

```json
{"type":"system","subtype":"informational","content":"The session's working directory /tmp/scratch/wdel no longer exists; shell commands cannot start there and relative file paths that use it will fail until it is restored.","level":"warning","uuid":"…","session_id":"…","written_at":"2026-12-13T06:31:33.912Z"}
```

The second turn answers as usual; exit 0.

## A custom command or skill that cannot build its prompt

`.claude/commands/boom.md` with the body `` !`false` ``, a skill with the
same body, and `deny.md` whose expansion is not allowed.

- text: stdout `Shell command failed for pattern "!`false`": ` (with the
  trailing space; the denied one: `Shell command permission check failed
  for pattern "…": <reason>`), exit 1.
- json: exit 1; the result has `subtype: "success"`, `is_error: false`,
  `num_turns: 0`, `local_command: "custom"`, `result` = that text.
- stream-json: exit 0; a synthetic assistant message with
  `local_command_source: "<local-command-stderr>…</local-command-stderr>"`,
  the trimmed text as content, `local_command_run {command, args}` and
  `local_command_outcome {kind: "failed", shell_line_end: "failed"}`.

## `claude login` and `claude logout`

At a terminal (tmux), stderr, exit 1:

```text
✘ unknown command "login"
  └ Did you mean claude auth login?

Run claude --help to list commands, or claude -p "login" to send as a prompt.
```

The glyph is `✘` (e2 9c 98); with `TERM=linux` it is `×` (c3 97).
`claude login now` gives the same. With stdout redirected the older
text is printed (`"login" isn't a Claude Code command, so this would
have started a session…`), exit 1. `claude status` still starts a
session.

## `CLAUDE_CODE_DEBUG_LOGS_DIR`

`CLAUDE_CODE_DEBUG_LOGS_DIR=/tmp/scratch/sub/x.log claude -p hi --debug`
writes the log to that file and makes `/tmp/scratch/sub/latest`, a link
to it: the variable is the file's path.

## Fleet and runner flags

At the session program, exit 1:

```text
$ claude --hard-fail            error: unknown option '--hard-fail'
$ claude --exec echo            error: unknown option '--exec'
$ claude -m x                   error: unknown option '-m'
$ claude --routine r            error: unknown option '--routine'
                                (Did you mean --continue?)
$ claude --nested-model-access  error: unknown option '--nested-model-access'
$ claude --nested-model-call-budget 5
                                error: unknown option '--nested-model-call-budget'
```

With `--bg`, in a trusted folder:

| Command | Output | Job |
|---|---|---|
| `claude --bg --exec` | `--exec requires a command.`, exit 1 | none |
| `claude --bg --exec echo hi-there` | `backgrounded · <id> · echo hi-there` and the four rows | template `exec`, intent `echo hi-there`, state `done`, detail `hi-there` |
| `claude --bg --name job1 --exec=echo named` | `backgrounded · <id> · job1` | `done` |
| `claude --bg hello --exec echo x` | `--exec can't follow "hello", so nothing was started. Remove it, also if an alias adds it: claude --bg --exec <command>`, exit 1 | none |
| `claude --bg --model x --exec echo y` | `warning: --exec ignores --model (only --name composes)`, then `backgrounded · <id> · echo y` | `done` |
| `claude --bg --hard-fail hello` | `backgrounded · <id>`, exit 0 | `failed`: `exit 1 before init — error: unknown option '--hard-fail'` |
| `claude --bg -m x hello` | `backgrounded · …`, exit 0 | `failed`: `… unknown option '-m'` |
| `claude --bg --nested-model-access hello` | `backgrounded · …`, exit 0 | `failed`: `… unknown option '--nested-model-access'` |
| `claude --bg --nested-model-call-budget 5 hello` | `backgrounded · …`, exit 0 | `failed`: `… unknown option '--nested-model-call-budget'` |
| `claude --bg --routine nosuch` | `backgrounded · <id> (idle — send a prompt to start)`, exit 0 | `failed`: `… unknown option '--routine' (Did you mean --continue?)` |

In an untrusted folder `claude --bg --exec 'echo hi'` answers
`Workspace not trusted. Run `claude` in <dir> once and accept the trust
prompt, then retry.`

`claude self-hosted-runner` (a runner for an organization's claude.ai
cloud sessions; subcommands setup, doctor, orchestrator, decode-token),
exit 2, each error followed by `Run 'claude self-hosted-runner --help'
for usage.`:

```text
$ claude self-hosted-runner
error: No environment secret provided. Use --environment-secret-file or set SELF_HOSTED_RUNNER_ENVIRONMENT_SECRET.
$ claude self-hosted-runner --nested-model-call-budget x
error: --nested-model-call-budget must be a whole number from 0 to 999999999 (got: "x")
$ claude self-hosted-runner --nested-model-access
error: --nested-model-access needs a list of models: set --nested-model-allow <models> or SELF_HOSTED_RUNNER_NESTED_MODEL_ALLOW to the comma-separated ids that a nested Claude Code may use, for example <model-id>,<prefix>*. Name every model that it uses: its main model, its small model for side tasks, and any subagent, fallback or advisor model. The runner forwards calls only to listed models, because it does not apply managed settings' model restrictions or ask before a model billed to usage credits.
```

Before the "No environment secret" error Claude Code prints a paragraph
on where to get the secret (claude.ai admin settings).

## Not probed live

`auto_mode_unchecked` (knowledge 15:125): the stub cannot make Claude
Code's auto-mode check fail on demand. The behaviour recorded in the
knowledge base is from the 2.1.337 code (`MO`, `print_unchecked_refusals_exit`).

## Read from the 2.1.337 code, not probed live

- Deep links (`--handle-uri`, the `claude-cli://` handler registration,
  `githubRepoPaths`): opening a terminal and writing a desktop entry are
  not things to do on a shared machine, so the parser, the terminals'
  command lines and the registration were read from the 2.1.337 bundle
  (`handleDeepLinkUri`, `lec`, `YIl`, `kMl`) and are recorded in
  knowledge/01-architecture-and-wire.md.
- The unknown-model stderr line (`M()`), the Agent result object
  (`toolStats: fia(e)`, `toolsUsed`, `modelsUsed`) and the timing of the
  IDE extension install (`yRa`): knowledge 09, 06 and 01.
