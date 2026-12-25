# sxh's command line against Claude Code 2.1.339

Every option and command of `claude` 2.1.339 next to sxh's, with its
status:

- **same**: Claude Code's name, value form, checks and texts (with
  `claude` read as `sxh`).
- **fixed**: it differed and now matches (this alignment, 2026-12-10).
- **differs**: kept different on purpose; the note says why.
- **owner decision**: a service sxh does not have (no cloud, desktop or
  Chrome features, nothing sent to Anthropic, no Anthropic sign-in).
  The name parses and answers with one line saying why, status 1.
- **sxh addition**: sxh's own, documented in
  [differences-from-cc.md](../differences-from-cc.md); none of them
  duplicates a Claude Code option.

## How it was compared

Claude Code 2.1.339 ran isolated (`env -i`, empty `HOME` and
`CLAUDE_CONFIG_DIR`, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, a
dummy API key, `ANTHROPIC_BASE_URL` at a local recording stub, the
proxy pointing nowhere; never signed in). For each command:

- `--help` of both tools, diffed option by option;
- the hidden options, from the bundle's option table, each probed as
  `claude --<name> --zzbogus` (an accepted name leaves `--zzbogus` as
  the unknown option);
- invocations: short forms, `--flag=value`, lists, optional values,
  camelCase and kebab-case aliases, `--`, extra operands, unknown
  options, invalid values, version and help; exact stdout, stderr and
  exit status;
- `--permission-prompt-tool` against a small MCP server answering each
  way (allow, allow with `updatedInput`, deny, not JSON, a wrong
  `behavior`, two blocks, `isError`), with the model's view of the
  result read from the stub. The parity harness scenario
  `tests/parity/scenarios/permtool.json` (CI) replays it against
  Claude Code's capture.

`cc-2.1.339-options.txt` records the commands and options found. Tests
check sxh's trees against it: `cmd/sxh` (`TestOptionsMatchClaudeCode`:
root and commands), `internal/cli` (auto-mode), `internal/plugins/plugincli`
and `internal/mcp/mcpcli`. Each allows only the sxh additions listed here.

