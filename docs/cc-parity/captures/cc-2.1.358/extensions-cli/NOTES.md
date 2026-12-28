# `claude mcp` and `claude plugin` on the command line, 2.1.358 (OWN-122, second round)

Made 2026-12-28 with Claude Code 2.1.358, offline: its own HOME and
`CLAUDE_CONFIG_DIR`, a dummy `ANTHROPIC_API_KEY`, the local stub as base
URL, `HTTPS_PROXY` on a dead port, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`,
standard input from `/dev/null`, standard output and error to one file.

Each `<case>.sh` is the script that was run (`fix.sh` makes the local
marketplace `mk` with its plugins; `$P` is the program, `$CFG` its
configuration folder, `$W` the workspace) and `<case>.txt` what Claude Code
printed: `$ claude <arguments>`, the output, `[exit <code>]`. The scratch
folder is scrubbed to `/home/user/tmp/parity-ext-area1` (same length),
escape sequences are removed, and the machine and user ids of
`.claude.json` are scrubbed.

| case | what |
|---|---|
| mcp1 | `mcp` help texts, add, get, list, add-json, remove, reset-project-choices, the files written |
| mcp2 | servers without arguments or variables, secrets in headers and variables, name rules, `.mcp.json` that is not JSON or not an object |
| mcp3 | reserved names, the internal server types, the diagnostics of `.mcp.json` documents |
| mcp4 | Claude Code alone: more internal types and names, addresses that are not URLs |
| mcp5 | the address shown after `mcp add` (no query, no trailing slash), `--` forms |
| pl1 | a local marketplace: add, install, enable, disable, update, details, uninstall, remove; the files written |
| pl2 | which stream each message goes to (`stdout<<…>>`, `stderr<<…>>`, `cat -A`) |
| pl3 | the `--json` line of each command, help texts |
| pl4 | Claude Code alone: more `--json` results and failure codes |
| pl5 | manifests that are not JSON or break the schema at install, an update after the folder's version changed, `plugin validate` |
| pl6 | two dependencies, two dependents, `update` of a plugin that is not there, the warning of `uninstall` |
| pl7 | a dependency outside its range, `plugin list` of plugins whose dependency is not met |

Not seen (no network, no account): marketplaces from GitHub, git or a URL,
`--claudeai`, the Anthropic Directory (it "could not be reached" in every
run), plugins installed by a command.
