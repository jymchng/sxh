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
- `srv.py`: the MCP server of the MCP cases (stdio, or `--http <port>`).

The scratch folder is scrubbed to `/home/user/tmp/parity-ext-area1`.

| case | what |
|---|---|
| sk1 | user and project skills and commands: frontmatter, arguments, name clashes, nested folders, a skill the model cannot call, one the user cannot, broken frontmatter, `!` and `@` in a skill |
| sk2 | the `init` line's lists, names that differ from the folder, folders with capitals or a space, the Skill tool's answers, a plugin from `--plugin-dir` (skill, command, agent, MCP server) |
| sk3 | which frontmatter names are shown beside the folder's, the order of commands, a command called twice by the model |
| mc1 | a stdio and an HTTP server: results of every kind, errors, a server that ends under a call, a list change, elicitation, progress, resources, prompts as commands |

Not seen: the terminal screens of these (`/skills`, `/plugin`, `/mcp`), live
reload while a session runs, servers that need a sign-in.
