# Skills, commands, plugin folders and MCP servers in a session, 2.1.358 (OWN-122, second round)

Made 2026-12-28 with Claude Code 2.1.358 in print mode (`-p`), offline: its
own HOME and `CLAUDE_CONFIG_DIR`, a dummy `ANTHROPIC_API_KEY`,
`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, `HTTPS_PROXY` on a dead port,
and the recording Messages API stand-in of `tests/parity` as base URL
(`parity-stub -script <case>.script.json`), one per case.

- `<case>.sh`: the script that was run (`$P` the program, `$CFG` its
  configuration folder, `$D` `.claude`, `$W` the workspace, `$T` the scratch
  folder; `fix.sh` is the one of `../extensions-cli`).
- `<case>.script.json`: what the stand-in answered (made with
  `mkscript.py`: a prompt that holds a token gets the tool calls listed for
  it, one a step, then a text).
- `<case>.txt`: what the program printed (lines cut at 3000 characters).
- `<case>.requests.txt`: for each `/v1/messages` request, the user and
  system messages after the standing reminders, the model's tool calls and
  their results (`last.py` of the scratch folder; texts cut at 1500
  characters, the skill listing as `<skills listing>` except in the first
  request of a case).
- `<case>.results.txt`: every tool result of the case's requests as it was
  sent, text or blocks (`tr.py` of the scratch folder).
- `os1.styles.txt`: for each `hi style [<setting>]` prompt of os1, the
  system prompt's opening, where a `# Output Style` head stands, the marker
  words of the style files found in the request, and the head's first
  characters (`sysp.py`, beside it).
- `srv.py`: the MCP server of the MCP cases (stdio, or `--http <port>`).

The scratch folder is scrubbed to `/home/user/tmp/parity-ext-area1`.

| case | what |
|---|---|
| sk1 | user and project skills and commands: frontmatter, arguments, name clashes, nested folders, a skill the model cannot call, one the user cannot, broken frontmatter, `!` and `@` in a skill |
| sk2 | the `init` line's lists, names that differ from the folder, folders with capitals or a space, the Skill tool's answers, a plugin from `--plugin-dir` (skill, command, agent, MCP server) |
| sk3 | which frontmatter names are shown beside the folder's, the order of commands, a command called twice by the model |
| sk4 | permission rules on a skill with two names (folder `dp`, frontmatter `deploy-prod`): deny, ask and allow rules in every form, called by either name and typed; two skills where one's frontmatter name is the other's folder; `disable-model-invocation`; `skillOverrides` under either name. Each run's rule is in the `[…]` of its `$` line; `sk4.results.txt` has the Skill tool's answers in the order of the runs |
| mc1 | a stdio and an HTTP server: results of every kind, errors, a server that ends under a call, a list change, elicitation, progress, resources, prompts as commands |
| mc2 | servers that fail, hang or are slow to start, a call past `MCP_TOOL_TIMEOUT`, `.mcp.json` in `-p`, `mcp list` and `mcp get` of them, tools that are not loaded |
| mc3 | a tool called without its schema loaded, with a wrong input, with strings for numbers; a server that ends under such a call; a tool added by a list change |
| mc4 | which strings become numbers, booleans, lists and objects; prompt commands with and without arguments; a search that finds nothing while servers failed |
| os1 | output styles from files: names, folders, a project's against the user's, broken frontmatter, the built-ins, `--settings` |
| md1 | a hooks module of a `--plugin-dir` plugin: `prompt.submit`, `classic.PreToolUse` deny, `plugin validate`, a module that does not parse |
| md2 | `plugin validate` text and `--json` of modules without hooks, with a string left open, in TypeScript; where the load failure is printed |
| sk5 | the skill listing with 70 project skills of 443 characters a line and three user skills (one description of 2000 characters, one long `when_to_use`): which lines are whole and which are a name only |
| sk6 | the same listing with `skillListingBudgetFraction` 0.005, 0.02, 0.001 and `skillListingMaxDescChars` 200: total size and whole lines |
| mc8 | `MCP_TIMEOUT`, `MCP_TOOL_TIMEOUT` and `ENABLE_TOOL_SEARCH` set for single runs of one folder: the count of MCP tools in the last request of each run (0: deferred, 17: sent) |
| mc10 | a tool added with `tools/list_changed` under a call, called in the same turn, with tool search on and off |
| in1 | `init` with skills and commands of the user, the project and a plugin, servers of every scope (one that never answers), and `outputStyle` in four spellings |
| in2 | when `init` comes with `--mcp-config` servers that answer `initialize` late or never, with and without `MCP_TIMEOUT=2000` |
| in3 | when `init` comes and what it says of servers of the configuration files that answer `initialize` late or never (seconds are rounded; the machine was loaded) |
| in4 | servers that answer `initialize` after 0 to 3 s: which are `connected` in `init`, by default, with `MCP_CONNECTION_NONBLOCKING=false`, with `MCP_CONNECT_TIMEOUT_MS=10000` |

Not seen: servers that need a sign-in or the internet. The terminal screens
are in `../extensions-tui`.

## Fourth round (2026-12-28 and 29)

Made the same way from another scratch folder, scrubbed to
`/home/user/tmp/ext2-round`. `<case>.txt` is what the case printed; the
cases print what they read from the request log themselves.

| case | what it shows |
|---|---|
| sk7 | `skillOverrides` `off`, `user-invocable-only`, `name-only` keyed by the folder's name and by the frontmatter name |
| sk8 | the same three on a custom command (`.claude/commands/pc.md`): typed and through the Skill tool |
| sk9 | whole lines of the 70-skill listing by `skillListingBudgetFraction` from 0.003 to 0.014 and by `SLASH_COMMAND_TOOL_CHAR_BUDGET` from 6000 to 30000 |
| sk10 | the same by model (`--model`, a `[1m]` name included), with budgets of 8000 and 40000 and with `CLAUDE_CODE_MAX_CONTEXT_TOKENS` |
| sk11 | the same with the auto-compact window set, with `CLAUDE_CODE_DISABLE_1M_CONTEXT=1`, and on five more models |
| sk12 | live reload in a terminal session (tmux, 120x40): a skill and a command added, a description changed, a text changed, a skill removed, each followed by a prompt; the requests of each step. Screens: `../extensions-tui/cc.120.lr-*.txt` |
| sk13 | the Skill tool on names that are no skill: which get `Did you mean` |
| sk14 | live reload: `when_to_use` changed, two names as near |
| sk15 | the unknown-command note for `/has_upper`, `/psk`, `/hel`, `/modle`, `/zz`, `/aab` with the skills of sk3 |
| sk16 | frontmatter names with a tab, a space, a bidi mark, a zero-width space, angle brackets: `init` and the listing |
| sk17 | sk15 without the skill whose folder has a space (only the model can call it): the count of the note (`32 more` for 33) |
| mc11 | one local server (`internal/mcp/mcptest/mcpstub` of the repository) over SSE, streamable HTTP and WebSocket, and dead ports: `mcp add`, `add-json`, `list`, `get`, calls, a tool that arrives later; the server's request log |
