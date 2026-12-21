# `claude doctor` machine and sandbox checks, config-dir warning, `mcp add` without XAA (2.1.353)

Made 2026-12-20/21, offline: `env -i` with a scratch `HOME` and
`CLAUDE_CONFIG_DIR`, `PATH=/usr/bin:/bin`, a dummy `ANTHROPIC_API_KEY`,
`ANTHROPIC_BASE_URL=http://127.0.0.1:9`,
`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, `DISABLE_AUTOUPDATER=1`, a dead
`HTTPS_PROXY`, stdin from `/dev/null`. `<W>` is a scratch working folder,
`<S>` a scratch folder of fake shells. Only the lines quoted here were kept.

## "This machine" (D352-08)

`claude doctor` in `<W>`; `<W>` trusted by
`{"projects":{"<W>":{"hasTrustDialogAccepted":true}}}` in `.claude.json`.

- Not trusted: `- Shell start: not timed. To time it, run claude doctor in a project folder you've trusted`.
- Trusted, `SHELL=/bin/bash`: `- Shell start, without startup files: 20 ms (fastest of 3 runs of /bin/bash --version)`.
  `SHELL` unset or `/usr/bin/fish`: `/usr/bin/bash` (the shell the Bash tool would use).
- Slow shells: `SHELL=<S>/<ms>/bash`, a script that sleeps `<ms>` and then
  runs bash. Measured 123, 173, 314, 404 and 499 ms: the line alone. 507, 616
  and 1117 ms: the line and, indented under it,
  `  That command normally takes under 150 ms. Slow starts delay the commands and hooks that Claude Code runs.`
  `  Fix: Check again when this machine is idle. If the command is still slow, show this to your IT team. A common cause is security software that scans every new process.`
  So the Fix starts at 500 ms. These lines are in the section, not in the
  "N warnings found" list (the count did not change).
- The section comes after "Remote Control" and before the warnings.
- macOS (`Memory used by macOS's file-watching service (fseventsd): `, the
  pattern `^fseventsd +(\d+)([BKMG])`, `/usr/bin/top`, `command,mem`, and the
  Fix `Restart this Mac. Or run \`sudo killall fseventsd\` to restart only that service, then restart your open Claude Code sessions so they still detect changes to your settings.`)
  is from the string table only: not run, its limit is not known.

## Sandbox paths written for Windows (D353-09)

User settings `{"sandbox":{"enabled":true,"filesystem":{…}}}`, `claude doctor`:

- One warning names every such path, each as `<path> (sandbox.filesystem.<list>, <source>)`,
  joined with `, `; lists in the order denyRead, denyWrite, allowRead,
  allowWrite; sources `user settings` then `project local settings`
  (`<W>/.claude/settings.local.json`). Paths in `<W>/.claude/settings.json`
  and in a `--settings` file are not named.
- Named: `D:/secret`, `E:`, `F:\x`, `c:/x`, `C:\Users\me\out`, `\\srv\share`,
  `%USERPROFILE%\z`. Not named: `C:rel`, `CC:/x`, `1:/x`, `a\b`, `a/b\c`,
  `$HOME/x`, `rel/dir`.
- A list is skipped when it also holds `/abs`, `/`, `//c/tools` or `~/x`.
  `~`, `./x`, `../x`, `rel`, `*.txt`, `**/x` do not make it skipped.
- Nothing is said without `sandbox.enabled: true` (key absent, or false).
- The managed `sandbox.enabled: false` warning was not reproduced
  (`CLAUDE_CODE_MANAGED_SETTINGS_PATH` is not read by this build, and
  `/etc/claude-code` cannot be written here). Its pieces in the string table of
  2.1.353 (none in 2.1.352): `Managed settings turn the sandbox off, so sandbox.enabled: true in `
  and `Your admin can remove sandbox.enabled from managed settings, which leaves the choice to each person. Removing sandbox.enabled from your own settings stops this warning.`
  The end of the first sentence after the file's name is not known.
- Search: `Search: OK (bundled)`; for a failing bundled ripgrep the table has
  `The bundled ripgrep, used for search, isn't working (` and
  `Install ripgrep, then set the environment variable USE_BUILTIN_RIPGREP to 0.`

## `CLAUDE_CONFIG_DIR` that is not a full path (D352-07)

`CLAUDE_CONFIG_DIR=<value> claude -p hi` in `<W>` (the request fails:
no server), standard error:

- `~/.cfg` and `~`: `CLAUDE_CONFIG_DIR needs a full path. With ~, each project gets its own config folder`,
  and a folder `<W>/~` is made.
- `rel/x`, `./x`, `~user/x`: no line; the folders `<W>/rel`, `<W>/x`,
  `<W>/~user` are made.
- The string table also has the short form for the terminal client:
  `CLAUDE_CONFIG_DIR needs a full path · ~ isn't expanded`.

## `claude mcp add` without XAA (D352-61)

- `mcp add --client-id abc srv -- echo hi`: 2.1.351
  `Warning: --client-id, --client-secret, --callback-port, and --xaa only work with HTTP/SSE servers and are ignored for stdio.`;
  2.1.353 `Warning: --client-id, --client-secret, and --callback-port only work with HTTP/SSE servers and are ignored for stdio.`
- `mcp add --xaa srv2 -- echo hi`: 2.1.351 `Error: --xaa needs CLAUDE_CODE_ENABLE_XAA=1 in your environment`;
  2.1.353 `error: unknown option '--xaa'`.
- `mcp add-json xs '{"type":"http","url":"https://example.invalid/mcp","oauth":{"clientId":"a","xaa":true,"zzz":1}}'`:
  2.1.351 stores `"oauth":{"clientId":"a","xaa":true}` and refuses
  `"xaa":"no"` with `Invalid configuration: oauth.xaa: expected boolean, received string`;
  2.1.353 stores `"oauth":{"clientId":"a"}` and accepts `{"xaa":"no"}` (stored as `"oauth":{}`).
- `mcp xaa`: `error: unknown command 'xaa'` in both (2.1.351 without the variable).
