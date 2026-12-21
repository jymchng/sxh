# Sandbox blocked-site prompt (D353-100)

How made: Claude Code 2.1.352 and 2.1.353 (linux-x64 native builds), offline and never signed in: `env -i`, a fresh HOME and CLAUDE_CONFIG_DIR under /var/tmp/cc353/t353b, a dummy ANTHROPIC_API_KEY, ANTHROPIC_BASE_URL set to the parity stub (tests/parity/cmd/parity-stub) with the scripted replies in stub-script.json where present, CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1, a dead HTTPS_PROXY with NO_PROXY=127.0.0.1,localhost. Interactive captures: tmux on a private socket (`tmux -S`), 120x45 unless the file name gives a width, `capture-pane -e -p` (.ansi keeps the colours and OSC 8 links). Date: 2026-12-20/21. Paths in the files are the scratch folders; no home path, host name, key or e-mail address.

Sandbox on (socat on PATH, `sandbox.network.allowAllUnixSockets: true`), default mode, scripted Bash `curl -sS -m 6 http://example.org/` (blocked by the allowlist; nothing left the machine). prompt-*: after the turn; allowed-session-*: after ctrl+x o; allowed-always-2.1.353: after ctrl+x y (adds `SandboxNetworkAccess(domain:example.org)` to `.claude/settings.local.json`); after-ctrl-x-d-2.1.353: ctrl+x d left the prompt as it was in this run.

## More screens (implementer d2, 2026-12-21)

Same way as above (offline, `env -i`, scratch HOME, stub, tmux 120x45, `capture-pane -e -p`), with user settings
`{"sandbox":{"enabled":true,"network":{"allowAllUnixSockets":true}},"permissions":{"defaultMode":"default","allow":["Bash"]}}`
and one Bash call that tries three sites (`stub-several-sites.json`). The folder shows as `~/proj`.

| file | what was done | what it shows |
|---|---|---|
| `multi-prompt-2.1.353.ansi` | the turn ended | `⎿  Blocked example.org, example.net` (colour 211) and the question for the newest site, `Allow example.com in the sandbox?` |
| `multi-denied-2.1.353.ansi` | ctrl+x d | the site joins the Blocked row; the next newest is asked at once; no request to the model |
| `denied-one-2.1.353.ansi` | one site, ctrl+x d | `⎿  Blocked example.org`, no question |
| `multi-allowed-2.1.353.ansi` | ctrl+x o | `⎿  ✔ Allowed example.net for this session` (colour 114); a turn starts with the user text `The network filter now allows "example.net". You may retry what it blocked. Part of a command may have run already.`; the question is hidden while the turn runs and the next site is asked after it |
| `multi-always-2.1.353.ansi` | ctrl+x y | `⎿  ✔ Always allowed example.org in this project`; `.claude/settings.local.json` gets `SandboxNetworkAccess(domain:example.org)` |
| `queued-after-2.1.353.ansi` | a message queued while that turn ran | the question is still asked after the turn |
| `message-closes-2.1.353.ansi` | a message sent while a question is open | the question closes; the Blocked row lists every site again |
| `float-prompt-2.1.353.ansi` | after that message's turn | the remaining sites are asked above the prompt input, at column 0, a blank row after |
| `float-denied-2.1.353.ansi`, `float-denied-later.ansi` | ctrl+x d there | the next site is asked; then nothing |
| `float-always-2.1.353.ansi`, `float-always-later.ansi` | ctrl+x y there | a green notice at the right, `always allowed example.org in this project` (`allowed <site> for this session` for ctrl+x o); the row under the call does not change |
