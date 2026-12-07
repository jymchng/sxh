# sxh command line

`sxh` takes Claude Code 2.1.337's command line: the same options,
commands, help pages, validation messages and exit codes, with `claude`
read as `sxh` and `.claude` as `.sxh`. This page lists each Claude Code
option and command and what sxh does with it. Where sxh has no
counterpart, the name still exists and answers with one line saying why
and what to use instead (exit status 1). sxh's own options and commands
are marked "(sxh only)" in `sxh --help`.

Sources: `claude --help` and each `claude <command> --help` of 2.1.337,
the study `docs/cc-parity/configuration.md` and its source notes
`docs/cc-parity/source-notes/configuration-2.1.337.md` (§1, §2).

## Reading a command line

`sxh [options] [command] [prompt]` is parsed as commander parses
Claude Code's:

- The first operand selects a command when it names one, even after
  options and after `--` (`sxh -- doctor` runs doctor, as `claude --
  doctor` does). Otherwise the operands are the prompt.
- Options given before a command are kept for it where they make sense:
  `sxh --socket <path> session list` and `sxh --daemon-settings <file>
  doctor` talk to that daemon; `sxh --model x agents` sets the default
  model of the hub's sessions.
- An unknown option fails with `error: unknown option '--x'`; a value
  outside an option's choices with `error: option '--x <v>' argument 'y'
  is invalid. Allowed choices are ...`. Both exit with status 1.
- `-h`/`--help` prints the help of the command it follows; `-v`/
  `--version` prints the version.

### Words Claude Code removed

`sxh config`, `login`, `logout`, `status`, `help`, `migrate-installer`
and `code` are not commands (Claude Code 2.1.337 removed `claude
config`). At a terminal they are a prompt like any other word. When the
output is not a terminal and `-p` is not given, sxh prints Claude
Code's two-line notice instead of starting a session nobody would see
(exit status 0 for `config` and `migrate-installer`, 1 for the others).
Settings are changed with `/config` in a session or by editing the
settings files; `sxh doctor` lists invalid settings (it replaces sxh's
former `sxh config validate`).

### Exit status

| Status | Meaning |
|---|---|
| 0 | done |
| 1 | an error, an invalid command line, or a service sxh does not have |
| 5 | `-c`/`-r` found no session (`No conversation found to continue`) |
| 10 | `-p`: the turn failed |
| 11 | `-p --permission-prompts host`: the turn waits for an approval |
| 129, 130 | hang-up, interrupt |

## Options

### Same as Claude Code

| Option | sxh |
|---|---|
| `--add-dir <directories...>` | more directories for the session |
| `--agent <agent>` | agent of the session (overrides the `agent` setting) |
| `--allow-dangerously-skip-permissions`, `--dangerously-skip-permissions` | make `bypassPermissions` available, or start in it |
| `--allowedTools`, `--disallowedTools <tools...>` | session permission rules, Claude Code's rule syntax (`Bash(git *)`) |
| `--append-system-prompt[-file]`, `--system-prompt[-file]` | session config `append_system_prompt`, `system_prompt` + `system_prompt_replace` (one of each pair; both of a pair is Claude Code's error) |
| `--autocompact <auto\|tokens>` | auto-compact window |
| `--ax-screen-reader` | flat, append-only output (sxh's `--linear`) |
| `--bare`, `--safe-mode`, `--restricted` | Claude Code's three reduced modes; `--restricted` refuses `bypassPermissions` |
| `--bg`, `--background` | start in the background: see [Background sessions](#background-sessions) |
| `-c`, `--continue`, `-r`, `--resume [value]`, `--fork-session`, `--session-id <uuid>` | Claude Code's rules, including `--session-id` only with `--fork-session` when resuming |
| `-d`, `--debug [filter]`, `--debug-file <path>`, `--verbose` | debug log, categories as Claude Code's |
| `--effort <level>` | `low`, `medium`, `high`, `xhigh`, `max` and levels the provider registers |
| `--fallback-model <model>` | models tried in order when the main one is busy |
| `--include-hook-events`, `--include-partial-messages`, `--replay-user-messages` | stream-json output, with Claude Code's preconditions |
| `--input-format`, `--output-format` | `text`, `json`, `stream-json` |
| `--max-budget-usd <amount>`, `--max-turns <turns>` | `-p`: stop with `Error: Exceeded USD budget (X)` / `Error: Reached max turns (N)` (subtypes `error_max_budget_usd`, `error_max_turns`), status 1 |
| `--mcp-config <configs...>`, `--strict-mcp-config` | JSON strings or files, merged in order, with Claude Code's errors (`MCP config file not found: <path>`, `MCP config is not a valid JSON`, `mcpServers: Invalid input: expected record, received ...`); sent as session config `mcp_config` and `strict_mcp_config` |
| `--model <model>` | `provider/model`, `provider/`, an alias or a model id, resolved by sxh-daemon |
| `-n`, `--name <name>` | session name |
| `--no-session-persistence` | `-p`: the new session is deleted when the run ends |
| `--permission-mode <mode>` | `acceptEdits`, `auto`, `bypassPermissions`, `manual` (`default`), `dontAsk`, `plan` |
| `--permission-prompts <host\|none>` | `-p`: who answers prompts; `none` denies them (the run attaches as approver) |
| `-p`, `--print` | one turn, output to stdout; stream-json input reads Claude Code's SDK user messages |
| `--prompt-suggestions [value]` | prompt suggestions |
| `--settings <file-or-json>` | a JSON object (trimmed value starting with `{` and ending with `}`) or a file; `Error: Settings file not found: <path>`, `Error: Invalid JSON provided to --settings` |
| `--setting-sources <sources>` | `user,project,local`; `Error processing --setting-sources: Invalid setting source: x. Valid options are: user, project, local` |
| `--tools <tools...>` | session config `tools`: `""`/`none`, `default`, or names (Claude Code's `Bash`, `Edit`, `Read` stand for sxh's tools) |
| `--tmux`, `--tmux=classic` | with `--worktree`: a tmux session (a new window when inside tmux) running the session; `classic` does the same, sxh has no iTerm2 panes |
| `-w`, `--worktree [name]` | a git worktree for the session |
| `--enable-auto-mode` | accepted; auto mode is always available |
| `--system-prompt-snapshot off` | accepted (sxh renders the prompt each request) |

### sxh only

`--daemon-settings <file-or-json>`, `--socket <path>`, `--no-autostart`,
`--workspace <directory>`, `--role <observer|controller|approver>`,
`--profile <name>`, `--theme <name>`, `--motion <mode>`,
`--reduced-motion`, `--linear`, `--no-shell-env`.

### Not available, with the reason

Each answers `sxh: --<flag>: <reason>` and exits with status 1.

| Option | Reason |
|---|---|
| `--betas` | sxh sends no beta headers from the command line; set the provider's `headers` |
| `--chrome`, `--no-chrome` | no browser extension |
| `--cloud`, `--remote`, `--environment`, `--pool`, `--teleport`, `--on-branch`, `--ref`, `--forward-home-settings`, `--metadata`, `--correlation-id`, `--attach-serve` | no cloud sessions; sessions run in sxh-daemon on this machine (`--bg`, `--resume`, `--worktree`) |
| `--desktop` | no desktop app; `sxh attach <id>` |
| `--file` | no Files API; name files in the prompt or use `--add-dir` |
| `--remote-control`, `--rc`, `--remote-control-session-name-prefix` | no Remote Control service; `sxh attach <id>` or sxh-daemon's HTTP transport |
| `--watch-artifact` | no hosted artifacts |
| `--gateway-json`, `--organization-gateway`, `--host-auth-is-org-sign-in`, `--enable-auth-status`, `--client-data-url`, `--allow-other-models` | no Anthropic sign-in or signed client configuration; providers authenticate with `apiKeyEnv` or `apiKeyHelper` |
| `--cowork`, `--deep-link-*`, `--prefill-b64`, `--workload` | no cowork directory, deep links or billing header |
| `--sdk-url`, `--await-claim`, `--await-initialize`, `--initialize-fields`, `--managed-settings-in-initialize`, `--hold-repository-while-parked`, `--session-mirror`, `--session-began-as-copy` | no SDK host process protocol; clients talk to sxh-daemon over its socket or HTTP transport (docs/protocol.md) |
| `--channels`, `--dangerously-load-development-channels` | no MCP channel notifications |
| `--agent-id`, `--agent-name`, `--agent-color`, `--agent-type`, `--team-name`, `--lead-verify-key`, `--parent-session-id` | no agent teams started by flags; sessions message each other through sxh-daemon (`sxh message`, `sxh peers`) |
| `--ide` | no IDE integration |
| `--brief` | no SendUserMessage tool |
| `--plugin-dir`, `--plugin-dir-no-mcp`, `--plugin-url` | sxh-daemon loads plugins from `~/.sxh/plugins` and `<workspace>/.sxh/plugins` (`sxh plugin validate`, `sxh plugin enable`) |
| `--from-pr` | sessions are not linked to pull requests |
| `--agents` | agent definitions are files (`.sxh/agents/<name>.md`) |
| `--exclude-dynamic-system-prompt-sections` | the per-machine sections stay in the system prompt |
| `--permission-prompt-tool` | approvals go to attached clients; `--permission-prompts none` or `sxh permission approve\|deny` |
| `--prefill` | pass the text as the prompt |
| `--init`, `--init-only`, `--maintenance` | no Setup hooks |
| `--plan-mode-required`, `--plan-mode-instructions` | no teammate plan gate; `--permission-mode plan`, `--append-system-prompt` |
| `--resume-session-at`, `--resume-drops-turn`, `--reply-on-resume`, `--rewind-files` | a session resumes at its end; `/rewind` inside it |
| `--advisor` | no advisor tool |
| `--managed-settings` | managed settings are `/etc/sxh/managed-settings.json` |
| `--project-config-root`, `--instruction-dirs` | project settings and instructions come from the workspace and `--add-dir` |
| `--append-subagent-system-prompt[-file]`, `--forward-subagent-text` | a subagent is a session built from its agent definition; `sxh events subscribe -session <id>` |
| `--json-schema` | no structured output; ask for JSON and use `--output-format json` |
| `--disable-slash-commands` | `--safe-mode` turns off every customization |
| `--ignore-persisted-trust` | trust decisions live in sxh-daemon; forget one with `/permissions` |
| `--thinking-display` | thinking is shown as the provider sends it |
| `--system-prompt-snapshot on` | sxh renders the prompt on every request |

The old `--config <file>` answers with the new settings place (no
migration: owner decision).

## Commands

| Claude Code | sxh |
|---|---|
| `agents [options]` | the agent hub; `--json` prints Claude Code's array (`pid`, `id`, `cwd`, `kind`, `startedAt`, `sessionId`, `name`, `status`, `state`) of the active and background sessions, `--all` adds stopped background sessions, `--cwd` keeps those under a path; the other options are defaults of the sessions dispatched from the hub |
| `attach <id\|name>` | the session in this terminal (short id, id, name or part of it) |
| `logs <id\|name>` | the session's recent output (last 200 lines of its text export) |
| `stop\|kill <id>` | cancels its turns and shell job, `stopped <short>`; the conversation stays |
| `rm <id> [--discard-unpushed …] [--force-remove-worktree …]` | archives the session and removes its git worktree when nothing would be lost, as Claude Code |
| `respawn <id>\|--all` | restarts sxh-daemon in place so sessions run the current binary (running turns are suspended and resumed) |
| `auth login\|logout\|status` | `status` prints each provider's key source; `login`/`logout` are not available (providers use `apiKeyEnv`/`apiKeyHelper`) |
| `auto-mode` | auto mode configuration |
| `doctor` | versions, binaries, daemon settings and state, providers, settings files of the directory and Claude Code's "Invalid settings" list (`- <file> › <key>: <message>`), validated by sxh-daemon's settings package without a running daemon |
| `install [target] [--force]`, `update\|upgrade` | download the release for this machine from sxh's GitHub releases (`$SXH_DOWNLOAD_BASE` moves the site), check its SHA-256 and replace `sxh` and `sxh-daemon` side by side |
| `plugin\|plugins` | sxh-daemon's plugin commands |
| `mcp` | sxh-daemon's MCP servers (docs of the MCP area) |
| `purge [path] [--all] [--dry-run] [-i] [-y]` | deletes a project's sessions in sxh-daemon and its files under `~/.sxh` (transcripts, tasks, todos, plans, file history, hook environment, debug logs, prompt history lines, `~/.sxh.json` entry), Claude Code's plan, prompts and messages |
| `accept-program [path]` | nothing to accept: sxh does not pin program paths (with a path: status 1) |
| `gateway`, `import`, `setup-token`, `ultrareview` | not available (no enterprise gateway, no importer, no Anthropic sign-in, no cloud review); Claude Code's options parse, status 1 |

sxh only: `daemon`, `session`, `turn`, `events`, `worker`,
`permission`, `message`, `peers`, `memory`, `instructions`, `profile`,
`version`.

## Background sessions

`sxh --bg [prompt]` (or `--background`) creates the session in
sxh-daemon (or continues the one `-r`/`-c` name), applies the session
options, marks it with metadata `background` = `1`, names it after the
prompt's first line when no name was given, submits the prompt and
prints Claude Code's lines:

```
backgrounded · 93132ea8
  sxh agents             list sessions
  sxh attach 93132ea8    open in this terminal
  sxh logs 93132ea8      show recent output
  sxh stop 93132ea8      stop this session
```

`--bg` with `-p` is Claude Code's error. An untrusted folder is
refused (run `sxh` there once and accept the trust prompt). `sxh stop`
sets `background` to `stopped`; `sxh rm` archives the session.

## Session configuration from the command line

The client sends the options as `session.configure` keys
(docs/protocol.md): `permission_mode`, `model`, `effort`,
`system_prompt`, `system_prompt_replace`, `append_system_prompt`
(feature `system_prompt_flags`), `tools` (feature `session_tools`),
`extensions` (`--safe-mode`), `auto_compact`, `auto_compact_ratio`,
`settings`, `setting_sources`, `profile`, and `mcp_config`,
`strict_mcp_config` (the MCP area's keys). `--allowedTools` and
`--disallowedTools` become session permission rules; the daemon's
`disallowed_tools` key, which removes tools from the offer, is there for
other clients.
