# Claude Code 2.1.346 → 2.1.351: what changed, triaged for sxh

The owner asked on 2026-12-17 to record every change in Claude Code from
2.1.346 (the parity target since 2026-12-12) to 2.1.351, then fix what
it finds. This page records and classifies; the fixes come in later
streams. It follows the method of
[diff-2.1.341-2.1.346.md](diff-2.1.341-2.1.346.md) and
[KNOWLEDGE.md](KNOWLEDGE.md#start-with-the-official-changelog-owner-2026-12-12):
the changelog first, then the bundles, then live checks.

**Inputs.**
- The official changelog, verbatim:
  [changelog/2.1.347-2.1.351.md](changelog/2.1.347-2.1.351.md).
  2.1.350 and 2.1.351 say only "Bug fixes and reliability improvements".
  2.1.350 is not installed on this machine.
- The bundle text of 2.1.347, 2.1.348, 2.1.349 and 2.1.351.
  `.cc-bundles/`, local only; made with
  `scripts/parity/extract-bundle.py`, the README's method.
- `--help` pages and hidden options of every command of each version.
- Recorded requests of 2.1.346 to 2.1.351 and of sxh. These are offline:
  a local stub and a dummy key, never logged in.
  See [captures/cc-2.1.351/requests/](captures/cc-2.1.351/requests/NOTES.md).

sxh was measured on `dev` 1eadb1b8 (v0.1.98+).

**Result (2026-12-17).** The releases are large:

| Version | Changelog items | Rows | n.a. as a group |
|---|---|---|---|
| 2.1.347 | 109 | 70 | 39 |
| 2.1.348 | 104 | 65 | 39 |
| 2.1.349 | 87 | 54 | 33 |
| 2.1.350, 2.1.351 | 1 each | 0 | |

2.1.351 adds no new text to the bundle: its "new" sentences are glued
fragments of 2.1.346 sentences. In every help page and every captured
request it is identical to 2.1.349.

Status of the 189 changelog rows:

| Status | 2.1.347 | 2.1.348 | 2.1.349 | All |
|---|---|---|---|---|
| matching | 9 | 20 | 8 | 37 |
| gap | 19 | 20 | 15 | 54 |
| partial | 8 | 9 | 4 | 21 |
| adapted | 2 | 3 | 3 | 8 |
| differs | 0 | 0 | 1 | 1 |
| n.a. | 16 | 8 | 4 | 28 |
| unknown | 16 | 5 | 19 | 40 |

Each unknown row names the probe that would settle it.

Beyond the changelog there are two more sets of rows:
- **Live captures and options:** 27 rows. 16 gap (W 14, O 2), 2 partial,
  3 adapted, 3 matching, 3 n.a.
- **String-table diff:** 39 rows, 14 of them gap
  ([strings-2.1.346-2.1.351.md](strings-2.1.346-2.1.351.md)).

The Claude Code facts are recorded in each area file under
[knowledge/](knowledge/), section "Changed in 2.1.347 to 2.1.351". There
are 102 facts, each with an `sxh:` status.

The prioritised gap list is in [Prioritised sxh gaps](#prioritised-sxh-gaps).

**Not applicable as a group.** sxh has no counterpart for these, so they
get no rows. Each triage's Notes lists them item by item.
- VS Code, Claude Code on the web, cloud sessions, Remote Control,
  Claude Tag, Claude Desktop and the self-hosted runner.
- Bedrock, Vertex, Foundry and Agent Platform.
- Windows, PowerShell and Git Bash.
- The macOS keychain.
- npm installs.
- OpenTelemetry.
- Subscriber credits.
- Safeguards.
- Startup speed.

**Method notes.**
- From 2.1.341 on, most code in the binaries is bytecode; only the
  string table can be searched. A fix that changes only a condition
  therefore shows no new string, and its row says "changelog only".
- Many strings that are new in 2.1.347 were already in the 2.1.346
  binary behind server flags. For those, the change is the rollout.
- The 2.1.349 triage ran before its extract existed and counted strings
  in the binaries directly.
- Live probes need `NO_PROXY=127.0.0.1,localhost` beside the dead
  `HTTPS_PROXY`. Without it, 2.1.351 sends its API calls into the dead
  proxy.
- On this machine `grep` is ugrep, which fails on long regexes. Use
  `/usr/bin/grep`.

Columns: ID, the item (shortened), the sxh area, the triage, the Claude
Code evidence (`346=0` means the string is new) and the sxh status.


## 2.1.347

Agent: cl347. Every item of "## 2.1.347" in
[changelog/2.1.347-2.1.351.md](changelog/2.1.347-2.1.351.md) (109 items):
70 rows below, 39 items n.a. as a group (Notes). Bundle evidence:
bundle-2.1.347.js against bundle-2.1.346.js (`grep -a -F -c`, reading
around byte offsets), plus a sentence-set diff of the two extracts
(scripts/parity/sentences.py extract; 1,745 sentences new in 347). sxh
measured against the code of dev 1eadb1b8 (this worktree).

| ID | Item | Area | Triage | Claude Code evidence | sxh (dev 1eadb1b8) |
|---|---|---|---|---|---|
| D347-01 | `/eval-builder` (beta on paid plans): test `/code-review` on past PRs, tune `REVIEW.md` | EXT (skills) | applies | skill text unchanged 346→347 (`Test and tune code review, or a Claude Approvals classifier, on this repo's past.`, flag `tengu_melodic_tide` in both); the change is the rollout (server flag), changelog only | **adapted** (owner decision OWN-033): bundled skill shipped off behind SXH_ENABLE_EVAL_BUILDER=1, prompt 2.1.346's SKILL.md (internal/bundledskills/gated.go evalBuilder; TestGated*) |
| D347-02 | Prompt to allow an action auto mode blocked, shown when Claude stops without it; `ctrl+x y` always / `ctrl+x o` once | PERM (auto mode), TUI | applies | `ctrl+x y`, `ctrl+x o` in the key-name table of both 346 and 347 (shipped behind a flag in 346); the prompt text is not a separate sentence: changelog only | **matching, layout inferred** (2026-12-17; not captured: live 2.1.351 in auto mode with a scripted verdict showed `Did not run 1 call … Blocked by auto mode · /permissions to review` and no card after the turn, also with candidate flags seeded): built from the 2.1.351 strings (`Allow Claude to run this command?`, `Blocked by auto mode: `, `allow once`, `always allow in this project`, `Saved a rule for this project.`) and the changelog: internal/tui/app/aftercard.go shows the card above the prompt when the turn completes, ctrl+x o retries the call once (`permission.blocked.retry`), ctrl+x y saves `Bash(<command>)` in the local settings first; keymap context `afterCard` (sxh action names); tests: internal/tui/app/aftercard_test.go, tests/tui/aftercard_test.go; capture steps: captures/cc-2.1.351/tui/NOTES.md |
| D347-03 | Prompt before a conversation continues on a different account or organization (VS Code, background sessions) | AUTH | n.a. | `rc_cross_account_suppression` new in 347 | **n.a.**: sxh has no claude.ai account or organization sign-in; providers use apiKeyEnv/apiKeyHelper (internal/cli/doctor.go "logout ... Not available in sxh") |
| D347-04 | Check that refuses `rm` of the home folder, the whole disk or a top-level system folder, even in a script (PATH shim; not on self-hosted runners or with a temporary config folder) | PERM, SHELL | applies | `rm-guard` folder of the config dir on PATH (`Claude Code's file tools do not write to the rm-guard folder ...: a script there can run in place of rm`), `This command could delete a whole drive, your home folder, or a top-level folder.` (all already in 346, rolled out in 347) | **done 2026-12-17** (worktree-agent-cc351-perm): rm guard on PATH, internal/shellenv/rmguard.go; was: **partial**: permissions.CriticalRemoval/criticalFloor (internal/permissions/shell.go, protected.go) make `rm` of `/`, `~`, the workspace root or above **always ask** (not refuse) when the command line itself names them; nothing covers `rm` inside a script, no rm-guard PATH shim, no top-level system folders (`/usr`, `/etc`, ...) |
| D347-05 | Company sign-in through device management: `inferenceIdpOidc` + `ANTHROPIC_BASE_URL` in managed settings, sign-in through the IdP, no `apiKeyHelper` | AUTH, CONF | applies (gateway users) | `inferenceIdpOidc` 1→9 hits; `Takes the value of Claude Desktop's inferenceIdpOidc: an object with clientId, and issuer (or authorizationUrl and tokenUrl), and optional scopes, bearerTokenType ...`, `inferenceIdpOidc needs ANTHROPIC_BASE_URL beside it`, callback `http://127.0.0.1:<port>/gateway-sign-in/callback` | **done** (r2-gaps-a): managed-only `inferenceIdpOidc` (schema entry, Claude Code's two error texts, policy-helper output ignored) with the managed env's `ANTHROPIC_BASE_URL`; `sxh auth login` (also `--organization-gateway`) runs the OIDC code flow with PKCE on `http://127.0.0.1:<port>/gateway-sign-in/callback`, stores the token like a key, and the gateway's Anthropic provider sends only `Authorization: Bearer <id_token or access_token>`, refreshed when expired or after a 401/403; `sxh auth logout` removes it (internal/gatewayidp, internal/config/gatewaysignin.go, internal/application/gatewaysignin.go, internal/cli/auth_gateway.go; TestParse, TestSignInFlow, TestGatewaySignInFrom, TestGatewaySignInProvider, TestGatewayAuth, TestGatewayLogin; commit 0d9032c2). Not probed against Claude Code: a real IdP is needed; tested against an httptest IdP. Claude Code's device sign-in flow (`inferenceIdpAuthFlow`) is not implemented |
| D347-06 | MCP tasks (long-running tool calls) in forks and subagents (in the apps), `CLAUDE_CODE_DISABLE_MCP_TASKS=1` turns them off | MCP | part (forks; the apps n.a.) | `CLAUDE_CODE_DISABLE_MCP_TASKS` in both 346 and 347; changelog only | **done** (r2-gaps-b): a fork's long MCP call moves to the background as an MCP task like the main session's (internal/extensions/module/mcp_calls.go backgroundDelayFor allows subagent_type fork; other subagents keep theirs in the foreground: the apps' subagent part is n.a.); `CLAUDE_CODE_DISABLE_MCP_TASKS=1` (alias `SXH_DISABLE_MCP_TASKS`, process or settings env) keeps every call in the foreground (autoBackgroundDelay); tests TestMCPTasksInForks, TestMCPTasksDisabledByEnv |
| D347-07 | Warning in the last 7 days before an Enterprise Admin Console sign-in expires (startup, stderr in `-p`, date in `auth status`) | AUTH | n.a. | `In a session under a sign-in to an Enterprise Admin Console organization, on any provider, it is that sign-in's end, or the login's if that is earlier.`, `organization sign-in expires in` | **n.a.**: sxh has no Admin Console or claude.ai sign-in |
| D347-08 | Search in Claude's Artifact tool (find artifacts by title) | TOOLS (Artifact) | applies | changelog only (no new Artifact-tool sentence found; the claude.ai artifact connector is server-side) | **done** (r2-gaps-b): Artifact `search` (the 2.1.351 schema text in internal/tools/ccdefs/cloudtools.json; the claude.ai side is server-side, so sxh's own pages are searched): list filters titles by every word, case-insensitive, scope all by default, one page, `No artifacts match "<q>".` (internal/pages/tool.go); test TestListSearchByTitle |
| D347-09 | Warning when removing a marketplace or `claude plugin prune` can't delete a plugin's saved options or secrets | EXT (plugins) | part | `Pending set-aside of plugin secrets:`, `Any secrets saved for the old plugins are withheld from the new ones.` (new in 347) | **done** (r2-gaps-b): `marketplace remove` says its removal also deletes the plugins' saved options, secrets and data where it can (internal/plugins/plugincli/manage.go, captures cc-2.1.351/r2-gaps-b/marketplace-remove-data-kept.txt); Claude Code prints nothing more when data cannot be deleted; Prune keeps DataLeftMessage; options and secrets n.a. (sxh saves no plugin userConfig) |
| D347-10 | Warning to `/logout` and `claude auth logout` naming the MCP server logins that could not be revoked | AUTH, MCP | n.a. | `Couldn't revoke the MCP sign-in for .`, `Any MCP sign-ins among them may still work until you revoke them at each service.` (new in 347) | **n.a.**: sxh has no `/logout` (internal/tui/app/cmd_unknown.go; internal/cli/doctor.go) |
| D347-11 | Claude no longer told to carry on with its last task and ask nothing after `/compact`, or when a compaction runs just before a new prompt | COMPACT, PROMPT | applies | resume text unchanged (`Continue the conversation from where it left off without asking the user any further questions. Resume directly ...`); the condition is in bytecode: changelog only | **done** (cc351-behav): the resume sentence is left out after a manual `/compact` and a compaction before a new prompt (internal/history/view.go; TestSummaryResumeOnlyMidTurn; commit a1bd4733) |
| D347-12 | Auto mode heeds what you say: to a running subagent, when you decline a prompt or plan, and (behind gateways) answers to Claude's questions | PERM (auto mode) | applies | changelog only | **done** (cc351-wire): a message the user typed into a running subagent is a `user` line; only the subagent's first message is `delegating_agent` (internal/application/automode.go transcript; TestClassifierTranscriptUserAnswers) |
| D347-13 | `WebFetch` allow rules cover pages Claude reads through a subagent (auto mode reviewed each; an `ask` rule for `Agent` made them ask, or fail in `-p`) | PERM, TOOLS | applies | `web-fetch` 20→23 hits; changelog only | **unknown**: sxh has the `web-fetch` subagent (internal/agents/definition.go WebFetch; internal/application/web.go raw mode) and webFetchAllowSkipsAsk (internal/permissions/webfetch_skipask.go), but nothing maps WebFetch allow rules onto the `Agent(web-fetch)` call; probe: Agent(web-fetch) with `WebFetch(domain:x)` allow + `Agent` ask rule, in auto mode and in `-p` |
| D347-14 | No `/login` or sign-in advice when a firewall, proxy or policy refuses a request (403) | API errors | applies | new SDK doc: `request_forbidden: comes with error authentication_failed on an HTTP 403 that signing in again is unlikely to fix, such as a firewall's page or a policy refusal`; `Refused by network proxy policy - signing in or retrying will not help`, `Blocked by enterprise managed policy` | **done** (cc351-wire): a plain-text 403 gives no API-key advice, error authentication_failed, api_error request_forbidden (internal/providers/apierror.go; apierror_test.go) |
| D347-15 | Re-authenticate in `/mcp` no longer signs you out of some servers; Clear authentication first to revoke the old token | MCP (OAuth) | applies | `Re-authenticate`/`Clear authentication` unchanged (6/3 hits both); changelog only | **matching** for Re-authenticate (internal/mcp/pool.go Authenticate starts a new flow and revokes nothing); **gap** for the revocation half: Clear authentication deletes the stored grant without asking the server to revoke it (no revocation code in internal/mcp) |
| D347-16 | MCP tools missing or stale for a session when an HTTP server's first list is cut off, or changes while Claude Code loads them | MCP | applies | changelog only | **unknown**: internal/mcp/pool.go onNotification drops a `tools/list_changed` that arrives before the client is set (stale check) and does not re-list after the first load; probe: mcptest server that sends list_changed during the first tools/list, and an HTTP tools/list body cut off mid-stream |
| D347-17 | Channel messages (`--channels`) no longer lost when sent before Claude Code listed its tools | MCP (channels) | applies | changelog only | **unknown**: channel notifications go through internal/mcp/pool.go and the extensions module; no buffering before tools are listed found; probe: mcptest channel server that sends notifications/claude/channel right after initialize |
| D347-18 | `--continue` in a worktree opened an old copy of a Desktop conversation; `/resume` listed a stopped background conversation twice or gave Claude an old `CLAUDE.md` | SESS | part (Desktop n.a.) | changelog only | **unknown**: sxh has no Desktop copies (n.a. half); probe: `/resume` with a stopped background session (hub row and its transcript), and a resumed session's CLAUDE.md after the file changed |
| D347-19 | `/rewind` stops agents that the removed messages started, and says when a file has no usable backup; `--rewind-files` exits 1 if nothing was restored | SESS (rewind) | applies | `Count of files the rewind leaves as they are because a backup failed:`, `Restored files lose later changes.` (new in 347) | **done** (cc351-behav): a rewind stops running subagents started by the removed messages (internal/application/rewind_agents.go, history/rewind.go `agents_stopped`; TestRewindStopsAgentsOfRemovedMessages); `--rewind-files` exits 1 with "Error: Failed to rewind: No files were restored: …" when nothing was restored (cmd/sxh/resumeat.go; TestRewindFilesNothingRestored; commit ba3ac78d); the menu's 2.1.351 backup texts (cc351-tui): `⚠ <file> won't be changed: no backup from then.` under the options for a file whose backup failed when it changed (list: `Code changes unknown`), `<file> won't be restored or deleted, because a backup failed.` for a snapshot that cannot be read at restore, and `-p --rewind-files`: `N file(s) left unchanged because a backup failed. Run with --debug for the paths.`; the confirm layout of 2.1.351 (description above the options, summarize field only on the focused option, `enter to confirm · esc to go back`) (internal/tui/dialogs/rewind/confirm.go, internal/tui/app/cmd_rewind.go, cmd/sxh/resumeat.go; TestRewindNoBackupWarning; live captures/cc-2.1.351/tui/rewind-*.ansi). `Restored files lose later changes.` was not triggered live and is not used |
| D347-20 | Claude no longer overwrites memories it hadn't read, or lines another session added to `MEMORY.md` | MEMORY | applies | changelog only | **unknown**: Write and Edit refuse an unread file and one changed since it was read (internal/tools/builtin/filestate.go), which covers memory files; probe: two sessions that add lines to the same MEMORY.md, and a Write to a memory file never read |
| D347-21 | Jupyter notebooks whose cells have no IDs: no more deleting or overwriting the wrong cells | TOOLS (NotebookEdit) | applies | new in 347: `Editing notebook  (the cells after it have new IDs: read the notebook again before you edit one of them)`, `The notebook was not changed by this call: it has changed since you last read it, so  may now be another cell. Read the notebook again, then edit it in your next reply with the current cell IDs. To edit several cells in one reply, start with the last one.` | **done** (cc351-wire): the renumbered-cells note after an insert or positional delete, and a refusal of a positional id until the notebook is read again (internal/tools/builtin/notebook_edit.go; TestNotebookEditRenumberedCells) |
| D347-22 | Subagents no longer restart after you stop them when a late message comes from the Claude app; "Send now" no longer sometimes stops a subagent instead of moving it to the background | AGENTS, COMP | part (Claude app n.a.) | changelog only | **unknown**: send now moves a running foreground subagent to the background (internal/application/sendnow.go moveAgentHolder) but interrupts the turn after two checks when the call has not started its child yet; probe: send now right after an Agent call starts (tests/tui send-now scenarios with `-run`) |
| D347-23 | Subagents can write `.md` files whose names start with report, summary, findings or analysis (#44657, #81475) | AGENTS, TOOLS | applies | 346 had the filter `^(REPORT\|SUMMARY\|FINDINGS\|ANALYSIS).*\.md$`; gone in 347 | **matching**: sxh never refused those names to subagents (no such filter in internal/tools or internal/permissions) |
| D347-24 | Subagents and tools can open images you send while Claude is working | AGENTS, COMP | applies | `Failed to save an image for a message:` (new in 347) | **done** (probed 2026-12-17, captures cc-2.1.351/probe-tui 30/31): Claude Code saves each image of a prompt; a prompt that starts a turn gets `[Image: source: <tmp>/<project>/<session>/images/N.png]` after its images, a mid-turn prompt gets a system message `The attached image is also saved at "<session>/tool-results/image-<sha256>.png". …` (plural "The 2 attached images, in display order, …"). sxh now does the same: internal/application/imagefiles.go, midturn.go, internal/runtime/agent/midturn.go (ImageSourceText, ImagesSavedNote), history.go; mid-turn text unwrapped for models that take system messages (internal/providers/midsystem.go); feature `image_files` (docs/protocol/turns.md §8.1); tests TestTurnImagesSavedToFiles, TestImagesSavedNote, TestPlaceSystemMessagesUnwrapsMidTurn |
| D347-25 | `$N` is one digit (prices such as `$20` stay); use `$ARGUMENTS[10]` for later ones (#87109) | EXT (skills, commands) | applies | regex `\$(\d+)(?!\w)` in 346 became `\$(\d)(?!\w\|\.\d\|,\d{3}(?!\d))` in 347 (one digit, not before `.5` or `,000`) | **done** (cc351-behav): `$N` takes one digit and is not replaced before `.5` or `,000` (internal/extensions/commands.go numberedAt; TestNumberedPlaceholdersCC347; commit ab3cc899) |
| D347-26 | Plugins in your own `enabledPlugins` settings load even when they weren't on the computer yet (#76759); claude.ai plugins in short `-p` runs | EXT (plugins) | part (claude.ai plugins n.a.) | changelog only | **done** (cc351-behav): a plugin the user's enabledPlugins turns on loads in place, uninstalled, from a marketplace the user declares on this machine (internal/plugins/market/userenabled.go; TestUserEnabledPluginsLoadInPlace; live probe captures/cc-2.1.351/behav/NOTES.md; commit 8fd15f0c). Not done: downloading a git marketplace's plugin at start-up; claude.ai plugins n.a. |
| D347-27 | Sessions with `--plugin-dir`, `--mcp-config` or `--agents` no longer refused after an admin removed `disableSideloadFlags` from server-managed settings | EXT, CONF | n.a. | `disableSideloadFlags` 11→13 hits | **n.a.**: sxh has no server-managed settings; the gate reads the managed settings file (internal/extensions/module/sideload.go, market.SideloadFlagsDisabled) |
| D347-28 | `SessionStart` hooks appending to `CLAUDE_ENV_FILE` no longer add the same lines at every resume and compaction | HOOKS | applies | changelog only | **matching**: each run gets an emptied file per session, event and hook (internal/homestore/sessionenv.go HookEnvFile: `an earlier file of the same hook is emptied`) |
| D347-29 | `SessionStart` hook messages show after `/clear`; plain text from `mcp_tool` hooks on a prompt reaches Claude; plugin `InstructionsLoaded` hooks run as `-p` starts | HOOKS | applies | changelog only | **unknown**: mcp_tool plain output goes through the same path as a command's stdout, which is context for UserPromptSubmit (internal/hooks/handlers.go, run.go: matching for that part); probes: SessionStart(source clear) message row after `/clear`, a plugin InstructionsLoaded hook under `sxh -p` |
| D347-30 | Typing no longer freezes when a hook's `watchPaths` names a huge folder, or at startup with a very large keybindings file | HOOKS, TUI | applies | changelog only | **adapted**: watches run in the daemon (internal/hooks/run.go, internal/extensions/module/hooks_files.go), not in the TUI's input loop; keybindings are read once at TUI start (not measured with a huge file) |
| D347-31 | Enter pressed at startup no longer accepts the offer to try fullscreen (which restarted and lost the message) | TUI | n.a. | changelog only | **n.a.**: sxh has no startup offer to switch to fullscreen |
| D347-32 | Turns no longer fail after `/effort` or a compaction behind a gateway that drops or rewrites effort; LiteLLM fallback to an older model | API (gateways) | applies | new matcher `Extra inputs\|requires a model that supports per-turn effort`; `x-litellm-version` | **done** (r2-gaps-a): Claude Code 2.1.347's matcher (`messages.N.output_config: Extra inputs` or `requires a model that supports per-turn effort`) gets one retry without the per-turn statements and the per-turn beta, remembered for the provider (internal/providers/anthropic/anthropic.go `perTurnRefusalRE`; TestRefusesPerTurn; captures cc-2.1.351/gateway-400/NOTES.md; commit 12a07d43) |
| D347-33 | Esc while `/ultrareview` starts stops it (or says it couldn't) instead of saying "cancelled" while it ran and billed | CODEREVIEW | n.a. | `Ultrareview cancelled and its cloud session stopped.`, `Ultrareview could not start the cloud session:` (new in 347) | **n.a.**: sxh has no cloud review; `ultra` falls back to a local review (internal/codereview/codereview.go) |
| D347-34 | `/cost` and the status line no longer report a cache miss after Claude asked the advisor (#114031) | USAGE | applies | changelog only | **unknown**: internal/usage/cachestate.go record compares each request's cache read with the previous one; whether an advisor call's usage enters the ledger is not checked; probe: a turn with the advisor tool, then /cost |
| D347-35 | The red "Auto-update failed" line goes once a later update check succeeds | TUI | n.a. | `Auto-update failed` 3/3 hits | **n.a.**: sxh has no auto-updater notice in the TUI |
| D347-36 | Plan mode in `-p` no longer spends turns looking for a tool that isn't there before giving the plan | MODES, HEADLESS | applies | changelog only | **unknown**: probe `sxh -p --permission-mode plan "<task>"`: which plan tools the request carries and whether the model searches for ExitPlanMode |
| D347-37 | `claude purge` no longer says it deletes memory it keeps (a worktree's); warns about what it leaves | CLI | applies | new in 347: `Memory may stay in folders that purge couldn't check`, `Memory may stay for sessions in`, `Memory may stay in the autoMemoryDirectory set in`, `Purge couldn't check that folder's setti…` | **done** (r2-gaps-a): purge says where the memory it keeps lives ("Memory stays in <dir>" / "It belongs to <root>, whose subfolders and worktrees share it." for a worktree or subfolder; "Memory may stay in the autoMemoryDirectory set in <file>"), and the project item no longer claims to delete it (internal/cli/purge_notes.go; TestPurgeWorktreeAndMemoryNotes; captures cc-2.1.351/purge/NOTES.md; commit 47e07749). Not reproduced offline in 2.1.351 and not implemented: "Memory may stay in folders that purge couldn't check", "Memory may stay for sessions in", "Purge couldn't check that folder's settings…" |
| D347-38 | A repository's git hooks keep running after Claude Code makes a worktree when `core.hooksPath` starts with `~` | WORKTREE | applies | changelog only | **matching**: sxh's worktree creation does not write core.hooksPath (it sets it only on its own git calls: `-c core.hooksPath=/dev/null` in internal/plugins/market/fetch.go, internal/codereview/reviewmd.go, internal/mods/nouns) |
| D347-39 | Teammates in tmux/iTerm2 panes no longer leave their team on `←`, `/background`, `/tui`, `/setup-bedrock`, `/setup-vertex` | TEAMS | n.a. | changelog only | **n.a.**: sxh teammates run in-process only (internal/teams/teams.go PaneInProcess) |
| D347-40 | Path lists such as `@./`: Enter or Tab no longer overwrite another word or pick a file with a similar name (Tab on Windows n.a.) | COMP (@ mentions) | applies | changelog only | **done** (probed 2026-12-17, captures cc-2.1.351/probe-tui 28/29): Claude Code keeps `./` in the rows and the inserted mention (`@./alpha.txt `), `@./src/` + Tab keeps listing, and the row goes in with its space even before another word (`@./alpha.txt  tail`). sxh now matches (internal/workspace/mention.go keeps `./`; internal/tui/composer/menu.go); tests TestMentionPathCompletion, TestMentionPathBeforeAnotherWord, workspace mention tests |
| D347-41 | Copied text in fullscreen no longer holds lines from behind the `@` and `/` menus, nor misses words under "Jump to bottom" | TUI (selection) | applies | `Jump to bottom` 1/1 | **done** (probed 2026-12-17, captures cc-2.1.351/probe-tui 23/24): Claude Code copies no transcript line hidden behind the `/` menu, copies the words under "Jump to bottom", and leaves out a reply's "● " and indent. sxh: rows behind the menu cannot be selected (internal/tui/app/mouse.go transRows, view.go menuOver), the row under the pill is copied (DragPointAt, already), the reply gutter is left out (internal/tui/transcript/navigate.go copyGutter); tests TestDragIntoSlashMenuCopiesNothingBehindIt, TestDragUnderJumpPillCopiesTheRow, TestSelectionText. Left as is: Claude Code's copy also holds the menu rows as drawn (screen selection); sxh's selection is of transcript text (owner decision listed in the report) |
| D347-42 | Narrow windows no longer cut file names in `/memory` and the default model in `/model`, nor hide "don't ask again" for Web Search | TUI | applies | changelog only | **done** (probed 2026-12-17, captures cc-2.1.351/probe-tui 07-22): `/model` labels wrap in their column with the ✔ at its end (internal/tui/dialogs/modelpick, TestNarrowLabelsWrap); `/memory` puts a long name's facts under it and shrinks the name column, link wraps (internal/tui/dialogs/ccdlg/list.go, memory.go; TestListNarrowPutsFactsBelow, TestNarrowKeepsNamesAndLink); WebSearch prompt: "Yes, and don't ask again for this tool in this project" and "│ This tool: Web Search" when the long option has fewer than 14 columns to spare, no blank row before the question (internal/tui/dialogs/permission.go narrowThisTool; TestPermissionWebSearchNarrow) |
| D347-43 | Screen reader mode: prompts in background sessions take more than Esc; VoiceOver in macOS Terminal (n.a.) | TUI (a11y) | part | changelog only | **done** (probed 2026-12-17 with `CLAUDE_AX_SCREEN_READER=1`, `--ax-screen-reader` and the setting): Claude Code's banner says "on via env", "on via flag" or "on via settings"; sxh's linear mode (its screen-reader mode, docs/differences-from-cc.md) now says "on via env" or "on via settings" (cmd/sxh/tui.go; tests/tui TestScreenReaderUserSettingAndTurnMarks). "Prompts in background sessions take more than Esc": n.a. in linear mode (no background-session prompt there) |
| D347-44 | `/design-sync` no longer leaves out some fonts, components and docs, or crops some toasts and dialogs | EXT (design-sync) | applies | changelog only (skill files are not plain text in the extract) | **gap**: internal/bundledskills/skills/design-sync is the 2.1.337 copy (internal/bundledskills/artifacts.go); re-copy from 2.1.347 |
| D347-45 | Failed commands no longer blamed on low inodes when the disk doesn't report free inodes (#113387) | SHELL | n.a. | `inodes` 6/6 | **n.a.**: sxh gives no low-disk or inode hint on a failed command |
| D347-46 | Connection failures behind company certificates that limit their IP addresses (name constraints) fixed | NET (TLS) | applies | changelog only | **matching**: Go's crypto/x509 checks IP name constraints (sxh uses the Go TLS stack) |
| D347-47 | Mods: messages a compaction hook removed no longer come back on resume; tool calls from some third-party models no longer lost; claude.ai connectors (n.a.) | MODS | part | changelog only | **unknown**: probes: a mod compaction hook that drops messages, then resume; a mod provider whose model sends tool calls in its own form (internal/mods) |
| D347-48 | macOS: sandboxed commands no longer take minutes to start on network drives with a wildcard `Read` deny rule (2.1.346 regression) | SANDBOX | n.a. | changelog only | **n.a.**: a regression of Claude Code 2.1.346's own macOS sandbox profile |
| D347-49 | Linux: no crash at startup where seccomp blocks `personality` | RUNTIME | n.a. | `personality` 7/7 | **n.a.**: Claude Code's runtime (Bun) calls it; sxh's Go binaries do not |
| D347-50 | `/effort` and `ultrathink` on Bedrock, Google Cloud and the Claude apps gateway: effort change keeps the cache; `ultrathink` runs at xhigh | MODEL, CACHE | part (providers n.a.) | changelog only | **matching** for the parts that apply: ultrathink sets xhigh for the turn (internal/tui/app/cmd_model.go ultrathink, ultrathinkEffort); a per-turn effort is sent as per-turn statements that keep the cache (internal/providers/anthropic/anthropic.go OutputConfig) |
| D347-51 | Reading with telemetry off: Claude opens short @-mentioned PDFs, reads the first 10 pages of long ones, finds up to 500 files at once | TOOLS (Read, Glob), COMP | applies (sxh runs with no flag service) | changelog only (the flag defaults change; no new strings) | **done** (r2-gaps-b, captures cc-2.1.351/r2-gaps-b/pdf-read-2.1.351.txt): Read of a PDF over 10 pages without `pages` returns pages 1-10 as images with `This PDF has N pages. These are pages 1-10. Use the pages parameter…` (internal/tools/builtin/read_pdf.go); the @-mention pdf_reference note drops "Do NOT call Read without the pages parameter…"; an @-mentioned short PDF is named, not attached (`The content of this file is not shown here. Read the file to see it.`, as 2.1.351 offline); Glob lists up to 500 paths (globMaxResults; not observable: Glob is not in Claude Code's list); tests TestReadFilePDF, TestPDFReferenceNote, TestPDFNotShownNote, TestSearchFilesLikeGlob |
| D347-52 | Compaction with telemetry off: Claude is told which skills were cut short so it can load them again | COMPACT, SKILLS | applies | `The text of these skills was cut short or left out to save room:` (346 too, now on by default); new: `[... skill content truncated for compaction. Its Path is a label, not a file. Where the text above names the skill's base directory, the full text is normally in SKILL.md there` | **done** (cc351-behav): skills cut short or left out are listed with 2.1.347's marker (internal/extensions/module/skills.go; skills_budget_test.go; commit a1bd4733) |
| D347-53 | Mouse in fullscreen: scrollbars, panel close buttons and slider arrows easier to click | TUI (mouse) | applies | changelog only | **done** (probed 2026-12-17, captures cc-2.1.351/probe-tui 25/26): Claude Code's slider takes clicks: folded arrows on their cell and the cell either side, full track and labels to the nearest stop; the /diff ✕ on its cell ±1 (sxh: same, Dock.CloseAt). sxh's sliders now take the same clicks (internal/tui/dialogs/ccdlg Slider.Click, scrollspeed and autocompact Click; folded note after two spaces); test TestSliderClick. No transcript scrollbar is drawn by Claude Code or sxh |
| D347-54 | Screen reader mode: headings and quotes say what they are, `/` and `@` say how many suggestions, VoiceOver (n.a.) | TUI (a11y) | part | changelog only | **done** (probed 2026-12-17): in linear mode headings read "heading level N: …", quotes "quoted: …", tables "H: v. H: v.", links "text (url)", code fences dropped (internal/tui/linear/items.go plainMarkdown; TestPlainMarkdownAsScreenReader). The `/` and `@` suggestion counts: n.a. (linear mode has no suggestion list, docs/differences-from-cc.md) |
| D347-55 | (breaking) `CLAUDE_CONFIG_DIR` set: `~/.claude` instructions stop loading | INSTR, CONF | applies | changelog only | **matching** (adapted names): user instructions load from the configuration directory only (internal/instructions/instructions.go userNames in ~/.sxh, replaced by SXH_CONFIG_DIR, internal/sxhhome/home.go); no fallback to ~/.sxh when it is set |
| D347-56 | (breaking) TLS refuses trusted roots and intermediates not marked as a CA, or limited to another use | NET (TLS) | applies | changelog only | **matching**: Go's crypto/x509 refuses a non-CA intermediate and checks extended key usage along the chain |
| D347-57 | (breaking) Bash allow rules such as `Bash(rm *)` no longer cover the command when `xargs` runs it: ask, or refused in `-p` | PERM | applies | changelog only | **done 2026-12-17** (worktree-agent-cc351-perm): stripRuleWrappers; was: **gap**: allow rules match the command with xargs stripped (internal/permissions/rules.go, the Allow path calls stripWrappers; shell.go stripXargs), so `Bash(rm *)` still allows `find . \| xargs rm` |
| D347-58 | (breaking) Agent SDK apps and GitHub Actions: read-only Bash commands with shell syntax (`$`, brackets) need permission | PERM, HEADLESS | applies | changelog only | **matching** (likely): the read-only allow refuses `<>()$\`\|{}&;` in arguments and opaque commands (internal/permissions/readonly.go) in every mode; `[` not in the list — probe `ls [ab]*` under `-p` |
| D347-59 | Plan mode asks more often before it plans when what you want is unclear | MODES (plan) | applies | changelog only (no plan-mode reminder sentence changed) | **done** (probed 2026-12-17, captures cc-2.1.351/probe-tui 05/06): the only difference in the plan-mode reminder was its sentence, now "Ask the user with AskUserQuestion rather than assume what they want." (internal/permissions/modes.go planModeNote; testdata plan-mode-enter.txt, plan-mode-reentry.txt) |
| D347-60 | `$N` after one or two capitals (`ID$1`) stays as written; use `$ARGUMENTS[1]` | EXT (skills, commands) | applies | changelog only (lookbehind not visible in the regex table) | **done** (cc351-behav): `$N` after one or two capitals is left alone (TestNumberedPlaceholdersCC347) |
| D347-61 | `/logout` and `claude auth logout` ask MCP servers to revoke recently used logins | AUTH, MCP | n.a. | `Couldn't revoke the MCP sign-in for .`, `Claude Code asked Anthropic to revoke the new sign-in.` | **n.a.**: sxh has no `/logout` |
| D347-62 | `/code-review` with no target reviews only the current branch of a Graphite or git-town stack | CODEREVIEW | applies | new in 347: `The checked-out branch is one layer of a stack of branches. Review this layer alone. Its diff is \`git diff …`, `A stack merges from the bottom up, so this layer has to work with only the layers below it.`, `The layers below this one are each reviewed on their own. …` | **done** (cc351-behav): git-town and Graphite stacks are detected; the parent branch is the default target with Claude Code's note (internal/codereview/stack.go; stack_test.go). Left: the non-fork (spawn) stack note is a guessed text; the `--comment` stack sentence is not written |
| D347-63 | `/code-review` findings: security and `REVIEW.md` ones are labeled; "Important" is gone | CODEREVIEW | applies | changelog only (the label text was not found as a sentence; `"Important:"` still in the 347 text table) | **done** (cc351-behav): 2.1.351 labels: no label for important, Pre-existing, Nit, Ungraded, Security and REVIEW.md, counts by category; "No important findings." (internal/codereview/forkresult.go; testdata/cc_golden.json) |
| D347-64 | Unexplained 400s behind gateways: retry once, then turn optional API features off until `/clear` | API (gateways) | applies | changelog only | **done** (r2-gaps-a): probe of 2.1.351 (captures cc-2.1.351/gateway-400/NOTES.md): an unexplained 400 is retried once as is, then without context_management, the thinking token count and display, then in the final shape; the heal level that got an answer stays on for the conversation until `/clear` (a new root session id); a heal that failed throughout is not remembered (internal/providers/anthropic/anthropic.go `healed`; TestBlindHealRememberedUntilClear; commit 12a07d43) |
| D347-65 | One more beta header on Bedrock, Google Cloud and Claude apps gateway requests | API | n.a. | changelog only | **n.a.**: providers in the n.a. group; sxh has no Claude apps gateway |
| D347-66 | Wait for a first response on custom base URLs and gateways ends at 5 minutes (was 5 to 6); `CLAUDE_STREAM_IDLE_TIMEOUT_MS` raises it | API (timeouts) | applies | `CLAUDE_STREAM_IDLE_TIMEOUT_MS` 3/3 | **done** (r2-gaps-a): on a base URL other than api.anthropic.com, with no API_TIMEOUT_MS or provider timeout set, the wait for response headers is the stream idle timeout (5 minutes, raised by CLAUDE_STREAM_IDLE_TIMEOUT_MS), and the error names that variable (internal/providers/send.go `FirstResponseWait`; TestFirstResponseWait; commit 818f3fda). The exact rule is not in the bundle's text (bytecode): taken from the changelog |
| D347-67 | Files Claude saves from connectors and the web (signed in to Claude): owner-only on macOS/Linux, marked downloaded | SECURITY | n.a. | changelog only | **n.a.**: tied to a claude.ai sign-in and its connectors |
| D347-68 | `PATH` changed for the new `rm` check (Bazel 8 `--action_env=PATH` note) | SHELL | n.a. until D347-04 | changelog only | **done 2026-12-17** with D347-04 (the guard goes first on PATH); was: **n.a.**: sxh does not change PATH (applies once D347-04's shim lands) |
| D347-69 | Gateway hint header: teammates in tmux/iTerm2 panes send `x-claude-code-request-class: subagent` | API (headers) | part | `x-claude-code-request-class` 1/1 | **n.a.** for panes (in-process teammates only); sxh sends no `x-claude-code-request-class` header at all (no hit in internal/providers) — left to the wire part |
| D347-70 | Mods keep routine lines (loads, reloads) out of the transcript; failures still show | MODS | applies | `This mod is now loaded.` gone in 347 (346=1, 347=0) | **done** (r2-gaps-b): routine load and reload lines go to the debug log only (internal/mods/host/host.go reloaded, specs.go new mods, internal/application/mods_devmods.go); failures still show; tests in internal/mods/host and internal/application/mods_test.go |

## 2.1.348

Status: done (2026-12-17). 104 items: 65 rows, 39 n.a. as a group (Notes).

| ID | Item | Area | Triage | Claude Code evidence | sxh (dev 1eadb1b8) |
|---|---|---|---|---|---|
| D348-01 | `UserPromptSubmit` hook input gets `attachments` (images and documents of the prompt, a file path per image) | EXT (hooks) | applies | changelog only: no schema string for the field (new identifiers `attachments_msgs`, `user_prompt_submit_hooks_shown` only); the field shape needs a live probe (UserPromptSubmit hook dumping stdin, prompt with a pasted image and a PDF, recording stub) | **done** (cc351-behav): UserPromptSubmit input carries `attachments`, with a file path for each image (internal/hooks/hooks.go, extensions/module/hooks.go; TestUserPromptSubmitAttachments; commit 58694165) |
| D348-02 | Fullscreen: `Shift+Left` at an empty prompt shows a cursor to select from; `Ctrl+]` opens the link under it | TERM, TUI | applies | new in 348: keybinding action `selection:openLink` and help rows `select text`, `open the link at the cursor` (347=0) | **done** (cc351-tui): Shift+Left at an empty prompt starts a keyboard cursor in the conversation (internal/tui/transcript/keysel.go `StartKeyCursor`, internal/tui/app/kcursor.go); arrows move, Shift+arrows/Home/End select, Ctrl+C copies, Backspace/Esc leave, typing leaves and types; `ctrl+]` (`selection:openLink`, Selection context) opens the link under the cursor, with Claude Code's `Couldn't open your browser. Open <url> yourself.` notice; the `?` panel rows `shift+← to select text`, `ctrl+] to open the link at the cursor`. outside the cursor `ctrl+]` stays `app:openArtifact` (Global), as in 2.1.351 (owner decision 2026-12-17). Live: captures/cc-2.1.351/tui/sel-*.ansi, shortcuts-help.ansi; tests: TestKeyboardCursor* (app), tests/tui TestKeyboardCursorSelectsAndCopies |
| D348-03 | `CLAUDE_CODE_RESTORE_CONFIG_FROM_BACKUP`: `-p` restores a damaged `~/.claude.json` from its newest good backup instead of exiting | CONF, HEADLESS | applies (`~/.sxh.json`) | new in 348: env name `CLAUDE_CODE_RESTORE_CONFIG_FROM_BACKUP` (347=0), `Could not restore the config file: . Changes made since that backup are lost.`, `… is no longer corrupted, so this run uses it.`, `it is on a network share, so this run uses a backup and doesn't save changes to the file until it's repaired. If later runs can't restore it either, restore it by hand.` | **adapted** (cc351-behav): with `CLAUDE_CODE_RESTORE_CONFIG_FROM_BACKUP`, `-p` restores a damaged `~/.sxh.json` from its newest good backup with Claude Code's lines (internal/sxhhome/restore.go, cmd/sxh/restoreconfig.go; TestRestoreGlobalFromBackup; captures/cc-2.1.351/behav/NOTES.md). Without it sxh carries on instead of exiting (existing adaptation) |
| D348-04 | `-p` warns on stderr when it continues although a managed hook couldn't run, timed out or returned invalid JSON | EXT (hooks), HEADLESS | applies (managed-scope hooks) | changelog only (no new warning text found next to the managed-hook strings) | **done** (r2-gaps-b; not observable: a managed hook needs /etc/claude-code; the wording is sxh's own): hook.executed carries `failed` and `invalid_json` (feature `hook_failure_kinds`, docs/protocol/extensions.md); `-p` prints once per hook on stderr `Warning: a managed <Event> hook (<command>) timed out|could not run|returned invalid JSON; continuing without it.` (cmd/sxh/headless.go managedHookWarning); test TestManagedHookWarning |
| D348-05 | Screen reader mode: a note field on permission prompts (select an option, then Tab) | TUI (a11y) | applies | new in 348: `To add a note, select `, `You can add a note to option `, ` doesn't take a note.` (all 347=0) | **done** (probed 2026-12-17 in Claude Code's screen-reader mode): select 1 or N then Tab adds a note ("To add a note, select 1 or N, then Tab.", "Option K doesn't take a note.", "Enter text for option K (…), or Escape for the list."); a plain No stops the turn ("Interrupted · What should Claude do instead?"). sxh's linear prompt now does both (internal/tui/linear/prompt.go, cmd/sxh/linear.go Cancel); tests TestLinearApprovalNote, kinds_test No cases |
| D348-06 | HTTP MCP servers no longer lose their tools after a short network loss (regression in 2.1.347) | MCP | applies (defect check) | changelog only (regression of 347 code) | **matching** (defect absent): the pool reconnects with backoff and lists the tools again on connect (internal/mcp/pool.go `connect`, `backoff`, `failLocked`); no test of a short outage on HTTP |
| D348-07 | Messages no longer all fail behind a gateway that refuses a new beta header with a 403 naming it (regression in 2.1.347) | API (wire) | applies | changelog only for the fix (`beta_header_refused`, `betasDroppedInPlainMode` already in 347); 2.1.347 added betas such as `tool-call-token-2026-12-09`, `message-threads-2026-12-01`, `dangerous-tool-use-2026-10-15` (absent in 346) | **done** (cc351-wire): a 403 naming a beta also drops it and retries once (betas.go refuseBetas; TestRefusedBetaWith403IsDropped) |
| D348-08 | Claude no longer restarts a background command, agent, monitor or MCP call you had stopped, after a restart or reopen | BG | applies (defect check) | `restore_if_stopped` exists in 347 and 348 (2 each); changelog only | **matching** (defect absent): jobs a previous daemon left running are marked stopped, never restarted (internal/application/shell_jobs.go `recoverJobs`); only turns cut by a daemon crash resume (internal/application/resume.go); a stopped run is terminal |
| D348-09 | Usage limit message no longer repeats each time a background notice wakes Claude at the limit | SESS (rate limit) | applies | changelog only | **done** (probed 2026-12-17, captures cc-2.1.351/probe-tui 01-03): with an API key Claude Code repeats the 429 error for each notice, as sxh does; the subscription usage-limit message cannot be observed offline (needs a claude.ai account). Found and fixed: sxh added "Resend your message to try again" after a notice's failed turn, Claude Code only after a user prompt (internal/tui/app/error_placeholder.go; TestErrorPlaceholderNotForNotices) |
| D348-10 | Messages typed during `/compact` or a `!` command are sent as one turn, not one per message | SESS (queue) | applies | changelog only | **matching**: queued user prompts are folded into the turn that starts (internal/application/actors.go `drainQueue`, `midTurnEligible`); no test that drives `/compact` or `!` with several queued prompts |
| D348-11 | Claude no longer removes passwords and codes from auto memory you asked it to keep (sessions started on 2.1.341–2.1.346) | MEM | n.a. (defect absent) | `checkAndStripMemoryText`, `makeMemoryRefusalError` (Claude Code's memory secret check, present in 347 and 348) | **n.a.**: sxh has no secret check on memory writes (internal/memory, internal/application/memory.go); nothing is stripped |
| D348-12 | Auto mode no longer blocks steps of a plan you just approved | PERM (auto) | applies | changelog only (`plan_classifier_backed` and `User has approved your plan. You can now start coding.` are in 347 and 348) | **done** (cc351-wire): decline feedback, AskUserQuestion answers and the plan approval are `user` lines of the transcript (automode.go userAnswer; the Input section of internal/permissions/automode/prompt.go says so) |
| D348-13 | Auto mode no longer refuses the first edit to `package.json` because PreToolUse/PermissionRequest hooks mention it (regression in 2.1.346) | PERM (auto) | applies (defect check) | changelog only | **matching** (defect absent): hook configuration is never given to the classifier nor used to mark files protected (internal/permissions/automode/prompt.go, internal/permissions/protected.go) |
| D348-14 | Auto mode no longer refuses some Bash commands that delete nothing as dangerous removals | PERM (auto) | applies (defect check) | `…so it can't rule out a dangerous removal` (347 and 348); changelog only for the fix | **matching** (defect absent): the critical-removal check looks only at `rm`/`rmdir` argv (internal/permissions/shell.go `CriticalRemoval`, `criticalTarget`); an unparsed command is not taken for a removal |
| D348-15 | Claude no longer waits forever when told to continue only after a background subagent completes | AGENT, BG | applies (defect check) | changelog only | **matching**: a background subagent's end queues a task notification that starts a turn (internal/application/midturn.go `isTaskNotice`, actors.go `drainQueue`); no test of a turn that ends to wait |
| D348-16 | Auto mode behind a gateway no longer sends a message up to 13 times on an unexplained 400/422 later in a session (regression in 2.1.347) | API (retries) | applies (defect check) | changelog only | **matching** (bounded): the blind heals of an unexplained 400 stop after Claude Code 2.1.339's six sends, and every targeted recovery retries once (internal/providers/anthropic/anthropic.go `blindHeal.next`, the replayed-thinking probe `thinkingProbe`); the safeguards field is dropped once refused (`refusesSafeguards`) |
| D348-17 | A slow commit or push is no longer moved to the background when a subagent reports back (a failing commit hook could erase later edits) | BG, AGENT | applies | changelog only | **done** (r2-gaps-a): a message to a running subagent or a subagent's report never moves a running `git commit` or `git push` (with -C/-c/option prefixes, in a pipeline or chain) to the background; other moves are unchanged (internal/procs/gitcommit.go, foreground.go `ErrKeepsForeground`; TestCommitsOrPushes, TestAgentMoveKeepsCommitInForeground; commit 39e0a6d1). Claude Code's exact predicate is in bytecode: best match of the changelog |
| D348-18 | Resumed sessions outside auto mode no longer fail with a 400 at every message when a non-Claude model behind a gateway needs its earlier thinking (regression in 2.1.347) | API (thinking) | applies (defect check) | changelog only | **matching**: the replayed-thinking probe sends the same request again, then without thinking, and remembers the outcome per conversation and model (internal/providers/anthropic/anthropic.go `thinkingProbe`, `probesThinking`), whatever the permission mode |
| D348-19 | A session resumed right after a compaction no longer overwrites its earlier file backups (rewind restored the wrong text) | SESS (rewind) | applies (defect check) | changelog only (`FileHistory: refusing to copy backups on restore …`, `No need to copy file history for resuming with same session id` unchanged 347→348) | **matching** (defect absent): snapshots are SQLite rows of the session (internal/storage/sqlite/snapshots.go `INSERT INTO file_snapshots`); a resume copies no backup files |
| D348-20 | Claude can no longer overwrite a notebook it hadn't seen (or any file on older models) after you stopped it while it was reading | TOOL (Read/Write) | applies | changelog only | **done** (r2-gaps-a): a Read whose call was stopped while reading records nothing (and restores the previous record), so the write guard still refuses an unseen file (internal/tools/builtin/read.go `undoIfStopped`, filestate.go `unset`; TestStoppedReadRecordsNothing; commit 62e2ad9f). Not probed live (needs a stop during a large read) |
| D348-21 | Claude Code no longer signs you out of `gh` (2.103+) by stopping a `gh` call while it renews the token | EXT (gh) | applies (sxh's own `gh` calls) | changelog only | **done** (r2-gaps-a): sxh's own `gh` calls (footer PR status, autofix, PR watcher, auto-mode setup) are never killed when their caller stops: the caller stops waiting and gh finishes; a gh still running 5 minutes later gets SIGTERM, never SIGKILL (internal/ghproc; TestStoppedWaitLeavesProcessRunning, TestOutput, TestGraceThenTerm; commit f61db14b). Claude Code's mechanism is in bytecode; the 5-minute grace is sxh's choice |
| D348-22 | A rename or automatic title no longer reverts to the old name; background sessions are not renamed after their first turn | SESS (titles) | applies | changelog only | **matching**: a generated title never replaces a user's name or an earlier name, checked in the session actor (internal/application/actors.go `update`, `AutoName`), and only interactive sessions are titled (internal/application/session_title.go); no race test |
| D348-23 | Fullscreen: mouse movement on a slow link no longer interrupts Claude or types `35;61;29M` into the prompt | TERM | applies | changelog only | **done** (probed 2026-12-17, captures cc-2.1.351/probe-tui 27): Claude Code drops a mouse report split across reads whatever the gap (0.15-1.5 s), also one cut right after its escape; sxh typed "29M" into the prompt (Bubble Tea's 50 ms escape timeout). sxh now drops the pieces (internal/tui/app/mousetail.go; TestSplitMouseReportIsDropped). A report cut right after its escape still reaches sxh as an Esc key first (it may interrupt a turn): Bubble Tea gives no hold of a lone escape |
| D348-24 | Tall tables no longer lose or repeat text in scrollback outside fullscreen when their widths change while streaming | TUI (render) | n.a. | changelog only | **n.a.**: sxh only has the fullscreen renderer (docs/differences-from-cc.md, `/tui classic`) |
| D348-25 | Undo (`Ctrl+_`) no longer removes typed text along with a paste, completion or history pick, works after a dialog, and can restore a draft replaced by a sent recalled prompt | COMP | applies | changelog only | **done** (probed 2026-12-17): a paste and a completion are separate undo steps (matching); a history pick is undone in one step back to the draft, an edit inside a recalled prompt keeps browsing, and undo after sending a recalled prompt restores the replaced draft (internal/tui/composer/composer.go; undo348_test.go). Claude Code groups typed text by time and words; sxh undoes typing by its own steps (not changed) |
| D348-26 | A half-written prompt is no longer lost after `↑` then a dialog or `Ctrl+O`; `↑` brings back a stopped prompt with its image | COMP | applies | changelog only | **matching** (probed 2026-12-17): `↑`, a dialog (Alt+P), Esc, `↓` gives the draft back in both; a stopped prompt with an image comes back with `↑` with its chip and image in both. With `Ctrl+O` Claude Code ends the browse (draft back with Ctrl+_), sxh keeps browsing (draft back with `↓`): the draft is kept either way |
| D348-27 | A stashed `!` or `/` command no longer comes back by itself and runs with the next line; it waits for `Ctrl+S` | COMP | applies | changelog only | **matching**: the stash comes back only on `Ctrl+S` at an empty draft, never by itself (internal/tui/composer/stash.go) |
| D348-28 | No stray space when a new line follows a pasted image (#91929) | COMP | applies | changelog only | **done** (cc351-tui): a new line typed right after an image chip drops the chip's trailing space (internal/tui/composer/images.go `dropChipSpace`; TestNewlineAfterImageNoStraySpace); not probed live (no image clipboard in the offline harness) |
| D348-29 | Marketplace updates no longer delete your own unpushed changes in its folder; they go to `~/.claude/plugins/.trash` for a while | EXT (plugins) | applies | changelog only (`plugins/.trash` already in 347) | **done** (cc351-behav): a marketplace update moves a clone with uncommitted edits or unpushed commits (or a folder that is not a clone) to `plugins/.trash/<name>-<ms>`, kept 30 days, then clones again (internal/plugins/market/trash.go; TestMarketplaceUpdateKeepsLocalChanges; commit 8fd15f0c) |
| D348-30 | Automatic plugin updates no longer replace a working plugin with one whose npm packages could not be installed | EXT (plugins) | applies | changelog only | **matching**: an update fetches the new copy first (npm sources with `npm install --ignore-scripts` into a temporary folder) and returns on any failure before the installed copy is touched (internal/plugins/market/ops.go `Update` → `fetchPlugin`, line 418) |
| D348-31 | Custom agents, commands and output styles in `~/.claude` no longer disappear when reloading them takes over 3 s | EXT | applies (defect check) | changelog only | **matching** (defect absent): the 3 s value is only how stale a snapshot may be; a slow read is waited for, not cut (internal/extensions/module/module.go `snapshotTTL`) |
| D348-32 | No "No transcript found for agent ID" when Claude messages an earlier subagent after `/branch` or a copy to another account | AGENT | applies (`/branch`) | changelog only (`No transcript found for agent ID` in 347 and 348) | **unknown**: `session.fork` copies the conversation but not the subagent runs (internal/history/rewind.go `Fork`), and SendMessage resolves the recipient through the run's parent (internal/application/messaging.go); probe: start a background agent, `/branch`, SendMessage to its id |
| D348-33 | Some workflows no longer fail at once with "parallel() expects an array of functions, not promises" | WF | applies (tool description) | new in 348 in the Workflow tool description, after the canonical pattern: `// parallel() takes functions, not promises: await parallel(items.map(x => () => agent(...)))` (347=0); the error text is unchanged | **matching** (probed 2026-12-17): the line is in the Workflow description (internal/tools/ccdefs/tools.json, commit 9e79748f) |
| D348-34 | Subagents get the new folder's `CLAUDE.md` after `/cd`; `InstructionsLoaded` hooks fire for that folder's `CLAUDE.md`, `AGENTS.md` and rules | MEM, EXT (hooks), AGENT | applies | changelog only | **matching**: subagents start from the parent's current `WorkspacePath` (internal/application/agents.go:1311), which `/cd` updates (session_move.go); instruction files are read per model call and InstructionsLoaded fires once per new path (internal/application/workspace.go:1464, internal/extensions/module/hooks.go `onInstructionsLoaded`) |
| D348-35 | Bash no longer runs in the wrong folder when a shell startup file such as `.bash_profile` changes directory | TOOL (Bash) | applies (defect check) | changelog only | **matching** (defect absent): startup files are read once into a snapshot (functions, aliases, options; `PWD`/`OLDPWD` left out), and each command sources the snapshot, not the startup files, in its own directory (internal/shellenv/snapshot.go, shell.go `Argv`, cwd.go `Prepare`) |
| D348-36 | A symlinked `.git/hooks` or settings file is no longer deleted after a sandboxed command; it is renamed and Claude says so | SANDBOX | applies | changelog only | **done** (r2-gaps-a): a link, file or non-empty entry found at a guard place after a sandboxed command is renamed to `.<name>.sxh-sandbox-quarantine-<12 hex>` (Claude Code's `.claude-sandbox-quarantine-` pattern), an empty guard folder is removed, and the tool result tells the model (Claude Code's notice, with sxh's name) (internal/sandbox/sandbox.go `RemoveGuards`, `QuarantineNote`; internal/application/shell.go; TestRemoveGuardsRenamesLinksAndFiles; commit bd02ac89) |
| D348-37 | Stopping a status line, hook or shell command no longer kills an unrelated process that got the same PID | EXEC | applies | changelog only | **done** (r2-gaps-a): a process group is recorded with its leader's start time; a group whose id now belongs to another process (other start time, that process leads the group) is never signalled; a hook that has just exited is not killed (internal/execution/owngroup.go `Group`; process.go, pty.go, internal/hooks/exec.go, internal/mcp/stdio.go, internal/shellenv/snapshot.go, internal/mods/nouns/process.go, internal/procs; TestGroupReusedIsNotSignalled, TestGroupNotLeaderIsNotReuse; commit ffd2a1b8) |
| D348-38 | Connectors no longer end up with no tools when their server refused a setup message | MCP | applies (MCP servers) | changelog only | **done** (r2-gaps-b): a refused `notifications/initialized` (an HTTP status other than 401/403) no longer fails the connection (internal/mcp/client.go initialize); test TestInitializedRefusedKeepsTools |
| D348-39 | A claude.ai connector is no longer hidden by an unsigned plugin MCP server at the same address | MCP | n.a. | changelog only | **n.a.**: sxh offers no claude.ai connectors (docs/differences-from-cc.md, MCP section) |
| D348-40 | MCP forms: not cancelled after a sign-in or reconnect; the first closes when the server cancels it; HTTP tool calls do not time out after 60 s while one is open | MCP (elicitation) | applies | changelog only | **done** (r2-gaps-b): while a form is open the HTTP request timer and the tool idle limit pause (internal/mcp/http.go doWithin, client.go forms); a restart after a sign-in or reconnect hands the open form to the new client (Client.HandOff, pool.go Restart); tests TestOpenFormPausesIdleLimit, TestOpenFormPausesRequestTimeout, TestFormSurvivesHandOff |
| D348-41 | `CLAUDE_CODE_MAX_TOOL_USE_CONCURRENCY` limits how many of a reply's tool calls run at once | TOOL (runtime) | applies (defect check) | changelog only | **matching**: one slot channel per turn sized by the variable (1–10, default 10), taken by every call while it runs (internal/runtime/agent/toolslots.go `MaxToolConcurrency`; `SXH_MAX_TOOL_USE_CONCURRENCY` with the Claude Code name as alias, internal/envx/envx.go:117) |
| D348-42 | The Read tool no longer shows garbled text for UTF-16 files without a byte-order mark | TOOL (Read) | applies | changelog only (encoding labels `utf32le`, `utf16`, `not_utf8nul` present in 347 and 348) | **done** (cc351-wire): BOM-less UTF-16LE is decoded with the NUL note; UTF-16BE is not (probe of 2.1.351); 2.1.351 not-UTF-8 and notice texts (read.go looksUTF16LE; TestRead cases) |
| D348-43 | `/code-review <number>` reviews that pull request, not the checked-out branch, in cloud sessions with a newer `gh` | CMD (/code-review) | n.a. (cloud sessions) | changelog only | **n.a.**: the defect is in cloud sessions; sxh's `/code-review <number>` reads the target through its own prompt (internal/codereview/target.go) |
| D348-44 | `/permissions` and `/config` no longer say a change was made when the settings file couldn't be written | CMD, CONF | applies | changelog only | **matching**: a failed write is reported, not announced as done: `/config` shows the toast `<setting> applied for this session, not saved: <error>` (internal/tui/app/prefs.go `setPrefsThen`), `/permissions` passes the error of `settings.update`/`permission.rules.add` back (internal/tui/app/cmd_permissions.go `ruleEdit`, `ruleEditMsg.err`); the `/config` close record with a failed write not checked |
| D348-45 | `claude purge` warns about transcripts of git worktrees outside the project folder | CLI (purge) | applies (`sxh purge`) | new in 348: `Transcripts may stay for any git worktrees outside the project folder, even removed ones. Run \`claude purge <path>\` for each.`, `Git's worktree list can be wrong or miss some worktrees, such as removed ones.`, `Check that each path belongs to this project, then run \`claude purge <path>\`.` (347=0) | **done** (r2-gaps-a): live probe of 2.1.351 (captures cc-2.1.351/purge/NOTES.md): subfolders and worktrees inside the project are purged with it; outside worktrees with transcripts are named ("Transcripts stay for sessions in …", "Git's worktree list can be wrong…", "Check that each path belongs to this project, then run `sxh purge <path>`."), otherwise the generic "Transcripts may stay for any git worktrees outside the project folder, even removed ones." line (internal/cli/purge.go, purge_notes.go; TestPurgeWorktreeAndMemoryNotes; commit 47e07749) |
| D348-46 | Claude in Chrome setup no longer waits forever; `/chrome` detects the extension on macOS 27 | EXT (Chrome) | n.a. | changelog only | **n.a.**: no Claude in Chrome in sxh (owner decision, docs/differences-from-cc.md "no Chrome"; `/chrome` is in the unknown-command list, internal/tui/app/cmd_unknown.go:46) |
| D348-47 | An unknown command no longer starts shells until memory runs out on Fedora without `gettext` | TOOL (Bash) | applies (defect check) | changelog only | **matching** (defect absent): the shell snapshot leaves `command_not_found_handle` (bash) and `command_not_found_handler` (zsh) out (internal/shellenv/snapshot.go:379–401) |
| D348-48 | Screen reader mode: links in Claude's replies show their address | TUI (a11y) | applies | changelog only | **matching**: linear (screen reader) mode prints replies as written, so `[text](url)` keeps its address (internal/tui/linear/items.go `plainMarkdown`) |
| D348-49 | The folder trust prompt shows the security guide's address in screen reader mode and in Terminal.app | TUI (trust) | applies | changelog only (`Security guide: https://code.claude.com/docs/en/security` present in 347 and 348) | **done** (cc351-tui, owner decision): the trust dialog shows `Files here can run code and change settings without asking. Security guide: https://code.claude.com/docs/en/security` (one line when it fits in width-2, else the link on its own line; below 64 columns only `Security guide`), and `No, exit` is first; /cd shows both, /add-dir and worktree trust the guide only (internal/tui/dialogs/trust.go `FilesGuide`, `SecurityGuide`). Live: captures/cc-2.1.351/tui/trust-hooks-{120,64,58}.ansi, cd-trust-120.ansi, add-dir-trust-120.ansi; tests: dialogs goldens, tests/tui TestFirstRunWithoutProvider |
| D348-50 | Screen reader mode: the timers on shell and agent pages in `/tasks` no longer redraw every second | TUI (a11y) | applies | changelog only | **matching**: linear mode is append-only and writes each line once, with no redraws (internal/tui/linear/linear.go package doc) |
| D348-51 | Screen reader mode: Ctrl+Backspace, Option+Delete and Ctrl+W delete a word in menu text fields | TUI (a11y) | applies | changelog only | **adapted**: linear mode reads whole lines from the terminal, so word deletion is the terminal line editor's (Ctrl+W); no menu text fields of its own (internal/tui/linear, cmd/sxh driver) |
| D348-52 | Screen magnifiers follow the selected row in `/diff` and plugin panes: with `CLAUDE_CODE_ACCESSIBILITY=1` the cursor moves to that row | TUI (a11y) | applies | changelog only | **adapted**: sxh turns `CLAUDE_CODE_ACCESSIBILITY`/`SXH_ACCESSIBILITY` into linear mode (internal/tui/term/caps.go:89), which has no `/diff` or plugin panes; in fullscreen the hidden cursor is parked only on the prompt caret (internal/tui/app/caret_cursor.go) |
| D348-53 | Linux: `pkill -f` no longer ends the Bash command that ran it; `pgrep -f` no longer finds that command's own shell | TOOL (Bash) | applies | changelog only (Claude Code's snapshot shadows `pkill` (`# Shadow pkill to refuse patterns matching the CLI process`) and `pgrep`/`pidwait` (`… to leave their own ancestors out of the results`), both already in 347) | **done** (r2-gaps-a): on Linux the shell snapshot defines `pgrep`, `pidwait` and `pkill` as Claude Code's: `--ignore-ancestors` when procps offers it, so they leave the command's own shell out; pkill also skips sxh's own processes ("pkill: skipped PID N to keep sxh running.", Claude Code's text) (internal/shellenv/procshadow.go; TestProcShadowsLeaveTheCommandsShell, TestProcShadowsSkipSxh; commit 3d290bd1) |
| D348-54 | Linux: `~/.claude.json` is saved, and first-run setup does not repeat, when the file is writable but its folder is read-only | CONF | applies (`~/.sxh.json`) | changelog only | **done** (r2-gaps-a): strace of 2.1.351 (captures cc-2.1.351/config-save/NOTES.md): the lock (`mkdir .claude.json.lock`) is skipped when the folder refuses it, and a refused temporary file falls back to rewriting the file in place; sxh's `~/.sxh.json` saves do the same, so first-run setup is not repeated (internal/sxhhome/global.go `writeGlobalFile`; TestUpdateGlobalReadOnlyFolder; commit a38fdd23) |
| D348-55 | Better contrast of gray text, and of coloured words in the light themes | TUI (theme) | applies | bundle: the theme colour literals changed 347→348 (67 `rgb(…)` lines of the sorted list differ, e.g. `rgb(153,153,153)` and `rgb(102,102,102)` gone, `rgb(168,168,168)` new; light colours such as `rgb(0,102,153)` replaced by darker `rgb(0,76,128)`-type values) | **done** (cc351-tui): palettes re-measured live in 2.1.351 (/theme picker, footer modes, `!` mode, an API error): dark Subtle 248 (rgb(168,168,168)), light Subtle 59, Suggestion 63, Success 29, Error 125, Warning 94, mode colours; daltonized variants likewise (internal/tui/theme/builtins.go, comments cite the rgb values). Live: captures/cc-2.1.351/tui/theme-picker-*.ansi, theme-footer-*.ansi |
| D348-56 | After auto mode blocks a command, commands with pipes or `&&` can be allowed for the session, not just once | PERM (auto) | applies | changelog only | **unknown**: sxh's blocked-call approval in `/permissions` adds no rule and approves a retry of the exact calls (internal/application/permission_retry.go `PermissionBlockedRetry`); whether Claude Code 2.1.348's prompt is that tab or a dialog shown at the block needs a live probe (auto mode, a blocked `a | b` command, read the offered answers) |
| D348-57 | `-p` and `dontAsk`: when a rule allows a program but not through `xargs`, Claude runs the program directly instead of giving up | PERM, HEADLESS | applies (model-visible) | new in 348: `Permission rules already allow <program>, but not through xargs. Run <program> itself instead, with each file's path written out (no wildcards, braces or $(...)).` and `Not a simple read-only command: xargs could run a different program` (347=0) | **done 2026-12-17** (worktree-agent-cc351-perm): Verdict.XargsHint, internal/permissions/xargs.go; was: **gap**: sxh still lets a rule cover a program run through `xargs` (internal/permissions/shell.go `stripXargs`, the 2.1.347 change is not made) and has no denial text telling Claude to run the program itself |
| D348-58 | `/code-review` on Opus 5.5 and Fable below max effort looks for missed bugs and hides minor findings; `--include-nits`/`--include-pre-existing` show them | CMD (/code-review) | applies | new in 348 in the skill description: ` On Fable and on Opus 5.5 or later, at every level but max, nits and bugs that predate the change are left out unless you pass --include-nits or --include-pre-existing.` (347=0) | **done** (cc351-behav): on Fable and Opus ≥ 5.5 in terminal sessions below max, nits and pre-existing findings are filtered after a second look unless the flags are given; the description has the sentence (internal/codereview/secondlook.go; TestCodeReviewSecondLook, secondlook_test.go; captures/cc-2.1.351/code-review; commit 251e0de8) |
| D348-59 | Auto memory: `MEMORY.md` is no longer presented as instructions to follow exactly | MEM, PROMPT | applies (model-visible) | new in 348: `Each line's leading "> " was added here: leave it out of edits to the file.` (347=0); the separate heading `Auto-memory is shown below.` (already in 347); a live Claude Code session of this week (2.1.348 or later) shows MEMORY.md in its own block, after `Auto-memory is shown below.`, with every line quoted `> ` | **done** (cc351-wire): MEMORY.md in its own `Auto-memory is shown below.` block with `> ` line prefixes (internal/ccprompt/context.go AutoMemory; golden user-context-automemory.txt, memory_l3_test.go) |
| D348-60 | VS Code and `-p` stop before a Claude-plan chat continues on a Console API key (`--fork-session` or `--allow-account-switch` to go on) | HEADLESS, account | n.a. | changelog only (`--allow-account-switch` already in 347) | **n.a.**: sxh has no claude.ai login, so no plan chat exists (docs/differences-from-cc.md:261); the API-key switch guard on `-p --resume` exists (internal/application/keyfp.go, configure.go:353) |
| D348-61 | Signing out in a container that mounts `.credentials.json` also signs out the host and erases its plugin secrets | account | n.a. | changelog only | **n.a.**: sxh has no claude.ai sign-in |
| D348-62 | `-p` and piped runs: `!` shell lines in skills and commands that use piped arguments beyond one plain word are left for Claude to run | EXT (skills), HEADLESS | applies | new in 348: `[shell command not run: it reads arguments that were piped in, so someone else may have written them. If you need this output, run the command with the shell tool, with the arguments quoted as plain text. Where a placeholder stands outside quotes, keep each argument a separate shell word.`, ` didn't run a shell command that reads piped text. To run it, pipe nothing in and type only arguments you trust in the prompt: claude -p "` (347=0) | **done** (cc351-behav): in `-p` and piped runs, `!` lines reading piped arguments stay unrun with Claude Code's placeholder (cmd/sxh/printcmds.go, internal/extensions/commands.go; TestPipedShellExpansion, TestRenderLinkPipedArguments). Difference left: Claude Code checks permissions first, sxh checks the piped source first (order of two refusals; owner note) |
| D348-63 | Diff views in sandboxed, cloud and Remote Control sessions show no content for files changed by the repository's git filters | DIFF | n.a. | changelog only | **n.a.**: those sessions are Claude Code's cloud and self-hosted kinds; sxh's `/diff` runs git locally |
| D348-64 | Artifact tool publishes up to 23 MiB (from 16 MiB for pages and text, 15 MiB for others) | TOOL (Artifact) | applies (adapted) | changelog only (no `23 MiB` string; the limit is the server's) | **adapted**: sxh publishes to its own page store, capped at 64 MiB (internal/artifacts/store.go:53; owner decision in docs/differences-from-cc.md "Artifact") |
| D348-65 | Mods: `ui.offer` also fires before a prompt suggestion is generated (a mod can decline it); `place: "toast"` matches toasts only | MODS | applies | changelog only (the hooks-module `.d.ts` is not in the string extract) | **done** (r2-gaps-b; changelog only): `mods.ui_event` kind `offer` raises `ui.offer` (internal/mods/render/render.go; a failing hook passes it); the TUI raises it before it asks for a prompt suggestion, `{kind: "hint", place: "prompt", id: "prompt-suggestion"}` (sxh's names: Claude Code's are not in its strings), and asks for none on `isShown: false` (internal/tui/app/suggest.go); sxh shows no upsell toasts, so none is raised with `place: "toast"`; docs/protocol/mods.md, docs/mods/api-surface.md, claude-code.d.ts; tests TestUIOffer, TestPromptSuggestionOffer |

## 2.1.349, 2.1.350 and 2.1.351

Agent cl349, 2026-12-17. Every item of "## 2.1.349" in
[changelog/2.1.347-2.1.351.md](changelog/2.1.347-2.1.351.md) (87 items),
plus the two one-line sections 2.1.350 and 2.1.351. Bundle evidence: the
2.1.349 binary against the 2.1.348 binary (counts are occurrences in the
binary, `348=… 349=…`, taken with `grep -a -F -o` because the extracts
`bundle-2.1.348.js`/`bundle-2.1.349.js` were not yet written when this ran;
the strings are the same printable runs). sxh measured on dev 1eadb1b8.

| ID | Item | Area | Triage | Claude Code evidence | sxh (dev 1eadb1b8) |
|---|---|---|---|---|---|
| D349-01 | MCP event subscriptions: opt-in beta on Pro, Max and Ultra | MCP | part (the feature exists since 2.1.346; only its gating changed) | The McpEvents texts are unchanged from 348 (`MCP events` 348=24 349=24, `disableMcpEvents` 2/2). New in 349: `Subscribe to MCP` (348=0 349=1, the start of a short label beside `MCP events turned off`); the opt-in is a server-side gate (no new setting key, no new `/config` row string found). The approval-card refusal `The server, the event, the arguments or the description holds text that a card may not show as it is, such as line breaks, curly quotes, runs of spaces, marks of no width, what looks like a token or a description of over …` is already in 348 (cl348's range) | **adapted** (owner decision OWN-043, docs/differences-from-cc.md "MCP events"): on with every provider and plan unless managed `disableMcpEvents: true`; no opt-in step (internal/extensions/module/mcp_events.go; TestMcpEventsDisabledByManagedSettings). Side finding: sxh has only the one-line length refusal `eventsCardTooLong` (mcp_events.go:123), not the 348 "text that a card may not show" refusal (to be recorded by cl348) |
| D349-02 | Claude Platform: built-in plugin that searches the Claude API docs (Pro, Max, Ultra, interactive) | EXT (plugins) | n.a. (subscriber plans) | `claude-platform` 348=7 349=8; the plugin and its flag texts (`claude-platform: its feature flag or the login changed whether it is offered`) are already in 348; 349 adds `claude-platform: whether it is offered changed` / `not offered now` and the reload note `no plugin reload is set up for this session, restart Claude Code to apply it` | **n.a.**: offered only to claude.ai Pro/Max/Ultra logins, which sxh does not have (internal/tui/app/cmd_unknown.go lists the other subscriber services). sxh's bundled `claude-api` skill (internal/bundledskills/reference.go) is the nearest counterpart |
| D349-03 | Sign-in prompt when an MCP server or claude.ai connector asks for authentication during a tool call | MCP, TUI | applies (MCP servers; connectors n.a.) | New in 349: `Sign in to "` … `" needs you to sign in to use this tool. Sign in now?` (348=0 349=1), `If it doesn't open, run /mcp to sign back in; its sign-in screen shows the link.`; the step-up texts (`" needs additional permissions for this tool (it asked for the scope "`, `Re-authenticate now?`, `The tool call fails with the permission error; other tools keep working`) already in 348 | **matching, layout inferred** (2026-12-17; not captured: live 2.1.351 with a revoked OAuth grant showed no prompt, only `Error: MCP server "auth" needs you to sign in again (run /mcp to re-authenticate)`, likely a server-side flag): a call refused for want of a sign-in asks (elicitation url mode, purpose `sign_in`, internal/extensions/module/mcp_signin.go); the TUI draws `Sign in to "<server>"`, `"<server>" needs you to sign in to use this tool. Sign in now?` and `If it doesn't open, run /mcp to sign back in; its sign-in screen shows the link.` without the address, opens the page on Accept, and the call runs again once signed in; declined, the captured error text; feature `mcp_sign_in_prompt`; tests: internal/extensions/module/mcp_signin_e2e_test.go, internal/tui/app/ext10_elicitation_test.go, tests/tui/mcp_signin_test.go; capture steps: captures/cc-2.1.351/tui/NOTES.md |
| D349-04 | `CLAUDE_CODE_WEB_SEARCH_MODEL` chooses the model that runs web searches | WEB, ENV | applies | `CLAUDE_CODE_WEB_SEARCH_MODEL` 348=0 349=2 (env-name list; `Ignoring CLAUDE_CODE_WEB_SEARCH_MODEL because ` + a reason such as `isn't allowed by your organization's model settings`) | **done** (cc351-behav): `CLAUDE_CODE_WEB_SEARCH_MODEL` chooses the search model when `web.search.model` is unset; a model the settings refuse is ignored with Claude Code's warning in the log (internal/application/web.go envSearchModel; TestEnvWebSearchModel; commit 4977bc0d) |
| D349-05 | Bash commands over 10,000 characters blocked or asked about because a quoted heredoc mentions a `deny`/`ask` command (regression 2.1.347) | PERM | applies | changelog only (the over-10,000 fallback is code, no distinctive string) | **done 2026-12-17** (worktree-agent-cc351-perm): parseShell skips here-document bodies; was: **gap** (code reading, at any length): `parseShell` marks `<<` Opaque but goes on splitting the here-document body on newlines into segments (internal/permissions/shell.go:219), and `ruleMatches` applies an ask/deny rule when any segment matches (internal/permissions/rules.go:451-460), so a commit message that mentions a denied command asks or is denied. A TestShellRuleForms case with `git commit -F - <<'EOF'\nrm -rf x\nEOF` against `Bash(rm -rf *)` deny would settle it |
| D349-06 | `$PWD` in double-quoted shell aliases expanded to `/` with the sandbox on; now an empty folder (regression 2.1.348) | sandbox, shell | part | changelog only (348's `/` came from where the snapshot ran) | **adapted**: sxh captures the shell snapshot with the working folder set to the home folder (internal/shellenv/snapshot.go:476 `cmd.Dir = s.opts.Home`), sandbox or not, so `$PWD` in a double-quoted alias is the home folder, never `/`; not an empty folder as in 2.1.349 (see D349-49) |
| D349-07 | Auto and plan mode asked about ordinary shell commands with `permissions.blockReadsOutsideWorkingDirectories`; the classifier now decides, `Read` still refuses | PERM, auto | applies | changelog; the 349 string `Git after a directory change, or after writes to files git reads (HEAD, config, hooks), cannot be checked against the read block` is already in 348 | **done 2026-12-17** (worktree-agent-cc351-perm): the classifier decides; was: **gap**: with the block on, a shell command whose reads `shellOutsideReason` finds outside is answered Ask (`blockedShellReadReason`) before the classifier (internal/permissions/rules.go:842-850), the pre-349 behaviour; the file-tool refusal (rules.go:756) matches |
| D349-08 | Resumed session after a kill or crash mid-reply could run a command or edit again; Claude is now told it may have run already | resume, AGENT | applies | changelog; 349 also adds `A tool call that was running then may have run in part or in full, so check before you repeat it.` (in the background-agent resume text, D349-18) | **matching**: after a crash or restart a call without result gets `Interrupted: sxh-daemon stopped unexpectedly while this tool call was running. It may have completed, partly completed or not run at all, and its output is lost. Check the current state before running it again.`; only read-only calls or calls never approved run again (internal/application/resume.go InterruptedCallText, Recover) |
| D349-09 | Written unicode escapes such as `é` turned into characters in files, edits and commands | TOOLS | applies | changelog only | **matching** (code reading): sxh never unescapes Write content or Bash commands; Edit unescapes `\uXXXX` only when `old_string` is absent as written and its unescaped form is present (internal/tools/builtin/edit_match.go:166, 280, Claude Code 2.1.337's fallback). Whether 2.1.349 also dropped that Edit fallback is unknown (probe: 2.1.349 `-p` with a stub replying Edit old_string `é` on a file holding `é`) |
| D349-10 | Long conversation replaced with a summary on return after idle compaction was turned off | compaction | applies | changelog only (anthropics/claude-code#108089) | **matching**: idle compaction runs only when automatic compaction and `idleCompaction` are on (internal/history/policy.go:297, idle.go); sxh has no "resume from a summary on return" path (idle.go comment) |
| D349-11 | An edit saved in a small file overwritten when @-mentioning other lines of it, in a resumed session or after a formatter hook | context, TOOLS | applies | changelog only | **matching** (probed 2026-12-17): an outside change saved between an `@f.txt#L5-6` prompt and an Edit of another line is kept by both (same prompt and next prompt); sxh's Edit applies to the file on disk and uses the read state only to compare (internal/tools/builtin/filestate.go). The resumed-session and formatter-hook variants were not reproduced offline |
| D349-12 | Sessions forked in VS Code or with the Agent SDK's `forkSession()` lost earlier messages after a very long message | SDK, storage | part (VS Code n.a.; SDK fork applies) | changelog only | **unknown**: sxh forks copy transcript items in the store (`--fork-session`, cmd/sxh/headless.go); probe: fork a session holding a 1 MB user message and compare item counts |
| D349-13 | Lines missing on screen outside fullscreen when a reply was retried after an API error, or arrived while `Ctrl+O` or a tall panel (`/status`) was open | TUI | applies | changelog only | **n.a.** (probed 2026-12-17, captures cc-2.1.351/probe-tui 04): sxh has no classic (non-fullscreen) renderer (docs/differences-from-cc.md); Claude Code's classic renderer kept all 60 lines after a 529 retry; sxh fullscreen shows every line |
| D349-14 | Text typed while the rewind menu is open was lost or moved the selection; now closes the menu and goes into the prompt | TUI | applies | changelog only | **done** (cc351-behav): typed text closes the rewind menu and goes to the prompt; `j`/`k` are typed, not moves (internal/tui/dialogs/rewind/rewind.go; TestRewindMenuTypedTextGoesToPrompt; commit ba3ac78d) |
| D349-15 | Several lines pasted into an answer to Claude's question showed as one line with `�` | TUI (AskUserQuestion) | applies | changelog only | **done** (cc351-tui): pasted lines stay lines in the free-text answer, each on its own row under `3.` (7 columns in), the caret moves within them, the answer keeps the line breaks, and `Answered …` lists the lines under the first (internal/tui/dialogs/question.go `insert`, `wrapRunes`; internal/tui/app/interaction_items.go; TestQuestionOtherPasteKeepsLines, TestAnsweredQuestionRowLines). Live: captures/cc-2.1.351/tui/question-paste-lines.ansi |
| D349-16 | The IDE's open file or selected lines disappeared from the prompt when MCP servers reloaded in the background | IDE | applies | changelog only | **matching (by test; not observable offline)**: needs an editor extension (the race is in Claude Code's MCP reload). sxh clears the selection only when the `ide` server itself leaves "connected" (internal/tui/app/ide_selection.go); TestIDESelectionSurvivesReloadAndQueues |
| D349-17 | A queued request sometimes applied to a file opened in the IDE after sending | IDE, context | applies | changelog only | **matching (by test; not observable offline)**: needs an editor extension. sxh attaches the selection shown when the prompt is sent, also for a prompt queued behind a running turn (SubmitOptions hook at Enter); TestIDESelectionSurvivesReloadAndQueues |
| D349-18 | Ctrl+C at an idle prompt stopped background agents for good; Claude can now resume them on request, also after `claude --resume` | AGENT, TUI | applies | New in 349: `The user stopped the background agents, including you. You have now been resumed, so a line above that tells you to stop and wait no longer holds. A tool call that was running then may have run in part or in full, so check before you repeat it. Background commands and agents that you started may have ended, and their reports may be lost.` (348=0 349=1) | **done** (cc351-behav): a woken user-stopped subagent gets 2.1.349's text as a system-reminder before the first message (internal/application/messaging.go ResumedAfterStopText; TestAgentCancelIsHumanStop; commit 8fd15f0c). The placement in the request is not observed in Claude Code (owner note) |
| D349-19 | Subagents lost a very large starting prompt to auto-compaction; `/login` to another account reset a 400K auto-compact window to 1M | compaction, AGENT | part (`/login` n.a.) | changelog only | **unknown** for the starting prompt (probe: a subagent whose prompt is over the auto-compact threshold with a stub; check the first request still holds it); `/login` half n.a. (no account login; the 400k auto window is internal/claudemodel/windows.go) |
| D349-20 | Subagents unable to stop the background agents they started | AGENT | applies | changelog only | **matching** (code reading): TaskStop stops a child of the calling session, whichever session calls it, a subagent included (internal/application/agents.go stopFromTool, `RelationChild` of the caller) |
| D349-21 | Subagents mixed up facts between web pages fetched at the same time | WEB | applies | changelog only | **matching** (code reading): each WebFetch call runs its own summarising request with its own page (internal/application/web.go); no shared state between concurrent fetches |
| D349-22 | A `context: fork` skill sometimes returned "Skill execution completed" or "Command completed" instead of its last text in `-p`, SDK, VS Code, desktop and cloud | SKILLS | applies | `Command completed` (348 and 349) | **matching** (r2-gaps-b): a fork skill whose run ends on a tool call returns its last text (internal/runtime/agent/loop.go lastText); test TestSkillForkResultAndMissingAgent ("tail" skill) |
| D349-23 | Skills and agents not loaded from trusted folders in `permissions.additionalDirectories` of `.claude/settings.local.json` | SKILLS, CONF | applies | `Ignoring \d+ (permissions\.(?:allow\|additionalDirectories)) entr(?:y\|ies) from (?:\.claude\/settings\.json and )?\.claude\/settings\.local\.json` (348 and 349) | **unknown**: probe a project `.claude/settings.local.json` with `additionalDirectories: ["../shared"]` holding `.claude/skills/x/SKILL.md`, then `/skills` |
| D349-24 | `--fork-session` copies worked on the original's `/goal` while it was open; the goal stays with the original | goals | applies | changelog only | **unknown**: probe `sxh --resume <id> --fork-session` of a session with an active goal, check which session's goal check-ins run (internal/goals) |
| D349-25 | An MCP server lost all its tools when one tool was malformed (Bedrock, Vertex, Foundry, API keys, newest MCP protocol) | MCP | applies | changelog only | **matching**: a tool whose schema the API would reject is skipped alone: `Skipping tool %q: its input schema would be rejected by the API (%s). Other tools from this server remain available.` (internal/mcp/pool.go:840) |
| D349-26 | MCP sign-in did not ask for the scope the server names | MCP | applies | changelog; step-up text `(it asked for the scope "` in 348 and 349 | **matching**: the authorization request uses the scope of the 401/403 `WWW-Authenticate` challenge, else the configured `oauth.scope`, else `scopes_supported` (internal/mcp/oauth.go:59-66, 626-631; pool.go:1183-1187; TestPoolForbiddenNeedsAuth) |
| D349-27 | A plugin's `.mcpb` or `.dxt` MCP server failed to start when its manifest leaves out `args` | EXT (plugins) | applies | changelog only | **done** (r2-gaps-b, captures cc-2.1.351/r2-gaps-b/mcpb-plugin-no-args.txt): plugins load `.mcpb`/`.dxt` bundles (a path, an https URL, or in an mcpServers array), unpacked by content in <plugins folder>/mcpb (`CLAUDE_CODE_PLUGIN_MCPB_DIR`, alias `SXH_PLUGIN_MCPB_DIR`); server.mcp_config without args starts with none; options from pluginConfigs[id].mcpServers[server] or defaults; a required option without a value is not started (internal/plugins/mcpb.go, internal/mcp/bundle.go); `plugin install --config <server>.<key>` still refused (sxh stores no plugin options); tests TestLoadMCPBBundle, TestLoadMCPBArrayAndRefusals, TestPluginMCPBServer |
| D349-28 | `claude plugin test` lost the end of a long report (totals hidden, passing tests shown failed) | EXT (plugins) | part | changelog only (anthropics/claude-code#103055, #109252) | **unknown**: `sxh plugin test` runs mod tests (internal/plugins/plugincli/modtest.go), a different command; Claude Code's plugin test harness is not built |
| D349-29 | `claude plugin validate` did not warn about marketplace entries whose `hooks` is a file path or array (they never load) | EXT (plugins) | applies | changelog; `].hooks must be an array of callbacks`, `A hook event is not an array of matchers` (validator texts) | **done** (r2-gaps-b, captures cc-2.1.351/r2-gaps-b/plugin-validate-market-hooks*.txt): `sxh plugin validate <marketplace>` reports `plugins.N.hooks: Invalid input` and warns on a path or array `hooks` entry, with Claude Code's texts and --json shape (internal/plugins/plugincli/validate_market.go); test TestPluginValidateMarketplaceHooks |
| D349-30 | Sandboxed Monitor commands always asked with `sandbox.autoAllowBashIfSandboxed`; they now follow Bash's rules | PERM, sandbox | applies | changelog only | **unknown**: internal/permissions/sandbox.go:112 covers Bash; probe a Monitor call with the sandbox and auto-allow on |
| D349-31 | `-p`/SDK lost a tool call when a `PreToolUse` hook deferred several in one response; the first stays deferred, Claude is told to retry the others | hooks, headless | applies | changelog only | **done** (cc351-behav): with several calls deferred in one `-p` response, the first stays deferred and Claude is told to retry the others (internal/runtime/agent/loop.go; TestSeveralDeferredCalls; commit 58694165) |
| D349-32 | `claude -p --resume` ran a deferred call but gave Claude an error instead of its result when the reply had other calls | hooks, headless | applies | changelog only | **matching** (by construction): sxh never defers a call that shares its response (see D349-31), so the case does not arise; the single-call resume path is TestHookDeferred* |
| D349-33 | Team/Enterprise members with a past-due payment, ended plan or no Claude Code seat were told their organization disabled Claude Code | auth | n.a. (claude.ai plans) | New: `'s payment is past due, its plan has ended, or you don't have a seat that includes Claude Code` (348=0 349=1), `Ask an owner of your organization to check the plan at https://claude.ai/admin-settings/billing and your seat at …/members` | **n.a.**: sxh has no claude.ai organisation login |
| D349-34 | `/code-review` silent about a mistyped flag (`--fixx`); now names it and lists the valid ones | skills (code-review) | applies | changelog only (no new message string found in the binary; probably in the skill text) | **done** (cc351-behav): an unknown `--` word gives Claude Code's "Unrecognized flag …" notice and prompt note in terminal sessions, nothing in `-p` (secondlook.go unknownFlags; secondlook_test.go) |
| D349-35 | Background sessions and agent view suggested a restart that doesn't apply an update; they now name `claude respawn` | BG, hub | applies | New: `Can't /restart here. Exit and run claude respawn --all (may end running work)` (348=0 349=1), `/restart isn't available in agent view` | **unknown**: sxh has `sxh respawn` (internal/cli/bg.go) and the hub; no `/restart` command or update-restart hint found (grep `/restart`: none), so the wrong hint likely never shows; probe the hub after an update |
| D349-36 | macOS: repeated permission dialog about `rm` on managed Macs that block programs in the home folder (regression 2.1.347) | PERM (macOS) | applies (macOS) | changelog only | **unknown**: the case is a 2.1.347 regression; sxh's rm handling is internal/permissions (protected paths); needs a managed Mac to probe |
| D349-37 | macOS: a MacBook with its lid closed re-sent the same long request at each short wake | wire | applies (macOS) | changelog only (the 349 binary carries `SetThreadExecutionState`, a Windows keep-awake, and power-assertion code) | **unknown**: sxh's daemon retries a failed request with backoff; probe on a Mac with power nap; low priority |
| D349-38 | Linux: dev servers failed with "No space left on device" because Claude Code used up the file watches | perf (Linux) | applies | changelog only | **unknown**: sxh's inotify use is internal/workspace/facts/watch_linux.go (watches every folder an answer depends on, root down); probe: count `/proc/<daemon>/fdinfo` inotify watches on a large repo |
| D349-39 | Linux: `pgrep -f X` loops never ended and `kill $(pgrep -f X)` ended Claude Code in `claude -p "Run X"` where `pgrep` has `--ignore-ancestors` | shell | applies | changelog only | **done** (r2-gaps-a): with the D348-53 shadows, `pgrep -f X` leaves the command's own shell and sxh's processes out, so `kill $(pgrep -f X)` cannot end sxh and `while pgrep -f X` loops end (internal/shellenv/procshadow.go; TestProcShadowsLeaveTheCommandsShell, TestProcShadowsSkipSxh; commit 3d290bd1) |
| D349-40 | Auto mode (Anthropic direct) also asks about a command it blocked in a subagent, once the subagent has finished | auto, AGENT | applies | changelog only | **unknown**: sxh asks the user about auto-mode denials of the main session (internal/permissions/automode.go); probe a subagent whose command the classifier blocks |
| D349-41 | Cloud, `-p` and SDK: a background command at its two-hour limit, Claude can keep waiting or resume it | procs, headless | part (cloud n.a.) | changelog; the deadline note `If the work in progress still needs it, start it again with run_in_background and a longer timeout. If it already had the longest timeout allowed, do not restart it.` is in 348 and 349 | **unknown**: sxh's note is 348's (internal/procs/watchdog.go:86, bgMaxLimit 2h in internal/application/procs.go:744); what 2.1.349 tells Claude at the cap needs a `-p` probe with `BASH_MAX_TIMEOUT_MS` low |
| D349-42 | Background commands stopped because memory runs low: Claude can restart one | procs | n.a. | `LocalShellTask stopped because the system is running low on memory` (348 and 349) | **n.a.**: sxh stops no background command for memory pressure |
| D349-43 | Sandbox network prompt: a command to an unallowed site fails at once; a card asks after the turn; `Ctrl+X O` allows for the session, `Ctrl+X Y` always; Claude retries | sandbox, TUI | applies | changelog; `reach this site. You may retry what it blocked. Part of a command may have run already.`, `The network filter now allows` (349) | **matching, layout inferred** (2026-12-17; not captured: the sandbox cannot start on the probe machine, no socat): an unlisted host is refused at once (`sandbox.network_blocked`, internal/application/sandbox_ask.go); after the turn the card `Allow network request` / `Host: <host>` / `Do you want to allow this connection?` / `ctrl+x o allow for this session · ctrl+x y always allow in this project` (internal/tui/app/aftercard.go) answers with `sandbox.network.allow` (session hosts, or `WebFetch(domain:<host>)` in the local settings), toasts `Allowed for this session.` / `Saved a rule for this project.`, and Claude is told `The network filter now allows <host> …, so commands can reach this site. You may retry what it blocked. Part of a command may have run already.` (the joining inferred); tests: internal/server/routes_sandbox_ask_test.go, routes_sandbox_card_test.go, internal/tui/app/aftercard_test.go, tests/tui/sandbox_test.go; capture steps: captures/cc-2.1.351/tui/NOTES.md |
| D349-44 | Default limit on concurrent subagents 20 → 64 (32 with ≤4 GB memory); `CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS` | AGENT | applies | `CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS` and `Concurrent subagent limit reached` (348 and 349; the default is code) | **done** (cc351-wire): default 64, 32 when the machine has at most 4 GiB (internal/config/agents.go DefaultParallel, memtotal_*.go; agents_limits_test.go) |
| D349-45 | Commands with a long `sleep` run instead of being blocked, on every provider; they move to the background at their timeout or when you send a message | TOOLS (Bash) | applies | changelog; `standalone sleep`, `Blocked: ` still in 349 (dead or flag-held) | **done** (cc351-behav): a foreground `sleep` runs (blockedSleep removed, internal/tools/builtin/shell.go) and moves to the background at its timeout or on a new user message (MoveSleepingForMessage on by default, internal/config/procs.go) (TestLongSleepRuns; commit ab3cc899) |
| D349-46 | `PostToolUse` hooks get little or no output from a `sleep` command that moved to the background; `CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=1` avoids it | hooks | applies (follows D349-45) | changelog only | **done** (cc351-behav): with D349-45: a running command moves to the background when the user sends a message (internal/application/procs.go; TestLongSleepRuns) |
| D349-47 | Interactive sessions stop loading uninstalled plugins from a project's `enabledPlugins` when its `extraKnownMarketplaces` are set up | EXT (plugins) | applies | changelog; `Trust not accepted for current directory - skipping plugin installations`, `Starting background plugin installations` | **done** (cc351-behav): a project's enabledPlugins loads nothing that is not installed (TestUserEnabledPluginsLoadInPlace) |
| D349-48 | Startup stops downloading a plugin from your own `enabledPlugins` when only the project declares its marketplace or sets custom env | EXT (plugins) | applies | changelog only | **done** (cc351-behav): a marketplace only the project declares does not count for the user's enabledPlugins (TestUserEnabledPluginsLoadInPlace) |
| D349-49 | Sandboxed sessions (macOS, Linux) run shell startup files in an empty folder: project aliases and functions don't load | sandbox, shell | applies | changelog only | **adapted**: the snapshot runs in the home folder for every session (internal/shellenv/snapshot.go:476), so project-only aliases never load, sandbox or not; not an empty folder (`$PWD` differs, D349-06) |
| D349-50 | Sandboxed sessions ask before a Bash command that sets a variable runs outside the sandbox, or refuse it in `-p`, if the shell reads a startup file like `.zshenv` for every command | sandbox, PERM | applies | changelog; `/etc/zshenv`, `/etc/zsh/zshenv` (348 and 349) | **done** (r2-gaps-a): in a sandboxed session, a command that sets a variable and runs outside the sandbox through `excludedCommands` asks (refused in `-p`/dontAsk) when the shell reads a startup file for every command (zsh: /etc/zshenv, /etc/zsh/zshenv, $ZDOTDIR/.zshenv; bash: BASH_ENV; sh: ENV); `dangerouslyDisableSandbox` escapes already asked (internal/permissions/setsvar.go, sandbox.go `Reason`; internal/shellenv/startupfile.go; internal/application/sandbox.go; TestSetsVariable, TestSandboxStartupFileAsks; commit 0655f621) |
| D349-51 | Sandbox paths ending in a space: `allowRead`/`allowWrite` open only that exact name | sandbox | applies | changelog only | **done** (r2-gaps-a): sandbox paths keep a trailing space, so `allowRead`/`allowWrite` open only that exact name (internal/application/sandbox.go `sandboxPath`; TestSandboxPathKeepsTrailingSpace; commit d4a4b299) |
| D349-52 | `/design-sync` publishes only to Design System artifacts (standalone Claude Design closed) | design | n.a. | `design-sync` 348=28 349=22 | **n.a.**: sxh's design-sync skill and design tool work on local design-system projects (internal/design, internal/bundledskills/artifacts.go); no artifacts service |
| D349-53 | Claude's `git status`, `diff` and `log` ask first (except in auto mode) when you trust only a folder inside the repository | PERM, trust | applies | changelog only | **done 2026-12-17** (worktree-agent-cc351-perm): internal/permissions/gittrust.go; was: **gap**: git status/diff/log are read-only and run without asking wherever the repository's top folder is (internal/permissions/readonly.go ReadOnlyShellCommand; only bare-repo indicators ask, readonly.go:639) |
| D349-54 | Removed `/design-login`, `/design consent`, `/design revoke` | design, TUI | applies | `design-login` 348=10 349=1 | **done** (cc351-behav): `design-login` is no longer a known service command (internal/tui/app/cmd_unknown.go; commit ba3ac78d); the design tool's description still names `/design-login`, as 2.1.351's does |

## What the model is sent (live request captures)

Agent: wire. Status: done (2026-12-17).

Evidence: `--help` pages of every command of 2.1.346, .347, .348, .349 and .351
(58 pages each), hidden options probed with `--<name> --zzbogus`, and
recorded Messages API requests (`-p` and one terminal session each) from a
local stub: [captures/cc-2.1.351/requests/](captures/cc-2.1.351/requests/NOTES.md).
sxh (dev 1eadb1b8, built from this worktree) was recorded the same way
against the same stub (`p-*-sxh-dev.json`, `p-351-vs-sxh.diff`).

| ID | Item | Area | Triage | Claude Code evidence | sxh (dev 1eadb1b8) |
|---|---|---|---|---|---|
| W-01 | Read description: PDFs "`pages` parameter (e.g. "1-5", max 20 pages/request; not needed up to 10 pages)" (was "required for PDFs over 10 pages") (2.1.347) | TOOLS, wire | applies | `-p` capture 346 vs 347; same in the terminal session | **done** (9e79748f) |
| W-02 | Workflow description: a line `  // parallel() takes functions, not promises: await parallel(items.map(x => () => agent(...)))` after `return results.filter(Boolean)` in the example (2.1.348) | TOOLS, wire | applies | capture 347 vs 348; bundle 346=0 351=1 | **done** (9e79748f) |
| W-03 | Workflow description example (2.1.342-2.1.346, never ported): one verifier per reviewer, `({findings}, d) => findings.length && agent(\`Adversarially verify each: ${JSON.stringify(findings)}\`, {…schema: VERDICTS_SCHEMA}).then(v => ({verdicts: v, findings}), e => ({error: e.message, findings}))`, `return results.filter(Boolean)` | TOOLS, wire | applies | 346 and 351 captures; bundle 341=0 346=1 | **done** (9e79748f) |
| W-04 | Bash description bullet ends "No `&` needed. To wait on a condition, use Monitor with an until-loop, not a long foreground `sleep`." (was "Foreground `sleep` is blocked; use Monitor with an until-loop to wait on a condition.") (2.1.349); both the `-p` text (with "With it, `timeout` is how long …") and the terminal text change | TOOLS, wire | applies | capture 348 vs 349 (p and terminal) | **done** (cc351-behav): the Bash bullet reads 2.1.349's "To wait on a condition, use Monitor with an until-loop, not a long foreground `sleep`." (tools.json, shell.go ccReplace; commit ab3cc899) |
| W-05 | A foreground command with a long `sleep` runs instead of being refused (2.1.349, changelog "Changed commands with a long `sleep` to run instead of being blocked, now on every provider"): `sleep 30 && echo ok` returns `ok`; `sleep 30` with `timeout: 4000` moves to the background with the usual "Command did not complete within its 4s timeout and was moved to the background …" result and a task notification | TOOLS (Bash), wire | applies | stub tool calls: 346 and 348 return `<tool_use_error>Blocked: standalone sleep 30. To wait for a condition, use Monitor …</tool_use_error>` and `Blocked: sleep 30 followed by: echo ok. …`; 351 runs both (`p-sleep-2.1.34{6,51}.json`). The Blocked text is still in the 351 bundle (other paths) | **done** (cc351-behav): no `Blocked: … sleep` refusal; the command runs (TestLongSleepRuns) |
| W-06 | Bash `run_in_background` schema description: "… (default 600000 ms, max 7200000 ms). If a command needs longer, split it or first tell the user, who can raise the max with BASH_MAX_TIMEOUT_MS." (2.1.342-2.1.346, never ported) | TOOLS, wire | applies | 346 and 351 captures; bundle 341=0 346=1 | **done** (9e79748f; internal/tools/builtin/process.go BackgroundParamText) |
| W-07 | Auto memory gets its own reminder block (2.1.348; confirms D348-59): the CLAUDE.md block ends at the last instruction file, and a second text block follows: `<system-reminder>\nAuto-memory is shown below.\n\nContents of <memory dir>/MEMORY.md (user's auto-memory, persists across conversations):\n\nEach line's leading "> " was added here: leave it out of edits to the file.\n\n> - [Fact one](one.md) — first line\n> - [Fact two](two.md) — second line\n</system-reminder>` | PROMPT, wire | applies | `p-memory-2.1.346.json` (memory inside the "Codebase and user instructions … MUST follow them exactly" block, lines unprefixed) vs `p-memory-2.1.351.json`; 347 = 346, 348 = 351 | **done** (cc351-wire, with D348-59) |
| W-08 | Terminal sessions list a deferred tool `McpTaskCheck` with a hint in the deferred-tools list: "McpTaskCheck: When the user asks how a background MCP task is going, whether it is done, or whether its stop worked, use it to find out, and not TaskGet; never to wait for a task or to poll it." (on by default from 2.1.347; the strings exist in 346 behind a gate) | TOOLS, MCP, wire | applies (needs background MCP tasks) | terminal captures 346 (absent) vs 347-351 (present); not in `-p` | **done** (r2-gaps-b, captures cc-2.1.351/r2-gaps-b/mcptaskcheck-*.json): deferred McpTaskCheck with Claude Code's description, schema and hint (internal/extensions/module/mcp_taskcheck.go; mcp_toolsearch.go DeferredBuiltins); it answers from sxh's MCP task registry; left out in `-p` without a prompt tool, as in Claude Code; test TestMcpTaskCheck |
| W-09 | Auto-mode `safeguards[0].classifier_context` (2.1.347): `text_provenance` is `{"typed":[<author id>],"instructions":[],"authors":[{"id":<same id>,"author":"typed"}]}` and comes before `refused_calls`; 2.1.346 sent `"refused_calls":[]` first and `{"unknown":"off","authors":[…]}` | wire, PERM | applies (OWN-030 sends safeguards) | `i-hi-2.1.346.json` vs `i-hi-2.1.351.json`; 347 = 351 | **done** (bfdd2cef) |
| W-10 | code-review skill description in the skill listing of terminal sessions adds "On Fable and on Opus 5.5 or later, at every level but max, nits and bugs that predate the change are left out unless you pass --include-nits or --include-pre-existing." before "- Use the max level only …" (2.1.348; the `-p` listing does not have it) | SKILLS, wire | applies | terminal captures 347 (absent) vs 348 (present); bundle string in 346 already (gate turned on) | **done** (cc351-behav): Description and listing are 2.1.351's, the filter is local (internal/codereview/secondlook.go ListingDescription; secondlook_test.go) |
| W-11 | ToolSearch result: the user turn holds the `tool_result` (list of `tool_reference` blocks) and then a text block `Tool loaded.` carrying the cache breakpoint (since <=2.1.341) | TOOLS (deferral), wire | applies | `p-toolsearch-2.1.351.json`; bundle `Tool loaded.` 341=1 | **done** (cc351-wire): `Tool loaded.` follows each ToolSearch result and carries its breakpoint (internal/providers/anthropic/defer.go; defer_test.go) |
| W-12 | Monitor under `-p`: "Every monitor expires after `timeout_ms` (default 5 minutes, at most 10 minutes)" and `timeout_ms` "Deadlines above 600000ms are capped to 600000ms" (headless cap; <=2.1.346) | TOOLS, headless | applies | `p-toolsearch-2.1.351.json` / `p-351-vs-sxh.diff` | **done** (9e79748f) |
| W-13 | Refused read outside the working folders under `-p`: "Claude requested permissions to read from /nonexistent/zz.txt, but you haven't granted it yet." (no second sentence) | PERM, wire | applies | `p-tool-results-2.1.351.json` (346 identical) | **done** (cc351-wire): no second sentence (outside.go outsideReason; outside_test.go). "sxh" for "Claude" is the usual substitution |
| W-14 | Background-task notice under `-p`, when the command finishes after the model replied: Claude Code's next request puts the reply text before the tool_use in the same assistant message, and the `<system-reminder>` task notification as a second text block of the tool_result's user message; no separate assistant/user pair (346 = 351) | wire, headless | applies | `p-moved-to-background-2.1.351.json` (3 requests: messages `assistant[text "done", tool_use]`, `user[tool_result, text <system-reminder>…]`) | **matching** (r2-gaps-b, captures cc-2.1.351/r2-gaps-b/p-moved-to-background-late-notice-2.1.351.txt; scenario tests/parity/scenarios/movedbg.json): 2.1.351 and sxh both send the four-message layout; the merged layout of the first capture came from the stub's repeated message id |
| W-15 | Moved-to-background result text under `-p` has no "If it is no longer needed, stop it with TaskStop." (TaskStop is deferred there) | TOOLS, wire | applies | `p-moved-to-background-2.1.351.json` | **done** (cc351-wire): live 2.1.351 terminal probe: no TaskStop sentence there either; removed (shell_output.go, process.go) |
| W-16 | `-p` agent list: Claude Code (API key, no login) lists claude, Explore, general-purpose, Plan, statusline-setup; no `claude-code-guide` (346 = 351) | AGENTS, PROMPT | applies | `p-hi-2.1.351.json` system message | **done** (cc351-wire): live 2.1.351: a terminal session lists claude-code-guide, a -p session does not; sxh's -p sessions leave it out (internal/application/agents.go; TestGuideAgentNotListedHeadless) |
| W-17 | Tool list and order (`-p`): Agent, Bash, Edit, ListAgents, Read, ReportFindings, ScheduleWakeup, Skill, ToolSearch, Workflow, DeferredToolPlaceholder, Write; deferred: CronCreate, CronDelete, CronList, EnterWorktree, ExitWorktree, Monitor, NotebookEdit, SendMessage, TaskStop, WebFetch, WebSearch; terminal adds EnterPlanMode, ExitPlanMode, McpTaskCheck (W-08); unchanged 346 -> 351 apart from W-08 | TOOLS, wire | info | all captures | **matching** for `-p` (same names and order, `p-hi-sxh-dev.json`); terminal: see W-08 |
| W-18 | Betas, headers, body keys, metadata unchanged 346 -> 351: `-p` beta list `claude-code-20250219, interleaved-thinking-2025-05-14, context-management-2025-06-27, per-turn-control-2026-07-01, mid-conversation-tool-changes-2026-07-01, thinking-token-count-2026-05-13, advanced-tool-use-2025-11-20, effort-2025-11-24`; terminal (auto mode) adds `dangerous-tool-use-2026-09-03, thinking-display-updates-2026-08-18, afk-mode-2026-01-31` and the body key `safeguards`; no new beta name in the 347-351 bundles | wire | info | captures; bundle beta-name scan | **matching** (betas and body keys, `p-hi-sxh-dev.json`) |
| W-19 | Identity on the wire (<=2.1.346): billing system block, `x-app`, `X-Claude-Code-Session-Id`, Stainless SDK headers, `anthropic-dangerous-direct-browser-access`, `User-Agent: claude-cli/…`, attribution reminder and the Bash attribution line, "built on Anthropic's Claude Agent SDK", product line, `.claude` paths, CLAUDE.md → AGENTS.md | wire, PROMPT | owner decisions | `p-351-vs-sxh.diff` | **adapted** (docs/differences-from-cc.md "Requests to api.anthropic.com", "Prompt adaptations"); sxh adds `X-Client-Request-Id` |
| W-20 | EnterWorktree/ExitWorktree and SendMessage texts differ (hooks WorktreeCreate/WorktreeRemove, `.claude/worktrees/` vs `.sxh-worktrees/`, exit prompt, pinned agents, teammate rows, other machines/cloud, `[Cross-session idle notice]` wording) (<=2.1.346, unchanged to 351) | TOOLS | owner/product | `p-351-vs-sxh.diff` | **adapted** (internal/tools/builtin/worktree_session.go and send_message.go rewrite them on purpose: no worktree hooks, no teams, one daemon) |

## CLI options

Option lists of every command per version; the 2.1.351 list is [cc-2.1.351-options.txt](cc-2.1.351-options.txt).

| ID | Item | Area | Triage | Claude Code evidence | sxh (dev 1eadb1b8) |
|---|---|---|---|---|---|
| O-01 | Hidden root option `--voice-call-helper` (2.1.347): starts a voice-call helper process (prints `{"event":"ready","library":"0.1.0-ant.478"}`) | CLI | n.a. (voice / desktop helper) | probe: 346 unknown, 347+ accepted; token `--voice-call-helper` 346=0 347=1 | **n.a.**: sxh has no voice calls |
| O-02 | Hidden root option `--lead-shell-folder <path>` (2.1.348), next to the "parked spare" session texts (a pre-started spare session that a host adopts) | CLI | n.a. (host / desktop spare sessions) | probe: 347 unknown, 348+ accepted (with no prompt: "Input must be provided … when using --print"); bundle `--lead-shell-folder <path>` after the spare-session help text; 346=0 347=0 348=1 | **n.a.**: sxh has no parked spare sessions (cmd/sxh/flags.go has no such option) |
| O-03 | `--allow-account-switch` help reworded (2.1.348): "let your current sign-in continue a session that was started with another account or an API key (only works with --print)" (was "your claude.ai account") | CLI | applies (text) | `root_.txt` diff 347 -> 348 | **adapted**: cmd/sxh/flags.go:141 "When resuming, let your current API key continue a session that was started with another API key (only works with --print)" (sxh has API keys only) |
| O-04 | `claude mcp list --json` (2.1.349, hidden: not on its help page): one JSON object per server, one per line: `{"name","type","state"}` plus `displayUrl` for remote servers; states seen `pending-approval`, `not-checked`, `failed` | CLI, MCP | applies | probe: 348 unknown, 349 and 351 accepted; run: `{"name":"u","type":"stdio","state":"not-checked"}`, `{"name":"h","type":"http","displayUrl":"http://127.0.0.1:9/mcp","state":"failed"}`, `{"name":"x","type":"stdio","state":"pending-approval"}`; nothing printed with no servers | **done** (cc351-behav): `sxh mcp list --json` (hidden) prints one object per server with Claude Code's states; nothing with no servers; a tools/list error is `tools-failed` / "! Connected · tools fetch failed — …" (internal/mcp/mcpcli/show.go, mcp/pool.go; TestListJSON; commit 4977bc0d). `needs-auth` and `blocked` names not observed |
| O-05 | `claude mcp --help` lists `list [options]` (2.1.349; `claude mcp list --help` still shows only `-h, --help`) | CLI | applies (text) | `root_mcp.txt` diff 348 -> 349 | **done** (cc351-behav): the mcp help line reads `list [options]` (internal/mcp/mcpcli/cli.go; TestListJSON) |
| O-06 | Hidden root option `--run-setup-script` (added 2.1.342-2.1.346; missing from cc-2.1.341-options.txt): "--run-setup-script is only for starting a cloud session." | CLI | n.a. (cloud) | probe: accepted on 346-351; token 341=0 346=1 | **n.a.** (cloud sessions) |
| O-07 | No option or subcommand was removed 2.1.346 -> 2.1.351; the 58 help pages list the same options in all five versions | CLI | info | parse of all pages, 346 = 351; every option of cc-2.1.341-options.txt still accepted by 351 | **matching** for the list itself; see O-04/O-05 |

## String-table diff

What the bundles changed that the changelog does not list: [strings-2.1.346-2.1.351.md](strings-2.1.346-2.1.351.md) (39 rows, S347-xx to S351-01).

## Prioritised sxh gaps

The gaps and partials of all the rows above, merged and deduplicated.
- **P1**: the model or the wire sees it, or a common user path.
- **P2**: visible in the UI or the CLI.
- **P3**: rare or edge cases.

Each item gives the rows, the files likely touched and the impact. The
per-triage lists, with more detail, are in the git history of
`docs/cc-parity/parts-351/` (the agents' part files, removed once merged
here). The rows are the reference.

### P1

1. **Long `sleep` runs instead of being refused** (349).
   - What 2.1.349 does: a foreground `sleep` runs. It moves to the
     background at its timeout or when the user sends a message.
     PostToolUse then gets little output.
   - New Bash bullet: "To wait on a condition, use Monitor with an
     until-loop, not a long foreground `sleep`."
   - sxh still returns `Blocked: standalone sleep …`.
   - Files: internal/tools/builtin/shell.go (`blockedSleep`,
     `StartsWithSleep`, the bullet at :312),
     internal/tools/ccdefs/tools.json, internal/procs (backgrounding on
     a new user message).
   - Impact: wire (tool results, Bash description).
   - Rows: D349-45, D349-46, W-04, W-05, S349-05.
2. **MEMORY.md gets its own block** (348).
   - The block follows the CLAUDE.md block:
     `Auto-memory is shown below.`, then
     `Contents of <dir>/MEMORY.md (user's auto-memory, persists across conversations):`,
     then the note
     `Each line's leading "> " was added here: leave it out of edits to the file.`,
     then each line prefixed `> `.
   - It is no longer inside the "MUST follow them exactly" preamble.
     This was confirmed by capture.
   - Files: internal/ccprompt/context.go (`Instructions`),
     internal/application/workspace.go, golden tests.
   - Impact: wire (system context).
   - Rows: D348-59, W-07.
3. **Tool descriptions have drifted.**
   - Read: PDFs "not needed up to 10 pages" (347).
   - Workflow: the new example with one verifier per reviewer (342 to
     346), and the line
     `// parallel() takes functions, not promises: …` (348).
   - Bash: the `run_in_background` and timeout schema text
     "…who can raise the max with BASH_MAX_TIMEOUT_MS." (342 to 346).
   - Monitor under `-p`: 10 minutes or 600000 ms, not 30 minutes.
   - Files: internal/tools/ccdefs/tools.json, the Workflow description,
     internal/tools/builtin/process.go.
   - Impact: wire.
   - Rows: W-01, W-02, W-03, W-06, W-12, D348-33, S347-09, S348-04.
4. **New subagent system-prompt section** `# Working as a subagent`
   (349).
   - It says the launcher reads only the final report and that the
     subagent cannot ask the user. Outward-facing or hard-to-reverse
     steps are left out and named in the report.
   - Files: internal/ccprompt/subagent.go.
   - Impact: wire.
   - Row: S349-01.
5. **Compaction** (347).
   - Leave out "Continue the conversation … without asking the user any
     further questions" after a manual `/compact` and after a
     compaction just before a new prompt.
   - Refill limit: "The context filled up again within 3 replies…". The
     turn stops after 3 refills in a row.
   - New prompt sentence "This summary takes the place of any such
     earlier summary…".
   - After a compaction, list the skills that were "cut short or left
     out", with 2.1.347's truncation marker.
   - Files: internal/history/view.go (`SummaryText`), compact.go,
     strategy.go, the compaction prompt in internal/ccprompt,
     internal/extensions/module/skills.go.
   - Impact: wire.
   - Rows: D347-11, D347-52, S347-02, S347-03.
6. **Bash permission rules.**
   - Breaking (347): an allow rule no longer covers a program that
     `xargs` runs. It asks, or is refused in `-p`.
   - 348 adds the denial text
     `Permission rules already allow X, but not through xargs. Run X itself instead…`.
   - 349: ask and deny rules do not match text inside a here-document
     body.
   - 349: with `blockReadsOutsideWorkingDirectories` on, auto and plan
     mode let the classifier decide shell commands.
   - 348: an `rm` that could remove the working directory, the start
     directory or a parent needs explicit approval.
   - Files: internal/permissions/shell.go (`stripXargs`,
     `stripWrappers`, `parseShell`), rules.go (:451, :842-850).
   - Impact: wire (decisions) and security.
   - Rows: D347-57, D348-57, D349-05, D349-07, S348-03.
7. **Auto-mode classifier input.**
   - The user's message to a running subagent is labelled as the
     user's, not as `delegating_agent`.
   - Decline feedback, AskUserQuestion answers and the user's plan
     approval are included.
   - `safeguards.text_provenance` is
     `{"typed":[…],"instructions":[],"authors":[…]}` and comes before
     `refused_calls`.
   - Files: internal/application/automode.go,
     internal/permissions/automode/prompt.go,
     internal/application/requestmeta.go (:176-177, :265).
   - Impact: wire.
   - Rows: D347-12, D348-12, W-09.
8. **Skill and command text.**
   - `$N` placeholders take one digit. They are not replaced before
     `.5` or `,000`, nor after one or two capitals. The new regex is
     `\$(\d)(?!\w|\.\d|,\d{3}(?!\d))`.
   - In `-p` and piped runs, `!` lines that read piped arguments are
     left unrun, with Claude Code's placeholder text.
   - Files: internal/extensions/commands.go (`substitute`),
     internal/extensions/module/skills.go, the cmd/sxh `-p` input path.
   - Impact: wire.
   - Rows: D347-25, D347-60, D348-62.
9. **New reminders and side-question behaviour.**
   - A changed CLAUDE.md is sent as a line diff with `[skipped]`,
     `[removed]`, `[added]` and `[kept]` markers. A probe must first
     show whether this is on by default.
   - A reminder goes with a message that waited behind a Stop:
     "People press Stop both to end the work and to get a waiting
     message read…".
   - `/btw` runs as a separate instance with read-only tools. sxh's
     prompt still says "Do not call tools".
   - Files: internal/instructions, the turn loop and queue in
     internal/application, internal/tui/app/midturn.go,
     internal/history/sidequery.go.
   - Impact: wire.
   - Rows: S347-01, S348-01, S347-04.
10. **Tool behaviour and result texts.**
    - NotebookEdit without cell IDs: the note that later cells got new
      IDs, and the refusal when the notebook changed since it was read.
    - Read decodes UTF-16 that has no byte-order mark, and warns that
      text extracted from a PDF leaves out scanned pages.
    - The background-command notice adds "The exit code may be only the
      last command's…".
    - ScheduleWakeup refuses in a subagent.
    - Files: internal/tools/builtin/notebook.go, read.go, read_pdf.go,
      schedule.go, internal/procs/notification.go.
    - Impact: wire.
    - Rows: D347-21, D348-42, S349-02, S349-03, S347-07.
11. **Hooks.**
    - UserPromptSubmit input gets `attachments`: the images and
      documents of the prompt, with a file path for each image. Capture
      the shape first.
    - When a PreToolUse hook defers several calls of one response in
      `-p`, the first stays deferred and Claude is told to retry the
      others.
    - New hook texts: the hook's model is unavailable; a required
      organization hook's settings have not been read yet.
    - Files: internal/hooks/hooks.go (`Payload`),
      internal/extensions/module/hooks*.go,
      internal/runtime/agent/loop.go (:689).
    - Impact: wire (hook input and tool results).
    - Rows: D348-01, D349-31, S348-02.
12. **Provider and limits.**
    - A beta header refused with a 403 that names it is dropped and the
      request retried, as for a 400.
    - A plain-text 403 (a firewall or proxy page) gives no API-key
      advice.
    - A `Tool loaded.` text block follows a ToolSearch result and
      carries the cache breakpoint.
    - The default limit on concurrent subagents is 64, or 32 with 4 GB
      of memory or less. `CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS` sets it.
    - The effort and unexplained-400 recovery behind gateways.
    - Files: internal/providers/anthropic/betas.go (`refuseBetas`),
      defer.go, internal/providers/apierror.go,
      internal/config/agents.go (:15).
    - Impact: wire.
    - Rows: D348-07, D347-14, W-11, D349-44, D347-32, D347-64.
13. **`/code-review`.**
    - On Fable and Opus 5.5 or later, below max, nits and pre-existing
      bugs are left out unless the flags ask for them. There is a
      missed-bug pass, and the skill description gains a sentence.
    - A mistyped flag is named, with the valid ones listed.
    - Stack-aware default target; new finding labels (no "Important").
    - Files: internal/codereview/codereview.go, templates.go.
    - Impact: wire (prompt) and UI.
    - Rows: D348-58, W-10, D349-34, D347-62, D347-63.

### P2

14. **Permission cards after the turn.**
    - An action that auto mode blocked gets a prompt when the turn
      ends.
    - A sandboxed command to a site that is not allowed now fails at
      once, and a card asks after the turn.
    - In both cards, `Ctrl+X O` allows once or for this session and
      `Ctrl+X Y` always.
    - Files: internal/tui permission and sandbox dialogs, keymap,
      internal/application/permission_retry.go, sandbox*.go.
    - Rows: D347-02, D349-43.
15. **MCP.**
    - A sign-in prompt when a tool call needs authentication
      (`Sign in now?`).
    - The McpEvents card refusal for text a card may not show (348).
    - The deferred `McpTaskCheck` tool.
    - MCP tasks in forks.
    - Tolerate a refused setup message.
    - Pause the 60 s HTTP timeout while a form is open.
    - Files: internal/extensions/module/mcp_calls.go, mcp_auth.go,
      mcp_events.go, internal/mcp/client.go, http.go.
    - Rows: D349-03, W-08, D347-06, D348-38, D348-40.
16. **Rewind.**
    - `/rewind` stops the agents that the removed messages started.
    - `--rewind-files` exits 1 when nothing was restored.
    - Text typed in the rewind menu closes it and goes into the prompt.
    - Files: internal/history/rewind.go, cmd/sxh/resumeat.go,
      internal/tui/dialogs/rewind/rewind.go.
    - Rows: D347-19, D349-14.
17. **Shell safety.**
    - `git status`, `diff` and `log` ask unless the repository's top
      folder is trusted.
    - `rm` of `/`, `~`, a whole disk or a top-level system folder is
      refused, not asked, also inside scripts (PATH guard).
    - Files: internal/permissions/readonly.go, shell.go,
      internal/application/shell.go.
    - Rows: D349-53, D347-04.
18. **Background agents.** User-stopped agents can be resumed with
    2.1.349's "You have now been resumed…" text, also after `--resume`.
    - Files: internal/application/messaging.go, agents.go.
    - Rows: D349-18.
19. **Plugins.**
    - A marketplace update moves local changes to `plugins/.trash`
      instead of `git reset --hard`.
    - `enabledPlugins` follows 2.1.349 (stop loading uninstalled project
      plugins). 2.1.347's auto-install was reversed, so implement the
      349 rule.
    - `plugin validate` warns about marketplace `hooks` given as a path
      or an array.
    - `.mcpb` and `.dxt` manifests without `args`.
    - Files: internal/plugins/market/fetch.go (`Pull`), ops.go,
      internal/plugins/validate.go.
    - Rows: D348-29, D347-26, D349-29, D349-27.
20. **TUI.**
    - Keyboard selection from an empty prompt: Shift+Left, and Ctrl+]
      opens the link under the cursor. Ctrl+] is bound to artifacts in
      sxh.
    - Gray and light-theme colours from 348.
    - The trust prompt prints the security guide's address when links
      are not drawn.
    - Screen-reader mode: the note field in permission prompts, plus the
      347 behaviours.
    - Mod load and reload lines stay out of the transcript.
    - Files: internal/tui/app/tmode.go, keymap/defaults.go,
      theme/builtins.go, dialogs/trust.go, linear/prompt.go,
      internal/mods/host/host.go.
    - Rows: D348-02, D348-55, D348-49, D348-05, D347-43, D347-54,
      D347-70.
21. **CLI and environment.**
    - `CLAUDE_CODE_WEB_SEARCH_MODEL`.
    - `CLAUDE_CODE_RESTORE_CONFIG_FROM_BACKUP`.
    - A stderr warning when `-p` goes on after a managed hook failed.
    - `sxh purge` notes about memory and worktrees.
    - `sxh mcp list --json` and the `list [options]` help line.
    - No `claude-code-guide` in the `-p` agent list.
    - The `-p` refusal wording.
    - Drop `design-login` from the command lists.
    - Files: internal/config, internal/application/web.go,
      internal/sxhhome, cmd/sxh, internal/cli/purge.go,
      internal/mcp/mcpcli/cli.go, internal/agents,
      internal/permissions/outside.go,
      internal/tui/app/cmd_unknown.go.
    - Rows: D349-04, D348-03, D348-04, D347-37, D348-45, O-04, O-05,
      W-16, W-13, D349-54.

### P3

22. **Edge cases.**
    - `inferenceIdpOidc`.
    - Artifact search by title.
    - MCP token revocation.
    - The `/design-sync` files.
    - First-response wait.
    - `.zshenv` check.
    - Sandbox paths that end in a space (sxh trims them; 349 keeps the
      exact name).
    - The snapshot in an empty folder under the sandbox.
    - `pkill -f` and `pgrep -f` matching themselves.
    - Read-only `~/.sxh.json` folder.
    - An interrupted Read counted as seen.
    - The image-chip space and composer undo.
    - Gentle `gh` stops.
    - PID-reuse-safe stops.
    - Sandbox guard removal.
    - `ui.offer`.
    - The `-p` late-notice layout and the TaskStop sentence.
    - Rows: D347-05, D347-08, D347-15, D347-44, D347-66, D349-50,
      D349-51, D349-06, D349-49, D348-53, D348-54, D348-20, D348-28,
      D348-25, D348-21, D348-36, D348-37, D348-65, W-14, W-15.
23. **Settle first, by the probe named in each row:**
    - the 40 unknown changelog rows;
    - S347-05, S347-06 and S349-04 (the gated `SwitchModel` tool).


## Notes from each triage

### 2.1.347

- Counts (70 rows): **gap 19**, **partial 8**, **matching 9**, **adapted 2**, **unknown 16**, **n.a. 16** (with reasons). D347-15 counts as matching (Re-authenticate) with a gap for revocation; D347-50 counts as matching for the parts that apply.
- n.a. as a group (39 items, no rows): `/desktop` and `claude --desktop` (Claude Desktop); skills from MCP servers on Bedrock/Vertex/Foundry (`disableDirectMcpSkills`); OpenTelemetry HTTP export retries and IPv6/`user:password@` endpoints; OpenTelemetry `claude_code.llm_request` span changes; Remote Control (Stop before Claude started, idle while an auto-mode prompt waits); `/remote-control <message>` and `/remote-control off`; `claude remote-control --only-plugins claude-science`; Windows (Astrill VPN crash; Explorer windows; mapped network drives startup time); Self-hosted runner (4 items: secret rotation, low-memory gauges and `/healthz`, runner exit on output read failure, `--nested-model-access` breaking change); [VSCode] (19 items); [Claude Code on the web] (5 items); [Remote Control] disconnected terminal session page.
- Rows kept although partly in a group: D347-03 (VS Code and background sessions; n.a.: no account sign-in), D347-06 (forks apply), D347-50/51/52 (the "with telemetry off" half applies to sxh, which has no flag service), D347-65 (Claude apps gateway).
- Method: most 2.1.347 strings were already in the 2.1.346 binary behind server flags; for those the evidence gives the string with its 346 count and the change is the rollout. Code is bytecode in these binaries (only the string table is greppable), so conditions (D347-11, 12, 57, 64) are "changelog only".
- Sentence diff: `sentences.py extract` of bundle-2.1.347.js into /tmp/cc351-cl347 (346 set reused from /tmp/cc351-strdiff), `comm -13` of the sorted sets: 1,745 new sentences, 6,490 new names. Scratch deleted at the end.
- No live probes were run (none needed to classify; the unknown rows name theirs).

### 2.1.348

- Scope: the 104 items of "## 2.1.348" in docs/cc-parity/changelog/2.1.347-2.1.351.md. 65 are rows D348-01 to D348-65 in changelog order; 39 are n.a. as a group (sxh has no counterpart) and have no row:
  - Windows / Git Bash / PowerShell: items 6 (rm of home in Git Bash), 63 (editors saving large files), 69 (Git Bash speed, ssh agent);
  - cloud and Remote Control: 21 (rewinds in cloud and `claude remote-control` sessions), 61 and 62 (Remote Control: archived session reopened; sign-out on deleting a background session), 68 (branch behind base in Remote Control and cloud sessions);
  - macOS keychain: 33 (`git-subdir` plugins in private repositories);
  - Foundry, Bedrock: 44 (dated model IDs on Foundry), 45 (`anthropic-user-profile-id` on Bedrock);
  - OpenTelemetry: 46 (gRPC TLS by IP), 73 (third-party plugin names in OTel data);
  - startup speed: 67 (many plugin skills);
  - self-hosted runner: 79–86 (8 items);
  - [VSCode]: 87–97 (11 items); [Claude Code on the web]: 98–101 (4 items); [Remote Control]: 102; [Claude Tag]: 103, 104.
- Item numbers above are positions in the 2.1.348 list (1-based). Row ID to item: D348-01..05 = items 1–5, D348-06..19 = 7–20, D348-20..31 = 22–32 skipping 33 (D348-20 = 22, D348-31 = 34), D348-32..40 = 35–43, D348-41..54 = 47–60, D348-55..59 = 64–66 and 70–71, D348-60 = 72, D348-61..65 = 74–78.
- Counts of the 65 rows by sxh status: **matching 20**, **gap 20**, **partial 9** (D348-03 counted here; it is partial/adapted), **unknown 5** (D348-09, 23, 26, 32, 56), **adapted 3** (D348-51, 52, 64), **n.a. 8** (D348-11, 24, 39, 43, 46, 60, 61, 63).
- Method: every candidate string was counted in bundle-2.1.347.js and bundle-2.1.348.js with `grep -F -c`; "new in 348" means 347=0, 348≥1. Snippet diffs (`grep -o` with context, then `comm`) were used to find candidates, and each was re-counted, since a context diff also shows strings whose neighbours moved. Several first candidates (`beta_header_refused`, `plan_classifier_backed`, the FileHistory restore texts, the pkill/pgrep shadows, `Auto-memory is shown below.`) turned out to be in 347 already; the rows say so.
- The theme row (D348-55) compares the sorted list of `rgb(a,b,c)` literals of both bundles (67 differing lines); a token-by-token map to sxh's palette is still to do.
- D348-59's block shape (own block, `> ` quoting) is taken from the context a live Claude Code session of this week (2.1.348 or later) gives its model, plus the new note string; a recording-stub capture of 2.1.348 should confirm it before the change is made.
- Unsettled, with the probe that settles each: D348-01 (attachments field shape: UserPromptSubmit hook dumping stdin, prompt with an image and a PDF), D348-32 (`/branch` then SendMessage to an earlier agent), D348-56 (2.1.348 prompt after a blocked compound command in auto mode).
- No Go code changed and no tests run (brief). Scratch in /tmp/cc351-cl348 removed at the end.

### 2.1.349 to 2.1.351

- Counts (54 rows): matching 8 (D349-08, 09, 10, 20, 21, 25, 26, 32); partial 4 (04, 15, 18, 22); gap 15 (03, 05, 07, 14, 27, 29, 31, 34, 43, 44, 45, 46, 50, 53, 54); differs 1 (51); adapted 3 (01, 06, 49); n.a. 4 (02, 33, 42, 52); unknown 19 (11, 12, 13, 16, 17, 19, 23, 24, 28, 30, 35, 36, 37, 38, 39, 40, 41, 47, 48). Total 54.
- Not applicable as a group (33 items, no rows): Bedrock/Agent Platform `deniedModels` with no Opus; desktop/VS Code pasted email ending in a quoted line; cloud session restarts and background agents; `/web-setup` GitHub token; a scheduled task's cloud run shown as failed after cancel; the four OpenTelemetry items (`api_request` events missing, `cost_usd` per try, metrics and `llm_request` spans, Claude Desktop `OTEL_RESOURCE_ATTRIBUTES`); Remote Control slash commands sent mid-turn; Windows startup speed (x64); prompt suggestions in cloud, desktop and VS Code after 8 background-started turns; Windows auto mode with Cygwin/MSYS2 git; the two self-hosted runner items (`Explore`-named agents without trust; `--release-idle-session-min`); the sixteen `[VSCode]` items; `[Claude Code on the web]` failed command output over 30 KB. 54 rows + 33 = 87.
- 2.1.350 is not installed; 2.1.350 and 2.1.351 say only "Bug fixes and reliability improvements". Their bundle difference (349 → 351) is covered by the strdiff agent, not here.
- Method: the 2.1.348 and 2.1.349 extracts were not written yet, so strings were counted in the binaries (`grep -a -F -o | wc -l`) and read with `tail -c +OFFSET | head -c N`; a 348→349 literal diff (`strings -n 25`, split on quotes, `comm`) was used to find new texts and deleted afterwards. Much of 2.1.349's code is bytecode-held, so the behaviour of most fixes is "changelog only"; the rows marked unknown name the probe that would settle them. No live probes were run.
- Side finding for cl348: 2.1.348 already has the McpEvents refusal `The server, the event, the arguments or the description holds text that a card may not show as it is, such as line breaks, curly quotes, runs of spaces, marks of no width, what looks like a token or a description of over …` (`… If they are in the description, reword it.`), absent from sxh (internal/extensions/module/mcp_events.go has only eventsCardTooLong).

### Live captures and options

- Counts: 27 rows. O (7): 2 gap (O-04, O-05), 1 adapted (O-03), 3 n.a. (O-01, O-02, O-06), 1 matching (O-07). W (20): 14 gap, 2 partial (W-13, W-15), 2 adapted (W-19, W-20), 2 matching (W-17, W-18). Of the 14 W gaps, 8 are new in 2.1.347-2.1.349 (W-01, W-08, W-09 in 347; W-02, W-07, W-10 in 348; W-04, W-05 in 349) and 6 predate 2.1.346 (W-03, W-06, W-11, W-12, W-14, W-16).
- 2.1.349 -> 2.1.351: no difference at all in any help page or captured request.
- Help pages wrap at 80 columns whatever COLUMNS says (env -i, no tty); compare pages of one run, not across machines.
- Probes: hidden-option candidates were every `--name` token new in the bundles since 2.1.341 (219 for 341->348, 78 for 348->349, 4 for 349->351), probed on the root (and on `mcp list` for 349). Subcommand hidden options other than `mcp list` were not re-probed (as for cc-2.1.341-options.txt). The fast-path flags `--settings-schema`, `--check-settings-text`, `--runner-declares`, `--daemon-worker` (older than 2.1.341) are accepted but are in neither options file.
- `--voice-call-helper` starts a helper that waits on stdin; the probe's 20 s timeout ended it.
- Capture method: [requests/NOTES.md](captures/cc-2.1.351/requests/NOTES.md). The proxy of scripts/cc-capture-proxy.py forwards to the gateway, which serves no Claude model, so a self-answering stub (same recording format, canned SSE replies and tool calls) was used instead. Requests needed `NO_PROXY=127.0.0.1,localhost` next to the dead `HTTPS_PROXY`, or Claude Code 2.1.351 sends its API call into the proxy and retries ("Connection error").
- The terminal session opens in auto mode on a fresh home (shows "auto mode on"), so terminal requests carry `safeguards` and the afk betas.
