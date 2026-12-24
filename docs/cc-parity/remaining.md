# What remains to reach Claude Code parity

> **Superseded snapshot (note of 2026-12-24).** This list describes
> v0.1.49 (2026-12-09) and is kept as history; it is not the current
> state. Most of what it calls gap, partial, planned or "in flight" has
> been built since. One example: agent teams (item 14 and "Agent teams
> and team messaging" below) exist since v0.1.72 (`internal/teams`,
> `internal/application/agents_teams.go`, [docs/protocol/agents.md](../protocol/agents.md) §7).
> The current state is in:
> the `sxh:` status of each fact in [knowledge/](knowledge/) (entry
> point [KNOWLEDGE.md](KNOWLEDGE.md));
> [docs/tui/traceability.md](../tui/traceability.md) for each requirement;
> [gap-wave-2026-12-13.md](gap-wave-2026-12-13.md) and the later
> `diff-*.md` studies for the figures and the gap lists;
> [docs/differences-from-cc.md](../differences-from-cc.md) for the
> owner's deliberate differences.

Part of the [Claude Code knowledge base](KNOWLEDGE.md). This is the single
list for waves 2 to 4 of the plan in [ANSWERS.md](../../ANSWERS.md)
(2026-12-08, "plan to reach 100% parity"). It was made on 2026-12-08 by
wave 1 ("measure") against **origin/main cf0bba63** (v0.1.48), and
refreshed on 2026-12-09 against **origin/main 5f31ba7f (v0.1.49)**, where
`worktree-agent-parity2` is merged. Items parity2 finished are marked
"done in v0.1.49"; `worktree-agent-commands` (command groups A–F) is still
in flight and named where it covers an item. The owner's answers of
2026-12-09 are applied (section "Owner decisions" below).

Sources of this list:

- every requirement in [docs/tui/research/requirements.md](../tui/research/requirements.md)
  (940 rows on v0.1.49; all have a [traceability](../tui/traceability.md) entry);
- every fact in [knowledge/](knowledge/) whose sxh status was `?`, `req`,
  `gap`, `partial` or `differs` (now set to matching, deviation, adapted,
  not applicable, gap, partial or unknown, with evidence);
- the [2.1.337 → 2.1.339 diff](diff-2.1.337-2.1.339.md).

## Parity figures

**Requirements** ("parity" = done + n.a. over all rows):

| | done | partial | gap | planned | n.a. | no entry | parity |
|---|---|---|---|---|---|---|---|
| Before (traceability.json, 889 rows with an entry) | 772 | 77 | 26 | 4 | 10 | 39 | 782 / 889 = **88.0 %** |
| Before (the generated matrix, 927 rows*) | 771 | 77 | 26 | 28 | 25 | – | 796 / 927 = **85.9 %** |
| After wave 1 (cf0bba63, 928 rows) | 800 | 74 | 32 | 0 | 22 | 0 | 822 / 928 = 88.6 % |
| **After the v0.1.49 merge and the owner decisions (940 rows, 2026-12-09)** | **812** | **74** | **28** | 0 | **26** | 0 | 838 / 940 = **89.1 %** |

\* The matrix counted rows with no entry as `planned` (or `n.a.` when the
applicability said so); one row has no P0–P3 priority and is left out of
its summary. The "889" quoted on 2026-12-08 left out the 39 rows without
an entry; they are now 8 done, 9 partial, 11 gap and 11 n.a.

