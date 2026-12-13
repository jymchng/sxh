# Salvaged worktrees (2026-12-12)

Part of the [Claude Code knowledge base](../KNOWLEDGE.md). Owner
instructions OWN-011 ("Are all the dead subagents in the worktrees saved
their findings or research on claude code in the repository?") and
OWN-013 ("always clean stale worktrees") in `REQUIREMENTS.md`.

Thirteen worktrees belonged to agents that were no longer running. None
was stale under the rule in `CLAUDE.md` (Git and worktrees): each had
commits that `dev` lacks, uncommitted work, or unrecorded findings. This
page records, per worktree, what was there, the salvage commit that
preserves it on the worktree's own branch, a classification of every
unique commit and salvaged change, the Claude Code facts added to the
knowledge base, and a recommendation for the integration owner, who
removes the worktrees. No worktree or branch was removed by the salvage.

Classes: **(a)** already on `dev` in another form; **(b)** superseded by
later work or an owner decision; **(c)** still missing and wanted;
**(d)** unknown.

## Preservation

Every uncommitted or untracked file was committed as found to the
worktree's own branch ("salvage: uncommitted work of <agent> as found on
2026-12-12") and pushed; nothing was force-pushed, nothing went to `main`
or `dev`. Before committing, the files were scanned for home paths, host
names, API keys and e-mail addresses.

| Worktree | Branch | Head after salvage | Salvage commit | Notes |
|---|---|---|---|---|
| `agent-a4d96f3423a10b9a5` | `worktree-agent-a4d96f3423a10b9a5` | `a0965ce1` | none needed | clean, already pushed |
| `agent-a6874176a7a5e6ff6` | `worktree-agent-a6874176a7a5e6ff6` | `7908bd10` | `7908bd10` | `.ccq/`; the home path in four helper scripts scrubbed to `/home/sxh-user/` (same length); `main-req.md` is byte-identical to a `requirements.md` blob already in history (`c0d0938a`), so it adds no storage |
| `agent-a7ddb11efa1950729` | `worktree-agent-a7ddb11efa1950729` | `328979cc` | `328979cc` | also pushed the merge `bc3223ec`, which had not been pushed |
| `agent-a7f64b7d0ae6dec58` | `worktree-agent-a7f64b7d0ae6dec58` | `43581eaf` | none needed | clean, already pushed |
| `agent-a8f4336a79dd1b01c` | `worktree-agent-a8f4336a79dd1b01c` | `8b62cdd8` | `8b62cdd8` | hook stack WIP (11 files) |
| `agent-aad22c97d03c192b8` | `worktree-agent-aad22c97d03c192b8` | `d0f0b4c5` | `d0f0b4c5` | theme/transcript WIP (7 files) |
| `agent-abe17e58f178b4eda` | `worktree-agent-abe17e58f178b4eda` | `8d08f07a` | `8d08f07a` | memory/permission WIP (7 files); the `/home/dev/...` path in a test is a fixture, not a real home |
| `agent-ac64ec364cd4ec0a4` | `worktree-agent-ac64ec364cd4ec0a4` | `e83a7c9f` | `e83a7c9f` | `.audit/`; left untracked: `.audit/gotest.json` (1.6 MB `go test -json` output, a test artifact), so `git worktree remove` needs `--force` |
| `agent-bg3f-b` | `worktree-agent-bg3f-b` | `8a0c7ecf` | `8a0c7ecf` | the push also carried 30 local commits that were already on `dev` |
| `agent-ccgaps` | `worktree-agent-ccgaps` | `abc3a643` | `abc3a643` | the session transcript `07-12-2026-0152-sxh.txt` (no home path, host name, key or e-mail in it) |
| `agent-partd` | `worktree-agent-partd` | `27cc944f` | `27cc944f` | first push of the branch (`-u origin HEAD`); the commit body lists the file stat of its parent merge by mistake, the commit content is the salvaged work |
| `/tmp/sxh-gh-docs` | `docs/private-release-download` | `f51fe90d` | none needed | clean, already pushed |
| `/tmp/sxh-private-installer` | `fix/private-release-installer` | `9046d0ad` | `9046d0ad` | README, docs and `install.sh` WIP |

## Summary and recommendations

| Worktree | Unique work | Classes | Recommendation |
|---|---|---|---|
| [agent-a4d96f3423a10b9a5](#agent-a4d96f3423a10b9a5) | 15 commits (PART-C follow-up, 2026-12-03) | 9 (a), 2 (b), 3 (c), 2 (d) | keep: needs the owner's decision on the three (c) items (plan row wording, daemon cancel-drop, 3 s chord timeout) and the HEAD-01 doc fix; record the two drops; then remove (no commit merges as is) |
| [agent-a6874176a7a5e6ff6](#agent-a6874176a7a5e6ff6) | `.ccq/` scratch (COMP-Q patch scripts, logs) | all (a) or (b) | remove (stale now) |
| [agent-a7ddb11efa1950729](#agent-a7ddb11efa1950729) | 8-line `checkStalls` fix | 1 (c) | keep: needs the port of the stalled/unstalled alternation fix with a test, or a recorded drop |
| [agent-a7f64b7d0ae6dec58](#agent-a7f64b7d0ae6dec58) | `-w`, `--effort`, `--add-dir` launch flags | 3 (a), 1 (b) | remove after recording "superseded by the `cmd/sxh` launch flags" in PROGRESS.md; never merge `de1b7843`, which also commits a 21 MB `sxh-tui` binary |
| [agent-a8f4336a79dd1b01c](#agent-a8f4336a79dd1b01c) | EXT-24, EXT-02, EXT-06 stacking WIP | 3 (a), 1 (b), 1 (c, low), 1 (d) | remove after recording the drop; the leftover (`rewakeMessage`/`rewakeSummary`) is recorded as a fact in 05-hooks.md |
| [agent-aad22c97d03c192b8](#agent-aad22c97d03c192b8) | CFG-10, REND-22, highlighter and theme WIP | 4 (a), 2 (c) | keep: needs the reasoning/recap prose cap and the environment-decided syntax row ported or recorded as dropped |
| [agent-abe17e58f178b4eda](#agent-abe17e58f178b4eda) | PERM-05, MEM-04 Loaded row WIP | 3 (a), 2 (b), 1 (c) + 2 optional tests | keep: needs the type-ahead guard for the ctrl+e edit field (the e2e tests optional) |
| [agent-ac64ec364cd4ec0a4](#agent-ac64ec364cd4ec0a4) | `.audit/` requirement audit | applied, then superseded | remove (stale now); `.audit/gotest.json` is untracked, so use `git worktree remove --force` |
| [agent-bg3f-b](#agent-bg3f-b) | SendMessage move exclusions WIP | 3 (a), 2 (c), 1 (d) | keep: needs the messaging.md / MSG-03 doc text ported and a decision on `CLAUDE_CODE_DISABLE_ATTACHMENTS` |
| [agent-ccgaps](#agent-ccgaps) | session transcript (2.1.336) | branch (a); transcript recorded as a capture | remove once `worktree-agent-salvage` is merged into `dev` |
| [agent-partd](#agent-partd) | rate limits, usage cache WIP | 1 (a), 4 (b) | remove after recording the drop (superseded by `61295c54`) |
| [tmp-sxh-gh-docs](#tmp-sxh-gh-docs) | private-release install docs | (b) | remove after recording the drop (the repository is public) |
| [tmp-sxh-private-installer](#tmp-sxh-private-installer) | `gh`-authenticated `install.sh` | (b) | remove after recording the drop, with the line above |

Because every salvage commit is a commit `dev` lacks, `git cherry` lists a
`+` for each of these branches until the drop is recorded; the rule in
`CLAUDE.md` then allows removing the worktree (`git worktree remove`, then
`git branch -D` for an unmerged branch; the remote branch stays as history).

### Still missing on dev and wanted (class c)

1. Plan call row in Claude Code's wording (`a4d96`, `e5b618fe`): `Approved Claude's plan` in the plan colour with `Plan saved to: <path> · /plan to edit`, dim `Rejected Claude's plan:`, dim `Interrupted · no decision saved on Claude's plan:`; dev writes `User approved the plan` (internal/tui/app/interaction_items.go `planCallBody`). The branch used "the plan" for "Claude's plan", citing an owner decision of 2026-12-03 that is not recorded anywhere: the owner should confirm the wording.
2. Daemon half of cancel-before-output (`a4d96`, `530e63cc`): Claude Code rewinds the conversation (`auto_restore_cancel`), dev keeps the cancelled prompt in the transcript. A rewrite on today's session actor.
3. Chord timeout 3 s (`a4d96`, `ecfef941`): dev `ChordTimeout = 1500 ms` (internal/tui/keymap/resolve.go).
4. HEAD-01 text (`a4d96`, `8dcb0510`): requirements.md and research/usage.md still say snake_case `model_usage`; dev emits `modelUsage`.
5. `checkStalls` alternation (`a7ddb`, `328979cc`).
6. `maxProseWidth` for expanded reasoning and the recap row (`aad22`, `c56d7e94`).
7. `CLAUDE_CODE_SYNTAX_HIGHLIGHT` and the environment-decided syntax row with an inert Ctrl+T (`aad22`, `d0f0b4c5`).
8. Type-ahead guard for the permission dialog's ctrl+e edit field (`abe17`, `8343d48c`); optional e2e tests `amend_test.go`, `memperm_test.go`.
9. `docs/protocol/messaging.md` and MSG-03 name the startedInForeground and bare-mode exclusions dev implements (`bg3f-b`, `8a0c7ecf`); decide on `CLAUDE_CODE_DISABLE_ATTACHMENTS`.
10. Hook `rewakeMessage`/`rewakeSummary` internal keys (`a8f43`, `010e21e9`), low priority.
11. Found in the transcript of `agent-ccgaps`: the TUI never draws a Bash call's file changes (`bashEditDiff`); Markdown tables do not wrap cells in the grid and fall back differently; `ResolveBaseRef` falls back to HEAD where Claude Code refuses. Each is a fact with status gap/differs in 14-tui.md or 03-tools.md.

### Unknown or proposed drops (class d)

- `f` in the footer panel (`a4d96`, `24c1a9c5`): Claude Code's `Footer` context has no `f`; drop.
- `/model` mid-conversation cache warning (`a4d96`, `f23f1a47`): sxh's own text, not in Claude Code; drop.
- Hook `onFailure` values other than `continue`/`block` (`a8f43`): open, see [contradictions.md](contradictions.md#the-salvaged-worktrees-2026-12-12).
- Persisting `started_foreground` across a daemon restart (`bg3f-b`, migration `0054`, whose number dev already uses): wanted only if the flag must survive a restart.

## Findings added to the knowledge base

| File | Added |
|---|---|
| [14-tui.md](14-tui.md) | 14 facts (plan result rows, `auto_restore_cancel`, chord timeout, Tabs and Footer contexts, the Loaded row, prose cap surfaces, theme picker syntax row, Bash file-change view and its notes, table sizing and vertical fallback, `/export` name, queue hints still absent in 2.1.341) |
| [05-hooks.md](05-hooks.md) | 8 facts (SessionStart resume/fork fields, HTTP body handling, prompt-hook system prompt and MCP paragraph, Stop prompt and truncation note, `ok:false` texts, asyncRewake keys and wake limit, mcp_tool `onFailure` text, `holdsTools`) |
| [06-agents-and-background.md](06-agents-and-background.md) | 5 facts (message move and `startedInForeground`, `Goal paused · …` texts, `Moved N running tool calls…`, expanded `Message from` row, 2.1.336 wake-up glyph) |
| [16-env-vars.md](16-env-vars.md) | 2 facts (`CLAUDE_CODE_SYNTAX_HIGHLIGHT`, `CLAUDE_CODE_DISABLE_ATTACHMENTS`/`CLAUDE_CODE_SIMPLE`) |
| [03-tools.md](03-tools.md), [04-permissions-and-modes.md](04-permissions-and-modes.md), [07-skills-and-plugins.md](07-skills-and-plugins.md), [15-headless-and-sdk.md](15-headless-and-sdk.md), [18-first-party-vs-third-party.md](18-first-party-vs-third-party.md) | 1 fact each (fresh base-ref failure, `updatedInput` validation, stacked-command limit, `permission_denials` entry shape, usage-limit rows) |
| [contradictions.md](contradictions.md#the-salvaged-worktrees-2026-12-12) | 6 entries (3 hook entries, the branch's Stop `usage`, `Message from` collapsed vs expanded, table rules) |
| [../commands-audit.md](../commands-audit.md) | `/export` default file name |
| [../captures/cc-2.1.336/integration-session-2026-12-06/](../captures/cc-2.1.336/integration-session-2026-12-06/) | the 2.1.336 session transcript with NOTES.md |

In all, 34 new facts. In each area file they are under "From the salvaged
worktrees (2026-12-12)". The salvage also refreshed 14 stale sxh statuses
for work that dev has done since: EXT-02 hook handler types, EXT-24 hook
usage fields, the `⎿ Loaded` rule row, headless `modelUsage` and the
header effort. These are in 05-hooks.md, 09-settings-and-configuration.md,
14-tui.md, 15-headless-and-sdk.md and 19-known-quirks.md, each marked
"status refreshed 2026-12-12".

Every fact in the `.ccq/` scripts and the `.audit/` notes was already
recorded. The `/tmp` branches, `agent-partd` and `agent-a7f64b7d0ae6dec58`
held no Claude Code facts.

## agent-a4d96f3423a10b9a5


- **Branch:** `worktree-agent-a4d96f3423a10b9a5` (upstream `origin/worktree-agent-a4d96f3423a10b9a5`, head `a0965ce1` "Merge origin/main into PART-C", 2026-12-03 20:09).
- **What was there:** the PART-C implementer's follow-up after PART-C was merged into main (`e955c676`, 17:34). It holds 15 commits that `git cherry origin/dev` lists as `+`, made 17:28–20:07 on 2026-12-03 and never merged. They cover the plan call row wording, headless result key names, dropping a prompt cancelled before output (`cancel_drops_prompt`), the welcome header's effort (LAUNCH-17), keymap contexts, chord timeout, Tabs/Home/End/PgUp/PgDn and footer keys (KEY-08/09/13), and the commands `/sandbox` (CMD-40), mid-turn commands (CMD-51), `/status` base URL (CMD-05), `/model` save (CMD-06), `/rename` without a name (CMD-19) and `--disable-slash-commands` (CMD-53). Most of this reached dev later in another form. Three pieces did not.
- **Salvage commit:** none needed. There was no uncommitted work, and the branch was already pushed at `a0965ce1`.

| Commit | Subject | Class | Evidence on dev / reason |
|---|---|---|---|
| e5b618fe | Plan call row in Claude Code's wording (`Approved the plan` / `Rejected the plan:` / `Interrupted · no decision saved on the plan:`) | (c) still missing | Dev `internal/tui/app/interaction_items.go` `planCallBody` still writes `User approved the plan` / `User rejected the plan` / `Exited plan mode`, all in the Subtle colour (test `TestPlanResultFixedWording` in `partc_bugs_test.go` expects `⎿  User approved the plan`). Claude Code 2.1.337 (`dw`, `Wn`) writes `Approved Claude's plan` in the plan colour plus `Plan saved to: <path> · /plan to edit`, dim `Rejected Claude's plan:`, and dim `Interrupted · no decision saved on Claude's plan:` for a cancelled or expired decision. The commit cites an owner decision of 2026-12-03 ("the plan" instead of "Claude's plan"), which is not recorded in ANSWERS.md, plan.md or REQUIREMENTS.md. To do: port `planCallText` (plan colour on approval; a cancelled or expired interaction gives the Interrupted row) into the current `planCallBody`. Keep dev's empty-plan `Exited plan mode` case, add the `Plan saved to: … · /plan to edit` line, and update the test. |
| 8dcb0510 | Headless: Claude Code's result key names (`modelUsage` camelCase, `permission_denials`, `errors`, `stop_reason`, `uuid`) | (a) on dev; docs stale | Dev `cmd/sxh/headless_cc.go`: `ccResult` (`json:"modelUsage"`, `json:"permission_denials"`), `ccModelUsage`, `ccDenial{tool_name, tool_use_id, tool_input}`, and `cmd/sxh/headless_cc_test.go`. The commit's doc edit did not land: dev `docs/tui/research/requirements.md` HEAD-01 (line 885) and `docs/cc-parity/research/usage.md` (line 491) still say "adapted: snake_case `model_usage`". To do: apply the commit's HEAD-01 text (docs only). |
| 530e63cc | Daemon: a user turn cancelled before any output drops its prompt (`session.rewound` reason `cancelled_before_output`, feature `cancel_drops_prompt`) | (c) still missing (daemon half) | The TUI half is on dev: `internal/tui/app/cmd_interrupt_restore.go` puts the prompt back into an empty composer (`TestInterruptBeforeOutputRestoresPrompt`, `partc_bugs_test.go`). The daemon half is missing. Dev traceability COMP-32 says: "The daemon keeps the cancelled turn's user item in the transcript (CC drops it)", so the next model request still sees the cancelled prompt. Claude Code 2.1.337 rewinds the conversation (`restoreMessageSync(…, "auto_restore_cancel")`, see Facts). To do: re-port `internal/application/cancel_drop.go` (hide in the CANCELLED transaction, durable `session.rewound {reason:"cancelled_before_output"}`, `session.unrewind` brings it back), the capability `cancel_drops_prompt`, `docs/protocol/turns.md` and the L3 test `internal/history/l3_cancel_drop_test.go` onto today's session actor. The code drifted by about 2900 commits, so this is a rewrite, not a cherry-pick. Claude Code also requires the prompt input to be empty, a client-side condition the daemon cannot see. |
| e08e958f | Welcome header names the model with its effort (LAUNCH-17) | (a) on dev | `internal/tui/app/tui4_header.go` `headerEffort`, `internal/tui/transcript` `Header.Effort` (`<model> with <effort> effort · <provider>`), and the tests transcript `TestHeaderEffort` and app `TestHeaderEffort` (traceability LAUNCH-17, Wave 3C). |
| 4d7ea5b7 | statusline-info goldens regenerated without the load-induced WaitDelay text | (b) superseded | Golden files only. Dev's `statusline-info_*` goldens have been regenerated many times since. |
| ecfef941 | Keymap: Claude Code's dialog contexts (ModelPicker, EffortSlider, ThemePicker, Help, MessageSelector, Settings, Footer) and the 3 s chord timeout (KEY-09) | (a) contexts; (c) chord timeout | The contexts are on dev: `internal/tui/keymap/keymap.go:65-69` (`ModelPicker`, `EffortSlider`, `ThemePicker`, `MessageSelector`), `config.go` `contextAliases`, and `TestApplyJSONClaudeCodeContext`. The chord timeout is not: dev `internal/tui/keymap/resolve.go:13` has `ChordTimeout = 1500 * time.Millisecond`, and `docs/tui/research/tui-design.md` still says 1.5 s [I]. Claude Code documents "3-second timeout between keystrokes". To do: a one-line change to 3 s, a test, and the design doc text. |
| a51ec1cf | Tab/Shift+Tab switch tabs; Home/End/PgUp/PgDn move long lists (KEY-13) | (a) on dev | `internal/tui/keymap/defaults.go:150-155` (`SelectPageUp`/`SelectPageDown`, `SelectFirst`/`SelectLast`, Tabs `left, shift+tab` / `right, tab`), traceability KEY-13. |
| 24c1a9c5 | `f` foregrounds a background agent from the footer panel; Ctrl+N on the last row reaches the footer (KEY-08) | (a) Ctrl+N; (d) footer `f` | Ctrl+N is on dev (traceability KEY-08: `TestFooterRowD5DownWithDraft` with ctrl+n, and pty `TestComposerDownToFooterPill` with Down and Ctrl+N). For `f`, dev has it only in the tasks dialog (`internal/tui/app/cmd_agents.go` `TaskViewAgentIntent`, `TestTUI5TasksFForegroundsBackgroundAgent`). Claude Code 2.1.337's `Footer` keybinding context has no `f` (up/ctrl+p, down/ctrl+n, right, left, enter, escape, x), and no capture shows `f` in the footer panel. Drop unless a capture shows it. |
| 8a40e34a | `/sandbox` in Claude Code's tabs over `sandbox.status` with a live menu description (CMD-40) | (a) on dev | `internal/tui/app/cmd_sandbox.go` (`sandboxDescription` `◯ sandbox disabled (⏎ to configure)`), daemon `sandbox.update` b191ca10, TUI ad66e4cf, `cmd_e_test.go`. The findings are in commands-audit.md `/sandbox`. |
| 43302f8b | Only Claude Code's immediate commands run mid-turn; others wait for the turn end (CMD-51) | (a) on dev; later owner decision | `internal/tui/app/midturn.go` `midTurnCommands` (`TestMidTurnImmediateCommandRunsAtOnce`, `TestMidTurnCommandIsQueuedUntilTurnEnd`). Owner decision ANSWERS.md 2026-12-10 23:00 (keep the behaviour captured on 2.1.341); KB 14-tui "Slash commands typed mid-turn". |
| 1946afb6 | `/status` shows the provider's base URL from `model.list` (CMD-05) | (a) on dev | `internal/tui/app/cmd_status.go` `baseURLRow` (`Anthropic base URL` / `OpenAI base URL`), fixed in 526d8bc6 (commands-audit.md `/status`). |
| 23c82b78 | traceability: CMD-05 daemon note | (b) superseded | Dev's traceability CMD-05 row has been rewritten since. |
| f23f1a47 | `/model` Enter saves the user default, `s` for this session only, cache warning mid-conversation (CMD-06) | (a) save and session-only; (d) cache warning | Save and session-only are on dev: `internal/tui/app/cmd_model.go` ("Set model to X and saved as your default for new sessions", `s` this session only), 62f16b0d. The picker paragraph "Switching models mid-conversation re-sends the whole conversation … without the prompt cache" is sxh's own text. No such picker warning was found in the 2.1.337 or 2.1.341 strings (Claude Code exposes only the SDK field `prompt_cache_warm`, "a switch then forfeits it"). Drop. |
| 72df7d81 | `/rename` without a name generates one over `session.side_query` with Claude Code's prompt (CMD-19) | (a) on dev, daemon-side | `internal/application/session_generate_name.go` (rename_generate_name, last 1000 characters), `internal/ccprompt/title.go`, `internal/interactions/l3_test.go`. The prompt is recorded in KB 02 (plan namer / rename_generate_name). |
| 8e3c37c3 | `--disable-slash-commands` leaves custom commands and skills out of the `/` menu (CMD-53) | (a) on dev | `cmd/sxh/launchflags.go` `noSlash`, `internal/extensions/module/module.go` `ConfigSlashCommands` "off", `internal/extensions/module/slashcmds_e2e_test.go` (CONF-141). |

Summary: 9 (a) (two of them only in part), 2 (b), 3 (c) (plan call row wording, daemon cancel-drop, 3 s chord timeout), plus the stale HEAD-01 doc text, and 2 (d) (footer `f`, `/model` cache warning).

**Recommendation:** keep: needs 3 actions before removal. (1) The integration owner decides whether to port e5b618fe (plan row wording), the daemon half of 530e63cc (cancel drop) and the chord timeout of ecfef941, and records each as a REQUIREMENTS.md row or a drop decision; the HEAD-01 doc fix of 8dcb0510 can go along with them. (2) Record the drop of the footer `f` (24c1a9c5) and of the `/model` cache warning (f23f1a47) in PROGRESS.md. (3) Then remove: none of the 15 commits needs to be merged as is, because each wanted change must be re-ported onto today's code.

## agent-a6874176a7a5e6ff6


- **Branch**: `worktree-agent-a6874176a7a5e6ff6` (COMP-Q: queued-message keys).
  Its last own commit `89950946` (merge of origin/main into COMP-Q) is an
  ancestor of `origin/dev`: the branch was merged as `c2f7c1ba` ("Merge
  COMP-Q: queued-message keys at Claude Code parity; system notices are not
  queued prompts (COMP-05/08/28/29/36/37, KEY-08/16)"), goldens refreshed by
  `5cb4a781`.
- **What was there**: untracked `.ccq/` (2026-12-03 05:19 to 08:01): the
  agent's edit scripts `patch1.py`..`patch10.py` (queue.go, view.go,
  cmd_footer.go, state/types.go, reduce_turn.go, session.go, compq_test.go,
  golden_test.go, composer_keys_test.go, scenarios.json, requirements.md,
  traceability.json, research/composer-keys.md), `resolve.py` (merge-conflict
  resolution against main), string-search helpers `find.py`, `near.py`,
  `range.py`, `grepr.py` run against a Claude Code 2.1.335 strings dump
  (`~/.claude/jobs/c144afde/tmp/cc-strings.txt`, gone), `cnt.py` (requirement
  counts), `accept.sh` and its logs (`fmt/build/vet.log` empty, `unit.log`,
  `full.log`, `make.log`, `e2e.log`), and `main-req.md` (a copy of
  `docs/tui/research/requirements.md`, blob `c0d0938a`, already in history).
- **Salvage commit**: `7908bd10` (pushed), home path in the four helper
  scripts scrubbed to `/home/sxh-user/` (same length).

| Item | Class | Evidence on dev |
|---|---|---|
| patch1/patch7: queued prompts taken back all at once above the draft, placeholders `Press up to edit queued messages` (+ `, Enter to send them now`), take-back via `turn.queue.remove`, toast when a turn already started | (a) on dev | `internal/tui/app/queue.go` (`takeBack`, `queuedCount`, `queuePlaceholder`), `compq_test.go` (placeholder tests l.56, l.189, l.202) |
| patch1: COMP-36 selection flow (`SXH_KB_COHESION_FIXES`, `selectionEditKeys`, `queuedSelect*` placeholders, selected row colour) | (b) superseded | removed by `c0f28cf3` "queue selection flow and its hints removed (gone in Claude Code 2.1.337)"; `compq_test.go:212-225` asserts the hints are gone even with `CLAUDE_CODE_KB_COHESION_FIXES=1`; confirmed on 2.1.341: `Press up to select a queued message` and `up again for history` are absent from the bundle, the env name remains |
| patch1/patch5: COMP-37 Enter on empty composer sends the queue (`SXH_QUEUE_ENTER_SENDS`, Claude Code `tengu_jiggly_mochi`) | (a) on dev, later reworked | `queue.go` `enterSends` → `sendQueuedNow(interrupt)` → `turn.send_now {interrupt:true}`; `midturn_test.go:128`, traceability COMP-37 |
| patch1 (cmd_footer.go): Down on the last row outside history focuses the footer even with text (row D5) | (a) on dev | `internal/tui/app/cmd_footer.go:361` (`m.comp.Browsing() \|\| !m.comp.OnLastRow()`) |
| patch7: `Turn.Source`/`FromUser`, `Session.QueuedUserTurns` (daemon-enqueued notices are not queued prompts) | (a) on dev | `queue.go:99,105,310`, `cmd_steer.go:56`, `midturn.go:181`, `sendnow.go:92,113` |
| patch3/patch4/patch9: requirements rows COMP-05/08/28/29/36/37, KEY-08/16, `CK §n` abbreviation; composer-keys.md §8 "Inputs that are not the user's" | (a) on dev | `docs/tui/research/requirements.md`, `docs/cc-parity/research/composer-keys.md:201-209` |
| patch5/patch10/patch8/patch6/patch2: traceability entries, unit tests, goldens, pty scenario | (a) on dev | `docs/tui/traceability.json` COMP-28/36/37, `compq_test.go`, `tests/tui/composer_keys_test.go`, golden `queued-notice` |
| resolve.py: conflict resolution (linear notice row, `UserPromptStyle.Selected`) | (a) on dev | `internal/tui/transcript/items.go` (`Selected bool`), `internal/tui/linear/items.go` |
| Logs: `unit.log` (TestQueueSelectedRowColour, golden `queued-notice` failing mid-work), `full.log` (`internal/procs` TestPromoteForegroundToBackground failed once), `make.log` (`tests/tui/harness` failed) | (b) superseded | state of 2026-12-03 07:04-08:01; the merged branch's goldens were fixed by `5cb4a781`; current `ci` on `main` is the gate |
| main-req.md, cnt.py, find/near/range/grepr.py | (b) scratch | requirements copy identical to blob `c0d0938a`; the strings dump they read is gone |

- **Claude Code facts**: every fact in the scripts (queue placeholders,
  `queuedCommandUpHintCount` < 3, `CLAUDE_CODE_KB_COHESION_FIXES`,
  `tengu_jiggly_mochi`, editable = mode not `task-notification`/`poll-event`,
  not meta, origin absent/`human`/`auto-continuation`, the `● Agent "<d>"
  finished · 16s` notice row, the `ctrl+r search history` hint, one cleared
  draft in 2.1.335, non-blank draft saved on the first Up, Down-to-footer with
  text) is already in `knowledge/14-tui.md` (lines 65, 269, 344-358, 583,
  600-609), `17-flags-and-gates.md` (25, 29), `06-agents-and-background.md`
  (253) and `research/composer-keys.md`. None added.
- **Recommendation**: remove (stale now). The only commit `dev` lacks is the
  salvage commit `7908bd10` (scratch scripts and logs, not wanted on `dev`);
  it stays on `origin/worktree-agent-a6874176a7a5e6ff6` as history.

## agent-a7ddb11efa1950729


- Branch: `worktree-agent-a7ddb11efa1950729`.
- What was there: the branch head `bc3223ec` (the PART-D merge) was unpushed, but it is already an ancestor of `origin/dev`. There was also one uncommitted 8-line change in `internal/application/agents_stall.go` `checkStalls`. When the same turn progressed and stalled again between two checks (a starved check loop), the change records `session.unstalled` before the new `session.stalled`, so the two events always alternate.
- Salvage commit: `328979cc` (pushed, together with `bc3223ec`).

| Commit / change | Subject | Class | Evidence on dev / reason |
|---|---|---|---|
| bc3223ec | Merge PART-D (subagents background by default, EXT-01, stall/terminate) | (a) | Ancestor of origin/dev (`git merge-base --is-ancestor` succeeds). |
| 328979cc | checkStalls: emit `session.unstalled` before a repeated stall of the same turn | (c) | Not on dev. Dev's `internal/application/agents_stall.go` L113-120 emits a second `session.stalled` with no `session.unstalled` in between. That breaks the contract in `docs/protocol/agents.md` L967-969 ("`session.stalled` … once per stall, and `session.unstalled` … when the same turn progresses again"). The port is the 8 lines, plus a case in `internal/agents/stall_l3_test.go` that progresses and stalls again between two checks. No Claude Code fact is involved: stall events are sxh's own design. |

- Recommendation: **keep: needs a port of the `checkStalls` alternation fix** (328979cc, with a test), or a recorded drop.

## agent-a7f64b7d0ae6dec58


- Branch: `worktree-agent-a7f64b7d0ae6dec58` (pushed), based on a 2026-12-03 `main`.
- What was there: 1 commit not on dev by patch (de1b7843 "sxh-tui: -w/--worktree [name], --effort and --add-dir launch flags (TUI-4, LAUNCH-11, LAUNCH-19)"); 3 other commits on dev by patch. No uncommitted work. Note: de1b7843 also committed a 21 MB `sxh-tui` binary at the repository root; never merge or cherry-pick that commit as is.
- Salvage commit: none needed (nothing uncommitted; branch already pushed).

| Commit / change | Subject | Class | Evidence on dev / reason |
|---|---|---|---|
| de1b7843 `-w/--worktree [name]` | new session in a linked git worktree via `session.create_worktree`, refused with `-c/-r/--fork-session` | a | `cmd/sxh` (the `cmd/sxh-tui` launcher was folded into `cmd/sxh`): `cmd/sxh/tui.go` `o.worktree`, `cmd/sxh/session.go` (`session.create_worktree`); tests `cmd/sxh/session_tui4_test.go` `TestWorktreeFlagAndSession`, `TestLaunchFlagsAgainstDaemon` (traceability LAUNCH-11 done). |
| de1b7843 `--effort` | joins `--model` in the launch `session.configure` | a | `cmd/sxh/tui.go` (`p.Has("effort")`), `cmd/sxh/session.go` `link.Configure(... "effort")`; `cmd/sxh/launch_daemon_test.go` (LAUNCH-19 done). |
| de1b7843 `--add-dir` | `session.add_dir` per directory, a refusal is a warning | a | `cmd/sxh/tui.go` `o.addDirs`, `cmd/sxh/launchflags.go` (LAUNCH-19 done). |
| de1b7843 `sxh-tui` binary | build output committed by mistake | b | build artefact; not wanted. |

Recommendation: **remove (stale now)** once the integration owner accepts the binary-only leftover (`git cherry` still shows `+` for de1b7843 because dev's version lives under `cmd/sxh`; record "superseded by cmd/sxh launch flags" in PROGRESS.md).

## agent-a8f4336a79dd1b01c


- Branch: `worktree-agent-a8f4336a79dd1b01c` (upstream `origin/worktree-agent-a8f4336a79dd1b01c`).
- What was there: two pushed commits from 2026-12-03 that dev never took (EXT-24: usage fields in SessionStart-on-resume and Stop hook inputs; EXT-02: the `http`, `prompt`, `agent` and `mcp_tool` hook handler types with `async`, `asyncRewake`, `onFailure`, `if`, `args` and `shell`). There were also 11 uncommitted files: a WIP of EXT-06 skill stacking (`commands.render {stack: true}`, `internal/extensions/module/stack.go`, TUI `customcmds.go`, tests).
- Salvage commit: `8b62cdd8` (pushed).

| Commit / change | Subject | Class | Evidence on dev / reason |
|---|---|---|---|
| f3c76c86 | EXT-24 SessionStart (resume) usage fields: `model`, `seconds_since_last_response`, `context_tokens`, `prompt_cache_likely_expired`, `estimated_cache_write_usd` | (a) | Dev has its own version: `internal/extensions/module/hooks_session.go` `sessionStartPayload`, `internal/application/hook_inputs.go` `LastResponseUsage`, `internal/hooks/hooks.go` Payload fields, and test `TestHookUsageFields` (`hooks_rows_e2e_test.go`); traceability EXT-24 is `done`. Dev is better here: its expiry uses the 1 h TTL when the last response wrote the 1 h cache, where the branch always used 5 min. |
| f3c76c86 | EXT-24 Stop input `usage {input_tokens, output_tokens, cache_read_input_tokens, cache_creation_input_tokens, requests, cost_usd}` | (b) | This field was sxh's own invention; Claude Code's Stop input has no `usage` key. Dev's Stop input carries Claude Code's `background_tasks` and `session_crons` instead (`internal/hooks/hooks.go` L447-448, `hook_inputs.go` StopHookWork). |
| 010e21e9 | EXT-02 handler types http, prompt, agent, mcp_tool; async, asyncRewake, onFailure, if, args, shell | (a) | Dev has a later and more complete implementation: `internal/config/extensions.go` HookSpec, `internal/hooks/handlers.go`, `run.go`, `exec.go`, `internal/extensions/module/hooks_runner.go`, `internal/application/hook_models.go` (Claude Code 2.1.337 evaluator prompts). Tests: TestHTTPHook, TestPromptAndAgentHooks, TestMCPTool…; traceability EXT-02 is `done`. Dev's `if` event set (adds PostToolUseFailure, PermissionDenied and PreSkillShellCommand) and its onFailure-ignored set (Stop, SubagentStop, TaskCompleted, TeammateIdle; Setup/SessionStart only for mcp_tool) replace the branch's narrower lists. |
| 010e21e9 | `rewakeMessage` key (custom prefix of the asyncRewake model text) | (c) | Not on dev: `hooks_runner.go` `asyncHookDone` always uses the fixed prefix `Stop hook blocking error from command "<name>":` and the fixed summary "Stop hook feedback". Claude Code 2.1.337/2.1.341 has two `@internal` keys, `rewakeMessage` (the prefix) and `rewakeSummary` (the summary). Porting them means two HookSpec fields plus use in `asyncHookDone`. This is low priority because both keys are internal in Claude Code's schema. |
| 010e21e9 | onFailure: any value other than `"continue"` reads as `"block"` | (d) | Dev blocks only on `"block"` (`internal/hooks/run.go` failBlocks). The bundle strings do not settle which is right; recorded in contradictions. |
| 8b62cdd8 | EXT-06 skill stacking WIP (`commands.render {stack:true}`, `MaxStacked` 5, notices) | (a) | On dev in another form: `internal/extensions/module/stack.go` (StackLimit, stackLimitText, `Stacked skill /<n> failed to load:`), `internal/application/command_turn.go` (command.stacked), `internal/tui/app/customcmds.go` sendStackedTurn; tests TestStackedCommands and TestStackedSkills; feature `command_stack`; traceability EXT-06 is `done`. |

- Stale knowledge-base statuses found here, for the integration owner to correct: `knowledge/05-hooks.md` L59 and L75-81 still say EXT-02 is a "gap"; L88, `09-settings-and-configuration.md` L149, `14-tui.md` L287 and `19-known-quirks.md` L13 still say EXT-24 is a "gap". Dev implements both.
- Recommendation: **remove after recording the drop in REQUIREMENTS.md/PROGRESS.md.** Dev supersedes the code. The one leftover, the internal `rewakeMessage`/`rewakeSummary` keys, is now recorded as a gap fact in `knowledge/05-hooks.md` and can be built on dev directly.

## agent-aad22c97d03c192b8


- Branch: `worktree-agent-aad22c97d03c192b8` (upstream `origin/worktree-agent-aad22c97d03c192b8`), based on a 2026-12-03 `main`.
- What was there: 2 commits not on dev by patch (5c7c618a CFG-10 effort chain + LAUNCH-17 header effort; c56d7e94 REND-22 maxProseWidth), and 7 uncommitted files: an off-render-path code highlighter with a lexer cache (REND-04: `internal/tui/transcript/code.go`, `model.go`, `stream.go`, `app/app.go`, `app/update.go`) and the theme picker's syntax row naming the environment (`dialogs/themepick/themepick.go`, `app/cmd_theme.go`).
- Salvage commit: `d0f0b4c5` "salvage: uncommitted work of agent-aad22c97d03c192b8 as found on 2026-12-12", pushed.

| Commit / change | Subject | Class | Evidence on dev / reason |
|---|---|---|---|
| 5c7c618a (effort chain) | CFG-10: SXH_EFFORT_LEVEL > session pick > `modelSettings.<model>.effortLevel` > `effortLevel` > model default; cap `maxEffortLevel` / per-model cap, lowest across files; `model.list` reports the source | a | Re-done on dev: `internal/settings/policy.go` `Snapshot.EffortSource`/`MaxEffort` (adds the managed-only locked effort), `internal/application/settings_policy.go` `settingsEffort`, `internal/envx/envx.go` `SXH_EFFORT_LEVEL`→`CLAUDE_CODE_EFFORT_LEVEL`, `dto.SessionModel.EffortSource`; tests `TestModelPolicy`, `TestModelListEffortSource`, `TestSubagentEffortPrecedence` (traceability CFG-10 done). Branch keyed `modelSettings` by configured name or canonical id; dev keys it by canonical id as Claude Code's `/model` writes it. |
| 5c7c618a (header) | LAUNCH-17: welcome header `<model> with <level> effort` | a | `internal/tui/app/tui4_header.go` `headerEffort`, `internal/tui/transcript/items.go` Header.Effort; tests transcript `TestHeaderEffort`, app `TestHeaderEffort` (traceability LAUNCH-17 done). |
| c56d7e94 (prose cap) | REND-22: `maxProseWidth` (≥40, else ignored) caps paragraphs, headings, lists, blockquotes; code and tables full width | a | `internal/tui/app/view.go` `maxProseWidth`, `internal/tui/transcript/markdown.go` `proseWidth` (paragraphs and headings, so also inside lists and quotes); setting in `internal/settings/schema_table.go`; test `TestMaxProseWidth` (CONF-174, REND-22 done). |
| c56d7e94 (reasoning) | the cap also applies to reasoning text | c | Dev's `renderReasoning` (`internal/tui/transcript/items.go`) wraps expanded reasoning as plain text at the full width, and the recap row (`items.go` ~549) wraps at the full width. Claude Code caps expanded thinking (rendered as Markdown, `capProseWidth:!0`) and gives the recap row `maxWidth: maxProseWidth` (facts below). Needs: pass `MaxProseWidth` to those two renderers (expanded reasoning through `renderMarkdown`), plus a test. Small. |
| d0f0b4c5 (async highlight) | REND-04: large code blocks lexed off the render path, lexer cache, repaint when done | a | Dev has it: `internal/tui/app/app.go` `transcript.SetHighlightNotify(... transcript.HighlightReadyMsg{})`, `diffdock_frame_test.go`. |
| d0f0b4c5 (syntax row) | theme picker: `Syntax highlighting disabled (via <env>=<v>)` and Ctrl+T inert when the environment turned highlighting off | c | Dev's `internal/tui/dialogs/themepick/themepick.go` (~378) shows `Syntax theme: <name> (ctrl+t to disable)` or `Syntax highlighting disabled (ctrl+t to enable)` only; `cmd/sxh/terminal.go` turns highlighting off from `SXH_TUI_SYNTAX` but the picker does not name it and Ctrl+T (`cmd_theme.go` `toggleSyntax`) still toggles and saves. Claude Code reads `CLAUDE_CODE_SYNTAX_HIGHLIGHT` (falsy) and then shows `(via CLAUDE_CODE_SYNTAX_HIGHLIGHT=<v>)` and ignores Ctrl+T. Needs: read the env (sxh name + CC alias in envx), the row text, Ctrl+T guard, a test. The salvaged themepick/cmd_theme hunks are a starting point. |

Recommendation: **keep: needs** the two (c) items carried to dev (reasoning/recap prose cap; env-decided syntax row and inert Ctrl+T) or recorded as dropped in REQUIREMENTS.md/PROGRESS.md; everything else is on dev, so after that: remove.

## agent-abe17e58f178b4eda


- Branch: `worktree-agent-abe17e58f178b4eda`.
- What was there: one pushed commit, `8343d48c`: PERM-05, `permission.approve {updated_input}`. The amended input is validated against the tool schema, re-checked by policy, and both inputs are recorded. The TUI's ctrl+e edit keeps the input's other fields, prompt text fields never take type-ahead, the model is told the input was amended, and there is an e2e test `tests/tui/amend_test.go`. There was also an uncommitted MEM-04 WIP: an `instructions_loaded` history item for on-demand rule files, rendered `⎿  Loaded <path>` with the path in bold; `displayPath` relative to the workspace root or `~`; tests `item_loaded_test.go`, `context_l3_test.go`, and e2e `tests/tui/memperm_test.go` with `memperm.json`.
- Salvage commit: `8d08f07a` (pushed).

| Commit / change | Subject | Class | Evidence on dev / reason |
|---|---|---|---|
| 8343d48c | `permission.approve {updated_input}`: daemon validation and policy re-check | (a) | On dev: features `approval_updated_input` and `permission_amend` (`docs/protocol/permissions.md` L19-20), `internal/server/routes_permissions.go` L130, `internal/permissions/service.go` (applied.updated_input), `internal/tools/updated_input.go`; traceability PERM-05 is `done`. |
| 8343d48c | A deny of the amended input refuses the decision with -32602 and the approval stays pending; scope limited to `once`; `amended_*` fields on `applied` | (b) | Dev's design replaces this (`docs/protocol/permissions.md` `permission_amend`): a deny makes the call an error result for the model, recorded as `permission.blocked`, and `applied.updated_input` holds the input. |
| 8343d48c | The model's tool result begins `[The user edited this tool call before approving it. It ran with this input instead: <json>]`; `tool.execution.started.amended_input` | (b) | This was sxh's own invention and is not on dev. Dev follows Claude Code's `updatedInput`: the tool runs with the new input and no note is added (`internal/tools/updated_input.go`). |
| 8343d48c | TUI ctrl+e edit keeps the input's other fields (timeout, description, run_in_background) | (a) | Dev: `internal/tui/dialogs/permission.go` L496-499 ("The other fields of the input … stay"). |
| 8343d48c | Prompt text fields (ctrl+e edit, Tab comment) never take type-ahead (`InTextField`) | (c) | Not on dev. In `internal/tui/app/typeahead.go` `typeaheadKey`, a ctrl-modified key (ctrl+e) returns without ending a typing burst. Letters typed into the edit field during a burst therefore go to the composer. Tab ends the burst, so the comment field is safe. The port is a few lines: treat an open text field (dialog `InTextField`), or ctrl+e, as engaging the prompt. |
| 8343d48c | e2e `tests/tui/amend_test.go` TestToolApprovalAmend | (c) optional | Dev covers PERM-05 with unit tests only (`internal/tui/dialogs/tui3_test.go`); no tests/tui scenario uses ctrl+e. |
| 8d08f07a | MEM-04 `instructions_loaded` history item and `⎿  Loaded <path>` row | (a) | On dev in another form: an event-based row under the tool call (`internal/tui/state/loaded.go` reduceInstructionsLoaded, `internal/tui/transcript/items.go` L116 "Loaded " + bold path, `internal/application/workspace.go` instructions.loaded trigger path; test `internal/tui/hub/spawn_test.go` L65-80). The path is relative to the working directory, as in Claude Code. The branch's `~/` form for paths under home is not Claude Code's. |
| 8d08f07a | e2e `tests/tui/memperm_test.go` TestRuleLoadedLine | (c) optional | No tests/tui scenario covers the Loaded row on dev. The test could be ported if the fake provider script format still matches. |

- Recommendation: **keep: needs a port of the type-ahead guard for the ctrl+e edit field** (8343d48c `InTextField`). The two e2e tests (`amend_test.go`, `memperm_test.go`) may come with it, or be recorded as dropped. Everything else is superseded.

## agent-ac64ec364cd4ec0a4


- **Branch**: `worktree-agent-ac64ec364cd4ec0a4` (requirement-status audit of
  2026-12-03). Its HEAD `9010a75a` is an ancestor of `origin/dev`.
- **What was there**: untracked `.audit/`: `part-A.json`..`part-D.json` (51
  requirement status entries: ARCH, LAUNCH, HEAD, STANCE-02 / COMP, CMD,
  STANCE-07 / KEY, CFG-09/10, REND-06, STANCE-06/14 / SESS, MEM), `planned.txt`
  (the 258 requirement rows then without a traceability entry, from
  `list.py`), `tests.idx` (grep index of 1445 test functions), scripts
  `apply.py` (adds part entries to `docs/tui/traceability.json` for IDs
  without one), `merge.py` (per-key merge with main, main wins), `check.py`,
  `res.py`, `summary.py`, `e2e-a.log` (a pty run, PASS, with
  TestObserverCannotSubmit skipped for want of `--role observer`), and
  `gotest.json` (1.6 MB `go test -json` output).
- **Salvage commit**: `e83a7c9f` (pushed). Left untracked: `.audit/gotest.json`
  (test artifact); `git worktree remove` needs `--force` for it.

| Item | Class | Evidence on dev |
|---|---|---|
| part-A..D statuses (51 IDs) | (a) applied, then (b) superseded | applied by the branch's commits `800fa696` (ARCH/LAUNCH/HEAD/STANCE-02), `f84045f1` (COMP/CMD/STANCE-07), `1b053f26` (KEY/REND/CFG/STANCE), `f9fa39f3` (SESS/MEM); 41 of 51 entries reached the branch unchanged, 10 (LAUNCH-02/03/04/19, CMD-02, CFG-09, SESS-03/16, MEM-04/13) were rewritten there or lost to main's entry in `merge.py`. On `origin/dev` 49 of the 51 are now `done`; CMD-51 and CMD-53 stay `partial` with newer notes |
| planned.txt, tests.idx, list.py | (b) scratch | regenerable from `scripts/gen-traceability.py` and the tree; the planned list is long out of date |
| e2e-a.log: TestObserverCannotSubmit skipped (no `--role observer`) | (b) superseded | a 2026-12-03 run; observer role handled since (traceability ARCH rows now `done`) |
| gotest.json | not committed | test artifact |

- **Claude Code facts**: the notes are sxh statuses. The few Claude Code
  remarks are recorded already: no composer height limit in the classic
  renderer (`14-tui.md:370`, `:543`), Claude Code's keybinding contexts
  (Chat, Scroll, Confirmation, ModelPicker, EffortSlider, MessageSelector,
  Settings, Help, Task, Footer, ThemePicker, Attachments…: `14-tui.md:490`,
  27 contexts), commands other than immediate ones waiting for the turn end
  (`14-tui.md:6`, COMP-31), the footer reached by Down rather than a key of
  its own (`14-tui.md:348`). None added.
- **Recommendation**: remove (stale now). The only commit `dev` lacks is the
  salvage commit `e83a7c9f` (scratch audit data); delete `.audit/gotest.json`
  or use `git worktree remove --force`.

## agent-bg3f-b


- Branch: `worktree-agent-bg3f-b` (upstream `origin/worktree-agent-bg3f-b`). Its 30 local commits that were not on the upstream are all on dev by patch (`git cherry origin/dev` lists no `+` except the salvage commit); they were pushed with the salvage commit.
- What was there (uncommitted, based on the 2026-12-09 15:59 merge of v0.1.61): SendMessage's move of a running subagent's tool call skips a subagent that **started in the foreground** (persisted `subagent_runs.started_foreground`, migration `0054_run_started_foreground.sql`, cleared on a resumed run), and skips everything under **`CLAUDE_CODE_DISABLE_ATTACHMENTS`** or bare mode; envx alias `SXH_DISABLE_ATTACHMENTS`; two L3 tests (`TestL3SendMessageLeavesAgentStartedInForeground`, `TestL3SendMessageMovesNothingWithAttachmentsDisabled`); doc text in `docs/protocol/messaging.md`, `docs/daemon-settings.md` and requirement MSG-03.
- Salvage commit: `8a0c7ecf` "salvage: uncommitted work of agent-bg3f-b as found on 2026-12-12", pushed.

| Commit / change | Subject | Class | Evidence on dev / reason |
|---|---|---|---|
| 30 earlier commits | (messaging, background, v0.1.61 merge) | a | all on dev by patch (`git cherry origin/dev` shows `-`). |
| 8a0c7ecf startedInForeground rule | no move for a recipient that started in the foreground | a (other form) | dev c88ad1f6 (2026-12-09 16:38, after this WIP) "SendMessage moves nothing for an agent that started in the foreground or under CLAUDE_CODE_SIMPLE": `internal/application/agents_fg.go` `startedInForeground` (in-memory `fromForeground` map), `sendnow.go` `forwardAgentMessage`; test `internal/history/l3_message_move_test.go` `TestL3SendMessageMoveExclusions`. Difference: dev keeps the flag in memory (lost on a daemon restart); the WIP persisted it (migration 0054). Dev's 0054 is `0054_home_transcript_facts.sql`, so the WIP migration number collides and would need renumbering if persistence is wanted. |
| 8a0c7ecf bare mode | no move under `CLAUDE_CODE_SIMPLE` / `--bare` | a | dev `sendnow.go` `s.simpleMode(ctx, toID)` (c88ad1f6). |
| 8a0c7ecf `CLAUDE_CODE_DISABLE_ATTACHMENTS` | no move under that variable (`SXH_DISABLE_ATTACHMENTS` alias) | c | Not on dev: `internal/envx/envx.go` has no alias; `internal/settings/env_names.go` lists the name only. Claude Code's `qFn()` = `CLAUDE_CODE_DISABLE_ATTACHMENTS || CLAUDE_CODE_SIMPLE` gates the move (`aVo`) and also the per-turn attachment builders (`f3r`), so a faithful port is wider than the WIP's messaging-only use. Needs: decide the scope (messaging only, or also attachments), add the envx alias, the check next to `simpleMode`, the salvaged L3 test. |
| 8a0c7ecf docs | messaging.md / MSG-03 name the startedInForeground and bare-mode exclusions | c | Dev's `docs/protocol/messaging.md` (~215) and requirement MSG-03 still list only foreground / foreground sender / background tasks off / unattended; c88ad1f6 changed code and tests but not these docs. Needs: port the salvaged doc text (drop the DISABLE_ATTACHMENTS clause unless that is implemented). |
| 8a0c7ecf migration 0054 | persisted `started_foreground` | d | Wanted only if the flag must survive a daemon restart; otherwise dropped. |

Recommendation: **keep: needs** the doc text (messaging.md, MSG-03) ported to dev, and a decision on `CLAUDE_CODE_DISABLE_ATTACHMENTS` (implement, or record the drop in REQUIREMENTS.md/PROGRESS.md); then remove.

## agent-ccgaps


- **Worktree:** `.claude/worktrees/agent-ccgaps`, branch `worktree-agent-ccgaps`
  (upstream `origin/worktree-agent-ccgaps`). Branch head before salvage:
  3bdc0e06 (2026-12-06 22:03, "TUI: HTML previews converted without daemon
  packages; /cd golden screens; …"). It is an ancestor of `origin/dev`, and
  `git cherry origin/dev 3bdc0e06` lists no `+`.
- **What was there:** one untracked file, `07-12-2026-0152-sxh.txt` (1764
  lines, 92 KB). It is a plain-text render, 80 columns wide, of the
  **integration owner's own Claude Code session** on 2026-12-06, about 16:15
  to 21:00 CET. Header: `Claude Code v2.1.336`, `Opus 5.5 · Claude Pro`
  (first-party subscription shape), cwd `.claude/worktrees/agent-ccgaps`.
  The name is not Claude Code's default export name (2.1.337 builds
  `YYYY-MM-DD-HHMMSS-<slug>.txt`), so it was saved under a name someone
  typed (`/export <name>` or a copy). The session holds two `/goal` runs:
  1. `/goal @06-12-2026-2313.txt Read this and finish where you left off`:
     four implementers relaunched on Fable (worktree-agent-worktree,
     -toolsearch, -askweb, -cmdnoarg), their reports, and the merges and
     releases v0.1.13 to v0.1.16. It also holds the owner's "always commit
     and push often" rule (now OWN-R6) and "where are the worktrees" (ANSWERS.md
     2026-12-06 17:15). It ends with `✔ Goal achieved (2h · 1 turn · 317.3k tokens)`.
  2. `/goal Don't spawn subagents, align these with claude code behaviour: …`
     (six differences left after v0.1.16). The session coded TOOL-70
     (ToolSearch takes Claude Code names, commit 2c36c52) and started
     TOOL-72/73 (exit_worktree task check, worktree base ref). It stopped
     on `You've hit your 5-hour limit` / `Goal paused · usage limit reached`.
     The work was finished later in the same worktree; the branch head
     3bdc0e06 is the end of it.
  Scanned: no `/home/<user>` path, host name, API key or e-mail. It holds
  `/root/golang_projects/sxh/...` paths (already on dev in ANSWERS.md and
  PROGRESS.md) and two `/tmp/claude-1002/-root-golang-projects-sxh/<session uuid>/tasks/…`
  paths (a uid and a session id, no personal data).
- **Salvage commit:** abc3a643 "salvage: uncommitted work of agent-ccgaps as
  found on 2026-12-12" (adds the transcript), pushed to
  `origin/worktree-agent-ccgaps`.

| Item | Class | Evidence |
|---|---|---|
| Branch commits (head 3bdc0e06) | (a) on dev | `git merge-base --is-ancestor 3bdc0e06 origin/dev` succeeds; in v0.1.18 |
| Goal 1 work: built-in deferral behind ToolSearch (TOOL-55..59), /output-style list, /add-dir dialog, silent /rewind, /cd texts (TOOL-65..69), enter_worktree/exit_worktree and `task` isolation (TOOL-50..54), AskUserQuestion previews and web_fetch domain check (TOOL-60..64) | (a) on dev | merges for v0.1.13 to v0.1.16 (a1378d1, 0d3a4a8 on dev); `internal/extensions/module/toolsearch_builtins_test.go` TestBuiltinDeferral, `internal/agents/worktree_l3_test.go`, `internal/web/preflight.go` TestDomainPreflight |
| Goal 2, gap 1: ToolSearch `select:` and keywords take Claude Code names (TOOL-70) | (a) on dev | 2c36c520; `internal/tools/builtin/aliases.go` ClaudeCodeTarget, `internal/extensions/module/mcp_toolsearch_test.go` TestSearchToolsClaudeCodeNames (v0.1.17) |
| Goal 2, gap 2: exit_worktree refuses remove while a task runs (TOOL-72); worktree base ref fresh/head (TOOL-73) | (a) on dev | ced017b5, 2c4f722c; `internal/application/worktree_session.go` runningTaskIn, `internal/workspace/worktree.go` ResolveBaseRef |
| Goal 2, gaps 3 to 6: `/add-dir <path>` asks and can remember, Tab completion in the /add-dir dialog (TOOL-75/76), /cd moves the whole session (TOOL-77), text/number questions and HTML previews (TOOL-78/79) | (a) on dev | 26fa1186, 4d2e56d0, b2349f48, 77d836fa (v0.1.18) |
| `/add-dir` record ends `/remove-dir to remove it` instead of `/permissions to manage` (named as different in the transcript) | (b) superseded | dev `internal/tui/app/cmd_add_dir.go` addDirManage = " · /permissions to manage" |
| Deferred tool names announced in a system-prompt section, not a system reminder | (b) owner decision | knowledge/13-toolsearch-and-deferral.md line 12, sxh: deviation |
| exit_worktree does not check other sessions in the worktree, no tmux kill | (a) on dev (re-measured 2026-12-13) | sxh: matching (re-measured 2026-12-13: `remove` is refused while another live session is in the worktree, even with discard_changes, and the worktree's tmux session is killed on remove and named on keep: `internal/application/worktree_session.go` ExitWorktree, otherSessionIn, killTmuxSession; `internal/agents/worktree_l3_test.go` TestExitWorktreeRefusesWhileAnotherSessionIsThere, TestExitWorktreeAndTmuxSession); knowledge/03-tools.md line 165 still says partial and is stale |
| fresh base ref: Claude Code refuses when the fetch succeeded but `origin/<default>` is missing; sxh falls back to HEAD | (c) still missing, new | added as a fact in [03-tools.md](03-tools.md); `ResolveBaseRef` would return an error with Claude Code's text |
| A Bash call's file changes (`bashEditDiff`) are not drawn by the TUI | (c) still missing, new as a TUI fact | daemon records `bashEditDiff` (`internal/application/bash_edit_diff.go`), but nothing in `internal/tui` reads it; added to [14-tui.md](14-tui.md) |
| Markdown tables: no in-grid cell wrapping, and a different narrow fallback | (c) still missing, new | `internal/tui/transcript/markdown.go` table / tableFallback; added to [14-tui.md](14-tui.md) |
| The transcript file itself | recorded | copied to [captures/cc-2.1.336/integration-session-2026-12-06/](../captures/cc-2.1.336/integration-session-2026-12-06/) with a NOTES.md (salvage branch `worktree-agent-salvage`) |

**Transcript recorded:** it is copied byte for byte to
[captures/cc-2.1.336/integration-session-2026-12-06/transcript.txt](../captures/cc-2.1.336/integration-session-2026-12-06/transcript.txt)
with a `NOTES.md` (how it was made, what it shows, line numbers). It is the
only 2.1.336 rendering in the repository of a Bash call's file-change view,
of the vertical table fallback, of the usage-limit row and of the
`Goal paused · usage limit reached` row. It also records two owner `/goal`
instructions from 2026-12-06 (covered by OWN-002). Nothing in it needed
scrubbing.

**Recommendation:** remove once `worktree-agent-salvage` (which carries the
capture) is merged into `dev`: no commit of the branch is missing from
`dev` except the salvage commit `abc3a643`, whose only file is the
transcript now in the captures, nothing is left uncommitted, and the
findings are recorded in the area files.

## agent-partd


- Branch: `worktree-agent-partd`, never pushed before the salvage (now `origin/worktree-agent-partd`), based on the 2026-12-03 08:46 `main` merge 34d5665e.
- What was there (uncommitted): provider rate-limit tracking from response headers (`internal/providers/ratelimit.go`: `x-ratelimit-{limit,remaining,reset}-{requests,tokens}` and `anthropic-ratelimit-{requests,tokens,input-tokens,output-tokens}-{limit,remaining,reset}`), a pricing `multiplier`, a provider `prompt_cache_ttl` (default 5m for type anthropic), a prompt-cache miss judge with causes (`system_prompt_changed`, `tools_changed`, `model_changed`, `effort_changed`, `messages_changed`, `ttl_expired`, `unknown`) from request fingerprints, usage-record columns `purpose`, `effort`, `cache_miss_*`, `cache_rebuild` (migration `0014_usage_cache.sql`), and a public base URL for display.
- Salvage commit: `27cc944f` "salvage: uncommitted work of agent-partd as found on 2026-12-12", pushed with `-u`. Its message body lists the stat of the parent merge, not of the commit; the commit content is right.

| Commit / change | Subject | Class | Evidence on dev / reason |
|---|---|---|---|
| ratelimit.go | per-key rate limits from response headers | b | Superseded by dev 61295c54 (2026-12-09, "usage: prompt-cache ledger, provider rate limits, usage attribution") and later: `internal/providers/ratelimit.go` (same two header families plus Claude Code's unified `anthropic-ratelimit-unified-*` windows), `ratelimit_test.go`, `dto` rate_limits, wired in `providers/anthropic` and `providers/openai`. |
| pricing multiplier | `pricing.multiplier` scales cost | b | dev `internal/config/models.go` `Multiplier` (must be > 0), `internal/providers/models.go`, `internal/usage/catalog.go`, shown in `usageview.go`; `tui4_usage_test.go`. |
| prompt_cache_ttl / miss judge | provider cache TTL, miss causes | b | dev `internal/usage/cachestate.go` (`lastMissCause`, `missCauses`), `dto.PromptCacheMissCause` (`internal/protocol/dto/models.go`), `internal/application/promptcache.go` (TTL from Claude Code's `promptCacheTtl` / `CLAUDE_CODE_PROMPT_CACHE_TTL`, not a provider key); `internal/tui/app/usage_cache_test.go`. |
| migration 0014 (purpose, effort, cache columns) | usage_records columns | b | dev has no 0014 (numbering skips it); `effort` came in `0046_usage_attribution.sql` with Claude Code's attribution columns (agent_type, skill, plugin, mcp_server, …). `purpose`/`cache_rebuild` have no dev counterpart; dev's ledger diagnoses misses in memory. Not wanted as is. |
| public base URL | endpoint for display without credentials | a | dev `internal/usage/routes.go` `publicBaseURL`, `usage_test.go`. |

Recommendation: **remove after recording the drop in REQUIREMENTS.md/PROGRESS.md** (superseded by 61295c54 and the SESS-20/25/26 work).

## tmp-sxh-gh-docs


- **Worktree**: `/tmp/sxh-gh-docs`, branch `docs/private-release-download`
  (pushed, clean), based on `a1378d12` (v0.1.16 era, 2026-12-06).
- **What was there**: one commit `f51fe90d` "Document authenticated private
  release installation": README.md, docs/installation.md and
  docs/tui/README.md replace `curl … install.sh | sh` with a `gh auth login`
  + `gh release download` copy-paste script, because the repository was
  private then.
- **Salvage commit**: none needed (clean, pushed).

| Item | Class | Evidence |
|---|---|---|
| `f51fe90d` private-release install docs | (b) superseded | the repository is public now (`gh repo view`: `"visibility":"PUBLIC"`), so `curl -fsSL …/install.sh \| sh` works; `origin/dev`'s README/docs/installation.md were rewritten since (`284808f6` "docs: … match v0.1.68") and document the curl installer only. No owner decision about private installs is recorded (ANSWERS.md, REQUIREMENTS.md, PROGRESS.md) |

- **Claude Code facts**: none (installer docs only).
- **Recommendation**: remove after recording the drop in PROGRESS.md
  ("private-release install docs dropped: repository is public"); remove the
  worktree (`git worktree remove /tmp/sxh-gh-docs`) and the local branch; the
  remote branch stays as history.

## tmp-sxh-private-installer


- **Worktree**: `/tmp/sxh-private-installer`, branch
  `fix/private-release-installer` (pushed), based on `a1378d12`.
- **What was there**: commit `014dd73d` "Support authenticated private
  release installs" (install.sh: when `gh` is installed and no
  `SXH_DOWNLOAD_BASE` is set, `fetch` downloads release assets with
  `gh release download`, `resolve_tag` asks `gh release view` for the latest
  tag; error texts mention `gh auth login`), plus uncommitted changes. The
  uncommitted state reverted `install.sh` to its base and carried the three
  docs files of `f51fe90d`: the salvage commit's tree is byte-identical to
  `f51fe90d`'s (tree `2a9d0f3f`), so it adds nothing new.
- **Salvage commit**: `9046d0ad` (pushed). Its message body lists two stat
  blocks; the second is the parent's.

| Item | Class | Evidence |
|---|---|---|
| `014dd73d` gh-authenticated download path in install.sh | (b) superseded | repository public (see above); `origin/dev`'s `install.sh` has no `gh` path (`git grep "gh release" origin/dev -- install.sh` is empty). Wanted only if the repository goes private again: then re-apply `014dd73d` on the current install.sh (the `fetch`/`resolve_tag` hunks still fit its shape) |
| `9046d0ad` (docs of `f51fe90d`, install.sh reverted) | (b) duplicate | same tree as `f51fe90d` |

- **Claude Code facts**: none.
- **Recommendation**: remove after recording the drop in PROGRESS.md
  together with `docs/private-release-download` (one line covers both).

## Decisions (integration owner, 2026-12-12)

Recorded in `REQUIREMENTS.md` (OWN-011, OWN-014). The rule followed is "follow Claude Code 2.1.341" (OWN-R1). Nothing here needed a new owner decision.

**Port** (re-implemented on today's dev, not merged from the old branches):

| # | Item | Source | Notes |
|---|---|---|---|
| P1 | Plan call rows: `Approved sxh's plan` (plan colour) with dim `Plan saved to: <path> · /plan to edit` and the plan; dim `Rejected sxh's plan:` and `Interrupted · no decision saved on sxh's plan:` above the plan box | a4d96 `e5b618fe`; 14-tui.md ExitPlanMode fact | "Claude" reads "sxh" as in sxh's plan dialog (`Here is sxh's plan:`, plan A1). The branch's "the plan" cited an owner decision that is not recorded: not followed |
| P2 | A user turn cancelled before any output rewinds it (Claude Code `auto_restore_cancel`) | a4d96 `530e63cc` | rewrite on the current session actor |
| P3 | Chord timeout 3 s | a4d96 `ecfef941`; Claude Code's keybindings help "3-second timeout between keystrokes" | dev had 1500 ms |
| P4 | HEAD-01 text: `modelUsage` (camelCase), as dev emits | a4d96 `8dcb0510` | docs only |
| P5 | `checkStalls`: one `session.stalled` per stall | a7ddb `328979cc` | with a test |
| P6 | `maxProseWidth` also for expanded reasoning and the recap row; `CLAUDE_CODE_SYNTAX_HIGHLIGHT` and the theme picker's syntax row | aad22 `c56d7e94`, `d0f0b4c5` | |
| P7 | Type-ahead guard for the permission dialog's ctrl+e edit field | abe17 `8d08f07a` | with the two e2e tests where they still apply |
| P8 | `docs/protocol/messaging.md` and MSG-03 text (`startedInForeground`, a resumed subagent starts in the background); `CLAUDE_CODE_DISABLE_ATTACHMENTS` (and `SXH_DISABLE_ATTACHMENTS`) as Claude Code | bg3f-b `8a0c7ecf` | |
| P9 | Hook rewake messages (`rewakeMessage`/`rewakeSummary`) | a8f43 `8b62cdd8` | |
| P10 | `bashEditDiff` drawn; markdown table cells wrap inside the grid and the narrow fallback as Claude Code; `ResolveBaseRef` refuses where Claude Code refuses | 2.1.336 session transcript (class c) | |

**Port status (integration owner):**
- **Merged in f4b2d1fe** (worktree-agent-salvport-daemon): P2, P4, P5, P8, P9, and the `ResolveBaseRef` part of P10.
- **Still open from those:**
  - P8: closed 2026-12-13 (OWN-022, worktree-agent-fu-daemon). Under `CLAUDE_CODE_DISABLE_ATTACHMENTS` sxh sends Claude Code's short list of notices (agent types, environment, model, output style, language) and skips the rest; in simple mode (`CLAUDE_CODE_SIMPLE`, `--bare`) it sends none and uses the bare system prompt. The facts and the function map are in 16-env-vars.md; live captures in captures/cc-2.1.341/disable-attachments.
  - P2: closed 2026-12-13 (OWN-022). tests/tui/cancel_rewind_test.go runs it in a terminal on both backends: `TestEscBeforeOutputRestoresPrompt` and the counter-case `TestEscAfterOutputKeepsPrompt`.
- **Merged in 58109ed2** (worktree-agent-salvport-tui): P1, P3, P6, P7, the TUI parts of P10, and the P9 notice for `hook.rewake_held`. All of P1–P10 are ported.
- **Open after the TUI merge:**
  - Teammate plan rows (`Plan submitted for team lead approval`): closed 2026-12-13 (OWN-022). A teammate's ExitPlanMode submits its plan to the team lead (`plan_approval_request` / `plan_approval_response`, feature `team_plan_approval`), and the TUI draws the rows and the request and answer panels; facts in 06-agents-and-background.md "Agent teams" and 14-tui.md.
  - bashEditDiff `shared` and `skipped`: closed 2026-12-13 (OWN-022, worktree-agent-fu-daemon). The daemon sets both as Claude Code does (03-tools.md); it keeps its 300000-tracked-files limit, which terminal Claude Code does not have.

**Drop** (recorded here; the worktree is removed, and the remote branch stays as history):
- **bg3f-b `started_foreground` persistence (migration 0054):** dropped. Claude Code has no daemon restart, and the flag is kept in memory.
- **a4d96 footer `f` and the `/model` cache warning (class d):** dropped. Claude Code's `Footer` keybinding context has no `f`, and no capture shows one. The picker warning is sxh's own text, absent from the 2.1.337 and 2.1.341 strings (see the a4d96 table).
- **a7f64 `de1b7843`:** superseded by the cmd/sxh launch flags. It must never be merged, because it commits a 21 MB binary.
- **a8f43, apart from P9:** on dev in another form.
- **partd:** superseded by `61295c54`.
- **/tmp/sxh-gh-docs and /tmp/sxh-private-installer:** obsolete, because the repository is public.
- **a6874 `.ccq/`, ac64e `.audit/` and ccgaps:** the findings are recorded and the transcript is now a capture.

The remaining open contradictions (hook `onFailure`) stay in `contradictions.md` until a live check settles them.
