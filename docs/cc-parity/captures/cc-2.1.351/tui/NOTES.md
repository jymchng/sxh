# Claude Code 2.1.351 TUI captures (cc351-tui, 2026-12-17)

Screens of Claude Code 2.1.351 taken live in tmux (`capture-pane -e`, 120
columns unless the name says otherwise), offline: a scratch
`CLAUDE_CONFIG_DIR`, a dummy API key, the parity stub
(tests/parity/cmd/parity-stub) as `ANTHROPIC_BASE_URL`, a dead
`HTTPS_PROXY` and `NO_PROXY=127.0.0.1,localhost`. Scratch folders are under
`/var/tmp/c351t/`; no home path, host name or key is in the files.

| File | What it shows | Row |
|---|---|---|
| trust-hooks-120.ansi, trust-hooks-64.ansi, trust-hooks-58.ansi | Folder trust dialog: `Files here can run code and change settings without asking.` and the dim OSC 8 `Security guide: https://code.claude.com/docs/en/security` (on one line at 120, the guide on its own line at 64, `Security guide` only below 64); `No, exit` first | D348-49 |
| cd-trust-120.ansi, add-dir-trust-120.ansi | `/cd` shows the warning and the guide; `/add-dir` the guide only | D348-49 |
| theme-picker-1..4.ansi, theme-footer-*.ansi | The /theme picker and the mode footer in dark, light and the daltonized themes (the rgb values behind internal/tui/theme/builtins.go) | D348-55 |
| sel-start.ansi, sel-up.ansi, sel-shiftleft.ansi, sel-shiftup.ansi | Shift+Left at an empty prompt: the cursor on the last character, the key row above the prompt; Up keeps the column; Shift+Left/Up select (bg rgb(38,79,120)) | D348-02 |
| sel-openlink-nobrowser.ansi | Ctrl+] on a link without a browser: `∷ Couldn't open your browser. Open <url> yourself.` and the toast `that link's address is in the main conversation` | D348-02 |
| shortcuts-help.ansi | The `?` panel with `shift+← to select text` and `ctrl+] to open the / link at the cursor` | D348-02 |
| rewind-backup-failed-menu.ansi | File history unwritable: the list says `Code changes unknown`; the confirm says `⚠ a.txt won't be changed: no backup from then.` | D347-19 |
| rewind-normal-menu.ansi, rewind-80x24-summarize.ansi | The 2.1.351 rewind confirm: description above the options, the summarize field on the focused option only, `enter to confirm · esc to go back`; at 80x24 five of six options with `↓` | D347-19 |
| spinner-2.ansi, spinner-6.ansi, spinner-35.ansi | A reply held 45 s: `✶ Forming…`, then `✢ Forming… (43s)` in rgb(255,107,128); no words for the silence | spinner row |
| question-paste-lines.ansi | Three pasted lines in a question's free-text answer, each on its own row under `3.` | D349-15 |
| mcp-401-at-call-no-prompt.ansi | An OAuth MCP server signed in through /mcp, then its tokens revoked: the call fails with `needs you to sign in again (run /mcp to re-authenticate)`; no sign-in prompt appears (likely behind a server-side flag) | D349-03 |

Not reproduced offline: the after-turn card for a call auto mode blocked
(D347-02; a scripted flagged `safeguard_results` verdict blocks the call,
but no card follows when the turn ends, also with candidate flags seeded
in `cachedGrowthBookFeatures`) and the sandbox network card (D349-43; the
sandbox does not start on this machine without `socat`).
