# `git status` below an untrusted repository top, 2.1.351 and 2.1.352 (D352-12)

Made 2026-12-20, offline, in tmux (120x40), `env -i`, scratch HOME (itself
a git repository: `git init` in it) with the trusted project folder
`~/proj` inside it, dummy API key, tests/parity's stub (the prompt
`rungit` is answered with a Bash call `git status`), `--permission-mode
default`, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, dead proxy.
The scratch home shows as `/var/tmp/cc353/t352/h351` and `…/h352`.

Both versions ask (`Bash command`, options `1. Yes`, `2. Yes, and switch
to auto mode · auto mode handles these prompts for you`, `3. No`); the
note under the command differs:

- 2.1.351 (`01-…`): `This project's git repository isn't trusted. Its settings can make git run programs. If you trust it, name it with --add-dir at the start, which also loads its skills and commands. Its folder: "<top>"`
- 2.1.352 (`02-…`): `The git repository this project is in isn't trusted. Its settings can make git run programs. If you trust it, run claude --permission-mode manual in this project and accept the trust dialog, or name it with --add-dir at the start, which also loads its skills and commands. Its folder: "<top>"`
