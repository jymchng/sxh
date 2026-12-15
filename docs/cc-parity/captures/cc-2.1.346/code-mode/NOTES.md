# Code Mode in Claude Code 2.1.346: live captures and extracted texts

Study: [../../../code-mode-2.1.346.md](../../../code-mode-2.1.346.md).

Taken 2026-12-15 with the 2.1.346 linux-x64 binary in tmux on a private
socket (`tmux -S <scratch>/t`, 120 columns), under `env -i` with `HOME`
set to a scratch home (`.claude.json` onboarded, the workspace `~/ws`
trusted, an approved dummy `ANTHROPIC_API_KEY`), and, except where noted,
`ANTHROPIC_BASE_URL` pointing at the scripted Messages stub of
`../protected-paths/stub.py`. Scratch paths (`/var/tmp/cmx/...`) are kept
as they were; they hold no personal data.

## Why there is no live run of a script

Code Mode never turned on in these runs, so no `REPL` call could be
captured. With the stub (`ANTHROPIC_BASE_URL`), the start-up check refuses
with "it isn't offered yet through a gateway or proxy"; with a direct
connection and a dummy key, it refuses with "Claude Code couldn't read your
organization's settings or policy". Turning it on needs an Anthropic
account that the feature is open to (a server-side flag), a supported
model, a direct connection and the organization's policy, none of which a
stub can give. No environment variable or setting was found that skips
those checks (`IS_DEMO` makes Claude Code skip the start-up steps that
check for it, which leaves it off). The engine check
("the JavaScript engine under Claude Code failed Code Mode's engine
check") is a separate, later check that the release native build passes
(the public docs require the native build); it could not be reached.

## Files

- `start-gateway-refused.txt` / `.ansi`: `CLAUDE_CODE_EXPERIMENTAL_CODE_MODE=1 claude --model claude-opus-5-5`
  with the stub: the warning line `⚠ Code Mode (experimental) isn't
  available: it isn't offered yet through a gateway or proxy, or with
  Claude for Government. Starting with the ordinary tools.` above the
  auto-mode notice.
- `status-gateway-refused.txt`: `/status` in that session: the row
  `Code Mode:  off · it isn't offered yet through a gateway or proxy, or
  with Claude for Government` (after `Auto mode server:`).
- `config-search-code.txt`, `config-bottom.txt`: `/config` has no Code
  Mode row ("No settings match "code mode"").
- `start-direct-policy-unread.txt`: no `ANTHROPIC_BASE_URL`, dummy key:
  `⚠ Code Mode (experimental) isn't available: Claude Code couldn't read
  your organization's settings or policy (starting Claude Code again may
  help). Starting with the ordinary tools.`
- `start-env1-settings0.txt`: env `=1` and `"0"` in the `env` block of
  `~/.claude/settings.json`: no Code Mode line at all (off, silently).
- `start-tools-flag.txt`: `--tools Bash,Read`: `⚠ Code Mode (experimental)
  isn't available: this launch's tool options (--restricted, --tools,
  --disallowedTools or a deny rule) leave it out. Starting with the
  ordinary tools.` (this reason wins over the gateway one).
- `start-old-model.txt`: `--model claude-sonnet-4-5` with the stub: the
  gateway reason again (the gateway check comes before the model check).
- `start-project-settings-env.txt`: the variable only in the project's
  `.claude/settings.json`: no line (project settings can't turn it on).
- `print-init.json`: `claude -p hi --output-format stream-json --verbose`
  with the variable set and the stub: the `system/init` message carries no
  Code Mode field and lists the ordinary tools.
- `repl-globals.bash.d.ts`: the TypeScript declarations of a script's
  globals (`$`, `edit`, `write`, `file`, `sleep`, `preview`, `log`, `self`,
  `running`, `console`, timers, `atob`/`btoa`, `searchTools`,
  `describeTool`), as given to the model. Extracted from the binary: it is
  the zstd blob `$bunfs/root/core.bash.async.d.ts-6ecbb55e.txt.zst`
  (found by scanning the binary for zstd frames, magic `28 b5 2f fd`, and
  decompressing each with `zstd -dcq`). The PowerShell variant
  (`core.powershell.async.d.ts`) differs only in the `$` comment (no
  sentence about grep/find/diff exit 1).

## Not committed, but extractable the same way

Each is a zstd blob in the binary; offsets are for this build.

- `kernel.prelude.js` (offset 302881194, 70,671 bytes): the script VM's
  kernel (frozen built-ins, the step budget, the value codec that copies
  arguments and results across the VM boundary, printing, stacks).
- `shell.prelude.js` (offset 303695984, 63,826 bytes, "Generated from
  src/tools/EvalTool/env/shell.ts"): the `$`, `edit`, `write`, `file`,
  `preview` implementations; constants `PREVIEW_DEFAULT_CHARS = 200`,
  `PREVIEW_SIZE_BYTES = 2000`, `UNSANDBOXED_RETRY_TAG = '[retried outside
  the sandbox]'`, `SHELL_ERROR_FAILED = 'Command failed with exit code '`.
- The `running()` / `tools` proxy source ("Generated from
  src/tools/EvalTool/env/running.ts") is plain text in the bundle; it is
  quoted in the study.
