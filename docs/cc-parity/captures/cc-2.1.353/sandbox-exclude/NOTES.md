# /sandbox exclude under --settings (D352-45)

Claude Code 2.1.353, parity harness (stub API, tmux, 2026-12-21), a
scratch scenario of one TUI run per setup: `/sandbox exclude "foo bar"`
typed at the prompt, the screen captured after it settled. Each file
holds the command line and its answer.

| file | setup | answer |
|---|---|---|
| plain.txt | user settings turn the sandbox on | `Added "foo bar" to excluded commands in .claude/settings.local.json` |
| user-strict.txt | user settings: `allowUnsandboxedCommands: false` | Added … (local) |
| user-nolocal.txt | user settings, `--setting-sources user,project` | Added … (local) |
| flag-on.txt | `--settings '{"sandbox":{"enabled":true,…}}'` | Added … (local): 2.1.351 refused this |
| flag-on-nolocal.txt | the same with `--setting-sources user` | `Nothing excluded. This session can't exclude a command for just this project.` / `Add the pattern to sandbox.excludedCommands in --settings, then restart Claude Code.` |
| flag-on-none.txt | the same with `--setting-sources ""` | the same two lines |
| flag-strict.txt | `--settings` with `allowUnsandboxedCommands: false` | `Nothing excluded. --settings sets allowUnsandboxedCommands to false, so project exclusions are ignored.` / `Add the pattern to sandbox.excludedCommands in --settings, then restart Claude Code.` |
| flag-strict-nouser.txt | the same with `--setting-sources project,local` | the same two lines |

sxh before: every `--settings` setup answered `✗ Sandbox settings not
changed: .sxh/settings.local.json couldn't be updated (Sandbox settings
can't be changed here. Higher-priority settings override them.).`