Open P0/P1 rows: 54 before, 41 after wave 1, 39 now (parity2's 12 new rows are all done and its other fixes closed clauses inside rows that stay partial for other reasons; 2 P1 gaps were dropped by the owner decisions).

The v0.1.49 merge adds 12 requirement rows (AGENT-35, TOOL-112/113, PERM-37/38, NET-24, EXT-25, MEM-20/21, REND-26/27, HUB-37), all done. The owner decisions of 2026-12-09 move 4 gap rows to n.a. (MSG-13, MSG-23, CMD-50, HEAD-10: sxh additions not shipped, dropped).

**Knowledge facts** (2,087 facts in knowledge/01–21; "parity" = matching
or an owner-approved deviation over all facts):

| | matching | deviation | adapted | not applicable | partial | gap | unknown | `?` / `req` / differs / other | parity | with adapted + n.a. |
|---|---|---|---|---|---|---|---|---|---|---|
| Before | 794 | 105 | 76 | 56 | 26 | 44 | 0 | 594 / 263 / 38 / 91 | 899 = **43.1 %** | 49.4 % |
| After wave 1 (cf0bba63) | 1,272 | 135 | 138 | 87 | 315 | 125 | 15 | 0 | 1,407 = 67.4 % | 78.2 % |
| **After the v0.1.49 merge (2,088 facts, 2026-12-09)** | **1,301** | **137** | **137** | **87** | **300** | **111** | **15** | 0 | 1,438 = **68.9 %** | **79.6 %** |

The knowledge figure moved most because 857 facts had no recorded status
(`?` or `req`); 440 facts are now known to be partial or gap, which is the
work below. "Adapted" facts are equivalents recorded in a requirement's
applicability (for example sxh event names instead of Claude Code's);
counting them and the not-applicable facts as parity gives 78.2 %.

Status changes of requirements in this refresh: 30 rows moved up (for
example REND-22 → done: it is `maxProseWidth`; HUB-19 → done: `!` jobs
exist; ARCH-04/07/08, STANCE-08/10/13, LAUNCH-07/15/19, CFG-01/02, PERM-15
→ done), 3 moved down (A11Y-03, EXT-03, EXT-04 → partial: the details
in the notes), 3 planned rows became gaps (AGENT-16, MSG-22, MSG-23:
not scheduled), 39 rows got their first entry. The full list is in the git
history of `docs/tui/traceability.json` (wave-1 commits).

## Proposed waves

Rules (from CLAUDE.md and the plan): at most four implementers at once,
disjoint files, Fable model (Opus 5.5 when rate-limited), each agent
compares its area with Claude Code 2.1.339 and finishes every difference.
Sizes: S ≤ ½ day, M ≈ 1 day, L ≥ 2 days of agent work.

### Wave 2: large gaps (four agents)

The draft groups hold, with these changes from the evidence: the
response-width cap and session-less shell jobs are already done (REND-22,
HUB-19); `@` session handles are dropped (no Claude Code counterpart; owner
decision 2026-12-09, question 12); the 2.1.339 /usage approximate view joins group C; the
2.1.339 /code-review changes go to wave 3 group 3D.

| Group | Items (headings in the detail sections below) | Main files | Size |
|---|---|---|---|
| **A. Hooks** (done in v0.1.52) | Lenient hook config parsing (`if`, `once`, `args`, `shell`, unknown events drop one entry); common hook input fields (prompt_id, permission_mode, effort, scratchpad_dir, tool result objects; duration_ms and agent_id/agent_type are done in v0.1.49); hook JSON answers (PreToolUse allow/ask/defer/updatedInput, PermissionRequest updatedInput/updatedPermissions/interrupt, PostToolUse updatedToolOutput, sessionTitle, reloadSkills, initialUserMessage, PreCompact instructions, 10,000-char cap); parallel and deduplicated hooks; handler types http (Claude Code's trust model with `allowedHttpHookUrls` and `httpHookAllowedEnvVars`, question 5), prompt, agent, mcp_tool; async, asyncRewake, onFailure; usage fields (EXT-24); non-blocking errors in the transcript; notification types and AskUserQuestion hooks; hook environment; `stop_hook_summary` row; CLAUDE_EFFORT. | internal/hooks, internal/config (HookSpec), internal/extensions/module/hooks*.go, stophook.go | L (≈ 3 L + 4 M + 5 S) |
| **B. Input** (done in v0.1.54; reduced modes stay in 3C) | Image paste and image turn input (`[Image #N]` chips, Ctrl+V); amend before approve (PERM-05: re-validate `updated_input`, advertise `permission_amend`, TUI editor); thinking toggle (Alt+T dialog, thinking env variables); effort keys, slider remainder (REND-23, KEY-15) and the cache-miss confirmation; prompt suggestions (example placeholder, enable and skip rules); `@` mentions attach file and MCP resource content; several skills in one message (EXT-06); Ctrl+Enter send now; Ultracode toggle; spell check (build it, question 4). | internal/tui/composer, internal/tui/app (input, dialogs/permission amend), internal/extensions/module/skills.go (render of several skills) | L (≈ 1 L + 6 M + 3 S) |
| **C. Usage and sessions** (done in v0.1.53) | Prompt-cache state (daemon report, /usage line, footer segment, statusLine `prompt_cache`); warm-cache confirmation before a model or effort change (SESS-22); usage attribution by skill, MCP server, agent type and schedule, plus 2.1.339's "Approximate · sessions on this machine only" local view; provider rate-limit headers; size notice on resume; context footer and context warning; `/metrics` token and cost series; Stats tab, `/recap` (CMD-29), `/autocompact` (CMD-12) after the commands merge. | internal/usage (or the daemon's usage store), internal/statusline, internal/tui/app (usage, footer), internal/provider (rate-limit headers) | L (≈ 1 L + 4 M + 4 S) |
| **D. Agents and rendering** (done in v0.1.55) | Agent colours (AGENT-18, per-theme values from the bundle); `⎿ Loaded <path>` row (MEM-04, reducer only); agent spawn block, waiting notice, tasks rows and agent detail; subagent activity short form; subagent limits as Claude Code (depth 3, 20 running, its env variables, auto-background at the timeout; question 13); agent definition frontmatter keys and the managed source (AGENT-10); worktree isolation leftovers (frontmatter `isolation`, sweep, branch in the TUI, `worktree.baseRef`); `/subtask` check after the commands merge; tmux mode details (session name, ExitWorktree kill/keep); child-view confirmations; foreground child output in the spinner token count. | internal/application/agents*.go, internal/ccprompt/agents*.go, internal/tui/transcript (agent rows), internal/tui/theme (agent colours) | L (≈ 2 L + 5 M + 5 S) |

### Wave 3: the partials (two rounds of four)

| Group | Items | Main files |
|---|---|---|
| **3A. Permissions, sandbox, shell** (done in v0.1.58) | Sandbox keys Claude Code applies and sxh only stores; permission prompt options and texts as Claude Code (one option written to `.claude/settings.local.json`, question 6); plan and mode texts; transcript JSONL permission fields; hook denials in Recently blocked; outside-file edit preview; shell wrappers stripped before matching; shell path check for relative arguments; Monitor removed with a Bash deny; auto-mode classifier details. | internal/permissions, internal/sandbox, internal/tools/builtin/bash*.go |
| **3B. Skills, plugins, MCP** | Skill frontmatter and substitutions; skill discovery and precedence (precedence done on worktree-agent-commands: CMD-72); listing budget and announcements; forked-skill records; skill shell expansions without a prompt and skill `allowed-tools` pre-approval (questions 7 and 8); plugin install and marketplaces as Claude Code (question 2); `/sandbox` writes project-local settings and sessions read project/local sandbox keys (done on worktree-agent-commands: CMD-73); skill name clashes in Claude Code's precedence (done: CMD-72); MCP output limits and annotations; elicitation URL mode, roots, status texts; connection details (403, timeouts, reconnect notice, protocol revision); resources tools; `/mcp` empty-state text; plugin.json keys; `/skills` toggles, `/plugin` texts and `/reload-plugins` record after the commands merge. | internal/extensions/module/skills*.go, internal/mcp, internal/plugins |
| **3C. Headless, configuration, launch** (done in v0.1.59) | stream-json and json output in Claude Code's shape; slash commands and skills in `-p`; print-mode details (stdin cap, budget with subagents, permission_denials); reduced modes `--bare`, `--safe-mode`, `--restricted` and `SXH_SIMPLE`/`SXH_SAFE_MODE` (read nowhere today); git status with `--system-prompt`; Claude Code env variables sxh does not read (C-input 16, 17; E-config "Command line leftovers", "Env variables of the TUI"); settings diagnostics and labels (`status.go` "stored" labels); stored keys sxh could act on; first-run theme chooser (LAUNCH-16); effort in the welcome header; new-session form; status line cancel and input fields; **2.1.339: project settings from ancestor folders** (live check first). | cmd/sxh, internal/settings, internal/runtime/agent/loop.go (user context), internal/tui/app (launch) |
| **3D. Wire, memory, tools, code review** (done in v0.1.57) | Request wire shape (`?beta=true`, default betas, `thinking.display`, redact-thinking); thinking budget clamp; effort `auto`, per-model downgrade, clamp and the output-limit "Lower the effort level" hint (HEAD-21); instruction controls (`CLAUDE_CODE_DISABLE_CLAUDE_MDS`, `--bare`), @import parsing, rule glob budget; memory index size error and frontmatter stamping; memory activity rows; memory recall and the stale-memory age reminder (question 1: Claude Code's reminder; MEM-15's claim checker dropped); Edit curly-quote matching; Grep time limit; PDF text mode; CronCreate `durable`; ExitWorktree checks; deferred tools that survive compaction; **2.1.339: /code-review `--include-nits` / `--include-pre-existing` and the second-look pass**. | internal/provider/anthropic, internal/memory, internal/ccprompt, internal/tools/builtin, internal/codereview |

Second round:

| Group | Items | Main files |
|---|---|---|
| **3E. TUI leftovers** | Side diff panel (REND-20, L); the Attachments key context for the question dialog's "Other" field (as Claude Code, from wave 2B); keybindings in Claude Code's contexts and action names; footer and dialog key tables; `?` panel entries; immediate commands set; status line JSON and triggers; `/hooks` dialog and detail (EXT-03, after the commands merge); goal row hint; AskUserQuestion review warning; background-tasks pill colour; fresh-session placeholder; `/btw` retry row; terminal modes (DEC 2026 under tmux, 2031); mouse all-motion in the hub; `▔` rule under a dialog; last response in the external editor; `CLAUDE_AX_SCREEN_READER` (A11Y-03); thinking phrases (REND-14); syntax highlighting of diffs (REND-04). | internal/tui (app, transcript, footer, keys) |
| **3F. Agents and background leftovers** | `CLAUDE_CODE_MAX_TOOL_USE_CONCURRENCY` now that read-only calls run in parallel (from 3B/3C); Sandbox violations as Claude Code (owner decision 2026-12-09): a monitor of refused file writes, and the proxy asking about a host off the allow list (`internal/sandbox`); plan mode after a bypass session (sxh applies Claude Code's rule to a session that entered bypass too; check); Agent tool `cwd` parameter: Claude Code's EnterWorktree refusal in an isolated subagent says "spawn an Agent with `cwd`" (check the schema, add `cwd` or cut the sentence; from wave 2D); Goal: API-error re-prompt and the impossible verdict; background shell watchdog texts, time limit and 5 GB kill; grouped notice for stopped agents; subagent report scanning; ScheduleWakeup result shape; subagent tool set and start context; subagent API-error texts and retry progress; built-in agents and their switches; SubagentStart/Stop notifications; agents view settings and `--json` fields; cron jitter, IDs and switches; hub preferences in the daemon; messages that move a long command to the background; large workflow warning. | internal/application (background, goal, cron), internal/runtime/agent |
| **3G. Storage and sessions** (done on worktree-agent-store3g) | Transcript fact rows and request records; `compact_boundary` and attachments in `~/.sxh`; global file keys and project defaults; system prompt snapshot on by default (question 18); client mark on another client's message; rewind limit of 100 checkpoints per session (question 21). | internal/homestore, internal/history |
| **3H. Commands after the merge** | Re-measure every CMD row once `worktree-agent-commands` is merged (its audit, docs/cc-parity/commands-audit.md, lists what it fixes); then `/heapdump`, `/cd` and `Cd(path)` rules, command registry (completion providers, state predicates, plugin namespacing), `/scroll-speed` (CMD-42), `/background` (CMD-18). | internal/tui/app/cmd_*.go, internal/commands |

### Wave 4: owner decisions

Answered on 2026-12-09 (next section). Every answer that follows Claude
Code is work in the wave 2 and 3 groups above; the deviations are
recorded in [differences-from-cc.md](../differences-from-cc.md).

### Wave 5: verification

The side-by-side harness of the plan. The 2.1.339 diff showed that the
string table cannot reveal numbers or gate defaults; the harness's request
captures are the way to compare them.

## Owner decisions (2026-12-09)

These answers apply to the 27 questions below:

- **Default rule:** every question below that is not listed here follows Claude Code exactly. This covers questions 1, 3, 4 and 9–27; for example, 1 becomes the age reminder and drops MEM-15's checker. The exceptions:
  - sxh additions with no Claude Code counterpart (12 `@` handles and message hooks, 24 palette, 25 completions) are dropped, unless they are already shipped and harmless; in that case they are recorded as sxh additions.
  - The privacy constraints still hold: nothing is sent to Anthropic, and account, login and telemetry stay unwired.
- **2. Plugin install and marketplaces:** as Claude Code (its marketplaces and install flow).
- **5. http hooks:** Claude Code's model: after trust, with the managed `allowedHttpHookUrls` and `httpHookAllowedEnvVars`.
- **6. Permission grants:** as Claude Code (the default rule).
- **7 and 8. Skill `allowed-tools` and `!cmd` expansions:** as Claude Code (pre-approved, no prompt).
- **Sandbox credentials (2026-12-09, from wave 3A):** `mask` credentials and `network.tlsTerminate` stay fail-closed (no TLS termination, no credential injection); recorded in differences-from-cc.md §8.
- **Ctrl+R (2026-12-09, owner report):** Claude Code 2.1.339 has a history picker instead of the inline `search prompts:` search sxh matched; COMP-06 is reopened and given to group 3E.
- **Unverifiable Claude Code features (2026-12-09):** build from a best guess, each marked as a guess in the docs: `CLAUDE_CODE_MANAGED_SETTINGS_PATH`, `policyHelper`/`policyHelpers`, plugin dependencies, `plugin eval`, MCP 2026-07-28 with MCP-served skills and `WaitForMcpServers`, and the unread environment variables listed in differences-from-cc.md.
- **`/plugin` Installed tab (2026-12-09):** as Claude Code 2.1.339, with MCP servers and skills, their token size and usage.
- **MCP call limits (2026-12-09):** Claude Code's, kept.
- **Pull request worktrees (2026-12-09):** fetch with the user's git config and credential helper.
- **Sandbox violations (2026-12-09, from wave 3A):** as Claude Code: a monitor of refused file writes and the proxy's prompt for a host off the allow list (group 3F).
- **Slash-command questions (2026-12-08):**
  - the loops pane is removed;
  - `/exit` keeps sxh's "(still running)" and "keeps running" lines (deviation);
  - skill name clashes follow Claude Code's precedence;
  - `/sandbox` writes project-local settings, as Claude Code.

How the decisions change this list (applied 2026-12-09):

- Every question answered "as Claude Code" stays a gap to implement in
  the wave 2 and 3 groups above (they now name the decision): 1 (age
  reminder, MEM-15's checker dropped), 2, 3, 4, 5, 6, 7, 8, 9, 10
  (Claude Code's "Claude needs your permission" text), 11, 13, 14, 15
  (no AskUserQuestion in subagents), 16, 17 (prompt suggestions off),
  18, 19, 20, 21, 22, 23, 26 (Claude Code's choice for each item; sxh's
  additions REND-07 "Enter on the focused item" and MEM-16's save turn
  are dropped).
- sxh additions with no Claude Code counterpart (12, 24, 25): none is
  shipped, so all are dropped: MSG-13, MSG-23, CMD-50 and HEAD-10 are now
  n.a. in [traceability.json](../tui/traceability.json).
- Question 27: parity2's exact hook matchers are Claude Code's, so they
  are not a departure (the behaviour change is in CHANGELOG.md);
  AGENT-20's update notice (owner decision 2026-12-07) is now recorded in
  [differences-from-cc.md](../differences-from-cc.md); the thinking budget
  has no recorded decision, so by the default rule it becomes Claude
  Code's clamp, max(1024, min(max_tokens − 1, budget)), in group 3D.
- The `/exit` deviation is recorded in differences-from-cc.md §8.

## Questions for the owner

Each question gives Claude Code's behaviour, sxh's, and the options. The
detail sections hold the evidence.

1. **Stale-memory claims.** Claude Code never checks what a memory
   claims; a Read of an auto-memory file older than a day, and a recalled
   memory, start with "This memory is N days old. Memories are
   point-in-time observations, not live state — claims about code behavior
   or file:line citations may be outdated. Verify against current code
   before asserting as fact." MEM-15 asks sxh to check claims.
   (A) do what Claude Code does and drop MEM-15's checker (recommended);
   (B) A plus MEM-15's path-claim checker as an sxh addition;
   (C) keep only the system-prompt sentence and record the missing
   reminder as a deviation.
2. **Plugin install and marketplaces** (EXT-15, EXT-16, `/plugin`
   Discover/Marketplaces tabs, plugin uninstall, `claude plugin` CLI).
   (a) no network install, local directories only (deviation);
   (b) git or path marketplaces with pinned commits and a digest review
   before install; (c) Claude Code's marketplaces as they are.
3. **Plugin UI mods** (EXT-20; 2.1.339 adds plugin panels and mod forms).
   Out-of-process sandboxed mods with a declarative UI protocol / WASM in
   the TUI / never (deviation).
4. **Spell check.** Claude Code 2.1.337 has a spell check in the composer
   (`spellcheck`, "Color of misspelled words…" setting). Build it (M) or
   record it as a deviation?
5. **http hooks trust model.** Claude Code runs project http hooks after
   trust, with managed allow-lists `allowedHttpHookUrls` and
   `httpHookAllowedEnvVars`. Same model / an extra confirmation per URL.
6. **Permission prompt grants.** sxh offers session and workspace grants
   kept in the daemon; Claude Code offers one option written to
   `.claude/settings.local.json`. Align / keep sxh's grants (deviation).
7. **Skill `allowed-tools`.** Claude Code pre-approves the listed tools
   while the skill runs; sxh does not. As Claude Code / deviation.
8. **Skill shell expansions** (`!cmd` in a skill). Claude Code runs them
   without a prompt; EXT-04 says "runs under permissions". Claude Code's
   rule / keep prompting (deviation).
9. **Hook `terminalSequence`.** Claude Code forwards allow-listed OSC
   sequences (0/1/2/9/99/777, BEL). Implement / skip (deviation).
10. **Notification hook text.** "sxh needs your permission…" (product
    name, deviation) or Claude Code's literal "Claude needs your
    permission".
11. **MCP `readOnlyHint` / `idempotentHint`.** Honour them as Claude Code
    for parallelism and retries, or keep ignoring server hints (deviation).
    Also: record the missing MCP channel permission relay as a deviation
    or implement it.
12. **`@` session handles** (MSG-13) and **message hooks** (MSG-23): no
    Claude Code counterpart. Keep as sxh additions (scheduled) or drop.
13. **Subagent limits.** sxh: depth 1, 8 running, no env variables;
    Claude Code: depth 3, 20 running, env-configurable. Take Claude Code's
    or record sxh's as a deviation. Same for auto-background at the
    timeout (sxh off with an 8 MiB log cap; Claude Code on, sleep exempt,
    5 GB cap).
14. **Agent teams** (AGENT-16, experimental in Claude Code): build or
    record out of scope.
15. **AskUserQuestion in subagents.** sxh routes a child's question to the
    root; Claude Code does not offer the tool to subagents. Keep
    (deviation) or remove.
16. **SDK stream-json parity** (`-p --output-format stream-json`): in
    scope? If yes, keep sxh's `{type:event}` lines next to Claude Code's
    messages, or only behind `--include-sxh-events`?
17. **Prompt suggestions default.** Claude Code without its flag service
    is off; sxh is on. Keep on (deviation) / off.
18. **System prompt snapshot** default: Claude Code on, sxh off. Switch
    to on?
19. **Project agent memory place.** Claude Code: `<project>/.claude/agent-memory/`;
    sxh: `~/.sxh/projects/<slug>/agent-memory/`. Move / deviation.
20. **Untrusted workspace env.** Claude Code applies a project's env
    allow-list before trust; sxh waits for trust. Claude Code / deviation.
21. **Rewind retention.** sxh keeps 5,000 snapshot rows; Claude Code 100
    checkpoints per session.
22. **Session-only cron jobs.** Claude Code's default is session-only
    jobs; sxh persists them in the daemon. Add session-only / keep.
23. **`@` outside the workspace.** Claude Code lists paths outside the
    session roots; sxh confines `@`. Allow / keep (deviation).
24. **Command palette** (CMD-50, sxh-only requirement; D20 says no
    palette): drop the requirement or keep it (which key).
25. **Shell completions** (HEAD-10, Claude Code has none): drop or keep as
    an sxh addition.
26. **Small wording and key choices:** keep sxh's Alt+V "expand paste"
    (Claude Code binds Alt+V only on Windows); image paste key (Ctrl+V);
    REND-07's "Enter on the focused item" (sxh addition: build or drop);
    unknown-model notice text ("context window unknown" vs "context assumed
    to be 1m tokens"); price labels for third-party models in `/model`;
    MEM-16's pre-compaction save turn (drop or keep off by default);
    SESS-23's "verbose context size" clause; `/tui classic` (save and say
    it does not exist, or map to `--linear`); `SXH_SAFE_MODE`/`SXH_SIMPLE`
    per session or daemon-wide; the 30-minute unattended stop of
    background agents; deep-link URL scheme name; the sticky prompt header
    drawn on the user band (asked 2026-12-03, not in differences-from-cc.md).
27. **Owner decisions not yet recorded** in differences-from-cc.md (found
    while measuring): parity2's exact hook matchers; AGENT-20's decision;
    the Anthropic adapter raising `max_tokens` instead of clamping the
    thinking budget (21-output-limits).

## Claude Code 2.1.339 changes

From [diff-2.1.337-2.1.339.md](diff-2.1.337-2.1.339.md); everything else
sxh copies is unchanged.

### /code-review: --include-nits, --include-pre-existing and the second look
- IDs: CMD-44 (bundled skills); 2.1.339 diff #1, #2
- Claude Code: the description adds "On Opus 5.5 and Fable, at every level but max, nits and bugs that predate the change are left out unless you pass --include-nits or --include-pre-existing."; the recipe adds a second look over the hunks no finding touches, with five questions per hunk (text in the diff doc).
- sxh now: 2.1.337 description in `internal/codereview/codereview.go` (`Description`), 2.1.337 templates in `internal/codereview/templates.go`.
- Work: the two flags and their filtering by model, the new description, the second-look text; update the goldens (`bundled_e2e_test.go`, `codereview_test.go`).
- Checked 2026-12-09 (wave 3D) on `claude` 2.1.339 itself, against a local stand-in for the Messages API (isolated `CLAUDE_CONFIG_DIR`, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`; nothing sent to Anthropic): the skill listing and the `/` menu show the 2.1.337 description and argument hint (no sentence on nits, no `[--include-nits] [--include-pre-existing]`), 40 prompts (Fable 5.2, Sonnet 5, Opus 4.8, Haiku 5.5; five levels, targets, `--fix`, `--comment`, `--max-findings`) are the 2.1.337 prompts byte for byte, a forked review on Fable 5.2 at medium makes one request (no second look) and its result keeps `nit` and `pre_existing` findings. So the new description, the filter and the second look are switched on from Anthropic's server and are off in a Claude Code that asks no server, which is the Claude Code sxh copies. One thing shows by default: the two flags are read and taken out of the review target.
- Done in sxh: `--include-nits` and `--include-pre-existing` are read and kept out of the target (`internal/codereview`: `TestIncludeFlags`, `TestPromptsOfClaudeCode339` with the 40 captures). The description, filter and second look are not built: 2.1.339 ships no readable code for them (only the strings in the diff doc), and they are off without the server. Owner question in the wave 3D report.
- Size: S–M
- Files: internal/codereview, internal/tui/app (argument parsing)
- Depends on: none
- Owner decision: none

### /usage: local approximate breakdown
- IDs: SESS-26 area; 2.1.339 diff #5
- Claude Code: "Approximate · sessions on this machine only · shares overlap" above the Last 7d / Top MCP servers / Top plugins / Top subagents / Top skills rows.
- sxh now: no breakdown (see "Usage attribution" in group C).
- Work: part of group C's attribution item.
- Size: in C
- Files: as group C
- Depends on: usage attribution
- Owner decision: none

### Project settings from ancestor folders (checked 2026-12-09: no change)
- IDs: CONF (settings sources); 2.1.339 diff #4
- Claude Code: the `attributionProject` description now says "In a git repository, files in folders above the starting folder, up to the root, can count too, nearest first, unless Claude Code can't confirm that they are safe to read."
- sxh now: `<cwd>/.sxh/settings*.json` only (internal/settings).
- Work: confirm live with 2.1.339 (capture with a settings file in a parent folder of a repository); if confirmed, read ancestor settings files up to the repository root, nearest first, with the trust rule.
- Size: M (after the check)
- Files: internal/settings
- Depends on: a live check
- Owner decision: none
- Result (headless6, live 2.1.339, 2026-12-09): not confirmed for settings. In a trusted git repository R with `R/.claude/settings.json` `{"model": "gpt-6-luna"}`, `claude -p` started in `R/sub` sent its requests with the default model (the file was not read); the same file in the start folder was applied. The sentence exists only in the `attributionProject` description (which claude.ai Project a session counts toward: account-related, unwired in sxh). Nothing to implement.

### Interjection note and AskUserQuestion classification (checked 2026-12-09: no change)
- 2.1.339 adds "The user sent a message while you were working. It comes with this note, and the app already answered it in your voice…" (an app-side quick reply sxh has no counterpart for) and drops `classifyAskUserQuestion` / `CLAUDE_CODE_AUTO_MODE_CLASSIFY_ASK_USER_QUESTION`. Check both with a capture before any work; no change is planned.
- Result (headless6, 2026-12-09): the interjection note is in the 2.1.339 bundle only (0 hits in 2.1.337) and belongs to the app-side quick reply ("the app already answered it in your voice"), which needs claude.ai's app; in a live capture a message typed during a turn was queued and merged into the next prompt with no note in any request. `classifyAskUserQuestion` and `CLAUDE_CODE_AUTO_MODE_CLASSIFY_ASK_USER_QUESTION` are absent from 2.1.339 (2 hits in 2.1.337) and sxh has neither. No change.

## Detail sections

The items below come from the six area reviews of wave 1. Each gives the
requirement IDs and knowledge facts it closes, what Claude Code does (with
its source), what sxh does now, the work, its size, the files it touches,
what it depends on, and any owner question. Some items appear in two areas
when two reviews met them; the wave tables above name each once.



### Hooks, permissions, skills, plugins, MCP (review A)

#### Hooks

##### Hook events, matchers and timeouts of Claude Code 2.1.337 (done in v0.1.49)
- IDs: EXT-01; knowledge: 05-hooks.md: "Hook events listed in HL", "The full 2.1.337 bundle array has 35 events", "[docs] 33 events", "Matcher syntax", "[docs] Matchers", "Hook default timeout is 60 s", "[docs] Default timeouts", "Elicitation hooks", "A slash command fires UserPromptSubmit", "UserPromptExpansion fires about 90 ms", "PermissionDenied payload", "[docs] StopFailure matcher values", "On Esc or \"Chat about this\"", "[docs] `CLAUDE_ENV_FILE` is available only"; 04: "The PermissionDenied hook fires for classifier blocks"
- Claude Code: 35 events (bundle `var zc=[...]` @861155); exact-list or unanchored-regex matchers; default timeout 600 s, 30 s for UserPromptSubmit/Pre/PostModelSwitch, 10 s MessageDisplay, SessionEnd budget 1.5 s (`CLAUDE_CODE_SESSIONEND_HOOKS_TIMEOUT_MS`); Interrupt instead of Stop on Esc; StopFailure on API errors; CLAUDE_ENV_FILE for SessionStart, Setup, CwdChanged, FileChanged.
- sxh now (v0.1.49): all 35 events (internal/hooks/hooks.go Events), Claude Code's exact matchers (hooks.MatchEvent), per-event default timeouts and the SessionEnd budget (hooks.TimeoutOf), Interrupt instead of Stop, StopFailure, CLAUDE_ENV_FILE for Setup, CwdChanged and FileChanged (hooks_events.go, hooks_files.go); tests hooks_cc35_e2e_test.go. The knowledge statuses were re-checked on 2026-12-09.
- Work: none.
- Size: –
- Files: internal/hooks, internal/extensions/module/hooks*.go
- Depends on: none
- Owner decision: the exact matchers follow Claude Code (question 27, default rule); the behaviour change for sxh users is in CHANGELOG.md. Not a departure, so nothing in differences-from-cc.md.

##### Common hook input fields
- IDs: EXT-01; knowledge: 05-hooks.md: "Common payload fields", "On this build the interactive permission_mode", "UserPromptSubmit: {prompt_id", "PreToolUse: {tool_name", "Stop payload", "PermissionRequest payload", "[docs] Common hook input fields"
- Claude Code: every event carries session_id, transcript_path, cwd, hook_event_name; turn-scoped events add prompt_id (absent before the first input) and permission_mode (manual sent as "default"; interactive auto sends "auto"); tool and Stop events add `effort:{"level":…}`; scratchpad_dir (v2.1.257); inside a subagent session_id is the main session and agent_id/agent_type are added; PostToolUse adds duration_ms and the tool's own result object (`{"success":true,"commandName":"my-skill"}` for Skill); PermissionRequest has no tool_use_id and may carry `permission_suggestions:[{type:"addRules",rules:[…],behavior:"allow",destination:"localSettings"}]`; Stop adds background_tasks[] and session_crons[] (captures/permission-modes/claude-code/hooks.jsonl; hooks-lifecycle-study.md §1.3, §2.3; bundle `hook_event_name:"PreToolUse",tool_name:e,tool_input:s,tool_use_id:o` @14912067).
- sxh now: hooks.Payload sends turn_id instead of prompt_id, no permission_mode, effort, scratchpad_dir, duration_ms (PostToolUse), permission_suggestions, background_tasks, session_crons; tool_response is `{output, is_error[, bashEditDiff]}` (internal/extensions/module/hooks.go postToolUse); duration_ms and agent_id/agent_type inside subagents are done in v0.1.49 (internal/hooks/hooks.go Payload); the rest is not.
- Work: add prompt_id (the turn's prompt id; keep turn_id as an sxh extra), permission_mode (the session's mode in CC spelling, "default" for manual), effort {level} on tool and Stop events, scratchpad_dir (the session scratchpad when one exists), duration_ms on PostToolUse, CC's tool result objects per tool in tool_response (reuse the transcript's toolUseResult shape that the ~/.sxh/projects JSONL writer already builds), permission_suggestions from the permission request's suggested rules, background_tasks/session_crons on Stop, and the parent session_id + agent_id/agent_type for hooks fired inside subagents. Tests: payload golden per event against hooks.jsonl captures.
- Size: M
- Files: internal/hooks/hooks.go (Payload), internal/extensions/module/hooks.go, stophook.go, hooks_events.go (after parity2), internal/application (turn prompt id, mode, effort accessors)
- Depends on: none (parity2 merged in v0.1.49)
- Owner decision: none

##### Hook JSON answers: PreToolUse allow/ask/defer/updatedInput and the other output fields
- IDs: EXT-01; knowledge: 05-hooks.md: "[docs] PreToolUse output", "[docs] PermissionRequest output", "[docs] SessionStart output", "[docs] Universal JSON fields", "[docs] Stdout counts as JSON only", "[docs] On exit 0, plain stdout", "[docs] Exit 2 blocks"
- Claude Code: PreToolUse permissionDecision allow|deny|ask|defer with precedence deny > defer > ask > allow across hooks; allow skips the prompt (deny rules still win); ask forces the prompt labelled `[settings]`/`[plugin:<name>]`/`[skill]` (bundle `Hook ${name} requires confirmation for this ${t}…[${hookSource}]` @33239573); defer (`A PreToolUse hook (${e}) deferred this call.` @13274609); updatedInput replaces the whole input; exit 2 stays a block even if JSON says allow. PermissionRequest decision {behavior, updatedInput, updatedPermissions, message, interrupt}. PostToolUse updatedToolOutput replaces the result. SessionStart initialUserMessage (-p), sessionTitle, reloadSkills; UserPromptSubmit sessionTitle. continue:false + stopReason stops Claude; systemMessage shown to the user; terminalSequence (OSC 0/1/2/9/99/777, BEL only). PreCompact plain stdout becomes compaction instructions. Texts capped at 10,000 chars, the excess saved to a file with a 2,000-char preview.
- sxh now: internal/hooks/hooks.go run reads decision/permissionDecision/decision.behavior but internal/extensions/module/hooks.go preToolUse acts only on block/deny; PermissionRequest allow/deny/message only; PostToolUse appends `[hook] …` to the result; systemMessage only a fallback message; no terminalSequence, initialUserMessage, sessionTitle, reloadSkills; PreCompact stdout unused (RunPreCompact); texts clipped at 8 KiB (maxMessage). Done in v0.1.49: continue:false as a stop (Outcome.Stopped) with systemMessage, watchPaths, suppressOriginalPrompt, PreSkillShellCommand's updatedInput, PermissionDenied retry.
- Work: (1) PreToolUse: aggregate decisions with CC's precedence, allow → skip the permission prompt unless a deny/ask rule applies (pass a hook verdict into the permission check), ask → force the prompt with the hook source label, defer → CC's defer text, updatedInput → re-validate and run with it; (2) PermissionRequest updatedInput, updatedPermissions (apply as session rules / settings destination), interrupt (end the turn); (3) PostToolUse updatedToolOutput replaces the result; (4) SessionStart initialUserMessage (print mode), sessionTitle (session.rename), reloadSkills (extensions.reload); UserPromptSubmit sessionTitle; (5) systemMessage as a user-visible notice record; terminalSequence forwarded to the TUI (allow-listed OSC); (6) PreCompact plain stdout appended to compaction instructions; (7) 10,000-char cap with overflow file and 2,000-char preview.
- Size: L
- Files: internal/hooks/hooks.go, internal/extensions/module/hooks.go, internal/permissions (hook verdict input), internal/application/permissions.go, internal/history/compact.go, internal/tui (systemMessage, terminalSequence rendering)
- Depends on: none (parity2 merged in v0.1.49)
- Owner decision: terminalSequence lets a hook write terminal escape sequences through the TUI: implement CC's allow-list (OSC 0/1/2/9/99/777, BEL) or leave it out? Options: implement as CC / skip and record a deviation.

##### Run matching hooks in parallel, deduplicated
- IDs: EXT-01; knowledge: 05-hooks.md: "[docs] Structure is event → matcher group → handlers", "User-level hooks fire before project-level hooks"
- Claude Code: matching handlers of one event run in parallel; identical handlers (same command/type) from several files run once; at most 12 prompt/agent hooks run at once; a JSONL `system` row `stop_hook_summary` {hookCount, hookInfos[{command,durationMs}]} lists Stop hooks with user before project (hooks-lifecycle-study.md §1.5).
- sxh now: hooks.DispatchObserved runs the selected hooks one after another and stops at the first block (internal/hooks/hooks.go); no dedup; no stop_hook_summary row in the ~/.sxh/projects transcript. Same on v0.1.49.
- Work: run selected hooks concurrently (keep the order of results for messages and the n/m progress), dedupe identical command strings across scopes, aggregate blocks/decisions after all finish; write the stop_hook_summary system row after Stop hooks.
- Size: M
- Files: internal/hooks/hooks.go (DispatchObserved), internal/extensions/module/hooks.go (run, progress), transcript writer (internal/homestore or wherever the CC-shaped JSONL is written)
- Depends on: Hook JSON answers (aggregation rules)
- Owner decision: none

##### Handler types http, prompt, agent, mcp_tool
- IDs: EXT-02; knowledge: 05-hooks.md: "Handler types http, prompt, agent, mcp_tool", "[docs] Five handler types", "[docs] Prompt hooks return", "[docs] Agent hooks are experimental"
- Claude Code: http POSTs the JSON input (headers may use `$VAR` only for names in allowedEnvVars); mcp_tool calls `server`/`tool` with `input` templated by `${path}` (plugin servers `plugin:<p>:<s>`); prompt asks the background model with `$ARGUMENTS` replaced by the input JSON (appended when absent) and expects `{"ok":bool,"reason":str,"impossible":bool}`, 30 s, continueOnBlock; agent runs a subagent with Read/Grep/Glob, up to 50 turns, 60 s (bundle `Hooks: Prompt hook error`, `Hooks: Agent hook error`, `tengu_agent_stop_hook_error`, hook_progress `promptText`); at most 12 prompt/agent hooks concurrently; default timeouts 600 s for command/http/mcp_tool.
- sxh now: config.HookSpec.UnmarshalJSON refuses any type but command (internal/config/extensions.go); nothing in flight.
- Work: a Handler interface in internal/hooks (command, http, mcp_tool, prompt, agent) sharing the Outcome; http with net/http (POST, headers with allowed env expansion, response body parsed like stdout, non-2xx = non-blocking error); mcp_tool through the extensions MCP pool (server resolved in the session's servers, `${path}` templating over the input JSON); prompt through the daemon's background/small model call (the goal evaluator's client) with CC's prompt and the {ok, reason, impossible} answer mapped to block/allow; agent through the subagent runner with a read-only tool set and 50-turn cap; per-type default timeouts; concurrency limit 12 for prompt/agent; hooks.list and /hooks show the type; docs/protocol extensions hooks section; runtime.capabilities feature hook_handler_types.
- Size: L
- Files: internal/hooks (new handler files), internal/config/extensions.go (HookSpec fields: type, url, headers, allowedEnvVars, server, tool, input, prompt, model), internal/extensions/module/hooks.go, module.go (MCP pool access), internal/application (model call, subagent run), docs/protocol
- Depends on: Lenient hook config parsing
- Owner decision: http hooks send session data to a URL from a settings file; accept CC's trust model (project settings only after trust; managed allow-lists `allowedHttpHookUrls` and `httpHookAllowedEnvVars`, both in the 2.1.337 settings schema) or require an extra confirmation? Options: as CC / extra confirmation per URL.

##### async, asyncRewake and onFailure
- IDs: EXT-02; knowledge: 05-hooks.md: "[docs] `async:true`", "[docs] `onFailure: continue|block`"
- Claude Code: `async:true` (command hooks) runs in the background and cannot block; its additionalContext/systemMessage are delivered on the next turn; killed at -p teardown. `asyncRewake:true` wakes the idle session when the hook exits 2. `onFailure: continue|block` (v2.1.295): a PreToolUse timeout or crash blocks only with block; a PreModelSwitch timeout blocks.
- sxh now: no such fields; strict decoding refuses them (internal/config/extensions.go); a timeout never blocks (internal/hooks/hooks.go run).
- Work: async: start detached, record hook.executed when done, queue its context as a next-turn notice (the hook notice path in hooks.go hookNotes), kill at print-mode teardown; asyncRewake: on exit 2 enqueue the stderr as an input (application.EnqueueInput, as stophook.go does); onFailure: per-hook field, a timeout/start failure with block becomes a block, with CC's per-event default (PreModelSwitch blocks).
- Size: M
- Files: internal/hooks/hooks.go, internal/config/extensions.go, internal/extensions/module/hooks.go, stophook.go
- Depends on: Lenient hook config parsing
- Owner decision: none

##### Lenient hook config parsing; `if`, `once`, `args`, `shell`; skill and subagent frontmatter hooks
- IDs: EXT-01, EXT-02; knowledge: 05-hooks.md: "[docs] Common handler fields", "[docs] Hook locations"
- Claude Code: settings validation drops an unknown event or a bad entry with a warning (`hooks.${g}: unknown hook event; entry ignored`, bundle @920943) and keeps the rest; handler fields `if` (one permission-rule string, evaluated only on PreToolUse, PostToolUse, PostToolUseFailure, PermissionRequest, PermissionDenied, PreSkillShellCommand), `once` (skill frontmatter only), `args` (exec form), `shell` bash|powershell; hooks in skill frontmatter (while the skill is active) and in subagent frontmatter (only while that subagent runs).
- sxh now: config.HookSpec strict decoding: any unknown field or event makes LoadSettingsFile fail for the whole file (a problem is listed, none of its hooks run); flag-scope hooks with an error are skipped silently (settings_policy.go flagScopeHooks); no frontmatter hooks (internal/extensions/skills.go, internal/agents/definition.go have no hooks key).
- Work: decode leniently per entry, report dropped entries as problems with CC's wording; implement `if` with the permission-rule matcher (internal/permissions rule parsing) on the listed events; `args` exec form (no shell); `shell: bash` (powershell n.a. on Linux/macOS → problem); skill frontmatter `hooks` registered as session hooks while the skill is active (`once` removes after first run); subagent frontmatter `hooks` registered for the child session only.
- Size: M
- Files: internal/config/extensions.go, internal/hooks/hooks.go, internal/extensions/skills.go, internal/agents/definition.go, internal/extensions/module/hooks.go, module.go
- Depends on: none
- Owner decision: none

##### Non-blocking hook errors in the transcript
- IDs: EXT-01; knowledge: 05-hooks.md: "[docs] Exit 2 blocks, using stderr or the JSON reason"
- Claude Code: exit codes other than 0/2 show `<Event>:<subject> hook error` with `Failed with non-blocking status code: <stderr or "No stderr output">` (bundle `Mft="Failed with non-blocking status code: "` @13276671; attachment `hook_non_blocking_error`); Claude never sees stderr of a successful hook.
- sxh now: the failure is only in the durable hook.executed event; the TUI shows nothing (internal/tui has no hook.executed renderer).
- Work: render hook.executed with a non-zero, non-2 exit as CC's hook error line under the tool call or turn; keep it out of the model context.
- Size: S
- Files: internal/tui/transcript (new hook row), internal/tui/app/cmd_hooks.go
- Depends on: none
- Owner decision: none

##### Usage fields in SessionStart and Stop inputs
- IDs: EXT-24; knowledge: 05-hooks.md: "[docs] SessionStart input includes resume cache fields"
- Claude Code: SessionStart on resume: seconds_since_last_response, context_tokens, prompt_cache_likely_expired, estimated_cache_write_usd; Stop: background_tasks[], session_crons[].
- sxh now: none on SessionStart/Stop (hooks.Payload); v0.1.49 sends context_tokens on the model-switch events only.
- Work: fill the fields from session usage (last response time, context size), internal/application/promptcache.go (cache likely expired), price table when known (else omit USD), background tasks/schedules lists.
- Size: S
- Files: internal/hooks/hooks.go, internal/extensions/module/hooks.go
- Depends on: Common hook input fields
- Owner decision: none

##### Notification types and AskUserQuestion hooks
- IDs: EXT-01; knowledge: 05-hooks.md: "Notification payloads", "AskUserQuestion hook order", "[docs] Notification matcher values"
- Claude Code: Notification `{"message":"Claude needs your permission","notification_type":"permission_prompt"}` ~10 ms after PermissionRequest; `Claude is waiting for your input` / idle_prompt; agent_needs_input, agent_completed, auth_success, auth_storage_failure, elicitation_dialog, elicitation_url_dialog, elicitation_complete, elicitation_response, quota_auto_resume_*, plugin_notification. AskUserQuestion fires PreToolUse → PermissionRequest → Notification, PostToolUse with questions/answers/annotations.
- sxh now: permission_prompt only, message `sxh needs your permission to use <tool>: <summary>` (hooks.go onPermissionRequested); AskUserQuestion is an interaction (internal/tools/builtin/ask.go), so no PermissionRequest/Notification hooks fire for it; elicitation_response is sent since v0.1.49.
- Work: fire idle_prompt when a turn ends and nobody answered within CC's idle delay, agent_needs_input / agent_completed for background agents, elicitation_dialog/url/complete around the elicitation interaction, auth_* around mcp.authenticate; fire PermissionRequest + Notification for interaction tools (AskUserQuestion, ExitPlanMode) when raised, and let a PermissionRequest hook answer AskUserQuestion with updatedInput.answers as the headless path already does (headless_interactions.go); PostToolUse tool_response with questions/answers/annotations.
- Size: M
- Files: internal/extensions/module/hooks.go, headless_interactions.go, internal/interactions
- Depends on: Common hook input fields
- Owner decision: the message names the product: keep "sxh needs your permission…" (product name) or send CC's literal "Claude needs your permission"? Options: sxh wording (record as deviation) / CC text.

##### ConfigChange veto of files edited outside sxh-daemon
- IDs: EXT-01; knowledge: 05-hooks.md: "[docs] InstructionsLoaded matchers … ConfigChange"
- Claude Code: a ConfigChange hook can block any change except policy_settings; the loaded settings stay as they were.
- sxh now: settings.update changes are vetoed before writing (gateConfigChange, TestConfigChangeHookVetoes); a file edited outside the daemon is reloaded before the hook runs (hooks.go configChanged, cannotBlock).
- Work: internal/settings keeps the previous snapshot per workspace; on an external change run ConfigChange hooks first and keep the old snapshot when one blocks.
- Size: M
- Files: internal/settings, internal/application/settings.go, internal/extensions/module/hooks.go
- Depends on: none
- Owner decision: none

##### Hook environment
- IDs: EXT-01; knowledge: 05-hooks.md: "[docs] Hook processes lose `OTEL_*`"
- Claude Code: hook processes do not inherit OTEL_* exporter variables; no CLAUDE_MODEL.
- sxh now: internal/hooks/hooks.go run passes os.Environ() whole.
- Work: drop OTEL_* from the hook environment.
- Size: S
- Files: internal/hooks/hooks.go
- Depends on: none
- Owner decision: none

##### /hooks dialog as Claude Code
- IDs: EXT-03; knowledge: 05-hooks.md: "`/hooks` dialog", "[docs] `/hooks` is a read-only browser"
- Claude Code: read-only line with Learn more, event summaries, `All events` screen, [Local]/[Session] labels, `<Type> hook` detail with `Source:` row, disableAllHooks state (commands-audit.md /hooks).
- sxh now: internal/tui/dialogs/hooks without those; in flight: worktree-agent-commands (cmd-c 2efa0498, 0d7c6490).
- Work: merge worktree-agent-commands; then add the type label for the new handler types.
- Size: S
- Files: internal/tui/dialogs/hooks
- Depends on: none
- Owner decision: none

#### Permissions

##### Amend before approve: re-validate and enable in the TUI
- Status (2026-12-09, branch worktree-agent-perms3): verified done (v0.1.54). The amended input is evaluated again and a stricter verdict refuses it (TestApproveUpdatedInput, TestApproveUpdatedInputDenied); the gates approval_updated_input and permission_amend are advertised; TestPermissionAmendInputGate, TestPermissionAmendFieldView.
- IDs: PERM-05
- Claude Code: the prompt's `Tab to amend` adds feedback text to Yes/No (bundle `yesInputMode`, `noInputMode`, `editablePrefix` for the Bash rule prefix); hooks and SDK `updatedInput` replace the input. The sxh requirement asks to edit the command itself, then approve the amended version, both recorded.
- sxh now: permission.approve {updated_input} (feature approval_updated_input; internal/server/routes_permissions.go, internal/permissions/service.go, internal/tools/updated_input.go; TestApproveUpdatedInput) is recorded with the decision but is not re-evaluated; the TUI's Ctrl+E is gated on `permission_amend`, which no daemon advertises (internal/tui/daemonlink/gates_permissions.go).
- Work: run the amended input through Evaluate again (deny rules, protected paths, outside-working-dir checks, daemon state, classifier in auto) and refuse or re-ask when it is stricter; advertise the gate (or switch the TUI gate to approval_updated_input); L3 test: amend to a denied command is refused.
- Size: S
- Files: internal/permissions/service.go, rules.go; internal/server/routes_permissions.go; internal/tui/daemonlink/gates_permissions.go, internal/tui/dialogs/permission.go
- Depends on: none
- Owner decision: none

##### Hook denials in Recently blocked
- Status (2026-12-09, branch worktree-agent-perms3): verified done (v0.1.52). internal/extensions/module/hooks_blocked.go records permission.blocked {source: "hook", hook_event, command}; the dialog lists it (TestPreToolUseHookDecisions, TestPermissionsRecentlyBlockedAsClaudeCode).
- IDs: PERM-14
- Claude Code: Recently blocked lists auto-mode denials only (adapted requirement asks for policy, hook and dontAsk denials too).
- sxh now: permission.blocked records deny rules, plan, dontAsk, denyInsteadOfPrompting and classifier blocks; a PreToolUse/PermissionRequest hook denial is only an error tool result (internal/extensions/module/hooks.go preToolUse, permissionHooks). PermissionDenied hooks run since v0.1.49 (not the record).
- Work: record hook denials as permission.blocked {source: "hook", hook_event, command} and list them (Enter prefills nothing; show the hook).
- Size: S
- Files: internal/extensions/module/hooks.go, internal/permissions/check.go (recordBlockedWith exported or an application method), internal/tui/dialogs/permissions_rules.go
- Depends on: none
- Owner decision: none

##### Sandbox keys Claude Code applies and sxh only stores
- IDs: PERM-17
- Claude Code: 2.1.337 applies sandbox.network.allowUnixSockets / allowAllUnixSockets / allowLocalBinding / allowMachLookup / strictAllowlist / allowManagedDomainsOnly / httpProxyPort / socksProxyPort / tlsTerminate, sandbox.filesystem.denyWrite / denyRead / allowRead / allowManagedReadPathsOnly / disabled, ignoreViolations, enableWeakerNestedSandbox, enableWeakerNetworkIsolation, allowManagedExcludedCommandsOnly, credentials (source: internal/config/sandboxsettings.go sandboxStored, copied from CC's schema).
- sxh now (done on worktree-agent-perms3): every key is read into the session's sandbox (internal/config/sandbox.go, sandboxsettings.go) with Claude Code's rules on which settings files may set which key (internal/application/sandbox_scopes.go) and applied: denyRead/allowRead/denyWrite/disabled, credentials (files hidden, variables unset), allowAllUnixSockets, the weaker-isolation switches and --unsetenv in the bubblewrap backend (internal/sandbox/linux.go), the macOS keys in the Seatbelt profile (internal/sandbox/seatbelt.go, text tested on Linux), httpProxyPort/socksProxyPort through a relay (internal/sandbox/relay.go), ignoreViolations on the <sandbox_violations> block, WebFetch/Edit/Read rules merged into the lists; tests TestSandboxSettingsKeysApplied, TestBubblewrapDenyAndAllowRead, TestBubblewrapFilesystemDisabled, TestBubblewrapAllowAllUnixSockets, TestBubblewrapWeakerArguments, TestRelaySendsTrafficToTheUsersProxies, TestSeatbeltProfileKeys, TestSandboxSettingsKeysConfineCommands, TestSandboxSettingsKeysScopes. Not done: credential masking (mode mask hides as deny does) and network.tlsTerminate (accepted, no effect); windows, ripgrep and socatPath stay stored.
- Work: owner decision on credential masking and TLS termination (below); run the darwin backend on a macOS machine.
- Size: L
- Files: internal/sandbox (linux.go, seccomp_linux.go, proxy.go, darwin.go), internal/config/sandbox.go, sandboxsettings.go, internal/application/sandbox.go
- Depends on: none
- Owner decision: needed. Claude Code's credential masking (credentials mode `mask`, `awsPairs`, `sigv4`, `allowPlaintextInject`) and `network.tlsTerminate` make the sandbox proxy terminate TLS with its own CA and put real credentials into requests on the way out. sxh hides a masked credential as a denied one (fail closed) and ignores tlsTerminate. Options: (a) implement TLS termination and masking in the daemon's proxy; (b) keep the fail-closed behaviour and record it in docs/differences-from-cc.md.

##### Permission prompt options and texts as Claude Code 2.1.337
- IDs: PERM-01/02 area (done rows); knowledge: 04-permissions-and-modes.md: "Bash in manual mode", "Outside-read dialog", "Outside-write dialog in acceptEdits", "Reasons:", "2.1.337 prompt key row", "Prompt footer:", "[docs] \"Don't ask again\" choices", "`\"Don't ask again\"` for Bash"
- Claude Code: Bash `1. Yes / 2. Yes, and don't ask again for: <prefix> * / 3. Yes, and switch to auto mode / 4. No`, tip `· auto mode handles these prompts for you` (bundle `showEnableAutoModeOption`, `enableAutoModeDescription`); don't-ask-again writes `Bash(<prefix> *)` to the project's `.claude/settings.local.json`; plain `No`; reason `A variable in this command can't be checked before it runs`; key row adds `ctrl+x ctrl+k twice to stop background agents` while one runs; Agent prompt `Tool use` / `Launch a new agent`; outside write option adds the directory as a working directory and switches to acceptEdits.
- sxh now (done on worktree-agent-perms3): owner decision 2026-12-09 (question 6): as Claude Code. The answers are Claude Code 2.1.339's (docs/cc-parity/permission-prompts.md): one "don't ask again" answer written to .sxh/settings.local.json (scope local), `Yes, and switch to auto mode` with its tip, plain `No`, the amend placeholders and key rows, the variable reason, the background-agent hint, the web, Agent and MCP layouts with the About block (internal/permissions/grantoptions.go, internal/application/permissions.go, internal/tui/dialogs/permission.go; TestGrantOptions*, TestL3GrantScopesAcrossRestart, TestPermissionAnswersAsClaudeCode).
- Work: none.
- Size: M
- Files: internal/permissions/rules.go, grants.go, shell.go; internal/application/permissions.go; internal/tui/dialogs/permission.go
- Depends on: none
- Owner decision: sxh deliberately offers session and workspace grants kept in the daemon (shared by every client). Options: (a) align to Claude Code (one option, written to .sxh/settings.local.json); (b) keep sxh's grants and record the deviation in docs/differences-from-cc.md.

##### Transcript JSONL permission fields
- IDs: (SESS/STORE area); knowledge: 04-permissions-and-modes.md: "Rejection JSONL:", "Approval JSONL:", "The JSONL records a model-invoked Skill"
- Claude Code: tool_result rows carry `toolUseResult:"User rejected tool use"`, `toolDenialKind:"user-rejected"`, `toolDenialBeforeRun:true`, then a `rowSource:"harness"` user row; approvals carry `permissionDecision:{decision, source (user_temporary|config|…), grantScope, reasonCode}`.
- sxh now (done on worktree-agent-perms3): internal/homestore/transcript.go writes permissionDecision, toolDenialKind, toolDenialBeforeRun and the harness row (TestTranscriptPermissionFields).
- Work: none.
- Size: S
- Files: internal/homestore/transcript.go and its row builder
- Depends on: none
- Owner decision: none

##### Plan and mode texts still missing
- IDs: none (PERM-27 done); knowledge: 04: "ExitPlanMode dialog without auto", "Long mode names", "2.1.337 transcript notices", "Plan approval:"
- Claude Code: `Exit plan mode?` / `Claude wants to exit plan mode` / `1. Yes, and switch to default (ask each time) for this session` / `2. No` (bundle near "wants to exit plan mode", the `dn` branch); long mode names table `Zs` (`default (ask each time)`, `auto (no routine prompts; a reviewer model screens actions)`, …); notice `∷ Session was started with bypass permissions, so plan mode won't ask before most edits or commands…`; unknown model warning `⚠ Model "<m>" isn't recognized · context assumed to be 1m tokens · …`; the rejected plan kept in a rounded box.
- sxh now (done on worktree-agent-perms3): `Exit plan mode?` for an empty plan (internal/tui/dialogs/plan.go, internal/interactions/service.go; TestPlanPaneWithoutPlanAsksToExitPlanMode), the long mode name in its consent row (the only place 2.1.339 shows one), the bypass-plan notice and plan mode that does not ask in such a session (permission_bypass_started; TestPlanModeAfterBypassDoesNotAsk), the unknown-model warning with the assumed window (internal/tui/app/cmd_model.go); the rejected plan was already kept in a box.
- Work: none.
- Size: M
- Files: internal/tui/dialogs/plan.go, internal/tui/app/interactions.go, cmd_model.go, internal/tui/transcript
- Depends on: none
- Owner decision: none

##### /diff placement
- IDs: none; knowledge: 04: "Only `/diff` and `/btw` draw above the composer"
- Claude Code: /diff draws above the composer and leaves it usable.
- sxh now (done on worktree-agent-perms3): the dialog is a Panel above the composer (internal/tui/dialogs/diffview/diffview.go): it holds the keys while focused, typed text goes to the composer, Esc there returns to the panel (TestDiffPanelLeavesTheComposerUsable). Claude Code 2.1.339 shows the diff beside the conversation: that is "Side diff panel" (REND-20) below.
- Work: none.
- Size: S
- Files: internal/tui/dialogs/diffview/diffview.go, internal/tui/app
- Depends on: none
- Owner decision: none

##### Outside-file edit preview
- IDs: PERM-22 (done, listed difference); knowledge: 04: "The edit-diff preview is shown for outside files"
- Claude Code: the edit diff preview shows for a file outside the working directories.
- sxh now (done on worktree-agent-perms3): the preview is computed for a file outside the working directories too (internal/tools/executor.go, internal/tools/builtin/edit_hunks.go; TestEditFilePreview).
- Work: none.
- Size: S
- Files: internal/tools/builtin/fs.go, internal/tools/scope.go
- Depends on: none
- Owner decision: none

##### Auto-mode classifier details
- IDs: PERM-24/25 (done); knowledge: 04: "Denial-tracking state", "Dedicated-model request"
- Claude Code: rewrite-denial tracking (bundle wOn/FHe: lastRewriteMessageId, lastRewriteFingerprint, rewriteDenials subtracted when the rewritten call passes); dedicated classifier model request max_tokens 64, `thinking:{type:"disabled"}`.
- sxh now (done on worktree-agent-perms3): blocks without a verdict count once per model response and are taken back when the call gets its verdict or is allowed (internal/permissions/automode.go; TestDenialsWithoutVerdictAreProvisional); a dedicated classifier model gets stage 1 with max_tokens 64 and thinking disabled (internal/application/automode.go; TestL3AutoModeClassifierUsageAndFallback).
- Work: none.
- Size: S
- Files: internal/permissions/automode.go, automode/classify.go, internal/application/automode.go
- Depends on: none
- Owner decision: none

##### Root bypass lifts (done in v0.1.49)
- IDs: PERM-30 (done); knowledge: 04: "Bypass refused for root outside a sandbox"
- Claude Code: `CLAUDE_CODE_BUBBLEWRAP` set also lifts the refusal (bundle `isRootOutsideDeliberateSandbox`).
- sxh now (v0.1.49): IS_SANDBOX=1, CLAUDE_CODE_BUBBLEWRAP (and SXH_ aliases), and daemon.permissions.allowBypass (owner decision 2026-12-08) lift it: cmd/sxh/tui.go, TestBypassLaunchRules, TestDaemonAllowsBypassLiftsRootRefusal.
- Work: none.
- Size: S
- Files: cmd/sxh/tui.go
- Depends on: none (parity2 merged in v0.1.49)
- Owner decision: none

##### Shell wrappers stripped before matching
- IDs: none (PERM rule matching); knowledge: 04: "[docs] Read-only Bash commands that never prompt"
- Claude Code: strips timeout, time, nice, nohup, stdbuf, command, builtin, noglob, xargs before matching.
- sxh now (done on worktree-agent-perms3): internal/permissions/shell.go strips stdbuf, command, builtin, noglob and xargs too (policy_test.go).
- Work: none.
- Size: S
- Files: internal/permissions/shell.go, policy_test.go
- Depends on: none
- Owner decision: none

#### Skills, plugins, MCP

- Status (2026-12-09, branch worktree-agent-skills3, wave 3B), checked on `claude` 2.1.339 itself against a local stand-in for the Messages API and a probe MCP server (isolated home, proxy blocked; nothing sent to Anthropic). Done: every item of this section except the ones below; the tests are listed per requirement in `docs/tui/traceability.json` (EXT-04, EXT-05, EXT-08, EXT-10, EXT-13, EXT-15, EXT-16).
- Captured and found already equal, so nothing changed: the skill listing over budget (whole descriptions while they fit, then names only, no note in the request); a failed MCP call stays in its group (`Called probe 3 times · 1 failed`); `MCP_CONNECT_TIMEOUT_MS` and `MCP_CONNECTION_NONBLOCKING` change nothing observable in print mode (only `MCP_TIMEOUT` does).
- Not done, with the reason: MCP-served skills and the MCP revision 2026-07-28 (`server/discover`; 2.1.339 falls back to 2025-11-25 against the probe, the newer exchange could not be captured); `WaitForMcpServers` (never offered in the captures); `/skill-doctor` (2.1.339 answers `/skill-doctor isn't available while CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC is set.`); plugin dependencies, `plugin eval`, the Built-in tab and the Anthropic directory of `/plugin` (they need Anthropic's services); LSP servers, UI mods and the channel permission relay (separate owner decisions).

##### Several skills in one message
- IDs: EXT-06; knowledge: 07-skills-and-plugins.md: "[docs] Stacked skills: the terminal expands the first skill"
- Claude Code: the terminal expands the first skill plus up to 5 more at the start of a message; -p/SDK load only the first; `/name` later in the message only permits the model to run it (source: handoff/digest-extensions-partial.md#2; requirements EXT-06)
- sxh now: commands.render and turn.submit {command} carry one name (internal/extensions/module/ops.go, internal/tui/app/customcmds.go); in flight: none
- Work: a multi-name render (up to six leading names, each skill's tags + prompt blocks in order) in the daemon; TUI parsing of leading `/a /b text`; -p keeps the first only
- Size: M
- Files: internal/extensions/module/ops.go, skills.go; internal/protocol/dto/extensions.go; internal/tui/app/customcmds.go; cmd/sxh headless submit
- Depends on: none
- Owner decision: none

##### Skill frontmatter and substitutions
- IDs: EXT-04 (partial); knowledge: 07: "Expansion result `[user(tags), user(prompt, isMeta:true)", "Frontmatter `arguments:` gives named", "[docs] Frontmatter fields:", "[docs] Substitutions:"
- Claude Code: frontmatter `model` and `allowed-tools` apply to the turn of an inline skill (command_permissions attachment); `arguments:` gives `$name`; `\$` escapes; `${CLAUDE_SESSION_ID}`, `${CLAUDE_EFFORT}`, `${CLAUDE_SKILL_DIR}`, `${CLAUDE_PROJECT_DIR}`, `${CLAUDE_PLUGIN_ROOT}`, `${CLAUDE_PLUGIN_DATA}`; also reads disallowed-tools, background, hooks, shell (source: skill-invocation.md#1.3, #4; handoff/digest-extensions-partial.md#2)
- sxh now: effort applies; model only for fork skills (SkillsRun); allowed-tools only grants the shell expansions of bundled skills; substitute knows $ARGUMENTS, $ARGUMENTS[N], $N (internal/extensions/commands.go, skills.go); in flight: none
- Work: apply model (and allowed-tools grants as a turn-scoped permission grant) to inline skill turns; `arguments:` named placeholders; `\$` escape; the ${CLAUDE_*} variables; read disallowed-tools/background/hooks (skill-scoped hooks, with `once`)/shell; record the allowed-tools stance in differences-from-cc.md if kept
- Size: M
- Files: internal/extensions/commands.go, skills.go, frontmatter.go; internal/extensions/module/skills.go, bundled.go; internal/permissions/grants.go; internal/application turn submit
- Depends on: skill-frontmatter hooks depend on the wave-2 hooks work for `once`
- Owner decision: should allowed-tools pre-approve a user skill's tool calls as in Claude Code (options: yes as CC / keep "every command follows the session's rules" and record it as a deviation)

##### Skill discovery: locations, precedence, reserved names
- IDs: EXT-04; knowledge: 07: "[docs] Skill locations:", "[docs] Same-name precedence:", "[docs] Reserved names:", "[docs] An MCP server can provide skills"
- Claude Code: enterprise (/etc/claude-code/.claude/skills) > personal > project; project skills from cwd up to the repo root, nested skills loaded on first touch, --add-dir skills; a skill beats a command file; `synced` folders skipped, `anthropic-skills[:*]`, bidi/control/private-use/`<>` names refused; MCP servers can provide skills; a skill folder with .claude-plugin/plugin.json loads as `<name>@skills-dir` (source: handoff/digest-extensions-partial.md#2)
- sxh now: workspace-root .sxh/skills and .claude/skills first, then ~/.sxh/skills (internal/extensions/module/module.go:652-659: project shadows user); custom commands shadow skills (ops.go invocables); validName refuses control chars, ':', '/'; in flight: none
- Work: reverse to user > project and skill > command (behaviour change: CHANGELOG); managed skills directory; walk cwd to repo root, nested skills, --add-dir; the reserved-name rules; MCP-provided skills; @skills-dir plugins
- Size: M
- Files: internal/extensions/skills.go, commands.go; internal/extensions/module/module.go, ops.go, mcp.go
- Depends on: none
- Owner decision: none (the requirement applicability "adapted: sxh paths first" covers only the .sxh directory names)

##### Skill listing over budget and announcements
- IDs: none (EXT-05 done); knowledge: 07: "[docs] Skill listing budget is 1%", "A skill created mid-session is announced", "/noarg with extra args showed", "Session title request input for a slash prompt"
- Claude Code: over budget keeps bundled skills whole, keeps descriptions by usage priority (`W2e`), cuts the rest to a common length and appends a note (bundle `O_o`, `Skill listing over budget:`); a changed listing shows `⎿  N skills available` under the user row; the title request for a slash prompt is `<session>\n/name\n<skill description>\n</session>`
- sxh now: name-order description dropping (internal/extensions/skills.go SkillListing); changed listing sent to the model only (hooks.go skillNotice); title from the typed line (internal/application/session_title.go)
- Work: port O_o/W2e (usage from skill.loaded records); the `N skills available` transcript line; the title input form
- Size: S
- Files: internal/extensions/skills.go; internal/extensions/module/hooks.go; internal/tui/transcript; internal/application/session_title.go
- Depends on: none
- Owner decision: none

##### Forked-skill launch record and skill JSONL rows
- IDs: none; knowledge: 07: "`context: fork`:", "JSONL: a visible row with only the tags"
- Claude Code: the main conversation gets `<forked-skill-launch>{"agentId","skillName","description"}</forked-skill-launch>`; JSONL keeps a tags-only visible row plus a hidden `isMeta:true, turnCompanion:true, rowSource:"local"` row, `attributionSkill` on the assistant row, a skill_listing attachment (source: skill-invocation.md)
- sxh now: the launch line only (internal/tui/app/customcmds.go); internal/homestore/transcript.go has an unused IsMeta field; in flight: none
- Work: the forked-skill-launch record for the model; Claude Code's skill rows in ~/.sxh/projects transcripts
- Size: S
- Files: internal/extensions/module/skills.go; internal/homestore/transcript.go and its writer
- Depends on: usage attribution by skill (wave 2 C) for attributionSkill
- Owner decision: none

##### Skill shell expansions as Claude Code
- IDs: none (EXT-04); knowledge: 07: "[docs] Inline shell"
- Claude Code: expansions never prompt (a deny match aborts with `Shell command permission check failed for pattern`), 2-minute timeout, failure `Shell command failed for pattern "..."`, PreSkillShellCommand fires, PreToolUse does not
- sxh now: each expansion is a Bash call through the permission gate and may prompt; error `shell command `<cmd>` of <by> failed: …` (internal/extensions/module/skills.go shellRunner); PreSkillShellCommand fires since v0.1.49 (TestPreSkillShellCommandHook)
- Work: no-prompt evaluation (allow unless a deny rule matches), CC's two error texts, the 2-minute timeout
- Size: S
- Files: internal/extensions/module/skills.go; internal/application (RunSessionTool options)
- Depends on: none (parity2 merged in v0.1.49)
- Owner decision (2026-12-09, question 8): Claude Code's no-prompt rule; EXT-04's "runs under permissions" clause gives way.

##### Skill permission rules tests
- IDs: none; knowledge: 07: "[docs] Skill permission rules:"
- Claude Code: `Skill` deny disables all; `Skill(name)`, `Skill(name *)`, `Skill(skill:deploy)`; /init and /security-review reachable through the Skill tool, /compact not
- sxh now: generic rule matching on the skill name (internal/tools/builtin/skill.go ResourceKey skill|name); untested
- Work: verify the three rule forms and the bare deny (tool removed from context) with tests; fix what fails
- Size: S
- Files: internal/permissions/rules.go; internal/tools/builtin/skill.go; tests
- Depends on: none
- Owner decision: none

##### /skills toggling, /plugin texts and tabs, /reload-plugins record
- IDs: EXT-16, EXT-17; knowledge: 07: "/skills: untouched", "/plugin `disable <not installed>`", "`/skills` shows `~N tok · never used`", "[docs] `skillOverrides` states", "[docs] `/plugin` tabs"
- Claude Code: Space cycles on/name-only/user-invocable-only/off, `Updated N skills in this project`, `never used`; `/plugin` tab dialog; `Plugin "x" isn't installed in this project`; `Reloaded: N plugins · N skills · N agents · N hooks · N plugin MCP servers · N plugin LSP servers`; /skill-doctor (commands-audit.md)
- sxh now: no toggling, different counts and texts; in flight: worktree-agent-commands (415b7b49, a4fe3084, 39101860, 01e51a0b) covers all but `never used`, /skill-doctor and Discover/Marketplaces/Stats
- Work: merge worktree-agent-commands; then `never used` usage column and /skill-doctor
- Size: S (after merge)
- Files: internal/tui/app/cmd_skills.go, cmd_plugin.go; internal/tui/dialogs/skills, plugins
- Depends on: worktree-agent-commands merge
- Owner decision: none

##### Plugin install, marketplaces, plugin CLI
- IDs: EXT-15, EXT-16 (Discover/Marketplaces/Update); knowledge: 07: "[docs] Plugin manifest is", "[docs] Plugin scope storage is `enabledPlugins`", "[docs] Marketplace sources", "[docs] Auto-update is on", "[docs] Shell commands: `claude plugin", "[docs] `disableBundledSkills`" (strictKnownMarketplaces/blockedMarketplaces)
- Claude Code: marketplaces (.claude-plugin/marketplace.json, sources owner/repo, git, path, URL), install scopes user/project/local via enabledPlugins, auto-update rules, `claude plugin list|install|uninstall|enable|disable|update|details|prune|validate|eval`, `marketplace add|list|update|remove`
- sxh now: local plugin directories, plugin.enable/disable, `sxh plugin validate` only; enabledPlugins stored, not acted on (internal/settings/status.go whyPlugins); in flight: worktree-agent-commands adds plugin.uninstall
- Work: depends on the owner's trust design (signing, pinning, update review), then marketplace fetch, install/update/uninstall atomic and reversible, enabledPlugins scopes, CLI subcommands
- Size: L
- Files: internal/plugins (new install/marketplace), internal/plugins/plugincli, internal/extensions/module/ops.go, internal/settings
- Depends on: owner decision
- Owner decision: plugin install and marketplace (ANSWERS.md 2026-12-08 wave 4): options (a) no network install, local directories only (record deviation), (b) git/path marketplaces with pinned commits and a review of the digest before enable (current trust prompt), (c) full Claude Code parity including official marketplace auto-add and auto-update

##### plugin.json experimental keys and strictPluginOnlyCustomization beyond MCP
- IDs: EXT-13; knowledge: 07: "[survey] From 2.1.129, plugin `themes` and `monitors`", "[docs] `disableBundledSkills`"
- Claude Code: `experimental.themes` / `experimental.monitors` (top-level still works, validate warns); strictPluginOnlyCustomization `[agents|hooks|mcp|skills]` locks each surface to plugins/managed
- sxh now: top-level keys only (internal/plugins/plugins.go, validate.go); strict lock only for MCP (internal/mcp/mcpsettings; internal/settings/status.go:158)
- Work: read the experimental block, validate warning; apply the strict lock to skills, agents and hooks
- Size: S
- Files: internal/plugins/plugins.go, validate.go; internal/extensions/module/module.go, settings_policy.go; internal/application/agents.go
- Depends on: none
- Owner decision: none

##### LSP servers and the LSP tool
- IDs: EXT-23, EXT-13 (1), EXT-17 (LSP count); knowledge: none
- Claude Code: an `LSP` tool (bundle tool-name table) backed by plugin `lspServers`; /reload-plugins counts plugin LSP servers
- sxh now: no LSP client; plugin.validate warns lspServers is ignored; in flight: none
- Work: daemon LSP client (process per server and workspace, initialize, didOpen/didChange sync), the LSP tool with Claude Code's definition from the bundle, permission effects, plugin lspServers loading, reload count
- Size: L
- Files: new internal/lsp; internal/tools/builtin; internal/tools/ccdefs; internal/plugins; internal/extensions/module
- Depends on: none
- Owner decision: none

##### Plugin UI mods
- IDs: EXT-20; knowledge: 07: "[docs] Mods are plugins with", "[docs] Mod panes:"
- Claude Code: plugins with a hooks/hooks.json `modules` entry exporting register(on); bands, panes (144 columns), toasts; allowManagedModsOnly; built-in mods
- sxh now: none; requirement applicability defers it until a sandboxed extension API; cc-plugin-agents-md's behaviour is reimplemented in Go since v0.1.49 (MEM-21)
- Work: design a sandboxed extension API (e.g. out-of-process mods speaking a declarative UI protocol), then bands/panes/toasts in the TUI
- Size: L
- Files: internal/tui/app, new mod host, internal/plugins
- Depends on: owner decision
- Owner decision: how to run mod code (options: out-of-process sandboxed mods with a declarative UI protocol / WASM in the TUI / never, record a deviation)

##### MCP permission prompt "About" block and collapsed-group pop-out
- Status (2026-12-09, branch worktree-agent-perms3): the About block is done (approval `about` from the tool description: internal/tools/about.go, internal/extensions/module/mcp_about.go, internal/tui/dialogs/permission.go; TestPermissionAnswersAsClaudeCode). The pop-out rule of the collapsed group is not part of this branch.
- IDs: EXT-08 (1), (6); knowledge: 08: "Collapsed group: MCP calls fold"
- Claude Code: the prompt shows `About the <server> — <Tool Title>:` and the tool description; a failed call of an unknown server pops out of the collapsed group (bundle `popsOutOnError`)
- sxh now: title and arguments only (internal/tui/dialogs/permission.go); failed calls stay in the group (internal/tui/transcript/group.go)
- Work: the About block (the daemon must send the tool description with the approval request); the pop-out rule
- Size: S
- Files: internal/tui/dialogs/permission.go; internal/tui/transcript/group.go; internal/permissions / approval payload
- Depends on: none
- Owner decision: none

##### MCP elicitation URL mode, roots, status texts
- IDs: EXT-08 (2), EXT-10; knowledge: 08: "Client capability:", "Elicitation status `MCP input:", "[docs] Elicitation has form or URL mode"
- Claude Code: declares `roots:{listChanged:true}` and `elicitation:{form:{},url:{}}`; URL mode {mode:"url", elicitationId, url}; status `MCP input: <server>`, notification `An MCP server needs your input`, label `input needed`
- sxh now: form mode only, roots refused (internal/mcp/client.go); notification `Claude needs your input` (internal/application/push.go:241); the Elicitation/ElicitationResult hooks run since v0.1.49
- Work: URL mode (open/show the URL, completion notification), roots/list with the workspace roots, CC's status/notification texts
- Size: M
- Files: internal/mcp/client.go, pool.go; internal/interactions; internal/tui/dialogs/elicitation.go; internal/application/push.go
- Depends on: none
- Owner decision: none

##### MCP output limits and annotations
- IDs: EXT-08 (3), (4); knowledge: 08: "[docs] Output: warning above 10,000 tokens", "[docs] `_meta[\"anthropic/requiresUserInteraction\"]`"
- Claude Code: warning above 10,000 tokens, cap MAX_MCP_OUTPUT_TOKENS 25,000, text over 50,000 chars saved to a file, `_meta["anthropic/maxResultSizeChars"]` up to 500,000, long errors keep first and last 5,000; requiresUserInteraction forces a prompt in every mode; idempotentHint/readOnlyHint allow one retry; read-only calls run in parallel
- sxh now: none of these (internal/extensions/module/mcp.go treats hints as untrusted; every MCP tool is a network tool)
- Work: output cap and spill (reuse internal/tools/builtin/persisted.go), error head/tail cut, requiresUserInteraction prompt floor, retry on idempotent/read-only, parallel read-only calls
- Size: M
- Files: internal/extensions/module/mcp.go, mcp_calls.go; internal/permissions (prompt floor); internal/runtime/agent (parallel calls)
- Depends on: none
- Owner decision: honouring readOnlyHint for parallelism/retry trusts server hints (options: as CC / keep ignoring hints and record a deviation)

##### MCP connection details: 403, timeouts, reconnect notice, protocol revision, env
- IDs: EXT-08 (5), (7); knowledge: 08: "[docs] OAuth: a 401/403", "[docs] Remote servers reconnect", "[docs] Timeouts:", "[docs] Client runtime v1", "[docs] `CLAUDE_CODE_MCP_ALLOWLIST_ENV=1`", "[docs] An MCP call still running after 2 min", "[docs] Same-name precedence", "[docs] `claude mcp list` states", "[docs] Tool search is on by default"
- Claude Code: 403 flags auth; failed refresh connects without a token; `MCP server "<name>" disconnected · still retrying · open /mcp to reconnect now`; MCP_TOOL_TIMEOUT ~28 h with 60 s per HTTP/SSE request, per-server timeout ≥1000, idle 5 min remote / 30 min stdio, MCP_CONNECT_TIMEOUT_MS, MCP_CONNECTION_NONBLOCKING; protocol 2026-07-28 (SDK 2.0) with MCP_SDK_GENERATION / MCP_PROTOCOL_NEGOTIATION; CLAUDE_CODE_MCP_ALLOWLIST_ENV, CLAUDE_CODE_SHELL_PREFIX; CLAUDE_CODE_MCP_AUTO_BACKGROUND_MS (not for subagents/-p); plugin servers dedup by endpoint; `✘ Blocked by enterprise managed policy`; descriptions 16,384 via search and CLAUDE_CODE_MAX_MCP_DESCRIPTION_LENGTH; WaitForMcpServers when tool search is off
- sxh now: 401 only, 120 s call default, protocol 2025-06-18, none of the listed env vars (internal/mcp, internal/envx/envx.go)
- Work: each listed behaviour; protocol revision negotiation is the largest piece
- Size: M (L with the 2026-07-28 revision)
- Files: internal/mcp/*.go; internal/config/network.go, extensions.go; internal/envx/envx.go; internal/mcp/mcpcli/show.go; internal/extensions/module/mcp*.go
- Depends on: none
- Owner decision: none

##### MCP resources tools and anthropic-skills prompts
- IDs: none; knowledge: 08: "[docs] Resources are mentioned as"
- Claude Code: ListMcpResourcesTool / ReadMcpResourceTool (names in the 2.1.337 tool table); prompts of a server named `anthropic-skills` hidden
- sxh now: resources via @ mentions only (internal/extensions/module/ops.go:560)
- Work: check whether 2.1.337 sends the two tools to the model (capture); if so add them with CC's definitions; hide anthropic-skills prompts
- Size: S
- Files: internal/tools/ccdefs; internal/extensions/module/mcp.go, ops.go
- Depends on: none
- Owner decision: none

##### Channel permission relay
- IDs: none; knowledge: 08: "Channel permission relay"
- Claude Code: `notifications/claude/channel/permission {request_id, behavior}` answers permission prompts when the server declares `claude/channel/permission`
- sxh now: not implemented; docs/protocol/extensions.md:740 says a server-pushed allow would bypass the approver role
- Work: none until decided; if accepted, route the relay through an approver-attached identity
- Size: S
- Files: internal/extensions/module/mcp_calls.go, session_channels.go
- Depends on: none
- Owner decision: record the missing relay as a deviation (security: approvals need an attached approver) or implement it as Claude Code

##### Stale /mcp empty-state text
- IDs: EXT-08; knowledge: none
- Claude Code: n/a (sxh text)
- sxh now: internal/tui/dialogs/mcp/mcp.go:288 names `mcp-local.json in your sxh directory`, but local servers live in ~/.sxh.json since the storage layout merge (internal/mcp/scopes.go)
- Work: fix the text (and tui4_mcp_auth_test fixture source path)
- Size: S
- Files: internal/tui/dialogs/mcp/mcp.go; internal/tui/app/tui4_mcp_auth_test.go
- Depends on: none
- Owner decision: none

##### Unverified CC behaviours (need a bundle check or capture)
- IDs: none; knowledge: 07: "[docs] A user skill named `verify` or `simplify` runs before each commit", 07: "Skill wire" (first-message attribution reminder)
- Claude Code: docs v2.1.286 claim; text not found in the 2.1.337 bundle by string search
- sxh now: no such rule
- Work: confirm in the 2.1.337/2.1.339 bundle or a capture; implement if present
- Size: S
- Files: internal/ccprompt
- Depends on: none
- Owner decision: none


### Commands, composer, keys, env variables and flags (review C)

Statuses describe main at cf0bba63. "commands" = origin/worktree-agent-commands (command groups A-F, not merged);
"parity2" = worktree-agent-parity2, merged into main as v0.1.49 (refreshed 2026-12-09).
Items 1-9 are the wave-2 "input" agent's scope; 10-19 are follow-ups or other areas.

##### 1. Image paste and image turn input
- IDs: COMP-10 (KEY-09 Attachments context, KEY-14 `ctrl+v to paste images` row); knowledge: 14-tui.md (not this group's file): "Image paste Ctrl+V (Alt+V on Windows)"
- Claude Code: Chat binds `ctrl+v` (`alt+v` on Windows and WSL, plus `ctrl+v` on WSL) to `chat:imagePaste` (bundle @552397, `h=m?"alt+v":"ctrl+v"`). The pasted image becomes an `[Image #N]` chip; the token regex `$H` also covers `[Image #N]`. Failures: `No image found in clipboard`, `No image read. Install <tool> to paste images`, `Couldn't read an image from the clipboard` (bundle @27370103, function `fa`). Attachments context: `right` attachments:next, `left` attachments:previous, `backspace`/`delete` attachments:remove, `down`/`escape` attachments:exit (bundle @555146). Images are sent as image blocks of the user message.
- sxh now: no image input. turn.submit carries text only; the TUI gates Ctrl+V on the daemon feature `image_input` (internal/tui/daemonlink/gates_composer.go GateImageInput, keymap FeaturePasteImages) and explains. sxh binds `alt+v` to "expand a collapsed paste" (ComposerExpandPaste), which collides with Claude Code's Windows/WSL binding. The providers already send media for tool results (internal/providers/provider.go Parts; openai mediaParts image_url; anthropic image blocks). In flight: none.
- Work: (a) daemon: `turn.submit` (and queue/steer/send-now) accepts image parts `{type:image, media_type, data}`; persisted with the user item; providers map them to user-message image blocks (reuse the tool-result media code; OpenAI image_url data URLs); advertise feature `image_input`; size and type limits as Claude Code; document in docs/protocol. (b) TUI: clipboard read (wl-paste / xclip / pngpaste, OSC 52 cannot read images) with Claude Code's three failure texts; `[Image #N]` chips in the composer, numbering per session; Attachments context with the five bindings; Submit sends the images; history and resume show `[Image #N]`. (c) transcript rendering of an image item.
- Size: L
- Files: internal/application (turn submit, queue), internal/server routes_turn, internal/history (user item content), internal/providers (anthropic, openai user parts), internal/tui/composer, internal/tui/app (paste, attachments), internal/tui/keymap (Attachments context), docs/protocol
- Depends on: none
- Owner decision: Alt+V: keep sxh's "expand paste" on Alt+V (Linux/macOS only, as Claude Code binds Alt+V only on Windows/WSL) or move it? Recommended: keep (no conflict on Linux/macOS).

##### 2. @ mentions attach their content (files and MCP resources)
- IDs: COMP-17, COMP-18
- Claude Code: an @-mentioned file is read into the turn as an attachment (`input_file_at_mention`; whole file, first lines, or `at_mention_reference` ranges under a token budget computed from the context room; bundle @17857232..17859412, functions BXo, vYt, jVi). An `@server:uri` mention attaches the MCP resource content.
- sxh now: the TUI inserts `@path` / `@server:uri` as plain text (internal/tui/app/mentions.go: "turn.submit has no structured file reference"); the model must call Read or read_resource itself. In flight: none.
- Work: turn.submit gains structured references (`mentions: [{kind:file, path, range?}, {kind:mcp_resource, server, uri}]`) or the daemon parses `@path` / `@server:uri` tokens itself; the daemon reads them (inside the session roots, permission rules for Read apply) and adds Claude Code's attachment blocks (same budget rules, "first lines only" and range variants), feature `mention_attachments`; the TUI sends the references it inserted.
- Size: M
- Files: internal/application (turn context builder), internal/tools/builtin/read.go (shared reader), internal/extensions/module (mcp.read_resource), internal/tui/app/mentions.go, docs/protocol
- Depends on: none
- Owner decision: none

##### 3. @ session handles
- IDs: COMP-18 (MSG-13)
- Claude Code: `@` also completes session handles for messaging (requirement MSG-13).
- sxh now: no handles in sxh-daemon (MSG-09); session.peers lists ids and names; no `@` source. In flight: none.
- Work: daemon handles (MSG-09), then a mention source listing them; accepting inserts the handle; the send goes through the messaging tool.
- Size: M
- Files: internal/agents (messaging), internal/tui/app/mentions.go
- Depends on: MSG-09
- Owner decision: none

##### 4. Prompt suggestions: example placeholder, enablement, suppression rules
- IDs: COMP-24
- Claude Code: (a) an empty composer at session start shows `Try "<example>"` from the built-in plugin cc-plugin-example-prompts, one of `fix lint errors`, `fix typecheck errors`, `how does <file> work?`, `refactor <file>`, `how do I log an error?`, `edit <file> to…`, `write a test for <file>`, `create a util logging.py that…`, chosen by a hash of the session id (bundle @44190735). (b) Next-prompt suggestions are enabled by `promptSuggestionEnabled ?? gLr()`; gLr: `CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION` true/false wins, else gate `tengu_chomp_inflection` (default false), off when non-interactive (bundle @19425354). (c) A suggestion is skipped when fewer than 2 assistant messages exist, the last response was an API error, the cache is cold, more than 8 unattended turns, plan mode, a pending permission or sandbox request, an MCP elicitation, or rate limits.
- sxh now: suggestions after a completed turn (internal/tui/app/suggest.go; TestPromptSuggestion), on by default, skipped in plan mode, with pending approvals, when blurred or busy; no example placeholder; CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION not read. In flight: none.
- Work: example placeholder at session start (needs a file path from the workspace for `<file>`); read CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION / SXH_ENABLE_PROMPT_SUGGESTION (envx); add the missing suppression rules (early conversation, API error, unattended turns, elicitation).
- Size: S
- Files: internal/tui/app/suggest.go, internal/tui/composer (placeholder), internal/envx
- Depends on: none
- Owner decision: default when no env is set: Claude Code without a flag service is OFF (gate default false); sxh is ON. Options: (A) keep on (sxh choice, record a deviation), (B) off by default like Claude Code. Also: show the `Try "…"` example (Claude Code ships it as a default-on built-in plugin) yes/no.

##### 5. Spell check
- IDs: COMP-25
- Claude Code: setting `spellcheck {enabled (default false), checker "aspell"|"hunspell"|"ispell"|"auto" (first on PATH), language (aspell --lang, hunspell -d, ispell -d; letters, digits, _ - . , only), color (default theme error colour)}`, from user, flag and managed settings only; the checker runs in pipe mode (`-a`, aspell `--encoding=utf-8 --sug-mode=ultra`, hunspell `-i utf-8`); misspelled words are underlined (bundle @1024729, @1129095); feature `input_spellcheck`.
- sxh now: the schema lists `spellcheck`, `.enabled`, `.checker` (internal/settings/schema_table.go:436-440, missing `language` and `color`); nothing reads them. In flight: none.
- Work: a background checker process per TUI (pipe mode, debounced, words only), marks via composer.AddMarker (underline + colour), the settings keys incl. `language` and `color`, sources limited as Claude Code.
- Size: M
- Files: internal/tui/composer (marker), internal/tui/app (spellcheck.go), internal/settings/schema_table.go
- Depends on: none
- Owner decision: none

##### 6. Send now on Ctrl+Enter
- IDs: COMP-30
- Claude Code: Chat binds both `ctrl+x ctrl+s` and `ctrl+enter` to `chat:sendNow` (bundle @552397).
- sxh now: `ctrl+x ctrl+s` and `alt+s` (internal/tui/keymap/defaults.go:62); no ctrl+enter (terminals without the kitty/modifyOtherKeys protocol cannot tell it from Enter).
- Work: add `ctrl+enter` to ComposerSendNow; check it does not shadow Enter on legacy terminals; update the `?` panel golden.
- Size: S
- Files: internal/tui/keymap/defaults.go
- Depends on: none
- Owner decision: none

##### 7. Thinking toggle (Alt+T) and the thinking env variables
- IDs: KEY-05; knowledge: 16-env-vars.md: "Thinking and tokens: MAX_THINKING_TOKENS"
- Claude Code: Chat `meta+t` chat:thinkingToggle (bundle @35051817). If the model cannot turn thinking off (`rejects_disabled_thinking`): notice `Thinking can't be turned off for <model>`, row hint `thinking always on for this model`. Otherwise the `Thinking mode` dialog (function Dee @34809161): subtitle `Turn thinking on or off for this session.`, options `On` (`Claude will think before responding`) / `Off` (`Claude will respond without extended thinking`); mid-conversation a confirm `Change thinking mode?` with `Changing thinking mode mid-conversation slows responses and may lower quality.` and `For best results, set it at the start of a session.`; then the session's thinking changes (set_max_thinking_tokens null|0, not persisted) and a notice `Thinking on|off` (row hint `thinking on|off`, suggestion colour when on) (@35065545). Tab on an empty prompt with nothing to complete shows `Use alt+t to toggle thinking`. /config's Thinking row persists `alwaysThinkingEnabled`. Env: MAX_THINKING_TOKENS, CLAUDE_CODE_DISABLE_THINKING, CLAUDE_CODE_DISABLE_ADAPTIVE_THINKING, DISABLE_INTERLEAVED_THINKING.
- sxh now: Alt+T toasts `thinking toggles needs daemon support (thinking)` (internal/tui/app/keys.go:187); the daemon has the alwaysThinkingEnabled setting (providers ThinkingAlways) but no session-only key; --max-thinking-tokens writes MAX_THINKING_TOKENS into the flag settings env and nothing reads it (cmd/sxh/launchflags.go:538). In flight: none.
- Work: daemon session.configure `thinking` (on/off/default, session only, feature `thinking_toggle`), model capability "thinking cannot be disabled"; read MAX_THINKING_TOKENS (budget), CLAUDE_CODE_DISABLE_THINKING, CLAUDE_CODE_DISABLE_ADAPTIVE_THINKING, DISABLE_INTERLEAVED_THINKING with SXH_ twins; TUI dialog, confirm, notices and the Tab hint as above.
- Size: M
- Files: internal/application/configure.go, internal/providers (anthropic, openai reasoning), internal/envx, internal/tui/app (thinking.go), internal/tui/keymap, docs/protocol
- Depends on: none
- Owner decision: none

##### 8. Effort keys, the effort slider remainder and the cache-miss confirmation
- IDs: KEY-15, CMD-55, CMD-06 (cache-miss confirm); knowledge: 16-env-vars.md: "Effort: CLAUDE_CODE_EFFORT_LEVEL"
- Claude Code: Chat `shift+up`, `ctrl+x =`, `ctrl+x ctrl+=` chat:increaseEffort; `shift+down`, `ctrl+x -`, `ctrl+x ctrl+-`, `ctrl+x ctrl+_` chat:decreaseEffort (bundle @552397). A step moves the session effort one supported level, stops below max unless held (gate tengu_polished_mountain default off: notice `shift+up stops below max · /effort max to set it`), flashes an animated `max`, and is ignored in vim VISUAL, bash mode or with a selection (@35020133). Before a change that loses a warm prompt cache (fVe/Uqd) the confirm JIe: title `Change effort level?` or `Switch model?`, subtitle `Your next response will be slower and use more tokens`, body `This conversation is cached for the current <effort level|model>. Switching to <X> means the full history gets re-read.`, options `Yes, switch to <X>` / `No, go back`; cancelling from the slider records `Kept effort level as <X>` (@35014697, @65306339). The slider: `Faster … Smarter`, 42-column track with ▲, coloured labels, `The default effort for this model` or `N× the estimated cost of <default> (the default)` when prices are known, cap note `Higher effort levels are capped by your settings or organization.`, organisation notes, `s` this session only, Enter saves (modelSettings.<model>.effortLevel; max never saved), Esc `Cancelled`, Tab Ultracode. CLAUDE_CODE_EFFORT_LEVEL sets the session effort (clamped by maxEffortLevel; `Not applied: CLAUDE_CODE_EFFORT_LEVEL=…` in /effort).
- sxh now: no effort keys; the effort pane is sxh's (Default cell, `◉ <level> effort`, Enter session only, toast `Kept effort as`); CLAUDE_CODE_EFFORT_LEVEL not read. commands (62f16b0d) rewrites the slider and /effort arguments; v0.1.49 has only the PreModelSwitch-hook variant of the confirm (internal/tui/app/cmd_model.go confirmModelSwitch). In flight: commands.
- Work: after the commands merge: chat:increaseEffort/decreaseEffort actions and bindings with the step rules and notices; the cache-miss variant of the confirm for /model, /effort, the slider and the keys (daemon must report "prompt cache may be warm" and the acknowledged output-token mark, or the TUI estimates it from the last turn's cache reads and time); the per-level cost line from model.list prices; read CLAUDE_CODE_EFFORT_LEVEL / SXH_EFFORT_LEVEL in the daemon with the `Not applied` text.
- Size: M
- Files: internal/tui/keymap, internal/tui/app/cmd_model.go, internal/tui/dialogs/modelpick (or the commands branch's slider), internal/application (effort resolution), internal/envx
- Depends on: commands merge
- Owner decision: none

##### 9. Ultracode toggle
- IDs: CMD-56
- Claude Code: `/effort ultracode [on|off]`, Tab in the effort slider (`effortSlider:toggleUltracode`, `Ultracode off, Tab to toggle`), ` · Ultracode on (/effort)` in the model picker; session only (`Dynamic workflows on every task, this session only`); refusals `Ultracode needs dynamic workflows turned on (see /config)`, `Ultracode isn't available on <model>`; Chat `meta+w` chat:workflowKeywordToggle.
- sxh now: the daemon honours the `ultracode` setting and keyword (internal/application/workflows.go onTurnStart, internal/workflow/texts.go); no TUI toggle, no session-only value, no meta+w. In flight: none.
- Work: session.configure `ultracode` (session only, not persisted, feature); /effort ultracode, the slider Tab, the picker suffix, the refusals; meta+w toggles the keyword for the current draft (workflow_keyword_ignored meta exists).
- Size: S
- Files: internal/application/workflows.go, configure.go, internal/tui/app/cmd_model.go, slider, keymap
- Depends on: item 8 (slider)
- Owner decision: none

##### 10. Skill stacking (several skills in one message)
- IDs: CMD-48 (EXT-06); knowledge: 07-skills-and-plugins.md (not this group's file): "Stacked skills"
- Claude Code: docs: the terminal expands the first skill plus up to 5 more at the start of one message (`/a /b text`); -p and the SDK load only the first; a `/name` later in the message only permits the model to run it. Bundle mechanism: not located (unknown).
- sxh now: commands.render renders one name; the TUI sends one command turn (internal/tui/app/customcmds.go). In flight: none.
- Work: parse up to six leading `/name` tokens; render each skill (commands.render with several names, or a `turn.submit {commands: [...]}`), with the remaining text as the arguments of the last one (verify Claude Code's argument split by a live capture first); the same in -p (first only).
- Size: M
- Files: internal/extensions/module/ops.go, internal/application/command_turn.go, internal/tui/app/customcmds.go, docs/protocol/extensions.md
- Depends on: none
- Owner decision: none

##### 11. Commands that land with the commands branch
- IDs: CMD-05, CMD-06, CMD-08, CMD-12, CMD-18, CMD-19, CMD-25, CMD-26, CMD-29, CMD-40, CMD-41, CMD-42, CMD-43, CMD-44, CMD-51 (and knowledge 16 "CLAUDE_CODE_AUTO_COMPACT_WINDOW" warning)
- Claude Code: per command in docs/cc-parity/commands-audit.md on the branch.
- sxh now: see the trace notes; In flight: commands closes every listed difference except those in items 8, 12, 13.
- Work: merge origin/worktree-agent-commands; then re-run this audit for those rows; fix requirement texts that predate 2.1.337: CMD-05 (Permission mode / Daemon / Attached as rows are gone in Claude Code's /status), CMD-08 applicability (sxh implements /fast), KEY-08 (`f` is not a Footer binding in 2.1.337), CMD-56 applicability (the Workflow tool exists).
- Size: S (after the merge)
- Files: docs/tui/research/requirements.md, docs/tui/traceability.json
- Depends on: commands merge
- Owner decision: none

##### 12. /heapdump
- IDs: CMD-43
- Claude Code: hidden `/heapdump`, `Dump the JS heap to the Desktop; on Linux with no Desktop folder, the home directory`, policy `allow_heap_dump` (bundle @14665224).
- sxh now: none on main or in flight (commands lists it in its table order only, internal/tui/commands/order.go).
- Work: hidden /heapdump writing a Go heap profile (runtime/pprof) of the TUI, and optionally of the daemon through a method, to ~/Desktop or ~; print the path.
- Size: S
- Files: internal/tui/app (cmd_heapdump.go), optionally internal/server
- Depends on: none
- Owner decision: none

##### 13. /cd moves the primary root; Cd(path) rules
- IDs: CMD-41
- Claude Code: /cd moves the session's working directory and the permission rules apply as for a `Cd(path)` request.
- sxh now: session.cwd.set moves the shell cwd; file tools keep resolving relative paths against the primary root; the method is gated by the attachment role, not by a permission rule. commands (732f59f4) adds trust disclosures and the model meta message, not these two.
- Work: move the primary workspace root on /cd (file tools, instruction files, git info), and evaluate a `Cd(path)`-style permission rule.
- Size: M
- Files: internal/application/shell.go (SessionSetCwd), internal/workspace, internal/permissions
- Depends on: commands merge
- Owner decision: none

##### 14. Command registry: completion providers, state predicates, plugin namespacing, palette
- IDs: CMD-53, CMD-50
- Claude Code: plugin commands are `/<plugin>:<name>`; argument completion per command; no command palette in 2.1.337.
- sxh now: availability is a gate check only; custom commands keep bare names and a built-in shadows a same-named one; no per-command completion; no palette. commands adds the source labels (CMD-64).
- Work: `Complete func(args string) []Item` in commands.Command and the composer hook; `Available func(state) (bool, reason)`; `/<plugin>:<name>` for plugin commands with the bare name when unique; palette if the owner keeps CMD-50.
- Size: M
- Files: internal/tui/commands, internal/tui/composer, internal/tui/app/customcmds.go
- Depends on: commands merge
- Owner decision: CMD-50 is an sxh-only requirement (Claude Code 2.1.337 has no palette): keep it (which key) or drop it?

##### 15. Footer and dialog key tables as Claude Code's contexts
- IDs: KEY-08, KEY-09, KEY-13
- Claude Code: Footer: up/ctrl+p, down/ctrl+n, right, left, enter, escape, x (no `f`). Select: up/down, j/k, ctrl+n/ctrl+p, pageup/pagedown, home/end, enter, escape. Tabs: tab/shift+tab, right/left. ModelPicker: left/right, s. EffortSlider: left/right, tab, s. ThemePicker: ctrl+t, ctrl+e. Contexts also include Attachments, AbovePrompt, AbovePromptInput, PaneField, Plugin, PermissionPrompt, HeldMessage, FeedbackSurvey (keybinding table g8, bundle near @552397).
- sxh now: footer focus handles literal keys (internal/tui/app/cmd_footer.go), so ctrl+p/ctrl+n fall through to the composer and keybindings.json cannot rebind them; select lacks pageup/pagedown/home/end and tabs lack tab/shift+tab (internal/tui/keymap/defaults.go:133-139); several context names have no alias (internal/tui/keymap/config.go contextAliases). In flight: none.
- Work: Footer as a real keymap context with `footer:*` actions; add the missing Select and Tabs bindings; own contexts (or aliases) for ModelPicker, EffortSlider, ThemePicker, Attachments, Footer, Settings, Help, Scroll and the rest.
- Size: S
- Files: internal/tui/keymap (defaults.go, config.go), internal/tui/app/cmd_footer.go, dialogs
- Depends on: none
- Owner decision: none

##### 16. Claude Code env variables that sxh does not read (request, tools, MCP, model)
- IDs: (NET-22 follow-up); knowledge: 16-env-vars.md: "Request: CLAUDE_CODE_EXTRA_BODY", "More watchdog variables", "Bash and tools", "MCP: MCP_TIMEOUT", "Tool behaviour", "Model env", "[docs] Bash", "[docs] Read", "Context and window", "Example int bounds"
- Claude Code: CLAUDE_CODE_EXTRA_BODY, CLAUDE_CODE_EXTRA_METADATA, CLAUDE_STREAM_FIRST_BYTE_TIMEOUT_MS, CLAUDE_SLOW_FIRST_BYTE_MS, CLAUDE_ENABLE_STREAM_WATCHDOG, CLAUDE_ENABLE_BYTE_WATCHDOG; BASH_DEFAULT_TIMEOUT_MS, BASH_MAX_TIMEOUT_MS, BASH_DEFAULT_BACKGROUND_TIMEOUT_MS, BASH_MAX_OUTPUT_LENGTH, TASK_MAX_OUTPUT_LENGTH, CLAUDE_BASH_MAINTAIN_PROJECT_WORKING_DIR; MCP_CONNECT_TIMEOUT_MS, MAX_MCP_OUTPUT_TOKENS, MCP_REMOTE_SERVER_CONNECTION_BATCH_SIZE, MCP_CONNECTION_NONBLOCKING, CLAUDE_CODE_MAX_MCP_DESCRIPTION_LENGTH, CLAUDE_CODE_MCP_AUTO_BACKGROUND_MS; CLAUDE_CODE_FILE_READ_MAX_OUTPUT_TOKENS, CLAUDE_CODE_MAX_TOOL_USE_CONCURRENCY, CLAUDE_CODE_GLOB_TIMEOUT_SECONDS; ANTHROPIC_MODEL, ANTHROPIC_DEFAULT_MODEL, ANTHROPIC_DEFAULT_*_MODEL_NAME/_DESCRIPTION/_SUPPORTED_CAPABILITIES, CLAUDE_CODE_AUTO_MODE_MODEL; CLAUDE_CODE_MAX_CONTEXT_TOKENS, CLAUDE_CODE_DISABLE_1M_CONTEXT, CLAUDE_CODE_RESUME_TOKEN_THRESHOLD, CLAUDE_CODE_RESUME_THRESHOLD_MINUTES; CLAUDE_CODE_GOAL_CHECKIN_MINUTES (0-10080), CLAUDE_CODE_HOOK_HEARTBEAT_INTERVAL_MS (source-notes/configuration-2.1.337.md §11.1-11.2; bundle @646554).
- sxh now: the defaults of the shell, read and MCP limits match, but these names are not read (sxh-own names SXH_SHELL_TIMEOUT, SXH_SHELL_MAX_TIMEOUT, config goals.checkin_interval, mcp.auto_background); internal/settings/status.go claims ANTHROPIC_MODEL (SXH_MODEL) is read, which is false. In flight: none.
- Work: read each name through internal/envx with its SXH_ twin and Claude Code's parser bounds (int min/max), mapping onto the existing config fields; fix the status.go claim; extend docs/configuration.md and the envx tests.
- Size: M
- Files: internal/envx, internal/config, internal/providers (extra body/metadata, first-byte timeout), internal/application (shell, goals), internal/mcp, internal/tools/builtin/read.go, internal/settings/status.go
- Depends on: none
- Owner decision: none

##### 17. Command-hiding and switch variables
- IDs: (NET-22 follow-up); knowledge: 16-env-vars.md: "Hide commands", "Switches", "Known-meaning variables", "Opt-outs", "[docs] CLAUDE_CODE_SUBPROCESS_ENV_SCRUB", "Network and dirs", "Proxy helper"
- Claude Code: DISABLE_{BUG,FEEDBACK,DOCTOR}_COMMAND hide those commands; CLAUDE_CODE_DISABLE_{FILE_CHECKPOINTING,TERMINAL_TITLE,AGENT_VIEW}; CLAUDE_AX_SCREEN_READER / CLAUDE_CODE_ACCESSIBILITY; CLAUDE_CODE_SIMPLE, CLAUDE_CODE_SAFE_MODE, CLAUDE_CODE_IGNORE_PERSISTED_TRUST, CLAUDE_CODE_MANAGED_SETTINGS_PATH; CLAUDE_CODE_SUBPROCESS_ENV_SCRUB=1 strips credentials from subprocess environments; CLAUDE_CODE_SHELL (bash or zsh only); CLAUDE_CODE_TMPDIR, CLAUDE_CODE_DEBUG_LOGS_DIR, CLAUDE_CODE_PLUGIN_CACHE_DIR, CLAUDE_CODE_PLUGIN_DIRS; CLAUDE_CODE_PROXY_AUTH_HELPER_TTL_MS, CLAUDE_CODE_ENABLE_PROXY_AUTH_HELPER; CLAUDE_CODE_DISABLE_ULTRATHINK.
- sxh now: none read by the Claude Code name; SXH_DISABLE_AGENT_VIEW, SXH_TUI_SCREEN_READER, SXH_IGNORE_PERSISTED_TRUST, SXH_SETTINGS_MANAGED_FILE exist without their Claude Code twins; --bare / --safe-mode write SXH_SIMPLE / SXH_SAFE_MODE that nothing reads (cmd/sxh/launchflags.go:540-546). In flight: none.
- Work: read the Claude Code names as envx aliases of the existing SXH_ variables; implement the missing behaviours (hide /bug, /feedback, /doctor; no file checkpoints; no terminal title; subprocess env scrub; SIMPLE and SAFE_MODE readers; tmp/debug/plugin dirs; ultrathink off); proxy auth helper only if NET wants it.
- Size: M
- Files: internal/envx, internal/tui/app (command availability, title, agent view), internal/tui/term/caps.go, internal/shellenv, internal/application (checkpoints), cmd/sxh
- Depends on: none
- Owner decision: CLAUDE_CODE_SAFE_MODE and CLAUDE_CODE_SIMPLE semantics in a daemon serving several sessions: per session (flag settings env) or daemon-wide?

##### 18. Auto-dream gate and stream idle cap (done in v0.1.49)
- IDs: none; knowledge: 17-flags-and-gates.md: "Gate tengu_onyx_plover", "Server settings `stream_idle_timeout_ms`"; 16-env-vars.md: "API_TIMEOUT_MS default 10 min"
- Claude Code: auto-dream needs gate tengu_onyx_plover (null without the flag service, so off) and then autoDreamEnabled; CLAUDE_STREAM_IDLE_TIMEOUT_MS is raised to at least 5 min and not capped (only the server value is capped at 1800000).
- sxh now (v0.1.49): auto-dream behind autoDreamEnabled, off by default (recorded deviation, owner 2026-12-08; TestSettingsAutoDream), and the env idle timeout is not capped. Knowledge statuses re-checked on 2026-12-09.
- Work: none.
- Size: S
- Files: none
- Depends on: none
- Owner decision: none

##### 19. Untrusted-workspace env allowlist
- IDs: none; knowledge: 16-env-vars.md: "Untrusted-no-dialog allowlist (Gwl, 220 names)"
- Claude Code: in an untrusted workspace, project settings env names on the Gwl list (ANTHROPIC_DEFAULT_*, BASH_*, MCP_*, prompt-cache and compaction variables, timeouts, …) still apply without the trust dialog; the truthy-only names apply only when truthy (source-notes/configuration-2.1.337.md §7.3).
- sxh now: the truthy-only list matches (internal/settings/env.go envOffOnly) but an untrusted workspace's project settings are skipped whole (internal/settings/store.go). In flight: none.
- Work: apply the Gwl names from project env before trust, as Claude Code; copy the 220-name list into internal/settings/env_names.go.
- Size: S
- Files: internal/settings/env.go, env_names.go, store.go
- Depends on: none
- Owner decision: apply project env before trust (Claude Code) or keep sxh's stricter rule (deviation)?


### Usage, sessions, headless, launch, settings, storage (review E)

Statuses describe main at cf0bba63, refreshed for v0.1.49 (parity2 merged) on 2026-12-09. In flight: origin/worktree-agent-commands.

#### Usage and sessions (planned wave-2 agent)

##### Prompt-cache state: daemon report, /usage line, footer segment
- IDs: SESS-20, SESS-13 (its cache line), CFG-07 (expires_at trigger), CFG-08 (prompt_cache object); knowledge: none in my files (11-prompt-caching is another group's)
- Claude Code: `r6s` builds `Prompt cache (main):   N requests · X% of input tokens from cache · no misses | N misses (last <dur> ago — likely cause: <causes>, N tokens re-cached) · N expected rebuilds (compaction or tool-result clearing) · warm (<ttl> TTL, last activity <dur> ago) | cold — idle <dur>, next turn re-caches ~N tokens | no prompt caching reported by the API`. `s6s` names causes: system prompt changed `(+N chars)`, tools changed `(+a/-r)`, model, effort, earlier messages, TTL expired (bundle: `Prompt cache (main):`, `likely cause:`).
- sxh now: usage_records (internal/storage/sqlite/migrations/0008_usage.sql) store cache_read_tokens and cache_write_tokens per request; the provider TTL is known (internal/providers PromptCache, internal/history/idle.go mainCacheTTL); no miss detection, cause, last activity or warm/cold state; usageview has no cache line.
- Work: (1) daemon: per main-session request, record expected cached prefix vs cache_read; a miss = re-processed > 5% and >= 2,000 tokens not explained by compaction or tool-result clearing; keep the last miss time, the re-cached tokens, the cause (compare system prompt hash and length, tool set, model, effort, earlier-message hash, elapsed > TTL); expose `prompt_cache {requests, hit_ratio, misses, last_miss_at, last_miss_causes, miss_recache_tokens, expected_rebuilds, caching_observed, ttl_s, last_activity_at, warm, recache_tokens_estimate}` in session.usage and as the status line `prompt_cache` object; (2) TUI: the `/usage` line with Claude Code's wording, warm/cold only when the TTL is known; status line refresh when a warm cache reaches expires_at.
- Size: M
- Files: internal/usage (module.go, routes.go, new cachestate.go), internal/storage/sqlite/migrations (new columns or table), internal/runtime/agent (prompt hashes per request), internal/protocol/dto, pkg/client, internal/tui/dialogs/usageview, internal/tui/statusline/command.go, internal/tui/app/cmd_statusline.go, docs/protocol/models.md
- Depends on: none
- Owner decision: none

##### Warm-cache confirmation before a model or effort change
- IDs: SESS-22
- Claude Code: `JIe`: `Switch model?` / `Change effort level?`, `This conversation is cached for the current <model|effort level>. Switching to <x> means the full history gets re-read.`, `Your next response will be slower and use more tokens`, options `Yes, switch to <x>` / `No, go back`; shown when `promptCacheMayBeWarm`; `cacheMissAckedAtOutputTokens` remembers the acknowledgement.
- sxh now: v0.1.49 has the PreModelSwitch-hook variant of the same dialog (internal/tui/app/cmd_model.go confirmModelSwitch, session.configure confirm_model_switch); no warm-cache ask.
- Work: reuse parity2's dialog; ask when the daemon reports the main cache warm (previous item) and the change invalidates it (model change; effort change on providers where effort is part of the cache key); remember the acknowledgement per session.
- Size: S
- Files: internal/tui/app/cmd_model.go, cmd_effort (effort slider), internal/tui/dialogs/modelpick
- Depends on: prompt-cache state
- Owner decision: none

##### Usage attribution by skill, MCP server, agent type and schedule
- IDs: SESS-25
- Claude Code: `What's contributing to your usage?` / `Approximate · sessions on this machine only · shares overlap`, blocks `Last 24h` and `Last 7d` with `% of usage` per behaviour, at most five recommendations (lower effort `/effort <level>`, compact before stepping away, `/clear` when switching tasks, child-agent models, fewer parallel sessions, large instruction file `<file> · N tokens per request`, unused skills) (bundle: `What's contributing to your usage?`).
- sxh now: usage_records have session, turn, provider, model, tokens, cost; no attribution tags.
- Work: tag each usage record with the child-agent type (child session's agent), the skills and MCP servers whose results are in that request's context (tool results since the last compaction), the schedule (/loop wakeup) and instruction-file sizes; daemon aggregate `runtime.usage {attribution: true, window: 24h|7d}` over the principal's sessions; Usage-tab block with `d`/`w` keys and the recommendations; per-extension `~N tok/turn`.
- Size: L
- Files: internal/usage, internal/storage/sqlite/migrations, internal/runtime/agent (request composition), internal/extensions/module (skill/MCP ids), internal/scheduler, internal/tui/dialogs/usageview, docs/protocol/models.md
- Depends on: none
- Owner decision: none

##### Provider-reported rate limits
- IDs: SESS-26, CFG-07 (resets_at trigger), CFG-08 (rate_limits object)
- Claude Code: subscription bars and `You've used N% of your 5-hour limit · resets <time>` from Anthropic's unified rate-limit headers (SESS-14 n.a.); the requirement adapts this to provider headers.
- sxh now: adapters only map HTTP 429 to ErrRateLimit (internal/providers/errors.go); headers are ignored.
- Work: parse `x-ratelimit-limit-*`, `x-ratelimit-remaining-*`, `x-ratelimit-reset-*` (OpenAI-compatible) and `anthropic-ratelimit-*` per response into a per-provider, per-limit record (used %, resets_at); expose in runtime.usage and an event on change; TUI `Limits` block in the Usage tab, warning notice above a threshold (`You've used N% of <limit> · resets <time>`), status line `rate_limits.<limit> {used_percentage, resets_at}` dropped after the reset; status line refresh at resets_at.
- Size: M
- Files: internal/providers/openai, internal/providers/anthropic, internal/usage, internal/tui/dialogs/usageview, internal/tui/statusline, internal/tui/app/cmd_statusline.go
- Depends on: none
- Owner decision: none

##### Size notice when resuming a long or idle session
- IDs: SESS-17
- Claude Code: dialog `Resume this conversation?` (warning colour) with `This conversation has been inactive for <dur>` / `… tokens long`, `Resuming it will use about N% of your 5-hour usage limit.`, options resume / `Start a new conversation` (bundle near `title:"Resume this conversation?"`).
- sxh now: session.context reports estimated_tokens and window; no notice.
- Work: on -r/-c//resume of a session whose context is large or whose cache is cold (prompt-cache state), show the dialog with the size, the cost estimate of re-reading it from the price table (SESS-27) instead of the 5-hour-limit share, and `Start a new conversation`.
- Size: S
- Files: internal/tui/app/cmd_resume.go, cmd/sxh/tui.go, internal/tui/dialogs
- Depends on: prompt-cache state (cold/warm), optional
- Owner decision: none

##### Token and cost series on /metrics
- IDs: HEAD-22
- Claude Code: OTel metrics `claude_code.token.usage` (type input/output/cacheRead/cacheCreation) and `claude_code.cost.usage`, labelled by model and session (push).
- sxh now: /metrics (internal/server/http.go, internal/observability/metrics.go) has only sxh_actor_messages_total and sxh_actor_message_latency_seconds.
- Work: on usage.recorded add counters `sxh_tokens_total{type, model, provider, session_kind}` and `sxh_cost_usd_total{model, provider, session_kind}` (priced requests only) and `sxh_model_requests_total`; document them; nothing pushed.
- Size: S
- Files: internal/usage/module.go, internal/observability, docs/daemon-settings.md
- Depends on: none
- Owner decision: none

##### Stats tab, /recap, /autocompact (merge in flight)
- IDs: SESS-24, SESS-19, SESS-10
- Claude Code: `/stats` tab (Overview heatmap, Models), `/recap`, `/autocompact [auto|<tokens>]`.
- sxh now: daemon parts done; TUI commands missing on main. In flight: worktree-agent-commands adds usageview/stats.go (TestStatsTab), cmd_recap.go, cmd_autocompact.go.
- Work: merge; then re-measure.
- Size: S
- Files: internal/tui/app, internal/tui/dialogs/usageview
- Depends on: worktree-agent-commands merge
- Owner decision: none

#### Headless (-p) and stream-json

##### stream-json and json output in Claude Code's shape
- IDs: HEAD-04, HEAD-05 (permission_denials); knowledge: 15: "`-p --output-format json` has", "--output-format json keys", "stream-json needs --verbose", "init keys", "[docs] `system/init` is the first event", "[docs] `--include-hook-events` emits", "[docs] With stream-json, denials", "[docs] The `result` message carries", "[docs] Subagent and forked-skill messages", "[docs] `system/api_retry` fields"
- Claude Code: init with model, tools, mcp_servers (status), plugins, plugin_errors, permissionMode, cwd, agents, skills, slash_commands, output_style, apiKeySource, claude_code_version, capabilities; hook_started/hook_response before init; assistant/user messages with parent_tool_use_id; system/api_retry; permission_denied system messages; result with modelUsage (camelCase), permission_denials, stop_reason, terminal_reason, uuid…; SessionStart/Setup hook events always streamed.
- sxh now: cmd/sxh/headless_output.go: init {session_id, turn_id}; every daemon event as {type:event}; result with model_usage (snake_case), pending_approvals, no permission_denials. *(Status 2026-12-12: fixed. The result uses Claude Code's camelCase `modelUsage` and has `permission_denials`: cmd/sxh/headless_cc.go, headless_cc_test.go; HEAD-01.)*
- Work: keep sxh's events (adapted, HEAD-04) but fill init from session.snapshot/model.list/tools/MCP/plugins; emit main-thread assistant/user messages (text, tool_use, tool_result) as Claude Code does, plus parent_tool_use_id for subagents; map provider.retrying to system/api_retry, hook.executed to hook_started/hook_response, denials to permission_denied; result: modelUsage camelCase keys, permission_denials (collect denied approvals and rule denials of the turn), stop_reason, terminal_reason; always stream SessionStart/Setup hooks.
- Size: M
- Files: cmd/sxh/headless.go, headless_output.go, pkg/client (types), docs/cli.md
- Depends on: none
- Owner decision: whether to keep `{type:event}` lines for sxh's own events next to Claude Code's messages (options: keep both; only Claude Code's messages unless `--include-sxh-events`)

##### Slash commands and skills in print mode
- IDs: (PROMPT/CMD print rows); knowledge: 15: "[docs] In `-p`, typing `/skill-name`", "[docs] A forked skill started with a `/<skill>` prompt"
- Claude Code: `-p "/skill args"` expands user-invocable skills (forked ones get parent id `forked-command-…`); `/model`, `/effort`, `/fast`, `/color`, `/rename` take an argument; `/mcp` prints text; `/config key=value` works; `/output-style [style]`.
- sxh now: cmd/sxh/headless.go handles only `/fast`; everything else is sent to the model as text.
- Work: route a leading `/name` in -p through the same resolution as the TUI (custom commands, skills via skills.run / commands.render, the supportsNonInteractive local commands) and print their text result; forked skills' messages with `forked-command-<id>` parent ids.
- Size: M
- Files: cmd/sxh/headless.go, internal/tui/app (shared command table) or a new internal/cli/printcmds.go
- Depends on: none
- Owner decision: none

##### Print-mode details
- IDs: HEAD-03, HEAD-11; knowledge: 15: "[docs] Piped stdin is capped at 10MB", "[docs] `--json-schema` puts the output", "[docs] `--max-turns` limits turns", "[docs] `--system-prompt` in `-p` also drops", "[docs] `--system-prompt-snapshot on`", "[docs] `CLAUDE_CODE_RESUME_INTERRUPTED_TURN=1`", "[docs] `--prompt-suggestions`" (part of "With stream-json, denials"), "`ultrathink` keyword"
- Claude Code: stdin cap 10 MB (non-zero exit) and a warning for unreadable stdin; `Error: --json-schema is not a valid JSON Schema: <reason>` after schema validation; --max-budget-usd counts subagent spend; --system-prompt drops the git status snapshot; --system-prompt-snapshot defaults to on (off under --bare) and `__SYSTEM_PROMPT_DYNAMIC_BOUNDARY__` splits a custom prompt; CLAUDE_CODE_RESUME_INTERRUPTED_TURN(_MAX_AGE_MS), CLAUDE_CODE_RESUME_SHOWS_CUT_OFF_CALLS, CLAUDE_CODE_EXIT_AFTER_STOP_DELAY; prompt_suggestion messages; CLAUDE_CODE_DISABLE_ULTRATHINK.
- sxh now: io.ReadAll without cap; JSON-object check only, sxh wording; budget from the main session only (headless.go limitHit); git status still added under replace (internal/runtime/agent/loop.go userContext); snapshot default off (cmd/sxh/flags.go); none of the env variables read; debug log has no tests and only launcher categories.
- Work: each point as Claude Code; budget over the turn's child sessions (session.usage include_children); skip gitStatusContext when system_prompt_replace; snapshot default on; marker split in providers.ConversationBlocks for custom prompts; read the resume env variables in the daemon; prompt_suggestion in stream-json; tests for debugLog; daemon-side categories into the debug file (or `--debug` asking the daemon for its log of the session).
- Size: M
- Files: cmd/sxh/headless.go, launchflags.go, flags.go, debug.go, internal/application/usercontext.go, prompt_snapshot.go, internal/providers/cache.go, internal/history (resume), internal/tui/app (ultrathink)
- Depends on: none
- Owner decision: snapshot default (Claude Code on; sxh off today): confirm switching to on

##### Lower-effort hint when thinking used up the output limit
- IDs: HEAD-21; knowledge: 15: "Thinking cut by output limit"
- Claude Code: `BR` appends ` Lower the effort level to leave room for a reply.` (or ` Lower the effort level with <key> to leave room for a reply.` in the interactive main thread) when the recovery is exhausted, the reply was thinking only, the model supports effort and the effort is not the lowest.
- sxh now: internal/runtime/agent/loop.go commits OutputLimitError only.
- Work: track whether the cut responses were thinking only; append the sentence with the effort key binding name when interactive.
- Size: S
- Files: internal/runtime/agent/loop.go, internal/application/outputlimit.go, internal/tui/app (key name)
- Depends on: none
- Owner decision: none

##### Reduced modes: --bare, --safe-mode, --restricted (merged with the 09 item below)
- IDs: LAUNCH-10; knowledge: 15: "[docs] `--bare` (also `CLAUDE_CODE_SIMPLE=1`)", "[docs] Bare-mode runtime limits", "[docs] `-p` shows no workspace trust dialog"; 09: see "Reduced modes" below
- Claude Code: see the 09 entry; bare also: only command-line MCP servers, no IDE auto-connect, no system reminders, no background commands or subagents; the `restart without --bare` / `unset CLAUDE_CODE_SIMPLE` hints.
- sxh now / Work / Files: as the 09 entry, plus: help text of --bare promises no user/project/local settings, which only --restricted applies (cmd/sxh/profile.go); read SXH_SIMPLE/SXH_SAFE_MODE/SXH_RESTRICTED (CLAUDE_CODE_*) in the launcher; tests in cmd/sxh.
- Size: M
- Depends on: none
- Owner decision: none

#### Launch and sessions

##### First-run theme chooser
- IDs: LAUNCH-16
- Claude Code: onboarding shows the theme picker (`Choose the text style that looks best with your terminal`, `To change this later, run /theme`).
- sxh now: themepick exists for /theme only; first start uses dark.
- Work: on a first start (hasCompletedOnboarding false, no theme setting) open themepick in onboarding mode before the session; save through settings.update; then set hasCompletedOnboarding.
- Size: S
- Files: cmd/sxh/tui.go, config.go, internal/tui/dialogs/themepick, internal/tui/app
- Depends on: none
- Owner decision: none

##### Effort in the welcome header
- IDs: LAUNCH-17
- Claude Code: `<model> with <effort> effort · API Usage Billing`.
- sxh now: header has model and provider, no effort (internal/tui/transcript/transcript.go Header).
- Work: add Effort to Header from model.list's session entry; render `<model> with <effort> effort · <provider>`; follow /effort changes.
- Size: S
- Files: internal/tui/transcript/transcript.go, items.go, internal/tui/app/tui4_header.go
- Depends on: none
- Owner decision: none

##### New-session form fields and worktree archive
- IDs: SESS-04, SESS-16
- Claude Code: (requirement-defined) title, execution mode, isolation in the form; worktree removal asked on archive, unpushed commits protected.
- sxh now: hub /new has model, effort, mode, isolation, workspace; `sxh rm` protects unpushed commits; hub ctrl+x does not ask about the worktree.
- Work: add title and foreground/background to newForm, defaults from settings; hub delete/archive of a worktree session asks (keep/remove) and refuses unpushed commits without confirmation (reuse internal/cli/bg.go removeWorktree logic through a daemon method); branch in the title area.
- Size: M
- Files: internal/tui/hub/hub.go, internal/tui/app/cmd_hub.go, internal/application/worktree_session.go
- Depends on: none
- Owner decision: none

##### Client mark on another client's message
- IDs: SESS-02
- Claude Code: n/a (multi-client is sxh's design, STANCE-03).
- sxh now (done on worktree-agent-store3g): turn.submit records the sender's client id, the prompt's user_message carries it as `client` (feature prompt_client), and the TUI draws `› from <client>` above a prompt another client sent (internal/server/routes_core.go, internal/application/actors.go, internal/tui/transcript/items.go; TestPromptNamesItsClient, TestPromptFromAnotherClient).
- Work: store the attachment/client label on turn.submit items; show `from <client>` on user messages not sent by this client.
- Size: S
- Files: internal/application (turns), internal/domain/conversation, internal/tui/transcript
- Depends on: none
- Owner decision: none

##### Status line: cancel a running script
- IDs: CFG-07
- Claude Code: a newer update cancels the running script; triggers listed in `Qts`.
- sxh now: a run in progress is followed by another (statuslineRun.dirty), never cancelled.
- Work: cancel the running command's context when a newer update is scheduled; trigger set as Qts (the resets_at/expires_at triggers come with the usage items above).
- Size: S
- Files: internal/tui/app/cmd_statusline.go, internal/tui/statusline/command.go
- Depends on: none
- Owner decision: none

##### Syntax theme line in /theme
- IDs: CFG-04
- Claude Code: `Syntax theme: <name> (ctrl+t to disable)` in the picker.
- sxh now: no separate syntax theme; ctrl+t toggles highlighting elsewhere.
- Work: show the line with the current highlighting theme; ctrl+t inside the picker toggles syntax highlighting.
- Size: S
- Files: internal/tui/dialogs/themepick
- Depends on: none
- Owner decision: none

##### Plan/execute model split (opusplan)
- IDs: HEAD-13
- Claude Code: `opusplan` uses the plan model in plan mode and the execution model otherwise.
- sxh now: aliases and fallback chain done; opusplan only listed among release aliases (internal/settings/policy.go).
- Work: a provider-neutral alias pair (plan model, execute model) resolved per model call from the session's permission mode.
- Size: S
- Files: internal/usage/module.go, internal/providers/catalog.go, internal/application/execution.go
- Depends on: none
- Owner decision: none

##### Shell completions
- IDs: HEAD-10
- Claude Code: none (no `completion` command in 2.1.337).
- sxh now: none.
- Work: only if kept.
- Size: S
- Files: internal/cli
- Depends on: none
- Owner decision: drop HEAD-10 (Claude Code has no completions) or keep it as an sxh addition (`sxh completion bash|zsh|fish` from the cmdline tree)?

##### Context warning: verbose size clause
- IDs: SESS-23
- Claude Code: `Tte` shows `N% until auto-compact` / `Context low …` with a key hint; no size.
- sxh now: matches Tte (internal/tui/statusline/contextwarn.go).
- Work: none unless kept; add an app-level test of refresh after compaction and /clear.
- Size: S
- Files: internal/tui/app/cmd_contextwarn.go (test)
- Depends on: none
- Owner decision: drop the requirement's "verbose option adds the context size" clause (not Claude Code behaviour) or implement it?

#### Storage (knowledge 10)

##### Transcript fact rows and request records
- IDs: STORE-05 (done row, remaining detail); knowledge: 10: "Fact rows without uuid", "Transcripts also keep api-request-shape"
- Claude Code: rows ai-title, agent-name, mode, queue-operation, file-history-snapshot, file-history-delta, tools-used, cost-state, continued-in; api-request-shape / api-request-blob records addressed by hash.
- sxh now (done on worktree-agent-store3g): internal/homestore/facts.go and requests.go write mode, ai-title, agent-name, queue-operation, file-history-snapshot, file-history-delta, tools-used, cost-state, the turn_duration row, hook_success rows and the request records (api-request-route, -shape, -blob, api-request, requestRef), where Claude Code 2.1.339 writes them (live capture docs/cc-parity/captures/storage-3g; TestTranscriptFactRows, TestTranscriptRequestRecords). Not applicable: continued-in (Claude Code's hand-over of a session to a background process) and the opaque atis-latch row.
- Work: write the remaining fact rows from the daemon's events (title generated -> ai-title, agent name, mode, queue operations, file-history snapshots, tools-used, cost-state, continued-in on fork/compaction); request-shape records if the transcript should rebuild the exact context.
- Size: M
- Files: internal/homestore/transcript.go, module.go
- Depends on: none
- Owner decision: none

##### Global file keys and project defaults
- IDs: STORE-04, STORE-09 (detail); knowledge: 10: "Live first-run keys", "Default per-project object", "Global defaults", "<project>/.claude/ holds"
- Claude Code: installMethod, autoUpdates, migrationVersion, pluginUsage, changelogLastFetched, closedIssuesLastChecked; per-project defaults mcpContextUris, mcpServers {}, enabled/disabledMcpjsonServers, hasClaudeMdExternalIncludes*; messageIdleNotifThresholdMs 60000; project agent memory in <project>/.claude/agent-memory[-local]/<agent>/.
- sxh now (done on worktree-agent-store3g): internal/sxhhome/global.go writes Claude Code's default project object, migrationVersion, lastAPIDurationWithoutRetries, and from `sxh install` installMethod, autoUpdates and autoUpdatesProtectedForNative; the idle notification waits messageIdleNotifThresholdMs (TestGlobalFileClaudeCodeKeys). Project agent memory is already placed as Claude Code places it (internal/memory/store.go). Not applicable: changelogLastFetched and closedIssuesLastChecked (Anthropic's network), pluginUsage of Claude Code's built-in plugins.
- Work: write the remaining keys where sxh has the function (installMethod from sxh install, autoUpdates, migrationVersion); project defaults; read messageIdleNotifThresholdMs for the idle notification; agent memory placement per owner decision.
- Size: S
- Files: internal/sxhhome/global.go, cmd/sxh/config.go, internal/memory/store.go, internal/tui/app (notifications)
- Depends on: none
- Owner decision: project agent memory: (a) <project>/.sxh/agent-memory/<agent>/ and agent-memory-local/ as Claude Code; (b) keep ~/.sxh/projects/<slug>/agent-memory/ and record a deviation

#### Settings and configuration (knowledge 09)


##### Effort environment override and effort source
- IDs: CFG-10; knowledge: 09: "Effort precedence (inferred)", "[docs] Effort resolution", "[docs] `--effort` levels"
- Claude Code: `CLAUDE_CODE_EFFORT_LEVEL` overrides the level for the session (clamped by maxEffortLevel; `auto`/`unset` sends no effort); `--effort ultracode` exists (source: research/effort.md#5; schema text of maxEffortLevel in internal/settings/schema_table.go:457 quotes the bundle).
- sxh now: settingsEffort resolves cap > session pick > modelSettings > effortLevel > model default (internal/application/settings_policy.go); no env override; model.list reports no source; --effort has no `ultracode` (cmd/sxh/flags.go:140).
- Work: read SXH_EFFORT_LEVEL / CLAUDE_CODE_EFFORT_LEVEL (with auto|unset) below the cap; report the effective level and its source in model.list; accept `--effort ultracode`.
- Size: S
- Files: internal/application/settings_policy.go, internal/settings/policy.go, internal/usage/routes.go, cmd/sxh/flags.go, launchflags.go
- Depends on: none
- Owner decision: none

##### Hook types and missing hook payload fields
- IDs: EXT hook rows (other group); knowledge: 09: "Hook types: command, prompt, agent, http, mcp_tool", "35 hook events", "SessionStart on relaunch adds", "Hook controls: … allowedHttpHookUrls"
- Claude Code: hooks of type command, prompt, agent, http, mcp_tool; allowedHttpHookUrls/httpHookAllowedEnvVars gate http hooks; SessionStart on relaunch carries context_tokens, estimated_cache_write_usd, prompt_cache_likely_expired, seconds_since_last_response, session_title; Stop carries background_tasks, session_crons.
- sxh now: command hooks only (internal/config/extensions.go refuses other types); v0.1.49 has the 35 events but not the other types or these fields.
- Work: http (with URL allowlist and env allowlist), prompt, agent and mcp_tool hook runners; add the SessionStart relaunch and Stop fields.
- Size: L
- Files: internal/config/extensions.go, internal/hooks, internal/extensions/module, internal/settings/status.go
- Depends on: none (the 35 events are in v0.1.49)
- Owner decision: none

##### Reduced modes (09 part; see also the headless entry above)
- IDs: LAUNCH-10; knowledge: 09: "--bare: skips hooks", "--safe-mode disables CLAUDE.md", "--restricted: drops code-running tools", "[docs] `--restricted` (v2.1.248)", "[docs] `--safe-mode`", "Reasons MCP config is ignored"
- Claude Code: --bare skips hooks, LSP, plugin sync, attribution, auto-memory, bg prefetches, keychain and CLAUDE.md discovery; --safe-mode also disables CLAUDE.md, custom themes, keybindings, status line, LSP and auto memory; --restricted confines file tools.
- sxh now: --bare = disableAllHooks + autoMemoryEnabled false + SXH_SIMPLE; --safe-mode = extensions=off + SXH_SAFE_MODE; --restricted denies Bash/Monitor/WebFetch, setting_sources none, refuses bypass (cmd/sxh/launchflags.go, profile.go). No daemon reads SXH_SIMPLE/SXH_SAFE_MODE.
- Work: session keys so the daemon skips instruction discovery (bare, safe), auto memory (safe), and MCP for bare as CC; the TUI skips custom themes, keybindings and status line under safe mode; confine file tools to the working directories under --restricted.
- Size: M
- Files: cmd/sxh/launchflags.go, internal/instructions, internal/memory, internal/extensions/module, internal/tui/app, internal/permissions
- Depends on: none
- Owner decision: none

##### Unknown-model warning and model env
- IDs: HEAD-13 (models); knowledge: 09: "An unknown model is sent unchanged", "[docs] Mistyped-model warning text", "[docs] Model priority", "[docs] Fable, Sonnet 5+ … 1M context"
- Claude Code: `⚠ Model "X" isn't recognized · context assumed to be 1m tokens` banner and stderr `[claude-code:unrecognized_model]`; `did you mean "<suggestion>"?`; `ANTHROPIC_DEFAULT_MODEL` below the `model` setting; `CLAUDE_CODE_DISABLE_1M_CONTEXT=1` holds 1M models to 200K.
- sxh now: none of these strings or variables in internal/ or cmd/.
- Work: warn (banner + suggestion from the provider model lists) when a model is not in any catalog; read ANTHROPIC_DEFAULT_MODEL (and SXH_ alias) as lowest model source; honour DISABLE_1M_CONTEXT on anthropic providers.
- Size: S
- Files: internal/usage, internal/providers (catalog), internal/tui/app/cmd_model.go, internal/settings/policy.go
- Depends on: none
- Owner decision: none

##### Thinking controls
- IDs: (TUI thinking toggle, wave-2 B); knowledge: 09: "[docs] Thinking toggle is Alt+T", "[docs] `MAX_THINKING_TOKENS` is capped", "[docs] `ultrathink` raises"
- Claude Code: Alt+T toggles and saves alwaysThinkingEnabled; models that cannot turn thinking off say `Thinking can't be turned off`; MAX_THINKING_TOKENS (cap max output − 1, floor 1,024) sets the budget; CLAUDE_CODE_DISABLE_THINKING omits thinking; CLAUDE_CODE_DISABLE_ULTRATHINK disables the keyword.
- sxh now: Alt+T toggles the reasoning display (internal/tui/keymap/defaults.go:54); --max-thinking-tokens only sets a session env var nobody reads; the two DISABLE variables are known names only (internal/settings/env.go, env_names.go).
- Work: Alt+T writes alwaysThinkingEnabled with CC's notice; provider requests read MAX_THINKING_TOKENS and DISABLE_THINKING; the TUI honours DISABLE_ULTRATHINK.
- Size: S
- Files: internal/tui/keymap, internal/tui/app, internal/providers/anthropic/anthropic.go, internal/runtime/agent
- Depends on: none
- Owner decision: none

##### Status line input fields
- IDs: CFG-07; knowledge: 09: "Status-line stdin fields"
- Claude Code: stdin also has transcript_path, workspace.added_dirs, output_style.name, exceeds_200k_tokens, fast_mode, thinking.enabled.
- sxh now: internal/tui/statusline/command.go lacks those six.
- Work: add them from session state (transcript path from the ~/.sxh store, added dirs, output style, fast mode, thinking).
- Size: S
- Files: internal/tui/statusline/command.go, internal/tui/app
- Depends on: none
- Owner decision: none

##### Stored keys sxh could act on
- IDs: CFG-01; knowledge: 09: "MCP keys: enableAllProjectMcpServers", "Messaging and remote keys: crossSessionInbound", "More sandbox keys", "Hook controls … strictPluginOnlyCustomization", "Per-source filter strips credential-helper keys", "policyHelper / policyHelpers", "`modelPricing` (managed only)"
- Claude Code: enableAllProjectMcpServers/enabledMcpjsonServers/disabledMcpjsonServers approve .mcp.json servers; crossSessionInbound accept|hold|refuse gates messages from other local sessions; sandbox filesystem.denyRead/denyWrite/allowRead, credentials.*, ignoreViolations; strictPluginOnlyCustomization locks skills, agents and hooks too; policyHelper computes managed settings; modelPricing multiplier and overrides.
- sxh now: all stored, not consulted (internal/settings/status.go); /config writes crossSessionInbound (cmd_config.go:292) though nothing reads it.
- Work: wire each key: MCP approval keys into mcp.approve defaults; crossSessionInbound into internal/messaging delivery; the sandbox members into internal/sandbox; strictPluginOnlyCustomization for skills/agents/hooks; policyHelper as a managed source; modelPricing as an override of provider prices. Fix status.go labels of parentSettingsBehavior and advisorModel, which are applied.
- Size: M (one S per key group)
- Files: internal/settings/status.go, internal/extensions/module/mcp_scopes.go, internal/messaging, internal/sandbox, internal/application/settings.go, internal/usage (pricing)
- Depends on: none
- Owner decision: none

##### Settings diagnostics and labels
- IDs: CFG-01; knowledge: 09: "Display names: user/\"user settings\"", "Settings error objects carry", "Managed files writable by the current account", "[docs] Screen-reader mode can be enabled from user settings only", "ANTHROPIC_CUSTOM_HEADERS / CLAUDE_CODE_EXTRA_BODY in settings", "Below the user layer: a plugin base"
- Claude Code: source labels "cli flag", "project, gitignored"; error objects with expected, invalidValue, suggestion, statusOnly; warning for writable managed files (unverified); `Screen reader mode is off: project settings can't turn it on`; CUSTOM_HEADERS/EXTRA_BODY from settings dropped whole; plugin settings base layer.
- sxh now: labels "session settings (--settings)", "local settings" (internal/settings/file.go sourceLabel); Diagnostic lacks the four fields; no writable-file check; no screen-reader notice; no plugin settings layer.
- Work: CC's labels (sxh names), the four diagnostic fields, the screen-reader notice, the drop-whole rule, a plugin settings layer below user (what CC puts in it needs a bundle check first).
- Size: M
- Files: internal/settings/file.go, merge.go, keys.go, internal/tui/app
- Depends on: none
- Owner decision: none

##### Command line leftovers
- IDs: LAUNCH-19, HEAD-11; knowledge: 09: "Hidden flags A to I", "Hidden flags J to X", "Argv-scanned, not commander options", "[docs] A mistyped subcommand", "[docs] `--settings` takes a path", "[docs] `--resume` accepts an id", "[docs] `--worktree [name]`", "[docs] `--debug[=filter]`", "[docs] `--fallback-model a,b`", "[docs] `--mcp-config` with `-p`"
- Claude Code: --interview, --locked-off, --replace; argv-scanned --teammate-mode, --messaging-socket-path, --task-budget, --exec, -m, --handle-uri, --tree-ready-file, --hard-fail, --routine …; `Did you mean claude update?`; --settings file cap 2 MiB; --resume <file.jsonl>; --worktree `#<n>`/PR URL; CLAUDE_CODE_DEBUG_LOGS_DIR; --fallback-model at most three models also for subagents and compaction; -p waits for pending MCP servers up to MCP_TIMEOUT.
- sxh now: none of these in cmd/sxh (flags.go, session.go, debug.go); the -p MCP wait is unverified.
- Work: accept or refuse each flag by name with a reason; command-word suggestion; 2 MiB cap; resume by transcript path under ~/.sxh/projects; worktree from a PR; SXH_DEBUG_LOGS_DIR; cap and scope of fallback; verify/implement the -p MCP wait.
- Size: M
- Files: cmd/sxh/flags.go, launchflags.go, session.go, debug.go, internal/cli/cmdline, internal/application (worktree), internal/mcp
- Depends on: none
- Owner decision: none

##### Env variables of the TUI
- IDs: (TUI); knowledge: 09: "Env vars: `CLAUDE_CODE_NO_FLICKER`"
- Claude Code: CLAUDE_CODE_NO_FLICKER, CLAUDE_CODE_SCROLL_SPEED, CLAUDE_CODE_ALT_SCREEN_FULL_REPAINT, CLAUDE_CODE_TMPDIR, FORCE_HYPERLINK.
- sxh now: only DISABLE_MOUSE and KB_COHESION_FIXES are read (internal/tui/app/mouse.go, queue.go).
- Work: read SCROLL_SPEED, ALT_SCREEN_FULL_REPAINT, FORCE_HYPERLINK, TMPDIR (NO_FLICKER is moot with A5).
- Size: S
- Files: internal/tui/app, internal/tui/render
- Depends on: none
- Owner decision: none

##### /config Stats tab and /tui
- IDs: SESS-24, CFG-02; knowledge: 09: "/config panel \"Settings\" has tabs", "(2.1.333) `/tui fullscreen`", "Hidden or gated /config rows"
- Claude Code: tabs Status/Config/Usage/Stats; /tui fullscreen|classic; rows show an override notice and turn read-only under policy (managedEnum).
- sxh now: no Stats tab; /tui only in flight (worktree-agent-commands cmd_tui.go); override/read-only state not verified.
- Work: Stats tab over runtime.usage {stats}; merge /tui; check and implement the managed notice/read-only rows.
- Size: M
- Files: internal/tui/dialogs/usageview, internal/tui/app/cmd_config.go, cmd_tui.go
- Depends on: worktree-agent-commands merge
- Owner decision: `/tui classic`: sxh has only the fullscreen renderer (A5). Options: (a) save `tui:"default"` and say the classic renderer does not exist in sxh; (b) map classic to --linear.

##### Plugin marketplaces and install
- IDs: (EXT plugin rows); knowledge: 09: "Plugin keys: enabledPlugins", "(2.1.333) `plugin marketplace add --scope project`", "plugin subcommands"
- Claude Code: marketplaces (known_marketplaces.json, installed_plugins.json), enabledPlugins, strict/blocked marketplaces, plugin install/eval subcommands.
- sxh now: all plugin keys stored (status.go whyPlugins); no marketplaces.
- Work: per owner decision.
- Size: L
- Files: internal/plugins, internal/settings/status.go, cmd/sxh plugin commands
- Depends on: owner decision
- Owner decision: plugin install and marketplace (security; listed in ANSWERS.md 2026-12-08): (a) implement CC's marketplaces as is; (b) local/git sources only with pinned hashes; (c) keep daemon-managed plugins only and record a deviation.


### Agents, background, messaging, compaction, deferral, output limits (review B)

#### Requirements (AGENT, HUB, MSG, BG) and the wave-2 "agents and rendering" items

##### Agent colours (definition `color`)
- IDs: AGENT-18; knowledge: 06-agents-and-background.md: "Frontmatter fields: name, description, tools, ..." (color)
- Claude Code: eight colours red, blue, green, yellow, purple, orange, pink, cyan (bundle `var kL={red:"red_FOR_SUBAGENTS_ONLY",…}`, `dC=Object.keys(kL)`). When definitions load, every definition with a valid `color` is put in a per-session map agentType -> colour (`for(let h of C)if(h.color)sKn(h.agentType,h.color)`; also on spawn from a plugin or teammate). `nDt(agentType)` returns the theme key `<colour>_FOR_SUBAGENTS_ONLY`, never for `general-purpose`. Each theme defines the eight keys: dark rgb(220,38,38) / rgb(106,155,204) / rgb(22,163,74) / rgb(202,138,4) / rgb(130,125,189) / rgb(217,119,87) / rgb(196,102,134) / cyan; light rgb(204,0,0) / rgb(0,102,204) / rgb(0,204,0) / rgb(255,204,0) / rgb(128,0,128) / rgb(255,128,0) / rgb(255,102,178) / cyan; ANSI ansi:red / blue / green / yellow / magenta / redBright / magentaBright / cyan (bright variants in the dark-ANSI theme); colourblind themes have their own rows. `tDt`: a user override (`userOverride`) wins over the definition's colour.
- sxh now: the daemon parses and lists `color` (internal/agents/definition.go Definition.Color, agent.definitions.list); internal/tui never reads it.
- Work: add the eight `*_FOR_SUBAGENTS_ONLY` tokens to every sxh theme (internal/tui/theme) with the values above; build agentType -> colour from agent.definitions.list (and session agents) once per session; tint the agent type / name in the panel rows (internal/tui/hub/panel.go), the tasks dialog (internal/tui/dialogs/tasks.go), the transcript's Agent tool rows and the child view's rule; nothing for general-purpose. Find in the bundle where `nDt` is called to match exactly which spans are tinted.
- Size: M
- Files: internal/tui/theme, internal/tui/hub/panel.go, internal/tui/dialogs/tasks.go, internal/tui/transcript (Agent renderer), internal/tui/app (definitions fetch)
- Depends on: none
- Owner decision: none

##### /subtask (forked background subagent from the prompt)
- Status (2026-12-09, branch worktree-agent-agents2): done. A /subtask fork is started by the user and skips the concurrency check (TestSubtaskIsNeverRefusedByTheLimit); fork rules and the fork gate added (TestForkRules).
- IDs: CMD-25 (also AGENT-01 fork); knowledge: 06-agents-and-background.md: "Forks inherit the whole conversation, …"
- Claude Code: `/subtask <task>`: "Send a subagent off with your full context; its result comes back here". Replies (system lines): `Usage: /subtask <task>`; `Can't start a subtask yet. Send a message first.`; coordinator: `Subtasks are not available in coordinator sessions. Use /branch instead.`; started `⑂ forked <name> (<last 4 chars of agentId>)`; result returns as a task notification. A /subtask fork always takes a concurrency slot and is never refused (docs A34). (source: commands-audit.md §/subtask on worktree-agent-commands)
- sxh now: main has the Agent tool's `subagent_type: "fork"` (TOOL-90, internal/agents/fork_l3_test.go TestForkInheritsTheConversation) and the feature name `agent_fork` registered (internal/server/routes_core.go:35), but /subtask is a dimmed stub (internal/tui/app/cmd_agents.go:58 `Planned: true`, "needs an sxh-daemon method to start subagents"); CMD-25's traceability row is stale. In flight: worktree-agent-commands (commit 8d792d32, from cmd-e) adds daemon `agent.fork {session_id, task}` and internal/tui/app/cmd_subtask.go with Claude Code's replies.
- Work: merge the commands branch; then check that a /subtask fork is never refused by agents.max_parallel (Claude Code: always takes a slot, never refused) and mark CMD-25 done.
- Size: S (after the merge)
- Files: internal/application/agents.go (limit exemption), internal/tui/app/cmd_subtask.go
- Depends on: merge of worktree-agent-commands
- Owner decision: none
- Merged with "Fork mode and /subtask" (knowledge pass):
  - IDs: AGENT-01, AGENT-17?; knowledge: 06: "Forks inherit the whole conversation…", "Default (documented)…", "One tool covers subagents, teammates…"
  - Claude Code: fork mode on by default (untyped call forks; CLAUDE_CODE_FORK_SUBAGENT=0 off); a fork cannot fork; `/subtask <task>` starts a fork
  - sxh now: fork only with subagent_type "fork" (internal/history/forkagent.go); no nested-fork refusal; /subtask planned (internal/tui/app/cmd_agents.go)
  - Work: nested-fork refusal, fork-mode default + env, /subtask; in flight: worktree-agent-commands adds /subtask (internal/application/subtask.go)
  - Size: M
  - Files: internal/application/agents.go, internal/tui/app/cmd_agents.go
  - Depends on: none
  - Owner decision: none
- Merged with "Fork mode as default and its rules" (knowledge pass):
  - IDs: AGENT-01, AGENT-19; knowledge: 06-agents-and-background.md: "[docs] Fork mode is on by default from v2.1.302"
  - Claude Code: an omitted subagent_type forks (fork mode on by default), `CLAUDE_CODE_FORK_SUBAGENT=0` or deny `Agent(fork)` turns it off; forks cannot fork again
  - sxh now: fork only with subagent_type "fork" (internal/application/agents.go, TestForkInheritsTheConversation); omitted type = general-purpose; no env switch; nested fork not refused (not found)
  - Work: default to fork when type is omitted, env switch, refuse a fork from a fork with Claude Code's text
  - Size: M
  - Files: internal/application/agents.go, internal/tools/builtin/task.go
  - Depends on: none
  - Owner decision: none

##### "Loaded <path>" line for on-demand instruction files
- IDs: MEM-04
- Claude Code: an attachment `{type:"nested_memory", path, content, displayPath}` is added when a file the model touches activates a nested CLAUDE.md or a path-scoped rule (displayPath relative to the cwd: `Cx(ue(),z.path)`); the transcript renders it as `Loaded <displayPath in bold>` under the tool row (bundle: `case"nested_memory":{… s(Wt,{children:["Loaded ",e(o,{bold:!0,children:a.displayPath})]})`), shown as `⎿ Loaded .claude/rules/python.md`. Cut files (`nested_file_cut`) still show the line.
- sxh now: the daemon already emits durable `instructions.loaded {turn_id, trigger:"path", touched, files}` when a touched path activates on-demand files (internal/application/workspace.go ~1383, table instruction_activations) and `trigger:"turn_start"` at turn start; internal/tui has no reducer for it.
- Work: a TUI state reducer for instructions.loaded (only trigger "path"), a transcript row `⎿ Loaded <path>` (path relative to the session cwd, bold) placed after the tool call that touched it; one row per file; register the event in the handled-events test.
- Size: S
- Files: internal/tui/state (new reducer), internal/tui/transcript (row), internal/tui/state handled-events test
- Depends on: none
- Owner decision: none

##### Response-width cap (maxProseWidth) is already implemented
- IDs: REND-22
- Claude Code: settings `maxProseWidth` (integer >= 40): "Maximum width … of the prose in Claude's responses (paragraphs, headings, lists, blockquotes). In a wider terminal the prose wraps at this width while tables and code blocks keep the full width" (bundle settings schema; list renderer `Math.min(n-ge,r.maxProseWidth??Infinity)`).
- sxh now: implemented as CONF-174 (internal/tui/transcript/markdown.go proseWidth for paragraphs, headings, list items and blockquotes; internal/tui/app/view.go maxProseWidth; internal/settings/schema_table.go `maxProseWidth` gte 40; test internal/tui/transcript TestMaxProseWidth). REND-22's traceability row still says gap.
- Work: mark REND-22 done pointing at CONF-174 (no code). Optional: a test with a blockquote and a table at the cap.
- Size: S
- Files: docs/tui/traceability.json only
- Depends on: none
- Owner decision: none

##### Session-less shell jobs in the hub are already implemented
- IDs: HUB-19 (marked done in B-agents-trace.json)
- Claude Code: `!cmd` in the `claude agents` dispatch input starts a shell job (jobs/<id>/state.json, no model): row under Working, last output line sampled every ~2 s, `exit N — line`, Ctrl+X stops, Enter opens its output (docs/cc-parity/agents-hub-parity.md §9.2).
- sxh now: done by HUB-25/HUB-30 (owner decision 2026-12-07): each job is a new daemon session marked shell_job (internal/tui/app/cmd_hub.go startShellJob, internal/application/shell_jobs.go, pty output view). Leftover: internal/tui/hub/hub.go newInput passes `ShellUnavailable: "! shell jobs are not available in the hub yet"` to the inner composer; unreachable but stale.
- Work: remove or reword the stale ShellUnavailable text; nothing else. If the owner wants jobs literally without a session (Claude Code's jobs are not sessions), that is a daemon design change: a workspace-scoped process table and overview rows not backed by a session.
- Size: S
- Files: internal/tui/hub/hub.go
- Depends on: none
- Owner decision: keep jobs as sessions (current, decided 2026-12-07) — no new question unless the owner wants the session-less model.

##### tmux mode
- Status (2026-12-09, branch worktree-agent-agents2): done. (a) done: session name, errors, made-up name, detached + switch-client, ExitWorktree kill/keep, the start notice (research/agents-panel-live.md §8.6). (b) TERM-24 stays with decision D18.
- IDs: TERM-24
- Claude Code: no managed `/tmux` mode. What exists: `claude -w [name] --tmux` ("Create a tmux session for the worktree (requires --worktree). Uses iTerm2 native panes when available; use --tmux=classic for traditional tmux."): checks `tmux -V` (error `Error: tmux is not installed. Install tmux with: sudo apt install tmux`), needs accepted workspace trust (`Workspace trust not yet accepted. Run \`claude\` once in this directory and accept the trust dialog, then retry with --worktree.`), a random name `<swift|bright|calm|keen|bold>-<fox|owl|elm|oak|ray>-<4 base36>` when none is given, tmux session name `<repo>_<worktree>` with `/ . #` replaced by `_` (bundle `XWr`), `tmux new-session -d -s <name>`; ExitWorktree `remove` kills the attached tmux session (`tmux kill-session -t <name>`) and `keep` leaves it running and returns its name; `teammateMode` (auto, tmux, iterm2, in-process) for agent teams.
- sxh now: `sxh -w [name] --tmux` exists (cmd/sxh/tmux.go tmuxLaunch: `new-session -A -s sxh-<short id>` or `new-window` inside tmux, running `sxh --resume <id>`); TERM-24's managed mode is not built and has no Claude Code counterpart (requirements: decision D18 open). Differences in --tmux: session name `sxh-<short id>` vs `<repo>_<worktree>`; no random adjective-noun name; no ExitWorktree kill/keep of the tmux session (internal/tools/builtin/worktree_session.go:86 says sxh has no tmux); no iTerm2 native panes (macOS only).
- Work: (a) align --tmux: tmux session name `<repo>_<worktree>`, the tmux-missing and trust errors, and ExitWorktree killing (remove) or naming (keep) the attached tmux session; (b) TERM-24 per the owner's D18 answer.
- Size: S for (a); L for TERM-24 if kept
- Files: cmd/sxh/tmux.go, cmd/sxh/launchflags.go, internal/tools/builtin/worktree_session.go, internal/application (session metadata for the tmux name)
- Depends on: none
- Owner decision: D18 — keep the PRD's managed `/tmux` mode (sxh-only, no Claude Code counterpart) or drop TERM-24 from parity scope (n.a.)? Options: drop (recommended for parity) / keep as P3 sxh addition.

##### Subagent limits as Claude Code (depth 3, 20 running, env variables, refusal text)
- IDs: AGENT-01; knowledge: 06-agents-and-background.md: "Depth: up to 3 layers below main", "Concurrency: 20 running subagents by default", "[docs] Subagents spawned from the main thread … Limits"
- Claude Code: 20 running subagents (`var Jon=20;function uft(){return r.CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS??Jon}`), refusal `Concurrent subagent limit reached. You can run ${h} subagents at once. Do not retry. If the user wants more concurrent subagents, ask them to increase CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS.`; depth 3 below main (`CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH`, 1 disables nesting); at the limit Agent is withheld; /subtask forks never refused; resuming takes a slot without a check.
- sxh now: defaults agents.max_depth 1 and agents.max_parallel 8 (internal/config/agents.go), tree-wide count, own refusal texts (internal/application/agents.go:814, 823); env variables not read. The knowledge base marks this "deviation (tighter limits)" but no owner record exists in differences-from-cc.md / ANSWERS.md / 20-owner-decisions.md.
- Work: either record the owner decision, or align: defaults 3 and 20, envx aliases SXH_MAX_CONCURRENT_SUBAGENTS/CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS and ..._SPAWN_DEPTH (digits only, as Claude Code), Claude Code's refusal text, per-session (not per tree) count if the bundle confirms it.
- Size: S
- Files: internal/config/agents.go, internal/envx/envx.go, internal/application/agents.go
- Depends on: none
- Owner decision: keep sxh's tighter limits (record in differences-from-cc.md) or use Claude Code's 3/20?
- Merged with "Subagent limits as Claude Code (depth 3, 20 concurrent)" (knowledge pass):
  - IDs: AGENT-01; knowledge: 06-agents-and-background.md: "[docs] Subagents spawned from the main thread (except web-fetch) default to background. Limits"
  - Claude Code: depth 3 (`CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH`), 20 concurrent (`CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS`, `Concurrent subagent limit reached`) (source: subagent docs digest 2.1.333)
  - sxh now: agents.max_depth default 1, agents.max_parallel default 8 (internal/config/agents.go); env vars not read; refusal text matches
  - Work: defaults 3 and 20; read both env vars (envx aliases); update docs/protocol/agents.md
  - Size: S
  - Files: internal/config/agents.go, internal/envx/envx.go, internal/application/agents.go
  - Depends on: none
  - Owner decision: none (unless the lower defaults were deliberate: keep 1/8 or follow 3/20?)

##### Agent definition frontmatter and sources
- IDs: AGENT-10, AGENT-15 (frontmatter isolation); knowledge: 06: "Frontmatter fields: …", "[docs] Frontmatter: name (≤256, no `:`) …", "[docs] Definition precedence: managed …"
- Claude Code: keys `name, description, prompt, tools, disallowedTools, model, effort, permissionMode, mcpServers, hooks, maxTurns, autoCompactWindow, skills, initialPrompt, memory, background, omitClaudeMd, isolation` (bundle `Rs=[…]`); managed `.claude/agents/` first; recursive directories, plugin IDs `p:review:security`.
- sxh now: name, description, tools, disallowedTools, model, permissionMode, color, memory, effort, experimental(cacheTtl) (internal/agents/definition.go knownKeys); `isolation` reported unsupported; others warned as unknown; no managed source. `background` is applied since v0.1.49 (TestDefinitionBackgroundKey).
- Work: apply `isolation: worktree` (reuse agents_isolation.go), `maxTurns` (turn cap of the child), `skills` (preload, first 32), `mcpServers` (child-only servers), `hooks` (child-scoped, Stop -> SubagentStop), `initialPrompt`, `omitClaudeMd`, `autoCompactWindow` (>= 100000); a managed agents directory read first.
- Size: L
- Files: internal/agents/definition.go, discover.go, internal/application/agents.go, internal/extensions (hooks, MCP)
- Depends on: none
- Owner decision: none
- Merged with "Agent definitions: sources, names, keys, Agent(types)" (knowledge pass):
  - IDs: AGENT-10, AGENT-15; knowledge: 06: "Agent definition priority…", "Definition file…", "Frontmatter fields…", "Combined agent descriptions…", "`tools: Agent(worker, researcher)`…", "Disabling: deny…"
  - Claude Code: managed > --agents > project > user > plugin; names ≤256 chars without `:`; keys maxTurns, autoCompactWindow, skills, mcpServers, hooks, background, omitClaudeMd, isolation, initialPrompt; 15,000-token description warning; `Agent(a, b)` in a main-thread agent's tools restricts spawnable types; CLAUDE_CODE_DISABLE_EXPLORE_PLAN_AGENTS, CLAUDE_AGENT_SDK_DISABLE_BUILTIN_AGENTS
  - sxh now: internal/agents/definition.go knownKeys (name, description, tools, disallowedTools, model, permissionMode, color, memory, effort, experimental), isolation warned unsupported; no managed source; plugin agents below built-ins
  - Work: add the missing keys (wire isolation to agents_isolation.go, omitClaudeMd, skills preload, maxTurns, autoCompactWindow, mcpServers, hooks, initialPrompt), managed source, precedence fix, name rule, the warning, Agent(types) parsing, the two env vars (`background` is done in v0.1.49)
  - Size: L
  - Files: internal/agents/definition.go, discover.go, internal/application/agents.go, agents_main.go, internal/envx/envx.go
  - Depends on: none
  - Owner decision: none
- Merged with "Agent definition frontmatter and sources (complete set)" (knowledge pass):
  - IDs: AGENT-10; knowledge: 06-agents-and-background.md: "[docs] Frontmatter: name (≤256, no `:`)", "[docs] Definition precedence: managed"
  - Claude Code: keys maxTurns, autoCompactWindow, skills (first 32), mcpServers, hooks (Stop→SubagentStop), background, omitClaudeMd, isolation, initialPrompt; plugin agents ignore hooks/mcpServers/permissionMode/initialPrompt; name ≤256 chars without `:`; sources managed > --agents > project > user > plugin, directories scanned recursively, plugin subfolders in the ID (`p:review:security`)
  - sxh now: name, description, tools, disallowedTools, model, permissionMode, color, effort, memory, experimental.cacheTtl (internal/agents/definition.go); isolation warned as unsupported although TOOL-53 isolation exists; name regex `[a-z0-9][a-z0-9_-]{0,63}`; no managed source; loadDir is one level; `background` is applied since v0.1.49
  - Work: parse and apply the missing keys (isolation → existing agents_isolation.go; maxTurns as a run cap; skills preload; mcpServers and hooks scoped to the child; omitClaudeMd; initialPrompt); relax the name rule; managed agents directory; recursive scan with subfolder IDs
  - Size: L
  - Files: internal/agents/definition.go, discover.go, internal/application/agents.go, agents_isolation.go, internal/extensions/module (hooks, mcp per child)
  - Depends on: none
  - Owner decision: none

##### Agent worktree isolation leftovers
- Status (2026-12-09, branch worktree-agent-agents2): done. Sweep, baseRef, branch in the spawn row, Agent row and tasks detail, `Stop this agent?` before stopping an agent with a dirty worktree (agent.worktree).
- IDs: AGENT-15, AGENT-07
- Claude Code: worktree branches from the repo default branch unless `worktree.baseRef:"head"`; a sweep removes Claude-created worktrees older than cleanupPeriodDays; dirty worktrees are never removed by force (`removeAgentWorktree: refused forced removal …`).
- sxh now: TOOL-53 done (create, keep dirty, remove clean, recreate); no sweep; branch from HEAD; the TUI never shows `worktree_branch` from subagent.started; `x` on a child with a dirty worktree does not confirm.
- Work: show the branch in the spawn row, panel and tasks detail (sxh addition per AGENT-15); a logged sweep of agent worktrees older than cleanupPeriodDays that never removes dirty ones; `worktree.baseRef`; a confirmation before `x` stops a child whose worktree is dirty (workspace.WorktreeChanges).
- Size: M
- Files: internal/application/agents_isolation.go, internal/tui/hub/panel.go, internal/tui/dialogs/tasks.go, internal/tui/app/cmd_footer.go
- Depends on: none
- Owner decision: none
- Merged with "Worktree isolation remainder" (knowledge pass):
  - IDs: AGENT-15 (status likely stale: isolation exists on main, TestTaskIsolationWorktree); knowledge: 06: "Worktree isolation branches from the repo default branch…"
  - Claude Code: sweep of Claude-created worktrees older than cleanupPeriodDays; WorktreeCreate hook; definition key isolation
  - sxh now: internal/application/agents_isolation.go; no sweep; definition key warned unsupported; WorktreeCreate/WorktreeRemove hooks run since v0.1.49 (internal/workspace/worktree_hook.go)
  - Work: logged sweep task, accept isolation in definitions
  - Size: S
  - Files: internal/application/agents_isolation.go, internal/agents/definition.go, internal/homestore/cleanup.go
  - Depends on: none
  - Owner decision: none

##### Child view: confirmations and /btw test
- Status (2026-12-09, branch worktree-agent-agents2): done. Captured live on 2.1.339 (research/agents-panel-live.md §8.3) and implemented (internal/tui/app/childview_commands.go).
- IDs: AGENT-08
- Claude Code: in an agent's view `/compact`, `/clear` and `/rewind` ask for confirmation (requirements source: agent-view docs; the wording was not found in the 2.1.337 bundle, so it must be captured live before implementing).
- sxh now: /btw already targets the viewed child (child view switches m.s; cmd_btw.go uses m.sid()), untested; no confirmation for /compact, /clear, /rewind in a child view.
- Work: capture Claude Code's confirmation texts (tmux), add them; a test for /btw in a child view.
- Size: S
- Files: internal/tui/app (cmd_compact, cmd_clear, rewind), internal/tui/app/cmd_btw.go tests
- Depends on: a live capture
- Owner decision: none

##### CLAUDE_EFFORT for hook commands
- IDs: AGENT-19
- Claude Code: hook commands and Bash get `CLAUDE_EFFORT` (`if(e.effortLevel!==void 0)o.CLAUDE_EFFORT=e.effortLevel`); `${CLAUDE_EFFORT}` is substituted in skill and hook text.
- sxh now: Bash gets SXH_EFFORT/CLAUDE_EFFORT (internal/application/shell.go effortEnv); hook commands do not (internal/hooks/hooks.go builds cmd.Env without it); `${CLAUDE_EFFORT}` substitution not checked.
- Work: pass the turn's applied effort to the hook runner env (SXH_EFFORT and CLAUDE_EFFORT); substitute `${CLAUDE_EFFORT}` in skill bodies and hook commands; a test.
- Size: S
- Files: internal/hooks/hooks.go, internal/extensions/module/hooks.go, skills expansion
- Depends on: none
- Owner decision: none

##### Hub preferences in the daemon and notification routing
- IDs: HUB-17, HUB-18
- Claude Code: hub choices are local (fleetViewGroupMode etc. in its config); the agents view fires `Notification` hooks `agent_completed` ("<name> finished") and `agent_needs_input` ("<name> needs your input: approve Bash: …"); `preferredNotifChannel`.
- sxh now: daemon client.prefs done; TUI keeps <state>/tui/hub.json only; no hub notification routing; global feed has no replay.
- Work: TUI reads/writes client.prefs {key: hub} (local file as fallback) and re-reads on client.prefs.changed; the hub's agent_completed / agent_needs_input notifications through the Notification hook and the terminal notifier.
- Size: M
- Files: internal/tui/app/cmd_hub.go, internal/tui/hub, internal/extensions/module/hooks.go
- Depends on: none
- Owner decision: none

##### Messages move a long-running command to the background
- IDs: MSG-03; knowledge: 06: "Changelog: 2.1.317 a message to a running background agent moves its running command …"
- Claude Code: a queued subagent message or report behind a command running for a minute, or a person's message behind a sleeping command, moves that command to the background so the turn takes the message (Bash output fields `backgroundedToDeliverMessage`, `backgroundedForAgentReport`); SendMessage says `Message queued for delivery to <agent> at its next tool round.` plus the resume sentence.
- sxh now: messages wait for the tool round to end; nothing is moved (the requirement text forbids it; it predates 2.1.337). Since v0.1.49 subagents run in the background (AGENT-35), so the case is rarer.
- Work: when a message (agent) is queued for a session whose running tool is a shell command older than 60 s, or (person) a command that sleeps, move it to the background (reuse COMP-30's send-now path), set the result fields; update MSG-03's text.
- Size: M
- Files: internal/application/midturn.go, internal/agents delivery, internal/application/shell.go
- Depends on: none
- Owner decision: none (the requirement text is outdated, not an owner decision)

##### `@` session handles in the composer
- IDs: MSG-13
- Claude Code: no composer completion of sessions in 2.1.337 (no `will message` text; peers are reached with SendMessage, ListAgents, /peers).
- sxh now: mentions are files, agent definitions and MCP resources (internal/tui/app/mentions.go); daemon handles exist (MSG-09).
- Work: if kept: a mention source of addressable sessions (handle, title) with a `will message` hint and a picker on ambiguity.
- Size: M
- Files: internal/tui/app/mentions.go, internal/tui/composer/mention.go
- Depends on: none
- Owner decision: keep this sxh-only feature or drop MSG-13 (no Claude Code counterpart)?

##### Agent teams and team messaging
- IDs: AGENT-16, MSG-22; knowledge: 06 "Agent teams" section
- Claude Code: experimental (CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS=1): Agent `name`, ~/.claude/teams/{team}/config.json and inboxes, tasks under ~/.claude/tasks/{team}/, protocol messages, TeammateIdle/TaskCreated/TaskCompleted hooks, teammateMode (auto, tmux, iterm2, in-process).
- sxh now: none.
- Work: L, from sessions + team_id + messaging + the task list.
- Size: L
- Files: internal/agents, internal/application/agents.go, internal/tasks, internal/messaging
- Depends on: owner decision
- Owner decision: build agent teams (experimental in Claude Code) or record them as out of scope?
- Merged with "Agent teams" (knowledge pass):
  - IDs: AGENT-16, MSG-22; knowledge: 06-agents-and-background.md: "[docs] Agent teams", "Agent teams; `/workflows`, `/batch`"
  - Claude Code: `CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS=1`, team config and inboxes, shared task list, teammates, TeammateIdle hook
  - sxh now: none (planned)
  - Work: as planned in AGENT-16/MSG-22 (sessions + team_id + messaging + task list)
  - Size: L
  - Files: internal/application (agents, messaging, tasklist), internal/tasks, internal/tui
  - Depends on: none
  - Owner decision: schedule now or keep deferred?

##### Message hooks
- IDs: MSG-23
- Claude Code: none of its 35 hook events concerns messages (bundle `zc=[…]`).
- sxh now: none.
- Work: none for parity.
- Size: S
- Files: docs only
- Depends on: none
- Owner decision: drop MSG-23 (n.a.: no Claude Code counterpart) or build sxh-only hooks?

##### /batch
- IDs: AGENT-17
- Claude Code: bundled skill `batch` ("Plan a large change; background agents each open a PR"; 5–30 isolated worktree agents).
- sxh now: absent on main; in flight: worktree-agent-commands adds it (internal/bundledskills/skills.go).
- Work: merge; mark AGENT-17 done.
- Size: S
- Files: none beyond the branch
- Depends on: merge of worktree-agent-commands
- Owner decision: none
- Merged with "/batch and /goal clear aliases (commands branch)" (knowledge pass):
  - IDs: AGENT-17, BG-25; knowledge: 06-agents-and-background.md: "Agent teams; `/workflows`, `/batch`", "[docs] `/goal`: up to 4,000 chars"
  - Claude Code: `/batch`; `/goal clear` aliases stop, off, reset, none, cancel; evaluator on the small fast model (Haiku)
  - sxh now: neither on main; in flight: worktree-agent-commands adds /batch and goalClearWords; the evaluator uses goals.model or the session's model (internal/application/goals.go)
  - Work: merge the commands branch; default the evaluator to smallFastModel when goals.model is unset
  - Size: S
  - Files: internal/application/goals.go
  - Depends on: merge of worktree-agent-commands
  - Owner decision: none

#### Knowledge facts, 06-agents-and-background.md lines 1-165

#### Remaining items from 06-agents-and-background.md lines 1-165 (fork k06a)

##### Goal: API-error re-prompt and the impossible verdict
- IDs: (BG goal rows); knowledge: 06: "API-error re-prompt: `Goal check-in: continuing…", "goal_status attachment `{type:\"goal_status\"…"
- Claude Code: a turn that ended on an API error is re-prompted with `Goal check-in: continuing after the last turn ended early` at 1/5/15 min ±20 %, notice `Goal still active · <cause> · retrying in N min (k/3) · send a message to retry now`; the evaluator verdict has `impossible`, which ends the goal as failed (bundle `hLl/V`; goal-deferral.md)
- sxh now: a failed turn pauses the goal (internal/goals/goals.go OnTurnEnd); verdict {met, blocked, reason} (ParseVerdictFull)
- Work: retry schedule with three attempts and the notice; `impossible` verdict -> goal cleared as failed with Claude Code's text
- Size: M
- Files: internal/goals/goals.go, internal/goals/checkin.go, internal/tui/hub/rows.go
- Depends on: none
- Owner decision: none

##### Background shell watchdog texts
- IDs: BG (shell notices); knowledge: 06: "Not mirrored in sxh: the stall check-in…"
- Claude Code: stall check-in `<prefix>"<d>" is still running after <t>, with no new output for <t>` + trailing "This is a check-in, not a completion…"; `"<d>" appears to be waiting for interactive input` warning; `<note>` on a deadline stop (bundle strings `with no new output for`, `appears to be waiting for interactive input`)
- sxh now: none of these in internal/procs
- Work: output-idle watchdog per background process, interactive-prompt detection, deadline note in the notification
- Size: M
- Files: internal/procs/manager.go, internal/procs/notification.go
- Depends on: none
- Owner decision: none

##### Grouped notice for user-stopped agents
- IDs: AGENT-07; knowledge: 06: "Bundle text for agents the user stopped…"
- Claude Code: one passive harness notice `Background agent "<d>" was stopped by the user.` / `N background agents were stopped by the user: "a", "b".` (mode task-notification, priority next) (bundle `enqueuePendingNotification`)
- sxh now: one `Agent "<d>" was stopped by user` task notification per agent (internal/procs/notification.go AgentNotification)
- Work: when the user stops several agents in one action, send one grouped notice with Claude Code's text
- Size: S
- Files: internal/application/agents.go, internal/procs/notification.go
- Depends on: none
- Owner decision: none

##### Subagent report scanning (G8)
- IDs: AGENT-01; knowledge: 06: "Report scanning: a backslash is put into…"
- Claude Code: neutralizes harness-shaped tags in subagent output and prepends `[harness: subagent output matched instruction-shaped pattern(s): <names>. Control tags below are neutralized …]` (bundle `ywo`, `oki`)
- sxh now: none
- Work: port the pattern list and the marker line to the bounded result
- Size: M
- Files: internal/application/agents.go (boundedResult), new internal/agents/scan.go
- Depends on: none
- Owner decision: none
- Merged with "Subagent output scanning marker" (knowledge pass):
  - IDs: MSG-07; knowledge: 06-agents-and-background.md: "[docs] Subagent output is scanned"
  - Claude Code: backslash into tags imitating harness tags and `Human:`/`Assistant:`, plus a prepended `[harness: subagent output matched instruction-shaped pattern(s): …]` line
  - sxh now: framing tags neutralised with `[sxh: framing tags inside this content were neutralised…]` (internal/messaging/frame.go)
  - Work: add the Human:/Assistant: patterns and Claude Code's marker wording for child results
  - Size: S
  - Files: internal/messaging/frame.go, internal/application/agents.go
  - Depends on: none
  - Owner decision: keep sxh's note wording or switch to Claude Code's `[harness: …]` line?

##### ScheduleWakeup result data shape
- IDs: BG (ScheduleWakeup); knowledge: 06: "Tool input `{delaySeconds, reason, prompt}`…"
- Claude Code: tool_response {scheduledFor (ms epoch), clampedDelaySeconds, wasClamped}
- sxh now: {schedule_id, next_run_at RFC 3339, clamped_delay_seconds, was_clamped} (internal/tools/builtin/schedule.go)
- Work: add Claude Code's keys to the result data given to PostToolUse hooks
- Size: S
- Files: internal/tools/builtin/schedule.go
- Depends on: none
- Owner decision: none

##### Hook progress in the spinner
- IDs: (hooks/REND); knowledge: 06: "A Stop hook running shows in the spinner…"
- Claude Code: `(running Stop hook · 5s · ↓ 43 tokens)` (live 2.1.337)
- sxh now: `running Stop hooks… 1/1` (internal/tui/app/cmd_hooks.go hookPhase)
- Work: find the template in the bundle and match it (singular, elapsed, tokens)
- Size: S
- Files: internal/tui/app/cmd_hooks.go, spinner.go
- Depends on: none
- Owner decision: none

##### MCP auto-background env alias and per-server opt-out
- IDs: (EXT MCP); knowledge: 06: "MCP auto-background: 120 s…"
- Claude Code: CLAUDE_CODE_MCP_AUTO_BACKGROUND_MS (0 disables); servers with disableAutoBackground never move
- sxh now: mcp.auto_background only (internal/config/extensions.go)
- Work: envx alias, per-server disableAutoBackground
- Size: S
- Files: internal/envx/envx.go, internal/config/extensions.go, internal/extensions/module/mcp_calls.go
- Depends on: none
- Owner decision: none

##### Subagent tool set as Claude Code
- IDs: AGENT-01; knowledge: 06: "Removed from every subagent…"
- Claude Code: subagents never get AskUserQuestion, EnterPlanMode, ExitPlanMode (unless plan mode), Workflow, ScheduleWakeup, EndConversation, propose_skills, WaitForMcpServers, and Agent at the depth limit
- sxh now: Agent withheld at depth limit; EnterPlanMode refused; the others offered (child questions answered by the root controller)
- Work: a ToolFilter for KindSubagent sessions removing those tools
- Size: S
- Files: internal/application/agents.go filterTools
- Depends on: none
- Owner decision: sxh deliberately routes child questions to the root (TestRootControllerAnswersGrandchildQuestion): keep AskUserQuestion for subagents (deviation) or remove it as Claude Code?
- Merged with "Tools never given to subagents" (knowledge pass):
  - IDs: AGENT-01; knowledge: 06-agents-and-background.md: "[docs] Never given to subagents: AskUserQuestion"
  - Claude Code: AskUserQuestion, EndConversation, EnterPlanMode, ExitPlanMode (unless plan mode), propose_skills, ScheduleWakeup, WaitForMcpServers, Workflow, and Agent at the depth limit are removed from a subagent's tool list
  - sxh now: EnterPlanMode refused at call time (tools/builtin/plan.go), goal tools hidden (goals_tools.go), Agent hidden at depth limit; the others are offered
  - Work: filter these tools out of a subagent session's tool list (toolFilterOf for KindSubagent), keep ExitPlanMode in plan mode
  - Size: S
  - Files: internal/application/agents.go (toolFilterOf), tool registry
  - Depends on: none
  - Owner decision: none

##### Subagent start context
- IDs: AGENT-01; knowledge: 06: "A non-fork subagent starts with its own system prompt…"
- Claude Code: Explore/Plan/omitClaudeMd skip CLAUDE.md and git status; preloaded skills; sibling-roster reminder
- sxh now: every child gets CLAUDE.md and git status (internal/application/usercontext.go); no roster, no skill preload
- Work: the skips, the roster reminder text from the bundle, skills preload
- Size: M
- Files: internal/application/agents.go, usercontext.go, internal/ccprompt
- Depends on: Agent definitions item (skills, omitClaudeMd)
- Owner decision: none
- Merged with "Subagent start context: sibling roster, CLAUDE.md/git status rules" (knowledge pass):
  - IDs: AGENT-01; knowledge: 06-agents-and-background.md: "[docs] A subagent starts with its own prompt plus environment details"
  - Claude Code: task, CLAUDE.md (not Explore/Plan/omitClaudeMd), git status (not Explore/Plan), preloaded skills, sibling-roster reminder; no history, output style or main auto memory
  - sxh now: no sibling roster string in internal/; the Explore/Plan exclusions were not verified
  - Work: extract the roster reminder from the bundle and add it; verify and fix the Explore/Plan CLAUDE.md/git-status omission with a test
  - Size: M
  - Files: internal/application/agents.go, internal/ccprompt
  - Depends on: frontmatter item (omitClaudeMd, skills)
  - Owner decision: none

##### Background-task kill switch and foreground children's shells
- IDs: AGENT-02, BG; knowledge: 06: "`CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=1`…", "A background command started by a foreground subagent…"
- Claude Code: the flag also disables Ctrl+B and Bash run_in_background; a foreground subagent's background commands end with its run
- sxh now: the flag only forces subagents to the foreground; every child waits on its background work (internal/application/agents_waiting.go)
- Work: apply the flag to Ctrl+B / tool.background and Bash run_in_background; stop a foreground child's background processes when its run ends
- Size: S
- Files: internal/application/agents.go, agents_waiting.go, internal/tools/builtin/shell.go, internal/tui/app/cmd_tasks.go
- Depends on: none (background mode is in v0.1.49, AGENT-35)
- Owner decision: none

##### Subagent API-error texts, retry progress and budget
- IDs: AGENT-01, AGENT-04; knowledge: 06: "API errors: a foreground agent with no output…", "A resumed subagent keeps task_id…", "`maxBudgetUsd` refuses new spawns…"
- Claude Code: `Agent terminated early due to an API error`; `This agent switched to <model> because its earlier model could not be used.`; subagent_retry progress; `Budget limit reached` refuses spawns and stops background subagents
- sxh now: errors pass through; no retry progress; -p budget ends the run only (cmd/sxh/headless.go)
- Work: the texts, a subagent.retry ephemeral event, budget refusal in runTask
- Size: M
- Files: internal/application/agents.go, cmd/sxh/headless.go
- Depends on: none
- Owner decision: none

##### SDK (-p stream-json) agent and task shapes
- IDs: (CLI/SDK); knowledge: 06: "SDK Agent output…", "SDK task events…"
- Claude Code: tool_use_result async_launched/completed/remote_launched shapes; system task_started/task_progress/task_updated/task_notification/background_tasks_changed
- sxh now: sxh's own result data; cmd/sxh/headless_output.go writes no task events
- Work: emit the SDK messages from subagent.*/process events in stream-json
- Size: M
- Files: cmd/sxh/headless_output.go, internal/application/agents.go
- Depends on: none
- Owner decision: is SDK stream-json parity in scope?

#### Knowledge facts, 06 lines 166-312, 12, 13, 21

##### Built-in agents and their switches (web-fetch, disable envs)
- IDs: AGENT-10; knowledge: 06-agents-and-background.md: "[docs] Built-in subagents: Explore (read-only; skips CLAUDE.md"
- Claude Code: built-in web-fetch (Haiku, always foreground); `CLAUDE_CODE_DISABLE_EXPLORE_PLAN_AGENTS=1`, `CLAUDE_AGENT_SDK_DISABLE_BUILTIN_AGENTS=1` (docs digest; bundle)
- sxh now: general-purpose, Explore, Plan, claude, statusline-setup, claude-code-guide (internal/agents/definition.go Builtin); no web-fetch, env switches not read
- Work: add web-fetch (prompt and tools from the bundle, model haiku, never background); honour the two env switches in Discover/Builtin
- Size: M
- Files: internal/agents/definition.go, internal/ccprompt/agents_cc.go, internal/application/agents.go (background rule)
- Depends on: none
- Owner decision: none

##### SubagentStart / SubagentStop / hub Notification hooks complete
- IDs: EXT (hooks), AGENT-01; knowledge: 06-agents-and-background.md: "`SubagentStart` fires on spawn, on resume", "`SubagentStop` input adds", "Hub-session hooks"
- Claude Code: SubagentStart on spawn, resume and per teammate message, additionalContext re-injected after compaction; SubagentStop adds background_tasks and session_crons, fires for internal agents (/btw, prompt suggestions), SubagentHandback tool in auto mode; the agents view raises Notification hooks `agent_completed` ("<name> finished") and `agent_needs_input` ("<name> needs your input: approve Bash: …")
- sxh now: SubagentStart on the child's first turn only (internal/extensions/module/hooks.go onTurnStart); SubagentStop without background_tasks/session_crons; no hub Notification hooks
- Work: fire SubagentStart on each run start (resume), keep its context as a post-compaction notice; add the two SubagentStop fields; fire for internal side agents; raise Notification hooks from the daemon when a hub-listed session finishes or needs input
- Size: M
- Files: internal/extensions/module/hooks.go, stophook.go, internal/hooks/hooks.go, internal/application (overview events)
- Depends on: none
- Owner decision: none

##### Agents view settings honoured; job state and --json fields
- IDs: HUB-01, HUB-03, STORE-08; knowledge: 06-agents-and-background.md: "Settings and env: `disableAgentView`", "state.json keys", "`--json` keys"
- Claude Code: defaultToAgentsView opens the agents view at start, leftArrowOpensAgents=false disables ←, fleetViewGroupMode persisted in ~/.claude.json (Ctrl+S); state.json has tokens, inFlight{tasks,kinds}, children, output.result, template, spare; `--json` has waitingFor
- sxh now: the two booleans are /config rows only (internal/tui/app/cmd_config.go), not read; group mode kept in <state>/tui/hub.json; jobState lacks those keys (internal/homestore/sidefiles.go); AgentSession lacks waitingFor (internal/cli/bg.go)
- Work: read defaultToAgentsView at launch and leftArrowOpensAgents in leftPressed; persist group mode as fleetViewGroupMode in ~/.sxh.json; add the state.json keys from session.overview; add waitingFor (permission prompt, input needed, …) from the overview's needs_input reason
- Size: M
- Files: cmd/sxh/tui.go, internal/tui/app/cmd_footer.go, internal/tui/hub, internal/homestore/sidefiles.go, internal/cli/bg.go
- Depends on: none
- Owner decision: none

##### Messaging leftovers: notify_when_idle expiry, auto-mode review of SendMessage
- IDs: MSG-19, MSG-11; knowledge: 06-agents-and-background.md: "`notify_when_idle` (2.1.236)", "SendMessage is reviewed by the auto-mode classifier"
- Claude Code: an unfired idle subscription is dropped after 12 h; SendMessage goes through the auto-mode classifier, and without one: "[tool execution error] Auto mode is unavailable: its safety check does not run for this session, so SendMessage was not run."
- sxh now: no 12 h drop found (internal/application/messaging_lifecycle.go); classifier path for SendMessage not traced (unknown), the text is absent
- Work: expire idle subscriptions after 12 h; verify SendMessage reaches the classifier in auto mode and add the unavailable text
- Size: S
- Files: internal/application/messaging_lifecycle.go, internal/permissions/automode.go
- Depends on: none
- Owner decision: none

##### Large workflow warning
- IDs: AGENT-17 (WF rows); knowledge: 06-agents-and-background.md: "[docs] Workflows: 16 concurrent agents"
- Claude Code: `Large workflow · /workflows to stop` above 25 agents or 1.5M tokens (bundle `rPo=25,sPo=1500000`, `Iat`, `$Te`)
- sxh now: no such warning (grep finds none)
- Work: show the warning in the workflow progress row and footer when a run passes either threshold
- Size: S
- Files: internal/application/workflows.go, internal/tui/app/workflows.go
- Depends on: none
- Owner decision: none

##### Background shells: time limit, 5 GB output kill
- IDs: BG-07, BG-08; knowledge: 06-agents-and-background.md: "[docs] Unattended background time limit", "[docs] Bash background: `run_in_background`"
- Claude Code: unattended background commands stop after 30 min (10 for -p), max 2 h, notice `Background command "<d>" was stopped after reaching its background time limit` (bundle `Aii.deadline`); output over 5 GB kills the command
- sxh now: no time limit (processes.idle_reap_after, off by default); log ring of 8 MiB, no size kill
- Work: deadline per background process with Claude Code's notice and `<note>`; kill at 5 GB written
- Size: M
- Files: internal/procs/manager.go, notification.go, internal/config/procs.go
- Depends on: none
- Owner decision: adopt the 30-min unattended stop (sxh processes are meant to survive clients) or keep no limit?

##### Cron jitter, IDs and switches
- IDs: BG-22; knowledge: 06-agents-and-background.md: "[docs] Cron: CronCreate/List/Delete, 8-character IDs"
- Claude Code: recurring jobs up to half the interval late (≤30 min), one-shots up to 90 s early; 8-character IDs; `CLAUDE_CODE_DISABLE_CRON`; `.claude/scheduled_tasks.json`
- sxh now: exact firing, prefixed ids, env only in the names list (internal/settings/env.go), schedules in the database
- Work: jitter as Claude Code, 8-char ids for tool-created jobs, honour the env switch, optionally mirror scheduled_tasks.json via homestore
- Size: M
- Files: internal/scheduler, internal/tools/builtin/cron.go, internal/homestore
- Depends on: none
- Owner decision: none

##### Deferred tools: run a validating call that was not loaded; survive compaction
- Status (2026-12-09, branch worktree-agent-wire3): done. A not-loaded call runs when its input fits the schema, else the validation error with Claude Code's hint (TestBuiltinDeferral, TestNotLoadedText); loaded tools stay loaded across a compaction (TestCompactionKeepsSearchedTools).
- IDs: TOOL (deferral); knowledge: 13-toolsearch-and-deferral.md: "Calling a not-loaded deferred tool", "On the Anthropic API: `tool_reference` blocks"
- Claude Code: a not-loaded deferred tool still runs if its input validates; discovered tools survive compaction (preCompactDiscoveredTools)
- sxh now: always refused (mcp_toolsearch.go NotLoadedText); loaded tools are unloaded at compaction with a reload notice (TestCompactionUnloadsSearchedTools); v0.1.49 adds tool_reference/defer_loading on the Anthropic adapter
- Work: validate the input against the deferred schema and run it when valid; keep the discovered set across compaction (record it in the compaction)
- Size: M
- Files: internal/extensions/module/mcp_toolsearch.go, internal/history/compact.go
- Depends on: none
- Owner decision: none (the unload-at-compaction may be deliberate: confirm)

##### Thinking budget clamp
- IDs: OUT; knowledge: 21-output-limits.md: "[bundle] Thinking budget = max(1024, min(max_tokens − 1, budget))"
- Claude Code: budget clamped to max(1024, min(max_tokens − 1, budget)) (bundle `jS`)
- sxh now: anthropic.go raises max_tokens to budget + 4096 instead
- Work: clamp the budget and keep max_tokens as computed by OUT-01
- Size: S
- Files: internal/providers/anthropic/anthropic.go
- Depends on: none
- Owner decision: none


### Rendering, terminal, accessibility, TUI facts (review D)

Statuses describe main (cf0bba63). Entries that several reviewers found are merged: one heading per piece of work, the merged findings below it.

##### Effort on screen: spinner, welcome header, narrow footer
- Finding "Effort on screen: spinner, welcome header, narrow footer":
  - IDs: REND-23, LAUNCH-17 (effort clause), REND-14 (effort part); knowledge: 14-tui.md: "Effort displays: welcome header", "at narrow widths the footer"
  - Claude Code: spinner statistics `(27s · ↓ 172 tokens · thinking with xhigh effort)`; welcome header `<model> with xhigh effort · API Usage Billing`; narrow footer second row `◉ xhigh · /effort` (source: docs/cc-parity/research/effort.md §7)
  - sxh now: only the model picker's `◉ <Level> effort ←/→ to adjust` (dialogs/modelpick); spinner shows the thinking phrase only (anim.ThinkingPhrase, app/view.go spinnerRow); header shows model · provider (app/tui4_header.go); no effort in the footer. In flight: none.
  - Work: add the applied effort to the spinner's thinking phrase, to the welcome header line and to the footer's second row at narrow widths (use the session's applied effort from session.get / model.list).
  - Size: S
  - Files: internal/tui/statusline/spinner.go, internal/tui/app/view.go, internal/tui/app/tui4_header.go, internal/tui/transcript/items.go (header), internal/tui/statusline/segments.go
  - Depends on: none
  - Owner decision: none
- Finding "Effort: slider, composer keys and displays":
  - IDs: REND-23, KEY-15, LAUNCH-17, CMD-06; knowledge: 14-tui.md: "Effort slider keys", "Composer effort keys", "Effort displays"
  - Claude Code: slider with `s` (this session only), Esc records `Cancelled`; shift+up / ctrl+x = raise, shift+down / ctrl+x - lower; header `<model> with <level> effort`, spinner `thinking with <level> effort`, narrow footer `◉ <level> · /effort` (research/effort.md §3, §4, §7; bundle `chat:increaseEffort`)
  - sxh now: modelpick Effort dialog without `s`; no keys; no effort in header, spinner, footer; in flight: worktree-agent-commands 62f16b0d (slider, `s`, Cancelled)
  - Work: bind the four keys (session.configure effort), add the three displays; merge the slider
  - Size: M
  - Files: internal/tui/keymap/defaults.go, internal/tui/app (spinner, tui4_header.go, footer), internal/tui/statusline
  - Depends on: merge of worktree-agent-commands
  - Owner decision: none (ultracode Tab: no sxh counterpart)
- Finding "Effort notice on the notifications row and narrow footer":
  - IDs: REND-23; knowledge: 14-tui.md: "At 40 columns the footer shows the mode indicator only" (193), "Items seen on that row: `◐ medium · /effort`" (199), "Effort glyph varies by level" (200)
  - Claude Code: `◐ medium · /effort` (level glyph ○ ◐ ● ◉ ◈) on the notifications row for a few seconds after start; at narrow widths `◉ <level> · /effort` on the footer's second row (source: composer-parity.md, captures footer-parity/claude-code/bypass-idle.txt, research/effort.md §7)
  - sxh now: no effort notice anywhere; per-level glyphs only in the /model picker bar (dialogs/modelpick EffortGlyph); the /effort slider always draws ◉ (modelpick.go:739)
  - Work: show the effort notice after start and on effort changes with EffortGlyph; narrow second footer row; use EffortGlyph in the /effort slider bar
  - Size: S
  - Files: internal/tui/app (cmd_model.go, cmd_footer.go), internal/tui/statusline, internal/tui/dialogs/modelpick
  - Depends on: none
  - Owner decision: none
- Finding "Effort on the welcome header / notifications row":
  - IDs: LAUNCH-17, REND-23; knowledge: 14-tui.md: "Welcome header 2.1.333…" (line 341)
  - Claude Code: 2.1.333 header `<model> with xhigh effort · API Usage Billing`; 2.1.337 shows effort on the notifications row
  - sxh now: header `<model> · <provider>` (app/tui4_header.go), no effort anywhere on screen outside dialogs
  - Work: show the applied effort as 2.1.337 does (notifications row) and/or in the header
  - Size: S
  - Files: internal/tui/app/tui4_header.go, internal/tui/statusline
  - Depends on: none
  - Owner decision: none
- Finding "Effort in the spinner statistics":
  - IDs: REND-23; knowledge: 14-tui.md: "Spinner row `<glyph> <Verb>… (<elapsed>`" (l.433)
  - Claude Code: `(27s · ↓ 172 tokens · thinking with xhigh effort)` while the model thinks
  - sxh now: spinner row writes `thinking` only (internal/tui/statusline spinner row); formats otherwise match
  - Work: append ` with <level> effort` from the session's applied effort
  - Size: S
  - Files: internal/tui/statusline (spinner row), internal/tui/app (effort state)
  - Depends on: none
  - Owner decision: none
- Finding "Effort shown in the narrow footer and at start; empty-composer placeholder and top-rule label":
  - IDs: REND-23 (no traceability entry); knowledge: 14-tui.md: "Effort UI: narrow footer second row" (line 487), "Startup shows CC's `◐ medium · /effort` notice" (line 576)
  - Claude Code: narrow footer second row `◉ <level> · /effort`; `◐ medium · /effort` on the notifications row for a few seconds after start; `Try "…"` placeholder in an empty composer of a fresh session; a label in the composer's top rule (source: research/effort.md §7; docs/cc-parity/composer-parity.md "Differences left")
  - sxh now: none of the four (statusline has no effort segment; no placeholder); in flight: none
  - Work: effort segment for narrow footers, timed start notice, CC placeholder texts, top-rule label (identify its source in the bundle first)
  - Size: M
  - Files: internal/tui/statusline, internal/tui/composer, internal/tui/app
  - Depends on: none
  - Owner decision: none (ANSWERS 2026-12-04 17:50 says "left as is" without an owner decision; the 100 % parity plan applies)

##### Thinking phrases as Claude Code
- Finding "Thinking phrases as Claude Code":
  - IDs: REND-14; knowledge: 14-tui.md: "Spinner `↓ N tokens` = streamed characters ÷ 4"
  - Claude Code: `thinking` → `still thinking` (10 s) → `thinking more` (20 s) → `thinking some more` (30 s) → `deep in thought` (45 s); `picking the thought back up (n of m)` on a retried stream; `thought for Ns` (bundle `nF`, `rF`, `sF`)
  - sxh now: anim.ThinkingPhrase says `thinking hard`, `thinking very hard`, then `thinking very hard (<elapsed>)` (internal/tui/anim/spinner.go); no recorded owner decision. In flight: none (v0.1.49 keeps the same text).
  - Work: replace the phrase table with CC's wording and thresholds; drop the appended elapsed time; add the retry phrase if the daemon reports stream retries.
  - Size: S
  - Files: internal/tui/anim/spinner.go, internal/tui/statusline/spinner_test.go
  - Depends on: none
  - Owner decision: none
- Finding "Spinner thinking labels after 20 s":
  - IDs: REND-14; knowledge: 14-tui.md: "Spinner `↓ N tokens` = streamed characters ÷ 4"
  - Claude Code: `thinking` → `still thinking` (10 s) → `thinking more` (20 s) → `thinking some more` (30 s) → `deep in thought` (45 s) (bundle `nF(d)`: `"deep in thought"`, `"thinking some more"`)
  - sxh now: `thinking hard`, `thinking very hard`, `thinking very hard (<t>)` (internal/tui/anim/spinner.go ThinkingPhrase)
  - Work: use CC's five labels and thresholds; update TestSpinnerRowThinkingPhraseAndRamp and anim spinner_test
  - Size: S
  - Files: internal/tui/anim/spinner.go
  - Depends on: none
  - Owner decision: none

##### Foreground child output in the spinner token count
- Status (2026-12-09, branch worktree-agent-agents2): done. subagent.progress output_tokens; the spinner adds foreground children (TestSpinnerCountsForegroundChildOutput).
- IDs: REND-14
- Claude Code: `↓ N tokens` covers the turn's streamed output
- sxh now: the daemon's usage.estimated covers the session's own calls only; foreground child sessions are not counted. Since v0.1.49 subagents run in the background in interactive sessions (AGENT-35); `-p` still has foreground children.
- Work: sum child usage.estimated into the parent's figure for foreground children (`-p`).
- Size: S
- Files: internal/runtime/agent (usage estimates), internal/tui/app/spinner.go
- Depends on: none (parity2 merged in v0.1.49)
- Owner decision: none

##### Syntax highlighting: diffs, off the render path, theme name
- Finding "Syntax highlighting: diffs, off the render path, theme name":
  - IDs: REND-04
  - Claude Code: syntax highlighting in diffs (setting `syntaxHighlightingDisabled`: "Whether to disable syntax highlighting in diffs"); theme picker row `Syntax theme: <name> (ctrl+t to disable)`
  - sxh now: chroma highlighting only for Markdown code blocks (internal/tui/transcript/code.go, markdown.go), computed during render and cached per block revision/width; diffs coloured by +/- only; picker row names the on/off state.
  - Work: highlight diff lines by file language; move first-time highlighting of large blocks to a background command with the cached result; optionally name the code palette in the picker row.
  - Size: M
  - Files: internal/tui/transcript/code.go, internal/tui/transcript/diff*.go, internal/tui/dialogs/themepick/themepick.go
  - Depends on: none
  - Owner decision: none
- Finding "Syntax theme row in /theme":
  - IDs: REND-04; knowledge: 14-tui.md: "`/theme` picker has `New custom theme…`" (l.454)
  - Claude Code: `Syntax theme: <name> (ctrl+t to disable)`
  - sxh now: `Syntax highlighting on (ctrl+t to disable)` (no syntax theme); in flight: worktree-agent-commands shows `Syntax theme: Monokai Extended (ctrl+t to disable)`
  - Work: land the commands branch
  - Size: S
  - Files: internal/tui/dialogs/themepick, internal/tui/app/cmd_theme.go
  - Depends on: worktree-agent-commands merge
  - Owner decision: none

##### Side diff panel
- IDs: REND-20
- Claude Code: /diff toggles a diff panel tab beside the conversation (replTab "diff", diffSidebarOpen; sources session/uncommitted/branch; refuses under 110 columns; `Diff panel shown`/`Diff panel hidden`) (bundle near `Resize your terminal to at least`)
- sxh now: /diff opens a dialog (internal/tui/app/cmd_diff.go, dialogs/diffview) with Current and per-turn sources; in flight: origin/worktree-agent-commands (6094daf6) adds CC's texts and toggle records, still as a dialog.
- Work: lay the diff view out beside the transcript when wide, auto-open at >=144 columns, add the branch source (`Branch changes (vs <base>)`), Ctrl+X B to cycle the base, Ctrl+Up/Down to scroll the file list.
- Size: L
- Files: internal/tui/app/cmd_diff.go, internal/tui/dialogs/diffview, internal/tui/layout, internal/tui/keymap, daemon workspace.git_diff (branch base)
- Depends on: commands branch merge
- Owner decision: none

##### Collapsed groups: git parts, edited-file pop-out, hook summaries
- Finding "Collapsed groups: git parts, edited-file pop-out, hook summaries":
  - IDs: REND-24
  - Claude Code: group parts `committed <sha>`, `pushed to <branch>`, merged, created PR; a shell call with bashEditDiff pops out; PreToolUse hook summaries absorbed (hookCount) (source: docs/cc-parity/research/tool-groups.md §3, §5)
  - sxh now: none of these in internal/tui/transcript/group.go / group_shell.go; in flight: none.
  - Work: classify git commit/push/merge/`gh pr create` shell calls and render their parts; pop out shell calls that edited files (needs an edit diff in shell results from the daemon); count hook summaries.
  - Size: M
  - Files: internal/tui/transcript/group.go, group_shell.go; internal/runtime (shell result edit info)
  - Depends on: none
  - Owner decision: none
- Finding "Activity groups: shell edit pop-out and the approval-wait live group":
  - IDs: REND-24; knowledge: 14-tui.md: "One-member groups", "While a prompt is open, CC titles the live group"
  - Claude Code: a Bash call with bashEditDiff pops out of the group; while a prompt is open the waiting call stays in a live group titled with the command's description (`● Creating the requested empty file`) (research/tool-groups.md §3; goal-deferral.md W10)
  - sxh now: no edit diff in shell results; a waiting call draws `● Bash(…)` / `⎿  Waiting for approval…` (internal/tui/transcript/tool.go, group.go)
  - Work: daemon reports files a shell command changed (snapshot diff) and the TUI pops such a call out; keep approval-waiting calls in the live group with the description as title
  - Size: M
  - Files: internal/runtime (shell tool result), internal/tui/transcript/group.go, tool.go
  - Depends on: none
  - Owner decision: none

##### CLAUDE_AX_SCREEN_READER
- IDs: A11Y-03
- Claude Code: the axScreenReader setting is "Overridden by the CLAUDE_AX_SCREEN_READER env var and the --ax-screen-reader CLI flag"
- sxh now: --ax-screen-reader and axScreenReader work (cmd/sxh/tui.go, config.go); the env var is not read (internal/tui/term/caps.go reads SXH_TUI_SCREEN_READER only).
- Work: read CLAUDE_AX_SCREEN_READER (and its SXH_ alias) in term.Probe, truthy enables and falsy disables over the setting.
- Size: S
- Files: internal/tui/term/caps.go, cmd/sxh/tui.go
- Depends on: none
- Owner decision: none

##### Enter on a focused transcript item (sxh-only)
- IDs: REND-07
- Claude Code: no keyboard focus on transcript items; a click expands one collapsed result, ctrl+o expands all (bundle `Click to expand collapsed tool results`)
- sxh now: click and ctrl+o, as CC.
- Work: none for parity; build keyboard item focus only if the owner wants UX §15.9's addition.
- Size: M
- Files: internal/tui/transcript, internal/tui/app
- Depends on: none
- Owner decision: keep REND-07's "Enter on the focused item" (sxh addition, build it) or drop the clause (CC parity, status done)?

##### /usage, /context, /status as Claude Code's Settings dialog and context report
- Finding "/usage, /context, /status as Claude Code's Settings dialog and context report":
  - IDs: CMD-05, CMD-13, CMD-14; knowledge: 14-tui.md: "`/usage` (aliases `/cost`, `/stats`) is immediate", "Session block lines: `Estimated cost:`", "`/context`: a 20×10 grid", "`/context` window line"
  - Claude Code: /usage, /cost on the Settings Usage tab, /stats on a Stats tab; `Estimated cost:` block padded to 21; /context with CC categories and an `Auto-compact window:` row (source: commands-audit.md /usage, /context, /status; research/usage.md §2.1.1, §2.3)
  - sxh now: separate `Usage` pane (Session / All sessions), `Total cost:` table, /context with sxh categories and `Auto-compacts at…` (internal/tui/app/cmd_usage.go, internal/tui/dialogs/usageview/usageview.go); in flight: worktree-agent-commands 526d8bc6 does all of this
  - Work: merge worktree-agent-commands; afterwards only the data limit remains (session.context has no MCP tool, custom agent, skill or deferred breakdown)
  - Size: S (after the merge); M for the missing breakdown categories in session.context
  - Files: internal/history (session.context breakdown), internal/tui/dialogs/usageview
  - Depends on: merge of worktree-agent-commands
  - Owner decision: none
- Finding "Settings dialog Stats tab and prompt-cache line":
  - IDs: CMD-05, CMD-14; knowledge: 14-tui.md: "(2.1.333) /status tabs" (151)
  - Claude Code: tabs `Status · Config · Usage · Stats`; /usage shows `Prompt cache (main): N requests · N% of input tokens from cache · warm (5m TTL, …)`
  - sxh now: Status · Config · Usage (cmd_status_tabs.go); no Stats tab, no cache line; in flight: worktree-agent-commands adds both (cmd_usage.go, dialogs/usageview)
  - Work: merge the commands branch; then the `warm (5m TTL…)` state if still absent
  - Size: S
  - Files: internal/tui/app/cmd_usage.go, cmd_status_tabs.go, internal/tui/dialogs/usageview
  - Depends on: worktree-agent-commands merge
  - Owner decision: none
- Finding "Slash command dialogs (on main, fixed in flight)":
  - IDs: CMD-05 and related command rows; knowledge: 14-tui.md lines 327 (`/agents`, `/vim`), 328 (`/status`), 329 (`/usage`), 331 (`/context`), 333 (`/rewind`), 335 (`/branch`, `/rename`, `/color`), 338 (`/reload-plugins`), 340 (theme picker)
  - Claude Code: see docs/cc-parity/commands-audit.md on worktree-agent-commands
  - sxh now: main still has the pre-audit behaviour; in flight: worktree-agent-commands fixes all of them
  - Work: merge worktree-agent-commands; remaining after merge: /usage prompt-cache warm/TTL (daemon keeps no TTL), /context MCP/agents/skills breakdown (session.context lacks it), /rewind `+A -R` counts (session.checkpoints lacks line counts)
  - Size: M (the three data gaps)
  - Files: internal/usage, internal/history (checkpoints), internal/application (session.context)
  - Depends on: worktree-agent-commands merge
  - Owner decision: none
- Finding "Settings dialog Stats tab; /usage, /cost, /stats in the Settings dialog":
  - IDs: CMD-05, CMD-14; knowledge: 14-tui.md: "Settings dialog tabs `Status · Config · Usage · Stats`" (line 477)
  - Claude Code: /usage and /cost open Settings on Usage, /stats on Stats (source: commands-audit.md /usage)
  - sxh now: no Stats tab; /usage opens a separate pane (cmd_usage.go); in flight: worktree-agent-commands 526d8bc6 does all of it
  - Work: none after the merge
  - Size: S
  - Files: internal/tui/app/cmd_status_tabs.go, cmd_usage.go
  - Depends on: worktree-agent-commands merge
  - Owner decision: none

##### Immediate commands: CC's fullscreen set
- IDs: CMD (midturn); knowledge: 14-tui.md: "`/context` is not immediate", "Always immediate: access, artifacts", "Immediate only with args"
- Claude Code: autocompact, fast, bug, workflows always immediate; fullscreen: add-dir, config, theme, diff always, help/background without args (source: midturn-queue.md §2; bundle `immediate:!0`)
- sxh now: internal/tui/app/midturn.go lacks autocompact (no command), fast, bug, workflows; classic-renderer arg rules; in flight: worktree-agent-commands has the fullscreen set and /autocompact
- Work: merge worktree-agent-commands
- Size: S
- Files: internal/tui/app/midturn.go
- Depends on: none
- Owner decision: none

##### Status line JSON and triggers
- IDs: CFG-07, CFG-08; knowledge: 14-tui.md: "Status line JSON: `context_window.*`", "Status line update triggers"
- Claude Code: `exceeds_200k_tokens`, `current_usage`, `remaining_percentage`, output_style, cost.total_duration_ms/lines added/removed, thinking, fast_mode, …; `refreshInterval` min 1; re-run when a warm cache reaches `expires_at` (bundle `exceeds_200k_tokens:z`, `refreshInterval:T().min(1)`)
- sxh now: internal/tui/statusline/command.go Input without those keys; refreshInterval accepts 0; no cache-expiry trigger
- Work: add the missing keys where sxh has the data; min 1 s; a cache-expiry re-run if the daemon reports cache expiry
- Size: M
- Files: internal/tui/statusline/command.go, internal/tui/app/cmd_statusline.go
- Depends on: none
- Owner decision: none

##### Subagent activity short form
- Status (2026-12-09, branch worktree-agent-agents2): done. subagent.progress last_tool_info (TestLastToolInfoAsClaudeCode).
- IDs: AGENT-06; knowledge: 14-tui.md: "Subagent activity short form"
- Claude Code: `Searching for 2 patterns, reading 3 files…` for a running child (bundle `n2s`, `TBr`; research/tool-groups.md §8)
- sxh now: `running <tool>` / `thinking` / `responding` (internal/application/agents.go recordActivity)
- Work: build the group wording from the child's calls of its current turn (reuse transcript/group.go classification) in the daemon's activity text or in the TUI from subagent.progress
- Size: M
- Files: internal/application/agents.go or internal/tui/state/agents.go, internal/tui/hub/panel.go
- Depends on: none
- Owner decision: none

##### Goal row hint in fullscreen
- IDs: BG-31; knowledge: 14-tui.md: "Ctrl+O on goal rows shows"
- Claude Code: fullscreen hides ` (ctrl+o to expand)` on goal rows (goal-deferral.md "The rows")
- sxh now: internal/tui/hub/goalrows.go goalExpandHint always appended
- Work: drop the hint (sxh is fullscreen only); update goldens
- Size: S
- Files: internal/tui/hub/goalrows.go
- Depends on: none
- Owner decision: none

##### Scheduled task rows
- Finding "Scheduled task rows":
  - IDs: BG-22; knowledge: 14-tui.md: "Wakeup turn row"
  - Claude Code: other cron fires draw `Running scheduled task (<time>)` (bundle `cqe`)
  - sxh now: `● Scheduled run · <prompt>` (internal/tui/hub/rows.go scheduleRows)
  - Work: CC's row for non-wakeup schedule fires
  - Size: S
  - Files: internal/tui/hub/rows.go
  - Depends on: none
  - Owner decision: none
- Finding "Scheduled (cron) run label and session-only jobs":
  - IDs: BG-22; knowledge: 14-tui.md: "(2.1.333) The /loop CronCreate job is session-only" (156), "Turn summary: `✻ <Verb>ed for 10s · done`" (296)
  - Claude Code: a cron fire shows the spinner label `✻ Running scheduled task (Dec 1 7:37pm)`; jobs are session-only unless durable
  - sxh now: row `● Scheduled run · <prompt>` (internal/tui/hub/rows.go scheduleRows); jobs always daemon-persisted (tools/builtin/cron.go cronKept); 30-day expiry matches
  - Work: spinner label `Running scheduled task (<time>)` for schedule-triggered turns; decide whether session-only jobs are offered
  - Size: S
  - Files: internal/tui/app/spinner.go, internal/tui/hub/rows.go
  - Depends on: none
  - Owner decision: keep daemon-persisted cron jobs (sxh design) or add session-only jobs as Claude Code's default?

##### AskUserQuestion review tab warning
- IDs: TOOL-80; knowledge: 14-tui.md: "AskUserQuestion screens"
- Claude Code: the review tab shows `⚠ Some questions are unanswered` (captures)
- sxh now: notice `Answer every question before submitting` (internal/tui/dialogs/question.go)
- Work: CC's warning line and submit behaviour with unanswered questions
- Size: S
- Files: internal/tui/dialogs/question.go
- Depends on: none
- Owner decision: none

##### Deferred tools default list
- IDs: EXT-10; knowledge: 14-tui.md: "Default tool list"
- Claude Code: the non-deferred list is Agent, AskUserQuestion, Bash, Edit, ListAgents, Read, ReportFindings, ScheduleWakeup, Skill, ToolSearch, Workflow, DeferredToolPlaceholder, Write
- sxh now: deferral only when tool search turns on, sxh wire shape, Glob/Grep listed (internal/extensions/module/mcp_toolsearch.go); v0.1.49 adds Claude Code's wire shape and turns Glob/Grep off
- Work: check that the rest are always deferred as CC
- Size: S
- Files: internal/extensions/module/mcp_toolsearch.go
- Depends on: none
- Owner decision: none (parity2 recorded the gateway fallback)

##### Permission dialog options and Write dialog last option
- Status (2026-12-09, branch worktree-agent-perms3): done, both findings. Plain `No` until Tab, the placeholders `and tell sxh what to do next` / `and tell sxh what to do differently`, `Yes, and switch to auto mode` with its tip, Claude Code 2.1.339's labels (docs/cc-parity/permission-prompts.md), the absolute path of a refused write in the detailed view (internal/tui/transcript/tool_write.go; TestRejectedEditNoteAndRejectedWrite).
- Finding "Permission dialog options and Write dialog last option":
  - IDs: PERM-01..06; knowledge: 14-tui.md: "Bash permission dialog options", "Write dialog:", "Write dialog Esc or No"
  - Claude Code: `Yes`, `Yes, and always allow access to <dir> from this project`, `Yes, and switch to auto mode · auto mode handles these prompts for you`, `No` (Tab turns it into `No, and tell Claude what to do differently`); Write: `3. No`; verbose rejected write uses the absolute path (captures p1-dialog, p5-amend, e1-write-dialog, e3-write-esc-verbose)
  - sxh now: internal/tui/dialogs/permission.go noLabel always `No, and tell sxh what to do differently (esc)`; no switch-to-auto option; grant labels `for this session` / `in this workspace`
  - Work: plain `No` until Tab; the auto-mode option when auto mode is available; label wording; absolute path in the detailed rejected write
  - Size: M
  - Files: internal/tui/dialogs/permission.go, internal/permissions/rules.go, internal/tui/transcript/tool_write.go
  - Depends on: none
  - Owner decision: none
- Finding "Amend field placeholders in permission prompts":
  - IDs: PERM-04; knowledge: 14-tui.md: "Tab on Yes/No → inline field" (l.459)
  - Claude Code: the Yes/No input rows carry placeholders `and tell Claude what to do next` / `and tell Claude what to do differently` (bundle `YKt`, `rs={accept,reject}`); the No row reads `No` until amended (captures p1-dialog, p5-amend)
  - sxh now: Tab opens `Yes, ▏` / `No, ▏` with no placeholder; the No row always reads `No, and tell sxh what to do differently (esc)`
  - Work: placeholders (product name per A1) and the plain `No` label until Tab
  - Size: S
  - Files: internal/tui/dialogs/permission.go, select.go
  - Depends on: none
  - Owner decision: none

##### Detailed transcript footer and per-message stamps
- Finding "Detailed transcript footer and per-message stamps":
  - IDs: TERM-08; knowledge: 14-tui.md: "Verbose (ctrl+o) footer"
  - Claude Code: `Showing detailed transcript · ctrl+o to toggle · ↑/↓ to scroll · v to open in vi · ? for shortcuts`, `verbose` on the right, right-aligned `10:31 AM <model>` per message, `⎿ 1 PostToolUse hook ran` (capture w2-wakeup-verbose)
  - sxh now: internal/tui/app/tmode.go footer with ctrl+e, no `↑/↓ to scroll`, no `verbose`, no stamps, no hook rows
  - Work: footer parts, right label, per-message stamp, hook-ran rows (needs hook events per call)
  - Size: M
  - Files: internal/tui/app/tmode.go, internal/tui/transcript
  - Depends on: hook progress events (hooks area)
  - Owner decision: none
- Finding "Detailed transcript footer parts":
  - IDs: TERM-08; knowledge: 14-tui.md: "Detailed transcript (Ctrl+O): every item expanded…" (line 367)
  - Claude Code: footer `… · ↑/↓ to scroll · v to open in <editor> · ? for shortcuts`, and `n/N to navigate` while searching
  - sxh now: `Showing detailed transcript · ctrl+o to toggle · ctrl+e to show all · v to open in <editor> · ? for shortcuts`, search counter on the right (app/tmode.go footer)
  - Work: add `↑/↓ to scroll` and the `n/N to navigate` part while a search is active
  - Size: S
  - Files: internal/tui/app/tmode.go
  - Depends on: none
  - Owner decision: none

##### Unknown model notice text
- Status (2026-12-09, branch worktree-agent-perms3): done with Claude Code's text and sxh's assumed window (`assumed_context_window` on the session model; internal/tui/app/cmd_model.go).
- IDs: LAUNCH (model warnings); knowledge: 14-tui.md: "Startup notice for an unknown model"
- Claude Code: `⚠ Model "<m>" isn't recognized · context assumed to be 1m tokens · update Claude Code, or see the docs`
- sxh now: `… · context window unknown · /model lists the models` (internal/tui/app/cmd_model.go)
- Work: none if recorded as an adaptation; else align the text
- Size: S
- Files: internal/tui/app/cmd_model.go
- Depends on: none
- Owner decision: keep sxh's text (sxh assumes no window and has provider model lists) and record it in differences-from-cc.md, or use CC's text with sxh's assumed window?

##### Agent spawn block, waiting notice, tasks rows and agent detail
- Status (2026-12-09, branch worktree-agent-agents2): done. Spawn block (hub/spawn.go), waiting notice to the parent model at each stop with its own shells running (Claude Code notifies at the stop; there is no timer), tasks rows and detail from a live capture (research/agents-panel-live.md §8).
- IDs: AGENT-04, AGENT-06, AGENT-09, AGENT-11, BG-03; knowledge: 14-tui.md: "Spawn block while launching", "Notices: `● Agent", "Tasks dialog (from the pill", "Agent detail view stats line"
- Claude Code: `● Running N agents… (ctrl+o to expand)` tree with `⎿  Initializing…`, collapsing to `● N background agents launched (↓ to manage)`; `● Agent "<d>" is waiting on its own background work · <elapsed>` repeated every 2–8 min and answered by the main model; task rows `running · <model>`; detail footer `← to go back · x to stop · f to foreground · Enter/Space to close · ctrl+x ctrl+k to stop all agents · Esc to close`, Progress last 5 with `›`, Prompt 2 lines (research/agents-panel-live.md §1, §6; claude-code-subagents.md)
- sxh now: one row per Agent call (internal/tui/hub/rows.go); subagent.waiting once, shown only on the panel (internal/application/agents_waiting.go); internal/tui/dialogs/tasks.go agentStatus and detailView differ
- Work: group consecutive Agent calls of one tool round into the spawn block; a waiting notice delivered to the parent (and repeated); tasks rows and detail as CC
- Size: L
- Files: internal/tui/hub/rows.go, internal/tui/transcript/group.go, internal/application/agents_waiting.go, internal/tui/dialogs/tasks.go
- Depends on: none
- Owner decision: none

##### Ctrl+Enter send now
- Finding "Ctrl+Enter send now":
  - IDs: COMP-30, AGENT-08; knowledge: 14-tui.md: "Ctrl+Enter or Ctrl+X Ctrl+S"
  - Claude Code: Ctrl+Enter and Ctrl+X Ctrl+S deliver a message to the viewed agent before its waited work finishes (claude-code-subagents.md A24)
  - sxh now: Ctrl+X Ctrl+S and Alt+S only (internal/tui/keymap/defaults.go)
  - Work: bind ctrl+enter to composer:sendNow where the terminal reports it
  - Size: S
  - Files: internal/tui/keymap/defaults.go
  - Depends on: none
  - Owner decision: none
- Finding "Ctrl+Enter as send-now":
  - IDs: COMP-30; knowledge: 14-tui.md: "Send now Ctrl+X Ctrl+S / Ctrl+Enter" (l.410)
  - Claude Code: Ctrl+X Ctrl+S and Ctrl+Enter send the queue to the running turn now
  - sxh now: ctrl+x ctrl+s and alt+s (internal/tui/keymap/defaults.go); no Ctrl+Enter in the conversation (the hub uses Ctrl+Enter to dispatch and attach)
  - Work: bind ctrl+enter to composer:sendNow in the conversation (kitty/CSI-u terminals report it)
  - Size: S
  - Files: internal/tui/keymap/defaults.go
  - Depends on: none
  - Owner decision: none

##### Esc decision table (unknown)
- IDs: KEY (Esc stack); knowledge: 14-tui.md: "Esc-key decision context fields"
- Claude Code: `JH` decides from isEscapeTaken … limitWait
- sxh now: internal/tui/app/keys.go escape; not compared field by field
- Work: compare the `JH` table with escape() and add the held-message, detached-tool-call and limit-wait cases if they apply
- Size: S (study) / M
- Files: internal/tui/app/keys.go
- Depends on: none
- Owner decision: none

##### /effort slider: Ultracode toggle and session-only key
- Finding "/effort slider: Ultracode toggle and session-only key":
  - IDs: CMD-06/07 (effort); knowledge: 14-tui.md: "(2.1.333) /model picker effort bar" (152)
  - Claude Code: slider row `Ultracode off, Tab to toggle`; `tab` toggles ultracode, `s` applies to this session only, Enter saves as default, Esc `Kept effort level as <level>` (research/effort.md §3)
  - sxh now: slider `Default Low Medium High xHigh Max` with `◉ <Level> effort ←/→ to adjust`, `Enter to apply · Esc to cancel` (dialogs/modelpick); no ultracode toggle, no `s`
  - Work: add the Tab ultracode toggle (session ultracode state exists in application/workflows.go) and the `s` session-only key
  - Size: S
  - Files: internal/tui/dialogs/modelpick, internal/tui/app/cmd_model.go
  - Depends on: none
  - Owner decision: none
- Finding "/effort Ultracode toggle":
  - IDs: CMD-07 (assumed effort command row); knowledge: 14-tui.md: "`/model`: rows with prices…" (line 330)
  - Claude Code: the effort slider shows `Ultracode off, Tab to toggle`; Tab turns session ultracode on/off (research/effort.md#3)
  - sxh now: no ultracode toggle in the TUI (only the `Ultracode keyword trigger` config row); in flight: worktree-agent-commands rebuilds the slider but without the Tab toggle
  - Work: add the Tab toggle and its row, wired to the daemon's session ultracode state (application/workflows.go UltracodeOn/Off)
  - Size: S
  - Files: internal/tui/dialogs/modelpick, internal/tui/app/cmd_model.go, daemon session config
  - Depends on: worktree-agent-commands slider
  - Owner decision: none
- Finding "/effort texts, saved default and slider as Claude Code":
  - IDs: CMD-07, CMD-55; knowledge: 14-tui.md: "`/effort` levels low/medium/high/xhigh/max + auto" (line 484)
  - Claude Code: typed level records `Set effort level to <l> (saved as your default for new sessions): <desc>`, `Effort level set to auto`, `Couldn't set effort level: …`, `Not applied: <VAR>=<v> overrides effort this session`; slider (Faster/Smarter track, coloured labels, cap note `Higher effort levels are capped by your settings or organization.`), `s` session only (source: commands-audit.md /effort on origin/worktree-agent-commands; requirements CMD-55)
  - sxh now: cmd_model.go /effort toast `Set effort to X · applies from the next turn`, not saved; modelpick.NewEffort picker with a Default cell; in flight: worktree-agent-commands 62f16b0d (records, per-model saved default, CC slider)
  - Work: after the merge, add the `Not applied: <VAR>=…` note when an env var overrides effort, and the cap note when managed settings cap levels
  - Size: S
  - Files: internal/tui/app/cmd_model.go, internal/tui/dialogs/modelpick
  - Depends on: worktree-agent-commands merge
  - Owner decision: none
- Finding "Ultracode toggle":
  - IDs: CMD-56 (applicability n.a. is stale); knowledge: 14-tui.md: "Ultracode: `/effort ultracode [on|off]`" (line 486)
  - Claude Code: `/effort ultracode [on|off]`, Tab in the effort slider (`Ultracode off, Tab to toggle`), `Dynamic workflows on every task, this session only`, refusals `Ultracode needs dynamic workflows turned on (see /config)`, `Ultracode isn't available on <model>`; interactive toggles never persist (requirements CMD-56)
  - sxh now: the daemon's Workflow module honours the `ultracode` setting per session (internal/application/workflows.go); no TUI toggle; in flight: none
  - Work: `/effort ultracode` argument and slider Tab writing the session-scoped ultracode setting, CC's texts; update CMD-56 applicability to applicable
  - Size: S
  - Files: internal/tui/app/cmd_model.go, internal/tui/dialogs/modelpick, internal/application/workflows.go (session-scoped value)
  - Depends on: /effort slider rework (first item)
  - Owner decision: none

##### Background-tasks pill colour
- IDs: (footer, COMP-35 area); knowledge: 14-tui.md: "Colours: hints, separators and cycle hint dim" (186)
- Claude Code: pill in `background` colour 44; focused: reverse video in 44 without padding (captures agent-panel/claude-code/run3-06-up.ansi, run3-01-down.ansi)
- sxh now: pill dim 246, focused reverse in the suggestion colour 153 (internal/tui/hub/footer.go pill()); same on v0.1.49 and commands
- Work: add a `background` theme token (44 dark, matching light/ANSI values) and use it for the pill and its focused reverse
- Size: S
- Files: internal/tui/theme/builtins.go, theme.go, internal/tui/hub/footer.go, footer goldens
- Depends on: none
- Owner decision: none

##### `← for agents` in a fresh session without other sessions
- IDs: HUB-14 area; knowledge: 14-tui.md: "A fresh session shows `· ← for agents`" (179)
- Claude Code: every fresh session shows `· ← for agents` for ~10 s while nothing waits, also in an isolated config (footer-parity.md §1.4, captures idle-auto-120, bypass-idle)
- sxh now: shown for 10 s only when the hub overview knows other sessions (internal/tui/app/cmd_footer.go:164 `st.others > 0`)
- Work: drop the others>0 condition (keep ComposerEmpty), adjust footer tests/goldens
- Size: S
- Files: internal/tui/app/cmd_footer.go, internal/tui/hub/footer.go
- Depends on: none
- Owner decision: none

##### /hooks detail sentence
- IDs: CMD (hooks dialog); knowledge: 14-tui.md: "(2.1.333) /hooks is a read-only dialog" (153)
- Claude Code: detail ends `To change or remove this hook, edit .claude/settings.json or ask Claude.`
- sxh now: `… edit the sxh-daemon configuration (hooks.<Event>)` / `.sxh/settings.json in this workspace` (dialogs/hooks/hooks.go where()); in flight: commands branch adds `or ask the model`
- Work: after the commands merge, name the real settings files (~/.sxh/settings.json for user hooks now that ~/.sxh mirrors ~/.claude)
- Size: S
- Files: internal/tui/dialogs/hooks/hooks.go
- Depends on: worktree-agent-commands merge
- Owner decision: none

##### Hook input fields (SessionStart, Stop)
- IDs: hooks area (wave 2 A); knowledge: 14-tui.md: "(2.1.333) After /tui relaunch, SessionStart payload adds" (154)
- Claude Code: SessionStart adds context_tokens, estimated_cache_write_usd, prompt_cache_likely_expired, seconds_since_last_response, session_title; Stop adds background_tasks, session_crons
- sxh now: none of these fields (internal/hooks, internal/extensions/module/hooks.go)
- Work: add the fields to the hook inputs (daemon has the data: usage, cache TTL, processes, schedules)
- Size: M
- Files: internal/hooks, internal/extensions/module/hooks.go, docs/protocol hooks doc
- Depends on: none
- Owner decision: none

##### /skills toggles and /plugin tabs
- IDs: CMD-38, EXT-14, EXT-16; knowledge: 14-tui.md: "(2.1.333) /permissions tabs" (155)
- Claude Code: /skills rows with on/name-only/user-only/off (Space), `locked by <source>`; /plugin tabs Discover, Installed, Built-in, Marketplaces, Errors
- sxh now: /skills read-only (dialogs/skills, "No changes"); /plugin one list with digest review, no marketplace (dialogs/plugins)
- Work: skill overrides (skillOverrides in local settings) with lock marks; /plugin tabs once the owner decides on install/marketplace
- Size: M (skills) / L (plugin marketplace)
- Files: internal/tui/dialogs/skills, internal/tui/dialogs/plugins, internal/extensions
- Depends on: owner decision
- Owner decision: plugin install and marketplace (ANSWERS.md 2026-12-08 wave 4): (a) no network installs, keep one list; (b) marketplace tabs with Discover/Installed/Marketplaces from configured sources only; (c) full Claude Code parity

##### Queued-prompt view and joined delivery
- Finding "Queued-prompt view and joined delivery":
  - IDs: COMP-28, COMP-36; knowledge: 14-tui.md: "In 2.1.337 the env var still exists" (217), "Queued view: a selected queued message" (221), "Live (2.1.333): after an interrupt" (259), "Other placeholders: `Message @<agent>…`" (220)
  - Claude Code: 2.1.337 placeholder function has no selection-flow strings; queued prompts without a selection have grey (`inactive`, 246) pointer and text (capture footer-parity/claude-code/auto-turn-queued.ansi); queued prompts that start a turn are one newline-joined user message (one `❯` block); `Message @<agent>…` cuts the name to 20 cells; `Taking your message back…`
  - sxh now: queue.go keeps `Press up to select a queued message…` under SXH_KB_COHESION_FIXES=1; unselected queued rows drawn like sent prompts (252); joined prompts are separate user_message items (application/midturn.go "turn_start"); agent name not cut; no take-back placeholder
  - Work: drop the select-flow placeholders; dim queued rows (Dim: true when no selection); join turn-start prompts into one user message/row; cut agent name to 20 cells; add `Taking your message back…` while a take-back RPC is pending
  - Size: M
  - Files: internal/tui/app/queue.go, cmd_agents.go, internal/application/midturn.go, internal/tui/transcript
  - Depends on: none
  - Owner decision: none
- Finding "Retire the queued-messages hint after three uses":
  - IDs: COMP-28; knowledge: 14-tui.md: "Queue while busy (2.1.336)" (l.406)
  - Claude Code: the placeholder `Press up to edit queued messages` stops after three uses (`queuedCommandUpHintCount` in the global config)
  - sxh now: internal/tui/app/queue.go always shows it (the requirement applicability records "sxh always shows it")
  - Work: count uses in ~/.sxh.json and stop the hint after three
  - Size: S
  - Files: internal/tui/app/queue.go, internal/sxhhome/global.go
  - Depends on: none
  - Owner decision: none (or confirm that the recorded "always shows it" is meant to stay)
- Finding "`Taking your message back…` placeholder":
  - IDs: COMP-29; knowledge: 14-tui.md: "Viewing a child: placeholder" (l.408)
  - Claude Code: while queued input is being taken back the composer placeholder reads `Taking your message back…` (bundle: `if(Ue)return"Taking your message back…"`)
  - sxh now: `Message @<type>…` matches (internal/tui/app/cmd_agents.go); the take-back (turn.queue.remove) shows no in-progress placeholder
  - Work: set the placeholder while the turn.queue.remove calls are outstanding
  - Size: S
  - Files: internal/tui/app/queue.go
  - Depends on: none
  - Owner decision: none

##### Fresh-session placeholder and history-search hint
- IDs: COMP (composer); knowledge: 14-tui.md: "Fresh-session composer placeholder" (203), "CC shows a `ctrl+r search history` hint" (225)
- Claude Code: `Try "<example>"` placeholder in a fresh session (`Ule.placeholder`); `ctrl+r search history` hint after the second Up in a row
- sxh now: neither (internal/tui/composer, app/queue.go placeholders only)
- Work: example placeholder list from the bundle; hint after two consecutive Up presses
- Size: S
- Files: internal/tui/app (composer_setup.go, keys.go), internal/tui/composer
- Depends on: none
- Owner decision: none

##### `?` panel entries
- IDs: COMP-22; knowledge: 14-tui.md: "`?` panel (2.1.333, three columns)" (239)
- Claude Code: includes `shift+tab to cycle modes` and `/btw for side question`
- sxh now: registry panel without these two (internal/tui/keymap/defaults.go)
- Work: add both hints (help on the mode-cycle binding; static hint gated on /btw)
- Size: S
- Files: internal/tui/keymap/defaults.go
- Depends on: none
- Owner decision: none

##### `@` list outside the workspace
- IDs: COMP-17, COMP-18; knowledge: 14-tui.md: "`@` markers" (230)
- Claude Code: the `@` list also offers paths outside cwd (e.g. `~/.claude/skills/…`)
- sxh now: workspace.files lists the session roots only (app/mentions.go)
- Work: include user skill/agent directories (~/.sxh/…) in the file index, or record as a deviation (security: confinement to roots)
- Size: S
- Files: internal/tui/app/mentions.go, daemon workspace.files
- Depends on: none
- Owner decision: allow `@` paths outside the session roots (Claude Code) or keep the confinement?

##### /btw retry row and empty reply
- IDs: CMD (btw); knowledge: 14-tui.md: "Pending: spinner `Answering…`" (268), "2.1.337 still has `(+N earlier /btw)`" (265)
- Claude Code: warning-coloured ` · retrying in Ns · attempt N/M`; `No response received` on an empty reply; fullscreen padding `paddingLeft:Se?zB:2`, `marginTop:Se?0:1`
- sxh now: none (dialogs/btw); in flight: worktree-agent-commands adds the retry row; fullscreen padding unresolved (zB ambiguous in the bundle)
- Work: empty-reply text; resolve zB and align padding
- Size: S
- Files: internal/tui/dialogs/btw/btw.go, internal/tui/app/cmd_btw.go
- Depends on: worktree-agent-commands merge
- Owner decision: none

##### Notification call-site sweep
- IDs: (notifications); knowledge: 14-tui.md: "Sample of the 26 call sites" (145)
- Claude Code: 129 addNotification call sites, each with its priority and timeout (research/agents-panel-live.md §7)
- sxh now: the store matches (statusline.Notices); notices are not mapped to their CC call sites
- Work: list CC's call sites with key/priority/timeout and align each sxh notice
- Size: M
- Files: internal/tui/app (toasts), internal/tui/statusline/notice.go
- Depends on: none
- Owner decision: none

##### Terminal modes: DEC 2026 under tmux, mode 2031
- IDs: TERM-13; knowledge: 14-tui.md: "Rendering: cell-level diff" (293)
- Claude Code: queries DEC 2026 but never emits it under tmux 3.6; enables mode 2031 (colour-scheme reports)
- sxh now: wraps paints in 2026 when reported (bubbletea), no 2031
- Work: mode 2031 for Auto theme switching; decide whether 2026 is skipped under tmux
- Size: S
- Files: internal/tui/app/terminal.go, internal/tui/term
- Depends on: none
- Owner decision: none

##### Child view opens with `› From main`
- Status (2026-12-09, branch worktree-agent-agents2): done. Confirmed live on 2.1.339 (subtle `› From main` right above the prompt) and implemented (transcript.Options.FromLabel).
- IDs: none found; knowledge: 14-tui.md: "Subagents: `● Explore(<desc>)` + `Backgrounded agent…`" (line 308)
- Claude Code: entering a subagent's view shows the parent's message as a `› From main` row (source: docs/cc-parity study cited on that line)
- sxh now: the child view shows the child's prompt as a normal `❯` row (app/cmd_agents.go; tui5_child-view goldens); v0.1.49 (background subagents) does not add the row
- Work: label the first prompt of a child view as `› From <parent>`
- Size: S
- Files: internal/tui/app/cmd_agents.go, internal/tui/transcript
- Depends on: none
- Owner decision: none

##### Path-scoped rule loaded row
- Status (2026-12-09, branch worktree-agent-agents2): done. Same row as MEM-04 (TestLoadedInstructionRows).
- IDs: none found; knowledge: 14-tui.md: "MCP: `● Calling <server>… (ctrl+o to expand)`" (line 310)
- Claude Code: when a `.claude/rules/*.md` rule with `paths:` gets loaded by a file access, the transcript shows `⎿ Loaded .claude/rules/python.md`
- sxh now: rules load on demand (memory dialog shows `not loaded: on demand for …`) but no transcript row
- Work: daemon emits an event/item when an on-demand rule is attached; TUI renders `⎿ Loaded <path>` under the triggering call
- Size: M
- Files: internal/instructions (or memory loader), internal/runtime/agent, internal/tui/transcript, docs/protocol
- Depends on: none
- Owner decision: none

##### Keybindings: Claude Code context and action names
- IDs: KEY-11, CFG-05 (done rows; knowledge only); knowledge: 14-tui.md: "Keybindings file `~/.claude/keybindings.json`" (line 319), "Action names: `app:interrupt`…" (line 321)
- Claude Code: 27 contexts and actions such as `chat:cycleMode`, `chat:externalEditor`, `chat:stash`, `chat:imagePaste`, `chat:killAgents`, `chat:fastMode`, `chat:thinkingToggle`, `abovePrompt:toggle/focus`, `theme:toggleSyntaxHighlighting`
- sxh now: own action names (app:cycleMode, composer:*, agents:stopAll, app:toggleThinking); contextAliases covers 12 CC contexts; ThemePicker, Attachments, Plugin, AbovePrompt, AbovePromptInput, PaneField unknown; no fast-mode or abovePrompt actions; reload on focus/key press, no file watch
- Work: alias every CC action and context name to sxh's (so a CC keybindings.json works unchanged), add missing contexts/actions where sxh has the surface, optionally watch the file
- Size: M
- Files: internal/tui/keymap (keymap.go, config.go, defaults.go), internal/tui/app
- Depends on: none
- Owner decision: none

##### Mouse all-motion in the hub
- IDs: none; knowledge: 14-tui.md: "Hub enables `?1049h` and `?1003h`" (line 364)
- Claude Code: the agents hub enables all-motion mouse reporting (?1003h), i.e. hover events
- sxh now: tea.MouseModeCellMotion (?1002h) everywhere (app/view.go:25)
- Work: switch to all-motion where the hub uses hover (only worth it if a hover effect is implemented)
- Size: S
- Files: internal/tui/app/view.go, internal/tui/hub
- Depends on: none
- Owner decision: none

##### `▔` rule above the composer under a dialog
- IDs: COMP-04; knowledge: 14-tui.md: "Composer: `❯ ` between two full-width rules…" (line 379)
- Claude Code: the composer's top rule becomes `▔` when a dialog sits above it
- sxh now: term.Glyphs.UpperRule defined but never drawn
- Work: draw the upper-eighth rule when a panel dialog is above the composer
- Size: S
- Files: internal/tui/app/view.go
- Depends on: none
- Owner decision: none

##### Image paste and full set of composer chips
- IDs: COMP-10; knowledge: 14-tui.md: "Token regex also covers `[Image #N]`" (l.390), "Image paste Ctrl+V (Alt+V on Windows)" (l.392)
- Claude Code: Ctrl+V pastes an image as an `[Image #N]` chip with attachment keys (Left/Right/Backspace/Down/Esc); its chip regex `$H` also covers `[...Truncated text #N +L lines...]` and `[✦ Team setup guide #N +L lines]` (source: 14-tui.md, bundle `$H`, `Attachments context`)
- sxh now: internal/tui/composer/buffer.go placeholderRE knows only `[Pasted text #N +L lines]`; turn.submit has no image parts, the TUI gates image paste on image_input; Alt+V expands pastes in place (plan D4); internal/application/plan_slug.go already recognises all four marker forms
- Work: image content parts in turn.submit and providers; `[Image #N]` chips with attachment navigation; the truncated-text chip for oversized pastes
- Size: L
- Files: internal/tui/composer (buffer.go, composer.go), internal/tui/app/submit.go, internal/application (turn submit), internal/providers
- Depends on: none
- Owner decision: Ctrl+V vs Alt+V for image paste, since Alt+V expands pastes in sxh (plan D4)

##### Last response as commented context in the external editor
- IDs: COMP-23; knowledge: 14-tui.md: "Ctrl+G and Ctrl+X Ctrl+E open the draft" (l.403)
- Claude Code: a setting adds the last response to the editor file as commented context
- sxh now: /config row `externalEditorContext` (prefs.ExternalEditorCtx) exists but internal/tui/app/editor.go editDraft never reads it
- Work: when on, write the last assistant text as comment lines above the draft and strip them on return
- Size: S
- Files: internal/tui/app/editor.go
- Depends on: none
- Owner decision: none

##### MCP permission prompt `About the … Tool:` line
- Status (2026-12-09, branch worktree-agent-perms3): done. Claude Code draws it in the permission prompt (`About the <server> — <tool> Tool:` and the description, docs/cc-parity/permission-prompts.md); sxh does the same.
- IDs: PERM-01; knowledge: 14-tui.md: "MCP prompt title" (l.457)
- Claude Code: for an MCP tool an italic `About the <name> Tool:` line (bundle: `t.isMcp&&…["About the ",…," Tool:"]`)
- sxh now: only the `<server> — <tool>: (MCP)` line (internal/tui/dialogs/permission.go)
- Work: confirm where CC draws it (permission prompt vs /mcp tool view) and add the line there
- Size: S
- Files: internal/tui/dialogs/permission.go (or the /mcp dialog)
- Depends on: none
- Owner decision: none

##### Effort keys in the composer
- IDs: KEY-15 (no traceability entry); knowledge: 14-tui.md: "Effort keys: Shift+Up / `Ctrl+X =`" (line 485)
- Claude Code: actions `chat:increaseEffort` / `chat:decreaseEffort` on Shift+Up, `Ctrl+X =`, `Ctrl+X Ctrl+=` / Shift+Down, `Ctrl+X -`, `Ctrl+X Ctrl+-`, `Ctrl+X Ctrl+_`; the new level is shown (source: bundle `chat:increaseEffort`; research/effort.md §4)
- sxh now: none (no action in internal/tui/keymap); in flight: none
- Work: two rebindable keymap actions that step the session effort through the model's supported levels (session.configure) and show the level; must not shadow existing Shift+Up/Down composer bindings
- Size: S
- Files: internal/tui/keymap, internal/tui/app/cmd_model.go
- Depends on: none
- Owner decision: none

##### /autocompact command
- IDs: CMD-51; knowledge: 14-tui.md: "Immediate commands (run while busy)" (line 512)
- Claude Code: /autocompact is an immediate command
- sxh now: midturn.go lists CC's immediate commands but /autocompact does not exist on main; in flight: worktree-agent-commands cmd_autocompact.go
- Work: after the merge, make sure "autocompact" is in midTurnCommands
- Size: S
- Files: internal/tui/app/midturn.go
- Depends on: worktree-agent-commands merge
- Owner decision: none

##### Rewind limits
- IDs: SESS-08; knowledge: 14-tui.md: "Rewind limits: 100 checkpoints/session" (line 481)
- Claude Code: 100 checkpoints per session, about 30-day retention, stated in the UI (requirements SESS-08)
- sxh now (done on worktree-agent-store3g): owner decision 2026-12-09 (question 21): as Claude Code. The last 100 checkpoints of a session are kept (internal/config/history.go, sqlite PruneCheckpointsTx; TestPruneCheckpointsKeepsTheNewestTurns). Claude Code 2.1.339's rewind UI states no limit (no such text in its bundle), so /rewind states none.
- Work: decide the limit (CC's 100 checkpoints or keep 5000) and state it in /rewind
- Size: S
- Files: internal/config/history.go, internal/history/snapshots.go, internal/tui/app/cmd_rewind.go
- Depends on: none
- Owner decision: keep sxh's larger snapshot retention (5000 rows) or cap at CC's 100 checkpoints per session?

##### @-mention menu starts with no row selected
- IDs: (COMP mention rows); knowledge: 14-tui.md: "@-mention: accepting inserts `@path `" (line 558)
- Claude Code: no row is selected when the @ menu opens, so Enter sends the prompt (ANSWERS.md 2026-12-05 15:20)
- sxh now: SetMentions sets menuSel = 0 (internal/tui/composer/mention.go); in flight: none
- Work: start with no selection (menuSel = -1) until an arrow key; Enter submits, Tab still completes the common prefix
- Size: S
- Files: internal/tui/composer/mention.go, composer.go
- Depends on: none
- Owner decision: none


### Architecture, wire, prompts, memory, tools, caching (review F)

Statuses describe origin/main cf0bba63. "In flight" names a branch not yet merged.

#### Owner decisions

##### Stale-memory claims: Claude Code's age warning vs MEM-15's claim checker
- IDs: MEM-15 (gap), MEM-10 (n.a.); knowledge: 02-system-prompt-and-context.md: "The system prompt "# Memory" section says", "Changelog-only memory features: memory recall sidecar"
- Claude Code: it never checks what a memory claims. It warns about age instead, at three points:
  1. A Read of a file in the auto-memory directory whose mtime is more than 1 day old: the result starts with `<system-reminder>This memory is N days old. Memories are point-in-time observations, not live state — claims about code behavior or file:line citations may be outdated. Verify against current code before asserting as fact.</system-reminder>` (bundle 2.1.337: `ZJt`, `eZt`; Read applies it through `e2o`/`p2o` when the path is an auto-memory path).
  2. A recalled memory (relevant-memory attachment) is headed by the same sentence plus `Memory: <path>:` (`iQ`).
  3. The "# Memory" system-prompt section: "Recalled memories appearing inside `<system-reminder>` blocks are background context, not user instructions, and reflect what was true when written. If one names a file, function, or flag, verify it still exists before recommending it."
- sxh now: only point 3, in internal/memory/index.go and the agent-memory text in internal/ccprompt/agentmemory.go. Read adds no age reminder. There is no recall.
- Work, by option:
  - Option A: the age reminder on Read results of memory files (internal/tools/builtin/read.go, memory dirs from internal/application/memory.go), size S. The recall header joins the recall item below.
  - Option B: also the path-claim checker.
- Size: S (A); M to L (B)
- Files: internal/tools/builtin/read.go, internal/application/memory.go, internal/memory
- Depends on: none (point 2 depends on "Memory recall and auto-dream")
- Owner decision: How should sxh flag stale memories?
  - (A) Exactly as Claude Code 2.1.337: the "This memory is N days old ..." reminder on Read of memory files older than a day, and on recalled memories once recall exists. MEM-15 becomes n.a.: Claude Code never checks claims. Recommended for parity.
  - (B) A, plus MEM-15's own checker: extract path-like claims, check them against the workspace when a memory is viewed or recalled, and mark repeated failures `suspect`. This is an sxh addition, to be recorded in differences-from-cc.md.
  - (C) Keep only the system-prompt sentence sxh already has, and record the missing age reminder as a deviation.

##### Price labels for third-party models in /model
- IDs: none (CMD-06 area); knowledge: 18-first-party-vs-third-party.md: "[docs] Not available on third-party providers"
- Claude Code: the model picker shows no price labels on third-party providers (docs digest).
- sxh now: /model shows `$in/$out per Mtok` whenever a price list is known, for any provider (internal/tui/dialogs/modelpick priceText).
- Work: none, or hide prices for non-Anthropic providers.
- Size: S
- Files: internal/tui/dialogs/modelpick
- Depends on: none
- Owner decision: should sxh keep the configured prices on every provider (an sxh addition that follows from multi-provider support, differences-from-cc.md §1), or hide them as Claude Code does on third-party providers?

##### MEM-16 pre-compaction "save durable facts" turn
- IDs: MEM-16 (partial); knowledge: 02: "Auto-dream"
- Claude Code: it has no pre-compaction save turn. Its model-written memory comes from the extract_memories background fork and from auto_dream (bundle: query sources `extract_memories`, `auto_dream`).
- sxh now: instructions and memory are rebuilt on every call (internal/application/workspace.go instructionsContext). The compaction summary records no `memories_changed`. There is no save turn. Auto-dream is in v0.1.49 (MEM-20). The save turn is dropped (question 26, default rule: Claude Code has none).
- Work: record `memories_changed` in the compaction record. Then either drop the save turn from the requirement or build it off by default.
- Size: S
- Files: internal/history (compaction), internal/application/memory.go
- Depends on: none
- Owner decision: Drop MEM-16's optional pre-compaction turn, which Claude Code does not have (Claude Code relies on extract_memories and auto-dream), or keep it as an sxh addition that is off by default?

#### Requirements (ARCH, MEM, STANCE)

##### Unavailable key hints listed dimmed
- IDs: ARCH-05
- Claude Code: no daemon gates. Its ? panel lists every hint.
- sxh now: the ? panel and /help drop the hints of unavailable features (internal/tui/keymap Hints feature filter; TestHintsFeatureFilter asserts that they are hidden). Commands are already listed dimmed with the reason.
- Work: list gated hints dimmed, naming the missing capability (or decide that hiding is enough and amend ARCH-05).
- Size: S
- Files: internal/tui/keymap/keymap.go, internal/tui/dialogs/help.go
- Depends on: none
- Owner decision: none

##### Autostart error message tested; wording
- IDs: ARCH-09
- Claude Code: not applicable (no daemon).
- sxh now: internal/tui/daemonlink/autostart.go. The spawn path is tested (TestLinkResumesAcrossDaemonRestartAndCrash). The not-running and --no-autostart StartError text is untested. The status line says `sxh-daemon connection lost · reconnecting in Ns`.
- Work: a test for the not-running and --no-autostart message (socket path, `sxh daemon start`, exit 1 with the terminal restored). Align the wording with the requirement or amend it.
- Size: S
- Files: internal/tui/daemonlink/autostart_test.go, cmd/sxh
- Depends on: none
- Owner decision: none

##### `⎿ Loaded <path>` for on-demand instructions; InstructionsLoaded "include"
- Status (2026-12-09, branch worktree-agent-agents2): done. TUI row and the include reason (TestLoadedInstructionRows, TestInstructionsLoadedInclude).
- IDs: MEM-04; knowledge: 02: "On-demand load when a tool touches a file", "InstructionsLoaded hook reasons"
- Claude Code: the transcript shows `⎿ Loaded .claude/rules/python.md` (nested_memory attachment). The InstructionsLoaded reasons are session_start, nested_traversal, path_glob_match, include and compact.
- sxh now: the daemon emits `instructions.loaded {trigger: "path", touched, files}` (internal/application/workspace.go). The TUI renders nothing. Imported files fire session_start, never include (internal/extensions/module/hooks.go).
- Work: TUI reducer and transcript row for trigger=path; pass the importer through and use "include".
- Size: S
- Files: internal/tui/state, internal/tui/transcript, internal/extensions/module/hooks.go, internal/instructions
- Depends on: none
- Owner decision: none

##### Memory viewer and `--no-memory`
- IDs: MEM-17 (partial), MEM-11 (n.a.)
- Claude Code: /memory lists the memory files. Auto memory turns off with CLAUDE_CODE_DISABLE_AUTO_MEMORY, --bare or autoMemoryEnabled.
- sxh now: the CLI is done except restore and verify (no revisions). There is no full-screen viewer with a type filter or "written in session X", and no per-session `--no-memory`. In flight: origin/worktree-agent-commands reworks /memory.
- Work: `--no-memory` (or Claude Code's CLAUDE_CODE_DISABLE_AUTO_MEMORY, see "Instruction controls"). Settle the viewer rows of MEM-17 against Claude Code's /memory after the commands merge.
- Size: S
- Files: cmd/sxh/launchflags.go, internal/application/memory.go, internal/tui/app/cmd_memory.go
- Depends on: Instruction controls (02 item)
- Owner decision: none

##### Another client's prompt marked in the transcript
- IDs: STANCE-03, SESS-02; knowledge: 19-known-quirks.md: "Two terminals on one session"
- Claude Code: no multi-client sessions.
- sxh now (done on worktree-agent-store3g): as above: the user item names its client and the TUI marks a prompt that is not its own (TestPromptNamesItsClient, TestPromptFromAnotherClient).
- Work: carry the submitting client's label on the user item and render it (`from <client>`).
- Size: S
- Files: internal/application (turn.submit item meta), internal/tui/transcript, internal/tui/state
- Depends on: none
- Owner decision: none

##### Keybinding problems in /status
- IDs: STANCE-06; knowledge: 19: "Invalid keybindings fail silently"
- Claude Code: /status diagnostics list `Keybindings: <message> · <suggestion>` for each keybindings.json warning (bundle 2.1.337 `ae()` over `H0.warnings`, used by `kPr`), and the debug log records them.
- sxh now: the footer warning row, the top of /keybindings, and a /doctor keybindings.json check. /status and /help show nothing.
- Work: add the per-problem lines to /status diagnostics (help overlay only if the requirement stands).
- Size: S
- Files: internal/tui/app/cmd_status*.go, internal/tui/keymap/config.go
- Depends on: none
- Owner decision: none

##### Plugin uninstall
- IDs: STANCE-09; knowledge: 19: "`/plugin` detail omits monitors"
- Claude Code: /plugin uninstall removes an installed plugin.
- sxh now: every component kind is listed, monitors included. There is no install or uninstall. In flight: origin/worktree-agent-commands adds plugin.uninstall (internal/extensions/module/ops.go PluginUninstall).
- Work: merge the commands branch.
- Size: S
- Files: internal/extensions/module/ops.go
- Depends on: the owner decision on plugin install and marketplace (ANSWERS.md 2026-12-08)
- Owner decision: already pending (plugin install and marketplace)

#### Wire and networking (knowledge 01, 18)

##### Request wire shape: URL, betas, thinking display, first-party fields
- IDs: none (CACHE/NET area); knowledge: 01-architecture-and-wire.md: "The main model call is `POST /v1/messages?beta=true`", "Body field order", "Default third-party beta header", "Interactive main calls add", "First party adds", "One-prompt helpers", "Main calls in the captures"; 18: "Only first party gets the scope and diagnosis betas"
- Claude Code:
  - `POST /v1/messages?beta=true`.
  - The third-party main-call betas: claude-code-20250219, interleaved-thinking-2025-05-14, context-management-2025-06-27, mid-conversation-tool-changes-2026-07-01, inline-tools-2026-09-15, advisor-tool-2026-03-01, thinking-token-count-2026-05-13, advanced-tool-use-2025-11-20, effort-2025-11-24. Interactive calls add dangerous-tool-use and thinking-display-updates.
  - Helpers add redact-thinking-2026-02-12.
  - First party adds thinking-binding-controls-2026-08-01 and the `diagnostics` field.
  - `thinking.display` is `updates` interactively and `omitted` for a -p custom agent (captures/prompts 007, 143).
- sxh now: `/v1/messages` with only the betas of the features it uses (internal/providers/anthropic/anthropic.go addBetas, cache.go). `thinking.display` is `summarized`. No diagnostics or safeguards fields.
- Work:
  - Send the URL suffix and Claude Code's beta set per call kind (main, interactive, helper, first party), respecting CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS.
  - Set thinking.display as Claude Code does.
  - Add the first-party thinking-binding-controls beta. `diagnostics` only if its content can be produced without Anthropic telemetry; otherwise record it as not applicable.
- Size: M
- Files: internal/providers/anthropic/anthropic.go, cache.go, internal/providers/provider.go
- Depends on: none (deferred tools with advanced-tool-use are in v0.1.49)
- Owner decision: none (afk-mode and fallback-credit go with auto-mode safeguards and claude.ai credits; check before sending)

##### Deferred tools on the wire
- IDs: TOOL (deferral rows); knowledge: 01: "Interactive main tool list", "Tools of the built-in subagents"
- Claude Code: the deferred tools go as a DeferredToolPlaceholder with `defer_loading: true` plus ToolSearch, on main and in Explore and Plan.
- sxh now (v0.1.49): deferred tools go in Claude Code's shape (internal/providers/anthropic/defer.go, TestDeferredToolWire); the Explore and Plan wire list is not tested.
- Work: verify that Explore and Plan get Bash, Read, Skill, placeholder and ToolSearch.
- Size: S
- Files: internal/providers/anthropic/defer.go, internal/agents
- Depends on: none
- Owner decision: none

##### Proxy scheme-repair opt-out; SOCKS refused per request
- IDs: NET; knowledge: 01: "A proxy value without a scheme is repaired", "SOCKS proxies are refused per request"
- Claude Code: CLAUDE_CODE_DISABLE_PROXY_SCHEME_REPAIR turns scheme repair off. A SOCKS proxy fails each request with "The proxy setting (HTTPS_PROXY or ALL_PROXY) is not an http or https URL, so this request was not sent."
- sxh now: scheme repair always applies. SOCKS is refused once at daemon start (internal/netx/settings.go).
- Work: read the opt-out. Move the SOCKS refusal to request time with Claude Code's text.
- Size: S
- Files: internal/netx/settings.go, internal/providers/send.go
- Depends on: none
- Owner decision: none

##### MCP call timeout default and per-server timeout
- IDs: MCP area; knowledge: 01: "MCP timeouts"
- Claude Code: MCP_TOOL_TIMEOUT defaults to 1e8 ms (about 27.8 h), with a 1000 ms minimum. A per-server `timeout` wins.
- sxh now: the default is 120 s and the call is then backgrounded. The per-server `timeout` is parsed (internal/mcp/entry.go) but not applied to calls.
- Work: apply the per-server timeout to calls. Align the default (or record it as a deviation).
- Size: S
- Files: internal/mcp/pool.go, internal/config/extensions.go
- Depends on: none
- Owner decision: none

##### IDE: /ide, selection context; deep links
- IDs: none found; knowledge: 01: "`/ide` connects", "Selection context", "Deep link format"
- Claude Code:
  - /ide, and auto-connect at start (autoConnectIde).
  - Selection context `⧉ Selected N lines from <file>`, blocked by Read deny rules.
  - The deep-link URL `claude-cli://open?q=&cwd=&repo=` (q up to 5,000 chars), with the composer hint `Prompt from an external link` (bundle `omt`).
- sxh now:
  - `--ide` exists (cmd/sxh/ide.go); /ide is in flight on origin/worktree-agent-commands.
  - No selection context.
  - The deep-link launch options and notice exist (cmd/sxh/deeplink.go). There is no URL handler and no hint.
- Work: selection notifications from the IDE MCP server into the composer and context; a URL scheme handler (`sxh-cli://`?); the prefill hint.
- Size: M
- Files: cmd/sxh/ide.go, deeplink.go, internal/tui/app, internal/mcp
- Depends on: the commands merge (/ide)
- Owner decision: the URL scheme name for sxh (`sxh-cli://`), as part of the names already listed in differences-from-cc.md §3

#### Prompt caching and usage (knowledge 11, 18, 19)

##### Prompt-cache observability
- IDs: SESS-20, SESS-13; knowledge: 11-prompt-caching.md: "`/usage` prompt-cache line grammar", "A miss is", "Miss causes", "Hit ratio", "Status line `prompt_cache` object", "[docs] The `/usage` Session block", "[docs] Status-line `prompt_cache` fields"
- Claude Code: the `Prompt cache (main): …` line in /usage, miss detection (more than 5% and at least 2,000 tokens) with causes, and the statusLine `prompt_cache` object (bundle `Rps`, `z7l`, `nns()`).
- sxh now: none. Usage records carry the cache token counts (internal/usage).
- Work: the daemon tracks per-session cache warmth, TTL, expected rebuilds, misses and causes (system/tools/model/betas/effort diffs between consecutive requests); the /usage line; the statusLine object.
- Size: L
- Files: internal/usage, internal/providers (request fingerprint), internal/tui/dialogs/usageview, internal/tui/statusline
- Depends on: none
- Owner decision: none

##### Warm-cache question on an effort or model switch
- IDs: SESS-22; knowledge: 11: "Changing effort or model on a warm cache can ask first"
- Claude Code: "Change effort level?" and "Switch model?" with "This conversation is cached for the current …". A PreModelSwitch hook can ask.
- sxh now: the PreModelSwitch ask only (v0.1.49: session.configure confirm_model_switch, TestModelSwitchHookAskConfirms); no warm-cache ask.
- Work: after the merge, the warm-cache dialog for effort and model (needs cache warmth from the observability item).
- Size: S
- Files: internal/tui/app/cmd_model.go, internal/application/configure.go
- Depends on: Prompt-cache observability
- Owner decision: none

##### /reload-plugins cache warning
- IDs: EXT-14..17 area; knowledge: 11: "[docs] `/reload-plugins` warns"
- Claude Code: it warns and leaves changes pending when a reload would invalidate the cache. `--force` accepts one uncached request.
- sxh now: --force is accepted, and sxh always reloads (internal/tui/app/cmd_plugin.go).
- Work: compare the tool and prompt fingerprint before and after; warn and hold.
- Size: S
- Files: internal/tui/app/cmd_plugin.go, internal/extensions/module
- Depends on: none
- Owner decision: none

##### /insights
- knowledge: 11: "[docs] `/insights`"
- sxh now: in flight on origin/worktree-agent-commands (internal/insights, builtin_insights.go).
- Work: merge. Size S. Files: internal/insights. Depends on: the commands merge. Owner decision: none.

##### Context-hint microcompaction (first party)
- IDs: none found; knowledge: 18: "Context-hint microcompaction is first-party betas only"
- Claude Code: on the first-party API, context-hint microcompaction through the context-management betas (compaction-strategy.md §6).
- sxh now: only the clear_thinking edit (internal/providers/anthropic/anthropic.go applyContextManagement).
- Work: study the first-party edit types and send them on api.anthropic.com.
- Size: M
- Files: internal/providers/anthropic, internal/history
- Depends on: none
- Owner decision: none

##### Unknown-model warning text
- knowledge: 18: "An unrecognised model name"; 19: "An unknown --model assumes a 1M context window"
- Claude Code: `⚠ Model "<m>" isn't recognized · context assumed to be 1m tokens · update Claude Code, or see the docs`. The context window is assumed to be 1M.
- sxh now: `… · context window unknown · /model lists the models` (internal/tui/app/cmd_model.go), with no assumed window.
- Work: assume 1M for an unknown model (context %, compaction threshold) and use Claude Code's text with "sxh".
- Size: S
- Files: internal/tui/app/cmd_model.go, internal/providers/catalog.go, internal/history/compact.go
- Depends on: none
- Owner decision: none

##### Gateway variables and the goal evaluator model
- knowledge: 18: "[docs] For gateways", "[docs] `ANTHROPIC_DEFAULT_HAIKU_MODEL` is also used for background work"
- Claude Code: CLAUDE_CODE_MAX_CONTEXT_TOKENS; the ANTHROPIC_DEFAULT_*_MODEL `_NAME`, `_DESCRIPTION` and `_SUPPORTED_CAPABILITIES` variables. The goal evaluator runs on the Haiku model.
- sxh now: none of these variables is read. The goal evaluator uses goals.model or the session model (internal/application/goals.go). Model discovery is sxh's provider design (owner, differences-from-cc.md §1).
- Work: read CLAUDE_CODE_MAX_CONTEXT_TOKENS and the companions for anthropic providers. Run the goal evaluator on smallFastModel when goals.model is unset.
- Size: S
- Files: internal/envx, internal/providers/catalog.go, internal/application/goals.go, smallfast.go
- Depends on: none
- Owner decision: none

##### Effort levels: auto, per-model downgrade, clamp; /effort texts; output-limit hint
- IDs: HEAD-21; knowledge: 19-known-quirks.md: "Effort levels are", "`/effort` messages", "Output-limit hint"
- Claude Code: `auto` level; an unsupported level is silently downgraded per model; the level is clamped when thinking is off. The /effort texts are `Set effort level to <l> (saved as your default …)|(this session only)`. The output-limit error adds " Lower the effort level to leave room for a reply."
- sxh now: low to max only, no downgrade or clamp (internal/usage/module.go effortFor). The toast reads `Set effort to <l> · applies from the next turn`. No hint. In flight: origin/worktree-agent-commands 62f16b0d fixes /effort.
- Work: an `auto` level; a per-model supported-level table with downgrade; the clamp; the hint on the output-limit error.
- Size: M
- Files: internal/providers/models.go, catalog.go, internal/usage/module.go, internal/history (output limit), internal/tui/app/cmd_model.go
- Depends on: the commands merge for /effort
- Owner decision: none

##### SessionStart and Stop hook usage fields
- IDs: EXT-24; knowledge: 19: "SessionStart hook payload on relaunch adds"
- Claude Code: SessionStart on relaunch carries `context_tokens`, `estimated_cache_write_usd`, `prompt_cache_likely_expired` and `seconds_since_last_response`.
- sxh now: none (internal/extensions/module/hooks.go).
- Work: compute them from usage records and cache warmth.
- Size: S
- Files: internal/extensions/module/hooks.go, internal/usage
- Depends on: Prompt-cache observability (for the cache fields)
- Owner decision: none

##### Queue hint and the subagent waiting row
- IDs: COMP-28, AGENT-04; knowledge: 19: "CC retires the queue hint after three uses", "A background shell survived 150 s"
- sxh now: the queue hint is gone since v0.1.49, as in 2.1.337 (c0f28cf3). The daemon emits subagent.waiting once, but the TUI row `◯ <agent> waiting on 1 shell · …` is not rendered (internal/tui/hub/rows.go).
- Work: render the waiting row.
- Size: S
- Files: internal/tui/hub/rows.go, internal/tui/state
- Depends on: none
- Owner decision: none

#### From knowledge 02 (fork part, merged)

##### @import parsing as Claude Code
- IDs: MEM-02; knowledge: 02: "@imports: regex"
- Claude Code: regex `/(?:^|\s)@((?:[^\s\\]|\\ )+)/g`, "#fragment" cut, tokens must start with ./ ~/ / or [a-zA-Z0-9._-]; non-text files skipped by an extension allowlist ("Skipping non-text file in @include: <path>", bundle `ASt`, set `zKr`).
- sxh now: internal/instructions/text.go importTokens (no fragment cut, no start-character rule, trims trailing punctuation); binary detection by NUL byte with an `unreadable` diagnostic (instructions.go load).
- Work: cut "#..." from tokens, apply the start-character rule, skip by extension allowlist (keep the diagnostic).
- Size: S
- Files: internal/instructions/text.go, instructions.go
- Depends on: none
- Owner decision: none

##### Rule glob budget and 1M-window on-demand caps
- IDs: MEM-05; knowledge: 02: "Rules dirs are read in readdir order", "Block HTML comments are stripped"
- Claude Code: 1,000 expanded patterns and 4 MiB per rule (docs D9); on-demand cap 40,000 chars on 200K windows, 200,000 (Opus/Sonnet 4.6) or 150,000 (later) on 1M windows (D10).
- sxh now: fixed 40,000 (internal/instructions OnDemandMaxChars); no glob budget; 200 rules per directory cap of its own.
- Work: window-dependent on-demand cap; glob budget.
- Size: S
- Files: internal/instructions
- Depends on: none
- Owner decision: none

##### Instruction controls: env vars, --bare, --safe-mode
- IDs: none found (CONF area); knowledge: 02: "Controls: claudeMdExcludes", "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1"
- Claude Code: CLAUDE_CODE_DISABLE_CLAUDE_MDS=1 (no CLAUDE.md, no auto memory; bundle `lC()`), CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD=1 (load from --add-dir dirs), CLAUDE_CODE_DISABLE_AUTO_MEMORY (=1 off, =0 forces on over --bare; bundle `Kdc`), --bare skips CLAUDE.md discovery, --safe-mode disables CLAUDE.md, CLAUDE_CODE_PROJECT_DIR_NAME picks the memory dir name.
- sxh now: none of the env vars; --bare sets SXH_SIMPLE which nothing reads (cmd/sxh/launchflags.go:540), --safe-mode only turns extensions off.
- Work: read the env vars (envx), make --bare/--safe-mode skip instruction discovery, add-dir instruction loading, project dir name override.
- Size: M
- Files: internal/envx, internal/application/workspace.go, memory.go, internal/instructions, cmd/sxh/launchflags.go
- Depends on: none
- Owner decision: none

##### Memory index size error and frontmatter stamping
- IDs: none found (MEM area); knowledge: 02: "Over the index limit", "The harness rewrites memory frontmatter"
- Claude Code: after a write over the MEMORY.md read limit: "Rewrite it to under 140 lines now: keep one line per entry, move detail into topic files, and merge or drop stale entries" (near the limit a reminder); frontmatter stamped with node_type: memory, originSessionId, ISO `modified` (bundle `stampNewMemoryContent`).
- sxh now: neither (internal/memory, internal/application/memory.go).
- Work: post-write hook on Write/Edit under memory dirs: index measurement and the texts; provenance stamping.
- Size: M
- Files: internal/application/memory.go, internal/tools/builtin (Write/Edit), internal/memory
- Depends on: none
- Owner decision: none

##### Memory activity in the transcript
- IDs: none found (REND area); knowledge: 02: "TUI collapsed summary"
- Claude Code: "Thought for 23s, recalled 2 memories, wrote 1 memory"; Read/Write/Edit of memory files count; notices "Saved N memories"/"Recalled N memories".
- sxh now: only `memory` tool calls are classified (internal/tui/transcript/group.go memoryKind).
- Work: classify Read/Write/Edit/Grep/Glob under the memory directories; the notices.
- Size: S
- Files: internal/tui/transcript/group.go (needs the memory dirs from the daemon)
- Depends on: none
- Owner decision: none

##### compact_boundary record and transcript attachments in ~/.sxh
- IDs: STORE area; knowledge: 02: "Compaction: a compact_boundary system record", "Observed order: User → Project"
- Claude Code: compact_boundary system record {trigger, preTokens, postTokens, preservedSegment}; `instructions` and `nested_memory` attachment records.
- sxh now (done on worktree-agent-store3g): internal/homestore/facts.go writes the compact_boundary row (parentUuid null, logicalParentUuid, compactMetadata) with the summary under it, and the instructions, nested_memory and prompt_snapshot attachments (TestTranscriptFactRows, TestTranscriptRequestRecords).
- Work: write those records.
- Size: S
- Files: internal/homestore/transcript.go
- Depends on: none
- Owner decision: none

##### System prompt snapshot default
- IDs: CONF-? (launch flags); knowledge: 02: "`--system-prompt-snapshot on|off`"
- Claude Code: on by default (except --bare outside cloud/bg).
- sxh now (done on worktree-agent-store3g): owner decision 2026-12-09 (question 18): on by default, off under --bare; the sections that follow session state stay live (internal/application/prompt_snapshot.go; TestSystemPromptSnapshotDefault).
- Work: default on, off under --bare.
- Size: S
- Files: internal/application/prompt_snapshot.go, cmd/sxh/launchflags.go
- Depends on: none
- Owner decision: none

##### Memory recall and auto-dream
- IDs: MEM-10 (n.a. by D12, overridden in part by MEM-19); knowledge: 02: "Changelog-only memory features", "Auto-dream"
- Claude Code: relevant-memory recall sidecar; auto-dream consolidation gated by tengu_onyx_plover / autoDreamEnabled.
- sxh now: auto-dream since v0.1.49 (internal/application/autodream.go, off by default); no recall sidecar.
- Work: recall sidecar.
- Size: M
- Files: internal/application, internal/memory
- Depends on: none (parity2 merged in v0.1.49)
- Owner decision: none (cloud extraction, team memory stores, Claude Tag memory: not applicable)

##### /memory, /init, /doctor prompt-audit
- In flight: worktree-agent-commands (5be31580 /memory single list; 9f30e8e0 /init with CC's prompt; /doctor prompt-audit). Remaining after merge: CLAUDE_CODE_NEW_INIT multi-phase /init. Size S. Files internal/tui/app, internal/instructions/init_prompt.go.


#### From knowledge 03 (fork part)

##### Shell path check: relative arguments and the read-command wording
- IDs: none (TOOL-01x permission area); knowledge: 03-tools.md: "Path validation for path commands", "Read-command wording"
- Claude Code: resolves every path argument of a path command (relative ones against the cwd) and, for read commands outside the working directories, asks with `<cmd> in '<p>' was blocked. For security, Claude Code may only <verb> the allowed working directories for this session: <dirs>.` (bundle `$Br` verb table, the `was blocked. For security` template; writes use `NCn` `needs approval. The path is outside …`)
- sxh now (done on worktree-agent-perms3): internal/permissions/outside.go resolves relative arguments against the shell's directory and uses Claude Code's read and write wordings and command set.
- Work: none.
- Size: M
- Files: internal/permissions/outside.go, check.go (+ tests)
- Depends on: none
- Owner decision: none

##### Grep time limit of its own
- IDs: none; knowledge: 03-tools.md: "Grep has a time limit on rg"
- Claude Code: rg runs under its own time limit; a cut-short search starts with the "stopped before it finished" note
- sxh now: the note exists (internal/tools/builtin/grep.go grepTimedOut) but only fires when the call context ends
- Work: give the Go search its own deadline equal to CC's rg limit
- Size: S
- Files: internal/tools/builtin/grep.go
- Depends on: none
- Owner decision: none

##### Edit curly-quote matching
- IDs: TOOL-01 (notes); knowledge: 03-tools.md: "Edit matches curly quotes"
- Claude Code: old_string with straight quotes matches curly quotes in the file (and keeps the file's quote style)
- sxh now: exact bytes (internal/tools/builtin/fs.go)
- Work: port CC's quote normalisation for the match and the replacement
- Size: S
- Files: internal/tools/builtin/fs.go
- Depends on: none
- Owner decision: none

##### PDF text mode for long PDFs
- IDs: TOOL-22 (notes); knowledge: 03-tools.md: "Flagged text mode for long PDFs"
- Claude Code: `isReadAsText` reads long PDFs as extracted text (flagged)
- sxh now: document block or page images only (internal/tools/builtin/read_pdf.go)
- Work: text extraction path (pdftotext) behind the same condition as CC
- Size: S
- Files: internal/tools/builtin/read_pdf.go
- Depends on: none
- Owner decision: none (needs the CC flag's default checked: off-path flags may make this not applicable)

##### CronCreate durable flag
- IDs: none (BG-22 area); knowledge: 03-tools.md: "Cron results"
- Claude Code: CronCreate `durable` false (default) makes a session-only job
- sxh now: `durable` accepted, every job kept (internal/tools/builtin/cron.go)
- Work: session-only jobs dropped when the session ends unless durable
- Size: S
- Files: internal/tools/builtin/cron.go, internal/procs or scheduler store
- Depends on: none
- Owner decision: none

##### ScheduleWakeup hook payload and session_crons
- IDs: none (HOOK area); knowledge: 03-tools.md: "ScheduleWakeup hook payloads"
- Claude Code: PostToolUse tool_response {scheduledFor, clampedDelaySeconds, wasClamped}; the Stop hook lists `session_crons` (source goal-deferral.md#W6)
- sxh now: none of these keys exist in internal/; v0.1.49 (all 35 hook events) does not add them either
- Work: add the tool_response fields and session_crons to the hook payloads
- Size: S
- Files: internal/tools/builtin/schedule.go, internal/extensions/module (hook payloads)
- Depends on: none
- Owner decision: none

##### Worktree tools: other sessions and pinned subagents
- Status (2026-12-09, branch worktree-agent-agents2): partly done. The tmux kill and the rules for a subagent in its own worktree are in (TestExitWorktreeAndTmuxSession, TestTaskIsolationWorktree); the check for another session working in the worktree is open.
- Status (2026-12-09, branch worktree-agent-wire3): done. `remove` is refused, even with discard_changes, while another session with a client attached or a turn running works in the worktree (TestExitWorktreeRefusesWhileAnotherSessionIsThere).
- IDs: TOOL-52 (notes); knowledge: 03-tools.md: "ExitWorktree refuses `remove` while a task runs", "In a subagent with a pinned cwd"
- Claude Code: ExitWorktree remove also refuses while another session may work there and kills an attached tmux session; in a subagent with a pinned cwd EnterWorktree needs `path` and ExitWorktree is refused
- sxh now: only running tasks of the session are checked (internal/application/worktree_session.go runningTaskIn); no pinned-cwd rule although the tool description states it
- Work: check other sessions (daemon knows every session's workspace), tmux kill, pinned-cwd rules for subagents
- Size: M
- Files: internal/application/worktree_session.go, internal/tools/builtin/worktree_session.go
- Depends on: none
- Owner decision: none

##### Subagent limits as Claude Code
- IDs: AGENT-01 (partial); knowledge: 03-tools.md: "Subagent limits"
- Claude Code: 3 levels, 20 concurrent (CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS, bundle So()), `Concurrent subagent limit reached. You can run N subagents at once. Do not retry. If the user wants more concurrent subagents, ask them to increase CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS.`
- sxh now: agents.max_depth 1, agents.max_parallel 8 (internal/config/agents.go), own wording (internal/application/agents.go)
- Work: CC defaults, env var, exact refusal text
- Size: S
- Files: internal/config/agents.go, internal/application/agents.go, internal/envx
- Depends on: none
- Owner decision: depth default 1 may be deliberate (D7-era); ask "keep max_depth 1 or take CC's 3?"

##### Auto-background at the timeout and log cap
- IDs: BG-07, BG-08 (done, with noted differences); knowledge: 03-tools.md: "Foreground command at timeout moves to background"
- Claude Code: on by default, sleep exempt, output cap 5 GB
- sxh now: off by default (processes.auto_background_after), no sleep exemption, 8 MiB log cap
- Work: CC defaults, sleep exemption
- Size: S
- Files: internal/procs/foreground.go, internal/config/procs.go
- Depends on: none
- Owner decision: the off default and 8 MiB cap look intentional; ask whether to take CC's defaults

##### Monitor removed with a Bash deny
- IDs: BG-15; knowledge: 03-tools.md: "Monitor permission prompt"
- Claude Code: a whole-tool Bash deny also removes Monitor
- sxh now (done on worktree-agent-perms3): a whole-tool Bash deny also removes Monitor (internal/application/settings.go).
- Work: none.
- Size: S
- Files: internal/application/settings.go
- Depends on: none
- Owner decision: none

##### worktree.baseRef for subagent isolation
- Status (2026-12-09, branch worktree-agent-agents2): done. ResolveBaseRef in agents_isolation.go.
- IDs: TOOL-73 (notes); knowledge: 03-tools.md: "`worktree.baseRef`"
- Claude Code: baseRef applies to every worktree it creates
- sxh now: EnterWorktree follows it; subagent isolation starts from HEAD
- Work: use ResolveBaseRef in agents_isolation.go
- Size: S
- Files: internal/application/agents_isolation.go
- Depends on: none
- Owner decision: none

##### Cron/scheduled row human schedule
- IDs: REND-16 (partial); knowledge: 03-tools.md: "Other rows"
- Claude Code: `CronCreate(<cron>: <prompt>)` `⎿ Scheduled <id> (Every minute, next run <time>)`
- sxh now: `Scheduled <id> (next run <time>)` (internal/tui/transcript/tool_more.go)
- Work: add the human schedule; confirm the cron row header
- Size: S
- Files: internal/tui/transcript/tool_more.go
- Depends on: none
- Owner decision: none

##### Bundle tools not offered
- IDs: none; knowledge: 03-tools.md: "Other tools in the bundle"
- Claude Code: LSP, REPL, RemoteTrigger, SubagentHandback exist in the bundle (gating not checked)
- sxh now: absent
- Work: first check their default gating on the third-party path; implement those that are on
- Size: M (unknown)
- Files: internal/tools/builtin
- Depends on: none
- Owner decision: none

##### BASH_DEFAULT_TIMEOUT_MS / BASH_MAX_TIMEOUT_MS
- IDs: none; knowledge: 03-tools.md: "Bash default timeout 120000 ms"
- Claude Code: the two env vars set the defaults
- sxh now: only tools.shell_timeout / tools.shell_max_timeout (internal/config/shell.go); envx has no alias
- Work: read the env vars (and SXH_ aliases) as the settings' env defaults
- Size: S
- Files: internal/envx/envx.go, internal/config/shell.go
- Depends on: none
- Owner decision: none