Note (2026-12-24): the tables below are the 2.1.339 comparison. The
tests now read later records (`cmd/sxh` reads `cc-2.1.341-options.txt`;
`cc-2.1.351-options.txt` and `cc-2.1.353-options.txt` exist too). What
later versions added is in
[Options and commands added after 2.1.339](#options-and-commands-added-after-21339).

## Parsing, errors, version and help

| Behaviour | Claude Code 2.1.339 | sxh |
|---|---|---|
| unknown options | collected, reported after the parsing (`error: unknown option '--x'`, with a "Did you mean" suggestion), status 1 | same |
| `--version`, `-v` | prints `<version> (Claude Code)` as soon as it is read, so `--version --bogus` prints the version | fixed (printed only after the whole line parsed) |
| `-V` | alone: the version (a fast path); with anything else: unknown option | fixed |
| `-h`, `--help` | help on stdout, status 0 | same |
| a command that only has subcommands, given none | its help on stderr, status 1 | fixed (`sxh auth` crashed; `sxh auto-mode` and `sxh plugin` had their own parsers) |
| extra operands | ignored, except `agents`, `setup-token`, `purge`, `accept-program` (`error: too many arguments`); `attach`, `logs`, `stop`, `rm`, `respawn` warn `warning: extra arguments ignored: …`, and `attach`/`logs` add "A name must be the only argument. Put a name with spaces in quotes." when nothing matches | fixed |
| `--flag=value` on a flag that takes none | unknown option (`--tmux=foo`); `--tmux=classic` is the one accepted form | fixed |
| invalid values | commander's `error: option '--x <v>' argument 'y' is invalid. …` | same; `--max-thinking-tokens` fixed to "must be a number" |
| `--effort bogus` | warns when the option is read and goes on | fixed |
| JSON values | JavaScriptCore's texts (`JSON Parse error: Expected '}'`, `Unexpected identifier "x"`, …) | fixed (`--agents`, `--json-schema`, `--mcp-config`) |
| `-p` without input | `Error: Input must be provided either through stdin or as a prompt argument when using --print`, before any session | fixed (checked before sxh-daemon is reached) |
| `--mcp-config` | variadic; every invalid value reported, one per line | fixed |
| `--session-id` with `--continue`/`--resume` | `Error: --session-id with --continue or --resume also needs --fork-session.` | fixed (2.1.339's text) |
| help layout | commander's: usage, description, Arguments, Options (sorted, wrapped at the terminal width), Commands, the epilog | same, except the epilog's `printf` line, which is not a command |

## `--permission-prompt-tool`

| Case | Claude Code 2.1.339 | sxh |
|---|---|---|
| call | `tools/call` with `{tool_name, input, tool_use_id}` | same |
| allow | one text block `{"behavior":"allow","updatedInput"?:{…}}`; `updatedInput` replaces the input | same |
| deny | `{"behavior":"deny","message":"…"}`; the model reads the message as it stands; the call is in `permission_denials` | fixed (the message was wrapped in the user-refusal text) |
| any other answer | the call is denied with `The permission prompt tool returned an invalid permission result. Expected {behavior: 'allow', updatedInput?: object} or {behavior: 'deny', message: string}. updatedPermissions may hold at most 4096 updates, rules and directories in all.` | fixed |
| the tool's call fails (`isError`) | the call's error `<tool_use_error>Error calling tool (Bash): …</tool_use_error>`, no denial recorded | fixed |
| no such MCP tool | at start: `Error: MCP tool <name> (passed via --permission-prompt-tool) not found. Available MCP tools: <list\|none>`, status 1 | fixed; a tool of a configured server that is not connected yet is reported the same way when a prompt is asked |
| the model's tools | the prompt tool is not offered to the model; `AskUserQuestion`, `EnterPlanMode` stay offered in `-p` (the tool answers them) | fixed |
| stream-json | a call the tool denies is in the result's `permission_denials`, with no `system/permission_denied` message | fixed |
| a built-in tool's name (`Bash`) | runs, with that tool removed from the session | differs: reported as not found (sxh asks no built-in tool for permission) |

## Options sxh no longer has

Claude Code 2.1.339 refuses these as unknown options; sxh had them as
"not available" names from 2.1.337, and dropped them: `--cowork`,
`--gateway-json`, `--organization-gateway`.

## Not commands

The `printf '\e[?1049l\e[?25h…'` line at the end of `claude --help` is
the epilog "If the terminal is left in a bad state", not a command.

## Commands

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `claude accept-program` | `sxh accept-program` | fixed | extra operands are an error, as in Claude Code |
| `claude agents` | `sxh agents` | fixed | extra operands are an error, as in Claude Code |
| `claude attach` | `sxh attach` | fixed | 2.1.339's help text; extra operands warn "extra arguments ignored" |
| `claude auth` | `sxh auth` | fixed | without a subcommand: help on stderr, status 1 (it crashed) |
| `claude auth login` | `sxh auth login` | owner decision | no account sign-in: providers authenticate with apiKeyEnv or apiKeyHelper. Since Claude Code 2.1.347's gateway sign-in there is one case where it signs in: when managed settings name a gateway (`inferenceIdpOidc`), it signs in to that gateway (added 2026-12-24: internal/cli/auth_gateway.go authLoginRun; `TestGatewayLogin`) |
| `claude auth logout` | `sxh auth logout` | owner decision | no account sign-in; with a gateway named by managed settings it signs out of that gateway (added 2026-12-24: internal/cli/auth_gateway.go authLogoutRun) |
| `claude auth status` | `sxh auth status` | same |  |
| — | `sxh auth set <provider>` | sxh addition (owner decision 2026-12-10) | stores a provider's API key in the Keychain, the secret service or `~/.sxh/credentials.json`, as `/login` stores Claude Code's; AUTH-01 |
| — | `sxh auth remove <provider>` | sxh addition (owner decision 2026-12-10) | deletes it |
| `claude auto-mode` | `sxh auto-mode` | fixed | commander tree: help, errors and subcommands as in Claude Code |
| `claude auto-mode config` | `sxh auto-mode config` | same |  |
| `claude auto-mode critique` | `sxh auto-mode critique` | same |  |
| `claude auto-mode defaults` | `sxh auto-mode defaults` | same |  |
| `claude auto-mode reset` | `sxh auto-mode reset` | same |  |
| — (`claude config` was removed; the word `config` is a prompt, and without a terminal the "isn't a Claude Code command" notice, status 0) | `sxh config` (`path`, `init`, `get`, `set`, `unset\|rm`, `add`, `remove`, `list\|ls`, `keys`, `describe`, `edit`, `validate`) | sxh addition (owner decision 2026-12-12) | **differs from Claude Code**: `config` is a command in sxh, so `sxh config list` runs it instead of starting a session with that prompt, and the removed-word notice no longer applies to `config`; plan.md D22, CFG-18..23, [differences-from-cc.md](../differences-from-cc.md#4d-sxh-config-owner-decision-2026-12-12) |
| `claude doctor` | `sxh doctor` | same |  |
| `claude gateway` | `sxh gateway` | owner decision | no enterprise gateway; fixed: commander's "required option '--config <path>' not specified" comes first |
| `claude import` | `sxh import` | fixed | Claude Code 2.1.339's own text: `sxh import` is not yet available in this build |
| `claude install` | `sxh install` | same |  |
| `claude logs` | `sxh logs` | fixed | extra operands warn "extra arguments ignored" |
| `claude mcp` | `sxh mcp` | same |  |
| `claude mcp add` | `sxh mcp add` | same | --web is refused (owner decision) |
| `claude mcp add-from-claude-desktop` | `sxh mcp add-from-claude-desktop` | same |  |
| `claude mcp add-json` | `sxh mcp add-json` | same |  |
| `claude mcp get` | `sxh mcp get` | same |  |
| `claude mcp list` | `sxh mcp list` | same |  |
| `claude mcp login` | `sxh mcp login` | differs | no claude.ai connectors (owner decision): the text about them is left out |
| `claude mcp logout` | `sxh mcp logout` | same |  |
| `claude mcp remove` | `sxh mcp remove` | same |  |
| `claude mcp reset-project-choices` | `sxh mcp reset-project-choices` | same |  |
| `claude mcp serve` | `sxh mcp serve` | same |  |
| `claude plugin` | `sxh plugin` | fixed | commander tree with every 2.1.339 subcommand (see below) |
| `claude plugin configure` | `sxh plugin configure` | fixed | lists the plugin's userConfig options (`--json` as Claude Code's), `--values-stdin` saves a JSON object of strings (captures cc-2.1.351/r2-plugopts) |
| `claude plugin details` | `sxh plugin details` | same |  |
| `claude plugin disable` | `sxh plugin disable` | same |  |
| `claude plugin enable` | `sxh plugin enable` | same |  |
| `claude plugin eval` | `sxh plugin eval` | differs | --verbose, --no-publish and --publish-report: reports are never published |
| `claude plugin eval init` | `sxh plugin eval init` | fixed | 2.1.339's message without a terminal |
| `claude plugin init` | `sxh plugin init` | same |  |
| `claude plugin install` | `sxh plugin install` | fixed | --marketplace adds the marketplace at user scope, then installs; --config KEY=VALUE (repeatable; `<server>.<key>` for an MCPB server's field) saves the plugin's options as Claude Code 2.1.351 does; a bad value only warns (`‼ Installed, but --config not applied: …`) |
| `claude plugin list` | `sxh plugin list` | same | --data-size is accepted and ignored |
| `claude plugin marketplace` | `sxh plugin marketplace` | same |  |
| `claude plugin marketplace add` | `sxh plugin marketplace add` | same | --claudeai is refused (owner decision); --json lines carry no failureCode |
| `claude plugin marketplace list` | `sxh plugin marketplace list` | same |  |
| `claude plugin marketplace remove` | `sxh plugin marketplace remove` | same |  |
| `claude plugin marketplace update` | `sxh plugin marketplace update` | same |  |
| `claude plugin prune` | `sxh plugin prune` | same |  |
| `claude plugin restore-set-aside` | `sxh plugin restore-set-aside` | differs | nothing is ever set aside: "No options or secrets are set aside for X." |
| `claude plugin tag` | `sxh plugin tag` | same |  |
| `claude plugin test` | `sxh plugin test` | same | corrected 2026-12-24 (it said "owner decision: sxh has no mods to test"): sxh has mods (internal/mods) and the command runs a mod's `*.test.ts` and `*.test.tsx` files: internal/plugins/plugincli/modtest.go runModTests, internal/mods/testkit; `TestPluginTest` |
| `claude plugin uninstall` | `sxh plugin uninstall` | fixed | "--json cannot be used with --prune" |
| `claude plugin update` | `sxh plugin update` | same |  |
| `claude plugin validate` | `sxh plugin validate` | fixed | --strict makes warnings exit 1; `--profile directory` also exits 1 on what the plugin directory would refuse, as Claude Code 2.1.353 (corrected 2026-12-24, it said "--profile is refused": internal/plugins/plugincli/plugincli.go validationVerdict; `TestPluginValidateCC353`) |
| `claude purge` | `sxh purge` | fixed | extra operands are an error, as in Claude Code |
| `claude respawn` | `sxh respawn` | fixed | extra operands warn "extra arguments ignored"; text: restarts sxh-daemon in place |
| `claude rm` | `sxh rm` | fixed | extra operands warn "extra arguments ignored"; text: no WorktreeRemove hook |
| `claude setup-token` | `sxh setup-token` | owner decision | no account sign-in; extra arguments are an error, as in Claude Code |
| `claude stop` | `sxh stop` | fixed | extra operands warn "extra arguments ignored" |
| `claude ultrareview` | `sxh ultrareview` | owner decision | no cloud review |
| `claude update` | `sxh update` | same |  |

## Options


### `sxh`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--add-dir <directories...>` | `--add-dir <directories...>` | same |  |
| `--agent <agent>` | `--agent <agent>` | same |  |
| `--agents <json-or-file>` | `--agents <json-or-file>` | fixed | Claude Code's errors ("Invalid --agents configuration", "--agents file not found"), JavaScriptCore JSON texts |
| `--allow-dangerously-skip-permissions` | `--allow-dangerously-skip-permissions` | same |  |
| `--allowedTools, --allowed-tools <tools...>` | `--allowedTools, --allowed-tools <tools...>` | same |  |
| `--append-system-prompt <prompt>` | `--append-system-prompt <prompt>` | same |  |
| `--autocompact <auto\|tokens>` | `--autocompact <auto\|tokens>` | same |  |
| `--ax-screen-reader` | `--ax-screen-reader` | same |  |
| `--bg, --background` | `--bg, --background` | differs | starts the session in sxh-daemon (no copy of the process) |
| `--bare` | `--bare` | differs | sxh has no LSP, keychain or OAuth to skip; attribution is an owner decision |
| `--betas <betas...>` | `--betas <betas...>` | differs | beta headers go to Anthropic-type providers only |
| `--brief` | `--brief` | fixed | 2.1.339's description |
| `--chrome` | `--chrome` | owner decision | sxh has no browser extension |
| `--cloud [description\|session_id\|url]` | `--cloud [description\|session_id\|url]` | owner decision | sxh has no cloud sessions; sessions run in sxh-daemon on this machine (start one in the background with --bg) |
| `-c, --continue` | `-c, --continue` | same |  |
| — | `--daemon-settings <file-or-json>` | sxh addition |  |
| `--dangerously-skip-permissions` | `--dangerously-skip-permissions` | same |  |
| `-d, --debug [filter]` | `-d, --debug [filter]` | same |  |
| `--debug-file <path>` | `--debug-file <path>` | same |  |
| `--desktop` | `--desktop` | owner decision | sxh has no desktop app; open the session in a terminal with `sxh attach <id>` |
| `--disable-slash-commands` | `--disable-slash-commands` | same |  |
| `--disallowedTools, --disallowed-tools <tools...>` | `--disallowedTools, --disallowed-tools <tools...>` | same |  |
| `--effort <level>` | `--effort <level>` | fixed | an unknown level warns when the option is read, as in 2.1.339 |
| `--environment <environment_id>` | `--environment <environment_id>` | owner decision | sxh has no cloud sessions or self-hosted environments |
| `--exclude-dynamic-system-prompt-sections` | `--exclude-dynamic-system-prompt-sections` | differs | sxh's dynamic sections differ |
| `--fallback-model <model>` | `--fallback-model <model>` | same |  |
| `--file <specs...>` | `--file <specs...>` | owner decision | sxh has no Files API; name the files in the prompt or give their folder with --add-dir |
| `--fork-session` | `--fork-session` | same |  |
| `--forward-subagent-text` | `--forward-subagent-text` | same |  |
| `--from-pr [value]` | `--from-pr [value]` | same |  |
| `--ide` | `--ide` | same |  |
| `--include-hook-events` | `--include-hook-events` | same |  |
| `--include-partial-messages` | `--include-partial-messages` | same |  |
| — | `--include-sxh-events` | sxh addition |  |
| `--input-format <format>` | `--input-format <format>` | same |  |
| `--json-schema <schema>` | `--json-schema <schema>` | fixed | JavaScriptCore JSON error texts |
| — | `--linear` | sxh addition |  |
| `--max-budget-usd <amount>` | `--max-budget-usd <amount>` | same |  |
| `--mcp-config <configs...>` | `--mcp-config <configs...>` | fixed | every invalid value is reported, one per line |
| `--model <model>` | `--model <model>` | differs | also takes provider/model |
| — | `--motion <mode>` | sxh addition |  |
| `-n, --name <name>` | `-n, --name <name>` | same |  |
| — | `--no-autostart` | sxh addition |  |
| `--no-chrome` | `--no-chrome` | owner decision | sxh has no browser extension |
| `--no-session-persistence` | `--no-session-persistence` | differs | wording: sessions live in sxh-daemon |
| — | `--no-shell-env` | sxh addition |  |
| `--output-format <format>` | `--output-format <format>` | same |  |
| `--permission-mode <mode>` | `--permission-mode <mode>` | same |  |
| `--permission-prompts <target>` | `--permission-prompts <target>` | fixed | 2.1.339's description (with sxh's "host" target) |
| `--plugin-dir <path>` | `--plugin-dir <path>` | same |  |
| `--plugin-url <url>` | `--plugin-url <url>` | same |  |
| `-p, --print` | `-p, --print` | fixed | a missing prompt and the --resume checks are reported before sxh-daemon is reached |
| — | `--profile <name>` | sxh addition |  |
| `--prompt-suggestions [value]` | `--prompt-suggestions [value]` | same |  |
| — | `--reduced-motion` | sxh addition |  |
| `--remote-control [name]` | `--remote-control [name]` | owner decision | sxh has no Remote Control service; open the session from another terminal with `sxh attach <id>`, or from another machine through sxh-daemon's HTTP transport |
| `--remote-control-session-name-prefix <prefix>` | `--remote-control-session-name-prefix <prefix>` | owner decision | sxh has no Remote Control service |
| `--replay-user-messages` | `--replay-user-messages` | same |  |
| `--restricted` | `--restricted` | differs | text names sxh's tools |
| `-r, --resume [value]` | `-r, --resume [value]` | same |  |
| — | `--role <role>` | sxh addition |  |
| `--safe-mode` | `--safe-mode` | matching |  |
| `--session-id <uuid>` | `--session-id <uuid>` | fixed | 2.1.339's text for --continue/--resume without --fork-session |
| `--setting-sources <sources>` | `--setting-sources <sources>` | same |  |
| `--settings <file-or-json>` | `--settings <file-or-json>` | same |  |
| — | `--socket <path>` | sxh addition |  |
| `--strict-mcp-config` | `--strict-mcp-config` | same |  |
| `--system-prompt <prompt>` | `--system-prompt <prompt>` | same |  |
| `--system-prompt-snapshot <on\|off>` | `--system-prompt-snapshot <on\|off>` | same |  |
| `--teleport [session]` | `--teleport [session]` | owner decision | sxh has no cloud sessions to teleport; resume a session with --resume |
| — | `--theme <name>` | sxh addition |  |
| `--tmux` | `--tmux` | fixed | `--tmux=<other>` is an unknown option (only `classic` is accepted after `=`); differs: no iTerm2 panes |
| `--tools <tools...>` | `--tools <tools...>` | same |  |
| `--verbose` | `--verbose` | same |  |
| `-v, --version` | `-v, --version` | fixed | ends the parsing at once, as commander does; `-V` alone prints the version too |
| — | `--workspace <directory>` | sxh addition |  |
| `-w, --worktree [name]` | `-w, --worktree [name]` | same |  |
| `--advisor <value>` (hidden) | `--advisor <model>` (hidden) | same |  |
| `--agent-color <value>` (hidden) | `--agent-color <color>` (hidden) | owner decision | refused with "sxh-daemon starts the teammates of an agent team itself, so no session becomes a teammate by this option; a teammate's pane runs `sxh attach`". sxh has agent teams ([protocol/agents.md §7](../protocol/agents.md)), but a teammate is a session that sxh-daemon starts, not an `sxh` process started with these flags, so nothing reads the flag (wording made exact 2026-12-24) |
| `--agent-id <value>` (hidden) | `--agent-id <id>` (hidden) | owner decision | refused with "sxh-daemon starts the teammates of an agent team itself, so no session becomes a teammate by this option; a teammate's pane runs `sxh attach`". sxh has agent teams ([protocol/agents.md §7](../protocol/agents.md)), but a teammate is a session that sxh-daemon starts, not an `sxh` process started with these flags, so nothing reads the flag (wording made exact 2026-12-24) |
| `--agent-name <value>` (hidden) | `--agent-name <name>` (hidden) | owner decision | refused with "sxh-daemon starts the teammates of an agent team itself, so no session becomes a teammate by this option; a teammate's pane runs `sxh attach`". sxh has agent teams ([protocol/agents.md §7](../protocol/agents.md)), but a teammate is a session that sxh-daemon starts, not an `sxh` process started with these flags, so nothing reads the flag (wording made exact 2026-12-24) |
| — | `--agent-teams` (hidden) | sxh addition | turns agent teams on (Claude Code 2.1.337 read it; 2.1.339 refuses it as unknown) |
| `--agent-type <value>` (hidden) | `--agent-type <type>` (hidden) | owner decision | refused with "sxh-daemon starts the teammates of an agent team itself, so no session becomes a teammate by this option; a teammate's pane runs `sxh attach`". sxh has agent teams ([protocol/agents.md §7](../protocol/agents.md)), but a teammate is a session that sxh-daemon starts, not an `sxh` process started with these flags, so nothing reads the flag (wording made exact 2026-12-24) |
| `--agents-view-if-allowed` (hidden) | `--agents-view-if-allowed` (hidden) | same |  |
| `--allow-other-models` (hidden) | `--allow-other-models` (hidden) | owner decision | sxh has no signed client configuration documents; models are configured per provider in ~/.sxh/settings.json |
| `--append-subagent-system-prompt <value>` (hidden) | `--append-subagent-system-prompt <prompt>` (hidden) | same |  |
| `--append-subagent-system-prompt-file <value>` (hidden) | `--append-subagent-system-prompt-file <file>` (hidden) | same |  |
| `--append-system-prompt-file <value>` (hidden) | `--append-system-prompt-file <file>` (hidden) | same |  |
| `--attach-serve <value>` (hidden) | `--attach-serve <session_id>` (hidden) | owner decision | sxh has no cloud sessions |
| `--await-claim` (hidden) | `--await-claim` (hidden) | owner decision | sxh has no SDK host process protocol; clients talk to sxh-daemon over its socket or HTTP transport (docs/protocol.md) |
| `--await-initialize` (hidden) | `--await-initialize` (hidden) | owner decision | sxh has no SDK host process protocol; clients talk to sxh-daemon over its socket or HTTP transport (docs/protocol.md) |
| `--channels <value>` (hidden) | `--channels <servers...>` (hidden) | same |  |
| `--client-data-url <value>` (hidden) | `--client-data-url <url>` (hidden) | owner decision | sxh has no signed client configuration documents; models are configured per provider in ~/.sxh/settings.json |
| — | `--config <file>` (hidden) | sxh addition | former flag: answers with where the daemon settings moved |
| `--correlation-id <value>` (hidden) | `--correlation-id <id>` (hidden) | owner decision | sxh has no cloud sessions or self-hosted environments |
| `--dangerously-load-development-channels <value>` (hidden) | `--dangerously-load-development-channels <servers...>` (hidden) | same |  |
| `--debug-to-stderr` (hidden) | `--debug-to-stderr` (hidden) | same |  |
| `--deep-link-cwd-b64 <value>` (hidden) | `--deep-link-cwd-b64 <b64>` (hidden) | same |  |
| `--deep-link-last-fetch` (hidden) | `--deep-link-last-fetch <ms>` (hidden) | same |  |
| `--deep-link-origin` (hidden) | `--deep-link-origin` (hidden) | same |  |
| `--deep-link-repo <value>` (hidden) | `--deep-link-repo <slug>` (hidden) | same |  |
| `--enable-auth-status` (hidden) | `--enable-auth-status` (hidden) | owner decision | sxh has no account sign-in; `sxh auth status` prints each provider's key source |
| `--enable-auto-mode` (hidden) | `--enable-auto-mode` (hidden) | same |  |
| `--fast-mode <value>` (hidden) | `--fast-mode <on\|off>` (hidden) | fixed | new in 2.1.339: on/off, sets the session's fast mode |
| `--forward-home-settings <value>` (hidden) | `--forward-home-settings <true\|false>` (hidden) | owner decision | sxh has no cloud sessions |
| `--handle-uri` (hidden) | `--handle-uri <uri>` (hidden) | same |  |
| `--hold-repository-while-parked` (hidden) | `--hold-repository-while-parked` (hidden) | owner decision | sxh has no SDK host process protocol |
| `--host-auth-is-org-sign-in` (hidden) | `--host-auth-is-org-sign-in` (hidden) | owner decision | sxh has no Anthropic organization sign-in |
| `--ignore-persisted-trust` (hidden) | `--ignore-persisted-trust` (hidden) | same |  |
| `--include-unsupported-models` (hidden) | `--include-unsupported-models` (hidden) | same |  |
| `--inherit-permission-mode <value>` (hidden) | `--inherit-permission-mode <mode>` (hidden) | same |  |
| `--init` (hidden) | `--init` (hidden) | same |  |
| `--init-only` (hidden) | `--init-only` (hidden) | same |  |
| `--initialize-fields <value>` (hidden) | `--initialize-fields <names>` (hidden) | owner decision | sxh has no SDK host process protocol; clients talk to sxh-daemon over its socket or HTTP transport (docs/protocol.md) |
| `--instruction-dirs <value>` (hidden) | `--instruction-dirs <json>` (hidden) | same |  |
| `--launch-model-request <value>` (hidden) | `--launch-model-request <request>` (hidden) | owner decision | sxh has no SDK host process protocol; clients talk to sxh-daemon over its socket or HTTP transport (docs/protocol.md) |
| `--lead-verify-key <value>` (hidden) | `--lead-verify-key <time.key>` (hidden) | owner decision | refused with "sxh-daemon starts the teammates of an agent team itself, so no session becomes a teammate by this option; a teammate's pane runs `sxh attach`". sxh has agent teams ([protocol/agents.md §7](../protocol/agents.md)), but a teammate is a session that sxh-daemon starts, not an `sxh` process started with these flags, so nothing reads the flag (wording made exact 2026-12-24) |
| `--maintenance` (hidden) | `--maintenance` (hidden) | same |  |
| `--managed-settings <value>` (hidden) | `--managed-settings <json>` (hidden) | same |  |
| `--managed-settings-in-initialize` (hidden) | `--managed-settings-in-initialize` (hidden) | owner decision | sxh has no SDK host process protocol; managed settings are /etc/sxh/managed-settings.json |
| `--max-thinking-tokens <value>` (hidden) | `--max-thinking-tokens <tokens>` (hidden) | fixed | commander's "must be a number" check |
| `--max-turns <value>` (hidden) | `--max-turns <turns>` (hidden) | same |  |
| `--messaging-socket-path <value>` (hidden) | `--messaging-socket-path <path>` (hidden) | differs | accepted and ignored (`TestArgvScannedFlags`): sessions message through sxh-daemon's socket, so there is no per-session messaging socket and Claude Code's checks of the path are not made (corrected 2026-12-24, it said "same") |
| `--metadata <value>` (hidden) | `--metadata <key=value>` (hidden) | owner decision | sxh has no cloud sessions or self-hosted environments |
| `--on-branch <value>` (hidden) | `--on-branch <branch>` (hidden) | owner decision | sxh has no cloud sessions; use --worktree for a session on its own branch |
| `--parent-session-id <value>` (hidden) | `--parent-session-id <id>` (hidden) | owner decision | sxh records no analytics; a subagent's parent is set by sxh-daemon |
| `--permission-prompt-tool <value>` (hidden) | `--permission-prompt-tool <tool>` (hidden) | fixed | start-up "not found. Available MCP tools" error, invalid-result text, deny message as it stands, failed call reported as the call's error |
| `--plan-mode-instructions <value>` (hidden) | `--plan-mode-instructions <instructions>` (hidden) | same |  |
| `--plan-mode-required` (hidden) | `--plan-mode-required` (hidden) | same |  |
| `--plugin-dir-no-mcp <value>` (hidden) | `--plugin-dir-no-mcp <path>` (hidden) | same |  |
| `--pool <value>` (hidden) | `--pool <pool_id>` (hidden) | owner decision | sxh has no cloud sessions or self-hosted environments |
| `--prefill <value>` (hidden) | `--prefill <text>` (hidden) | same |  |
| `--prefill-b64 <value>` (hidden) | `--prefill-b64 <b64>` (hidden) | same |  |
| `--proactivity <value>` (hidden) | `--proactivity <level>` (hidden) | fixed | new in 2.1.339; built 2026-12-25 (OWN-120): the level is the session config `proactivity_level`; the model is told it in Claude Code's reminder (`## Proactivity: low`, `medium`, `high`); with no permission mode on the command line, `ask` and `proactive` start a new session in auto mode, or in manual and accept edits where auto mode is off; at `ask` a file edit asks in auto mode too; `CLAUDE_CODE_DISABLE_PROACTIVITY`, `--bare` and `CLAUDE_CODE_DISABLE_ATTACHMENTS` keep levels off (`--proactivity ask isn't available here · Started in manual mode`). Not built: changing the level in the terminal (Claude Code's footer pill, level menu and `chat:cycleProactivity`) and the SDK request `set_proactivity_level` |
| `--project-config-root <value>` (hidden) | `--project-config-root <dir>` (hidden) | same |  |
| `--rc <value>` (hidden) | `--rc [name]` (hidden) | owner decision | sxh has no Remote Control service; open the session from another terminal with `sxh attach <id>`, or from another machine through sxh-daemon's HTTP transport |
| `--ref <value>` (hidden) | `--ref <ref>` (hidden) | owner decision | sxh has no cloud sessions; use --worktree for a session on its own branch |
| `--remote <value>` (hidden) | `--remote [description\|session_id\|url]` (hidden) | owner decision | sxh has no cloud sessions; sessions run in sxh-daemon on this machine (start one in the background with --bg) |
| `--reply-on-resume` (hidden) | `--reply-on-resume` (hidden) | same |  |
| `--resume-drops-turn <value>` (hidden) | `--resume-drops-turn <message id>` (hidden) | same |  |
| `--resume-session-at <value>` (hidden) | `--resume-session-at <message id>` (hidden) | same |  |
| `--rewind-files <value>` (hidden) | `--rewind-files <user-message-id>` (hidden) | same |  |
| `--runner-declares <value>` (hidden) | `--runner-declares <names>` (hidden) | owner decision | sxh has no cloud sessions or self-hosted environments |
| — | `--screen-reader` (hidden) | sxh addition | sxh's earlier name of --linear |
| `--sdk-url <value>` (hidden) | `--sdk-url <url>` (hidden) | owner decision | sxh has no SDK host stream; clients talk to sxh-daemon over its socket or HTTP transport (docs/protocol.md) |
| `--session-began-as-copy <value>` (hidden) | `--session-began-as-copy <value>` (hidden) | owner decision | sxh has no SDK host process protocol; fork a session with --fork-session |
| `--session-mirror` (hidden) | `--session-mirror` (hidden) | owner decision | sxh has no SDK host process protocol; sxh-daemon keeps every session's event log (events.replay) |
| `--system-prompt-file <value>` (hidden) | `--system-prompt-file <file>` (hidden) | same |  |
| `--task-budget <value>` (hidden) | `--task-budget <tokens>` (hidden) | same |  |
| `--team-name <value>` (hidden) | `--team-name <name>` (hidden) | owner decision | refused with "sxh-daemon starts the teammates of an agent team itself, so no session becomes a teammate by this option; a teammate's pane runs `sxh attach`". sxh has agent teams ([protocol/agents.md §7](../protocol/agents.md)), but a teammate is a session that sxh-daemon starts, not an `sxh` process started with these flags, so nothing reads the flag (wording made exact 2026-12-24) |
| `--teammate-mode <value>` (hidden) | `--teammate-mode <mode>` (hidden) | same | read by the TUI for the teammate panes, and wins over the `teammateMode` setting: internal/tui/app/teammate_panes.go teammateModeOverride |
| `--thinking <value>` (hidden) | `--thinking <mode>` (hidden) | same |  |
| `--thinking-display <value>` (hidden) | `--thinking-display <display>` (hidden) | fixed | accepts `highlights` (2.1.339) |
| `--tree-ready-file <value>` (hidden) | `--tree-ready-file <path>` (hidden) | same |  |
| — | `--trust-workspace` (hidden) | sxh addition | trusts the workspace for this run (Claude Code 2.1.337 read it; 2.1.339 has it on ultrareview only) |
| `--watch-artifact <value>` (hidden) | `--watch-artifact <artifact>` (hidden) | owner decision | sxh has no hosted artifacts |
| `--watch-artifact-no-autoreact <value>` (hidden) | `--watch-artifact-no-autoreact <artifact>` (hidden) | owner decision | sxh has no hosted artifacts |
| `--workload` (hidden) | `--workload <tag>` (hidden) | owner decision | sxh sends no billing attribution header |

### `sxh accept-program`

No options (besides `-h, --help`).


### `sxh auth`

No options (besides `-h, --help`).


### `sxh auth login`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--claudeai` | `--claudeai` | owner decision | the command is not available |
| `--console` | `--console` | owner decision | the command is not available |
| `--email <email>` | `--email <email>` | owner decision | the command is not available |
| `--sso` | `--sso` | owner decision | the command is not available |

### `sxh auth logout`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--json` (hidden) | `--json` (hidden) | owner decision | the command is not available |

### `sxh auth status`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--json` | `--json` | same |  |
| `--text` | `--text` | same |  |

### `sxh auto-mode`

No options (besides `-h, --help`).


### `sxh doctor`

No options (besides `-h, --help`).


### `sxh gateway`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--check <checks...>` | `--check <checks...>` | owner decision | the command is not available |
| `--config <path>` | `--config <path>` | owner decision | the command is not available |

### `sxh import`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--dry-run` | `--dry-run` | same |  |
| `--yes` | `--yes` | same |  |

### `sxh install`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--force` | `--force` | same |  |

### `sxh logs`

No options (besides `-h, --help`).


### `sxh mcp`

No options (besides `-h, --help`).


### `sxh plugin`

No options (besides `-h, --help`).


### `sxh purge`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--all` | `--all` | same |  |
| `--dry-run` | `--dry-run` | same |  |
| `-i, --interactive` | `-i, --interactive` | same |  |
| `-y, --yes` | `-y, --yes` | same |  |

### `sxh respawn`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| — | `--all` (hidden) | same | Claude Code's usage `respawn <id>\|--all` reads it as a word |

### `sxh rm`

No options (besides `-h, --help`).


### `sxh setup-token`

No options (besides `-h, --help`).


### `sxh stop`

No options (besides `-h, --help`).


### `sxh ultrareview`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--json` | `--json` | owner decision | the command is not available |
| `--no-post` | `--no-post` | owner decision | the command is not available |
| `--post` | `--post` | owner decision | the command is not available |
| `--timeout <minutes>` | `--timeout <minutes>` | owner decision | the command is not available |
| `--trust-workspace` | `--trust-workspace` | owner decision | the command is not available |

### `sxh update`

No options (besides `-h, --help`).


### `sxh agents`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--add-dir <directory>` | `--add-dir <directory>` | same |  |
| `--agent <agent>` | `--agent <agent>` | same |  |
| `--all` | `--all` | same |  |
| `--allow-dangerously-skip-permissions` | `--allow-dangerously-skip-permissions` | same |  |
| `--cwd <path>` | `--cwd <path>` | same |  |
| `--dangerously-skip-permissions` | `--dangerously-skip-permissions` | same |  |
| `--effort <level>` | `--effort <level>` | same |  |
| `--json` | `--json` | same |  |
| `--mcp-config <config>` | `--mcp-config <config>` | same |  |
| `--model <model>` | `--model <model>` | same |  |
| `--permission-mode <mode>` | `--permission-mode <mode>` | same |  |
| `--plugin-dir <path>` | `--plugin-dir <path>` | same |  |
| `--restricted` | `--restricted` | same |  |
| `--setting-sources <sources>` | `--setting-sources <sources>` | same |  |
| `--settings <file-or-json>` | `--settings <file-or-json>` | same |  |
| `--strict-mcp-config` | `--strict-mcp-config` | same |  |
| `--managed-settings` (hidden) | `--managed-settings <json>` (hidden) | same |  |
| `--plugin-dir-no-mcp` (hidden) | `--plugin-dir-no-mcp <path>` (hidden) | same |  |

### `sxh attach`

No options (besides `-h, --help`).


### `sxh auto-mode config`

No options (besides `-h, --help`).


### `sxh auto-mode critique`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--model <model>` | `--model <model>` | same |  |

### `sxh auto-mode defaults`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--label <prefix>` | `--label <prefix>` | same |  |

### `sxh auto-mode reset`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `-y, --yes` | `-y, --yes` | same |  |

### `sxh plugin configure`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--json` | `--json` | same |  |
| `--values-stdin` | `--values-stdin` | same |  |

### `sxh plugin details`

No options (besides `-h, --help`).


### `sxh plugin disable`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `-a, --all` | `-a, --all` | same |  |
| `--json` | `--json` | same |  |
| `-s, --scope <scope>` | `-s, --scope <scope>` | same |  |

### `sxh plugin enable`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--json` | `--json` | same |  |
| `-s, --scope <scope>` | `-s, --scope <scope>` | same |  |

### `sxh plugin eval`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--ablation <mode>` | `--ablation <mode>` | same |  |
| `--allow-real-servers` | `--allow-real-servers` | same |  |
| `--allow-tools <tools...>` | `--allow-tools <tools...>` | same |  |
| `--case <glob>` | `--case <glob>` | same |  |
| `-j, --concurrency <n>` | `-j, --concurrency <n>` | same |  |
| `--disallow-tools <tools...>` | `--disallow-tools <tools...>` | same |  |
| `--eval-dir <dir>` | `--eval-dir <dir>` | same |  |
| `--json [path]` | `--json [path]` | same |  |
| `--judge-model <model>` | `--judge-model <model>` | same |  |
| `--keep-temp` | `--keep-temp` | same |  |
| `--max-cost-usd <usd>` | `--max-cost-usd <usd>` | same |  |
| `--mocks <mode>` | `--mocks <mode>` | same |  |
| `--model <model>` | `--model <model>` | same |  |
| `--no-publish` | `--no-publish` | same |  |
| `--no-scaffold` | `--no-scaffold` | same |  |
| `--output-dir <dir>` | `--output-dir <dir>` | same |  |
| `--publish-report` | `--publish-report` | owner decision | Not available in sxh (reports are never published) |
| `--report <path>` | `--report <path>` | same |  |
| `--runs <n>` | `--runs <n>` | same |  |
| `--scaffold` | `--scaffold` | same |  |
| `--tag <tag...>` | `--tag <tag...>` | same |  |
| `--threshold <0..1>` | `--threshold <0..1>` | same |  |
| `--trust-plugin` | `--trust-plugin` | same |  |
| `--verbose` | `--verbose` | same |  |
| — | `--mock-server <config>` (hidden) | sxh addition | internal: plugin eval runs this binary as the mock MCP server |

### `sxh plugin eval init`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--bare` | `--bare` | same |  |
| `--eval-dir <dir>` | `--eval-dir <dir>` | same |  |
| `-i, --interactive` | `-i, --interactive` | same |  |
| `--interview` (hidden) | `--interview` (hidden) | same |  |

### `sxh plugin init`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--author <name>` | `--author <name>` | same |  |
| `--author-email <email>` | `--author-email <email>` | same |  |
| `--description <text>` | `--description <text>` | same |  |
| `-f, --force` | `-f, --force` | same |  |
| `--with <components...>` | `--with <components...>` | same |  |

### `sxh plugin install`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--accept-command <sha256>` | `--accept-command <sha256>` | same |  |
| `--config <key=value>` | `--config <key=value>` | same |  |
| `--json` | `--json` | same |  |
| `--marketplace <source>` | `--marketplace <source>` | same |  |
| `-s, --scope <scope>` | `-s, --scope <scope>` | same |  |
| `-y, --yes` | `-y, --yes` | same |  |

### `sxh plugin list`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--available` | `--available` | same |  |
| `--data-size [plugin]` | `--data-size [plugin]` | same |  |
| `--json` | `--json` | same |  |

### `sxh plugin marketplace`

No options (besides `-h, --help`).


### `sxh plugin marketplace add`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--claudeai` | `--claudeai` | owner decision | Not available in sxh (there are no claude.ai marketplaces) |
| `--json` | `--json` | same |  |
| `--scope <scope>` | `--scope <scope>` | same |  |
| `--sparse <paths...>` | `--sparse <paths...>` | same |  |

### `sxh plugin marketplace list`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--json` | `--json` | same |  |

### `sxh plugin marketplace remove`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--json` | `--json` | same |  |
| `--scope <scope>` | `--scope <scope>` | same |  |

### `sxh plugin marketplace update`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--json` | `--json` | same |  |

### `sxh plugin prune`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--dry-run` | `--dry-run` | same |  |
| `-s, --scope <scope>` | `-s, --scope <scope>` | same |  |
| `-y, --yes` | `-y, --yes` | same |  |

### `sxh plugin restore-set-aside`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--discard` | `--discard` | same |  |

### `sxh plugin tag`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--dry-run` | `--dry-run` | same |  |
| `-f, --force` | `-f, --force` | same |  |
| `-m, --message <msg>` | `-m, --message <msg>` | same |  |
| `--push` | `--push` | same |  |
| `--remote <name>` | `--remote <name>` | same |  |

### `sxh plugin test`

No options (besides `-h, --help`).


### `sxh plugin uninstall`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--json` | `--json` | same |  |
| `--keep-data` | `--keep-data` | same |  |
| `--prune` | `--prune` | same |  |
| `-s, --scope <scope>` | `-s, --scope <scope>` | same |  |
| `-y, --yes` | `-y, --yes` | same |  |

### `sxh plugin update`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--accept-command <sha256>` | `--accept-command <sha256>` | same |  |
| `--json` | `--json` | same |  |
| `-s, --scope <scope>` | `-s, --scope <scope>` | same |  |
| `-y, --yes` | `-y, --yes` | same |  |

### `sxh plugin validate`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--json` | `--json` | same |  |
| `--profile <name>` | `--profile <name>` | same |  |
| `--strict` | `--strict` | same |  |

### `sxh mcp add`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--callback-port <port>` | `--callback-port <port>` | same |  |
| `--client-id <clientId>` | `--client-id <clientId>` | same |  |
| `--client-secret` | `--client-secret` | same |  |
| `-e, --env <env...>` | `-e, --env <env...>` | same |  |
| `-H, --header <header...>` | `-H, --header <header...>` | same |  |
| `-s, --scope <scope>` | `-s, --scope <scope>` | same |  |
| `-t, --transport <transport>` | `-t, --transport <transport>` | same |  |
| `--web` | `--web` | owner decision | no claude.ai connectors |

### `sxh mcp add-from-claude-desktop`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `-s, --scope <scope>` | `-s, --scope <scope>` | same |  |

### `sxh mcp add-json`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--client-secret` | `--client-secret` | same |  |
| `-s, --scope <scope>` | `-s, --scope <scope>` | same |  |

### `sxh mcp get`

No options (besides `-h, --help`).


### `sxh mcp list`

No options (besides `-h, --help`).


### `sxh mcp login`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `--no-browser` | `--no-browser` | same |  |

### `sxh mcp logout`

No options (besides `-h, --help`).


### `sxh mcp remove`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `-s, --scope <scope>` | `-s, --scope <scope>` | same |  |

### `sxh mcp reset-project-choices`

No options (besides `-h, --help`).


### `sxh mcp serve`

| Claude Code 2.1.339 | sxh | Status | Note |
|---|---|---|---|
| `-d, --debug` | `-d, --debug` | same |  |
| `--verbose` | `--verbose` | same |  |

## sxh additions

Options: `--daemon-settings`, `--include-sxh-events`, `--linear`,
`--motion`, `--no-autostart`, `--no-shell-env`, `--profile`,
`--reduced-motion`, `--role`, `--socket`, `--theme`, `--workspace`;
hidden: `--agent-teams`, `--trust-workspace`, `--screen-reader`,
`--config`; `sxh plugin eval --mock-server` (internal).

Commands: `config` (owner decision 2026-12-12, see the Commands table),
`daemon`, `events`, `instructions`, `memory`, `message`,
`peers`, `permission`, `profile`, `session`, `turn`, `version`,
`worker`; subcommands `auth set` and `auth remove`
(cmd/sxh/ccoptions_test.go `sxhCommands`, `sxhSubcommands`).

## Options and commands added after 2.1.339

Added 2026-12-24 from the code. These came with later Claude Code
versions and are not in the 2.1.339 tables above.

| Claude Code | sxh | Status | Note |
|---|---|---|---|
| `--allow-account-switch` (2.1.341, in `--help`) | `--allow-account-switch` | differs | with API keys in place of sign-ins: a `-p` resume continues a session that began with another API key (cmd/sxh/keyswitch.go; `TestKeySwitchRefusal`) |
| `--args-from-env` (2.1.341, hidden) | `--args-from-env` (hidden) | same | counts only as the first argument: the arguments come from `CLAUDE_CODE_ARGS_FROM_ENV` (cmd/sxh/argsenv.go; `TestArgsFromEnv`) |
| `--checkout-stand-in`, `--stand-in-rules-from-checkout`, `--host-keeps-route`, `--self-hosted-runner-wizard` (2.1.341, hidden) | the same names (hidden) | owner decision | refused with "sxh has no self-hosted runner" (cmd/sxh/flags.go) |
| `claude self-hosted-runner` (hidden, parses its own arguments) | `sxh self-hosted-runner` (hidden) | owner decision | follows Claude Code up to where Anthropic's service begins (cmd/sxh/fleetflags.go, OWN-038; `TestSelfHostedRunner`) |
| `claude auth login --organization-gateway` (2.1.347, hidden) | `sxh auth login --organization-gateway` (hidden) | same | hidden as in Claude Code; managed settings with `inferenceIdpOidc` make `auth login` sign in to the gateway with or without it (internal/cli/doctor.go, internal/cli/auth_gateway.go; D347-05) |

## Remaining differences and open questions

- `--proactivity`: built 2026-12-25 (OWN-120), see the table. The level
  cannot be changed from the terminal yet (Claude Code's footer pill,
  level menu, `chat:cycleProactivity` and the SDK request
  `set_proactivity_level`); `session.configure` changes it.
- `restore-set-aside` has nothing to act on (sxh sets nothing aside);
  `plugin eval --verbose`, `--no-publish`, `--publish-report` keep
  sxh's behaviour (reports are never published). Corrected 2026-12-24:
  this item also said that `plugin test` needs mods, which sxh does not
  have, and that `plugin configure` has nothing to act on. Both work
  now: see their rows in the Commands table.
- Hidden options of subcommands were probed for `agents`, `auth
  logout` and `plugin eval init` only; other subcommands may have hidden
  options that are not recorded.
