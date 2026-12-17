# Owner instructions and their status

Every instruction the project owner gives is recorded here and tracked
until it is done (owner instruction, 2026-12-12; rule in `CLAUDE.md` and
`AGENTS.md`, "Owner instructions"). This file says what was asked and
where it stands. `ANSWERS.md` keeps the conversation, `PROGRESS.md` the
work log, `docs/tui/plan.md` the decisions, and
`docs/tui/traceability.md` the product requirements (AREA-NN IDs).

**Status values:** `standing` (a rule that always applies), `open`, `in
progress`, `done` (with the commit, release or file that shows it),
`superseded` (by the entry named).

**Adding an entry:** the newest first in its table, with the next free
`OWN-NNN` number. Quote the owner's words, or restate them briefly. Update
the status in the same commit as the work that changes it.

## Instructions (one-off work)

| ID | Date | Instruction | Status | Where |
|---|---|---|---|---|
| OWN-076 | 2026-12-17 | Owner answers: phase-3 follow-up on the daemon's session-creation writes (writes stay immediate); chroma vendoring stays out (PERF-BOOT-09 n.a.); perf workflow manual only (no nightly); parity checks now: Claude Code 2.1.346 → 2.1.351 diff and side-by-side harness re-run, then fixes. | in progress | `worktree-agent-p3-dmn`, `-cc351-diff`, `-harness351` |
| OWN-075 | 2026-12-17 | Phase 3 of the overhaul, the last (owner: "YES START NOW"): one-shot start (`session.open`), pushed derived state, nightly perf workflow. Targets: prompt ≤ 0.5 s warm, ≤ 1.0 s autostart; ≤ 3 non-delta requests per turn and at start-up. | done (v0.1.99) | `worktree-agent-p3-{boot,wire,guard,dmn}` |
| OWN-074 | 2026-12-16 | Phase 2 of the overhaul (OWN-073: "Continue with Phase 2 after you're done with Phase 1"). Decisions under the owner's away rule: O-TUI-1 app-side dirty flag (no Claude Code equivalent; plan's recommendation, no dependency change); the TUI rendering part (PERF-TUI-13, -14, -16..18) starts while P1-STATE2 finishes because it touches only internal/tui. | done (v0.1.98) | `worktree-agent-p2-{tui,wire,hist}` |
| OWN-073 | 2026-12-16 | "I am going to sleep, don't ask me any questions. When in doubt, see what claude code does and follow it. You should make decisions also to improve performance. If the two are in conflict, choose to follow claude code." Then: "Continue with Phase 2 after you're done with Phase 1. Write summaries saved as markdown so i can review them when i wake up." | in progress: phase 1 merging, phase 2 next; summary in docs/perf/results/SUMMARY.md | integration owner |
| OWN-072 | 2026-12-16 | "Implement Phase 1 entirely." (docs/perf/overhaul-plan.md phase 1). Owner decision O-DMN-1: **keep every write immediate** — no batched durable writes (PERF-DMN-13 dropped) and no debounced homestore mirror (PERF-DMN-14 keeps per-step syncs but hashes only appended messages). | done (v0.1.97) | `worktree-agent-p1-{state,state2,ws,wire,tui,boot,stalelabel}` |
| OWN-071 | 2026-12-16 | "Can you please start the overhaul implementations?" (docs/perf/overhaul-plan.md). Phase 0 first: streams P0-TUI, P0-DMN, P0-WIRE, P0-BOOT. O-TUI-2 (dev-only profiling switches) taken as recommended (integration owner default, owner may override). PERF-BOOT-09 (vendored chroma copy, ~18 ms init) left out by the owner. Context figures refresh per model call (owner). | done (phase 0, v0.1.96); phases 1-3 await | `worktree-agent-p0-{tui,dmn,wire,boot}` |
| OWN-070 | 2026-12-16 | "Study the `sxh` repository thoroughly and write PRDs to greatly increase its performance, right now it is feeling very laggy." Owner (same day): "The end goal of these PRDs is to eventually devise a plan for an overhaul or refactor to make sxh run faster." Owner decisions (2026-12-16): D1 resume loads the recent part of the history and pages older items in on scroll (scrollback, ctrl+o and /export stay complete), and decoding is made faster too; D2 merge streamed deltas, never drop them (indices may skip, documented); D3 parallel requests per connection, ordered per session; D4 `-p`'s 2 s wait: check Claude Code live first and match it. | done (study and PRDs); implementation awaits the owner | docs/perf/README.md, prd-01..06, overhaul-plan.md; studies docs/perf/research/ |
| OWN-069 | 2026-12-15 | "Why is there a blank line? is this consistent with claude code?" (a blank row between a submitted prompt and `⎿  1 skill available`). Not consistent: Claude Code 2.1.337/2.1.341 hang `⎿  N skills available` / `⎿  N agent types available` directly under the prompt. Fix sxh. | done | v0.1.95 (merge 59a9769b) |
| OWN-068 | 2026-12-15 | Code Mode subagent framing: the "[Code Mode — what they were answering]" block, whose layout Claude Code's code does not show. Owner: "Build a best guess" (marked as inferred). | done | v0.1.95; merge of `worktree-agent-cmanswering` (7b34e214) |
| OWN-067 | 2026-12-15 | Owner accepted: "start a study of Code Mode, followed by an implementation in sxh. The study would cover how it's switched on, how the REPL tool works, how permissions and hooks apply inside scripts, and how the terminal shows it." (Claude Code 2.1.346's experimental Code Mode.) | done | v0.1.94 (merge ec2031ad); study merged b29729dd (docs/cc-parity/code-mode-2.1.346.md); Owner confirmed (2026-12-15, asked after v0.1.94 was built): O1 any model (no model-family gate); O2 drop gateway/account/HIPAA/native-build refusals, keep a goja engine self-check; O3 per-session switch in the daemon, no restart; O4 both lanes (waiting and background) in this wave; O5 goja; O6 desktop/SDK/OTel parts not applicable; O7 Claude Code's exact wording where known, sxh's own text from the fragments and d.ts elsewhere. Deviations go in docs/differences-from-cc.md. Implementation: `worktree-agent-codemode` |
| OWN-066 | 2026-12-15 | "It doesn't make much sense to seek approval for using skills"; "Fundamentally, I want it to be aligned with Claude Code." Running a skill's script (`SK=~/.sxh/skills/x && node $SK/...`) asked as a possible API-key read, in every mode. Fix that false alarm, then align approvals and protected paths with Claude Code 2.1.346 (from the OWN-065 study, R1–R10). Owner decisions 2026-12-15: AUTH-08 stored API keys "Match Claude Code fully" (reads are ordinary outside reads in every mode); daemon state file-history, sessions, ~/.sxh.json "Match Claude Code" (ask like protected writes; bypass writes). | done | v0.1.93 (merge 051bcf5a) |
| OWN-065 | 2026-12-15 | "sxh asks for approvals when the agent accesses protected directories, e.g. `~/.sxh`; is this Claude Code behaviour too?" Study and compare with Claude Code 2.1.346. | done (study) | docs/cc-parity/protected-paths-2.1.346.md (merge 21498c0d) |
| OWN-064 | 2026-12-15 | "You sure Claude Code does this?": the skill watcher folders. sxh watches managed, parent and nested folders that Claude Code does not. Owner to choose: match exactly or record the difference. Also: Claude Code's main-checkout fallback for `.claude/skills` in a git worktree, which sxh likely lacks. Owner: match Claude Code exactly and release. | done | v0.1.92 (merge c9e82223) |
| OWN-063 | 2026-12-15 | Fix: a user or project skill shows in `/skills` but is missing from the `/` command menu. Refresh the menu live, as Claude Code does. | done | v0.1.91 (9646a389) |
| OWN-062 | 2026-12-14 | /config "Always deliver in this session": Claude Code's rule, listed only while "Messages from your other sessions" is at its default. | done | config346 (8532690e) |
| OWN-061 | 2026-12-14 | A `/reload-plugins` held back to protect the prompt cache changes nothing until it is released, as Claude Code does (sxh applied skills, commands, agents and hooks at once). | done | W3-E (b6a4f65e) |
| OWN-060 | 2026-12-14 | `/config` deviates from Claude Code: fix it. Compare sxh's /config with Claude Code 2.1.346 live, row by row, and fix every difference that is not a recorded owner decision. | done | config346 (8532690e) |
| OWN-059 | 2026-12-13 | Plugin agent files: cache each session's plugin agent definitions as read at start-up until `/reload-plugins`, as Claude Code does (sxh re-read plugin folders every 3 s). | done | W3-D (b67764a3) |
| OWN-058 | 2026-12-13 | MCP event cursor file: keep sxh's choices (`<data dir>/mcp-event-cursors.json`, 4 KiB per cursor, 256 KiB per file); recorded as sxh's own in differences-from-cc.md. | done | W2-A |
| OWN-057 | 2026-12-13 | The auto-compact raise keeps its load measure in memory; after a daemon restart it is known again at the next model call. | done | W2-B |
| OWN-056 | 2026-12-13 | `autoCompactRaisedForLoad` is honoured only in print/SDK (non-interactive) sessions, closer to Claude Code's gate; supersedes the every-session reading of OWN-051. | done | W2-B (1b7bc183), v0.1.89 |
| OWN-055 | 2026-12-13 | Plugin grant notice (OWN-047): leave it out. A second live probe of 2.1.346 never showed it (captures cc-2.1.346/plugin-grant); build it once Claude Code is seen showing it. | done | W2-D |
| OWN-054 | 2026-12-13 | Linear mode's flat dialogs keep digits 1-9 plus typed arrow keys for longer lists, as the full TUI and Claude Code. | done | docs/tui/linear-commands.md |
| OWN-053 | 2026-12-13 | Linear mode opens the editor as Claude Code's screen-reader mode does (`/keybindings`, editing from `/memory`): pause linear mode's input reader, run `$EDITOR`, resume after it exits. | done | gap wave 2 W2-C |
| OWN-052 | 2026-12-13 | IDE extension auto-install: install only when missing; recorded as a difference (Claude Code reinstalls an extension older than itself). | done | differences-from-cc.md |
| OWN-051 | 2026-12-13 | Honour `autoCompactRaisedForLoad` from `--settings` and flag settings, so the auto-compact raise and the `/context` "raised from N to M tokens" row can happen. | done | gap wave 2 |
| OWN-050 | 2026-12-13 | `sxh --bg` with an option Claude Code refuses: match Claude Code (`backgrounded · <id>`, exit 0, then a background session failed before start with the error). | done | gap wave 2 |
| OWN-049 | 2026-12-13 | McpEvents stays offered with every provider and on by default; recorded as a difference (Claude Code: Anthropic API only, off on Team/Enterprise). | done | differences-from-cc.md "MCP events" |
| OWN-048 | 2026-12-13 | Linear mode: bring the client slash commands over to linear mode one by one, as Claude Code's screen-reader mode has them all (P7 report). | done | gap wave 2 |
| OWN-047 | 2026-12-13 | Plugin grant notice (S346-20): one more interactive probe of 2.1.346, then build it as Claude Code shows it. | done | gap wave 2 |
| OWN-046 | 2026-12-13 | holdsTools (OWN-032): build Claude Code's early send while the held PostToolUse hook runs, dropping the reply when the hook adds context or blocks. | done | gap wave 2 |
| OWN-045 | 2026-12-13 | MCP skill version approval: build it as Claude Code (version hash, `Skill(name@sha256:…)` rules, the prompt and refusal texts, the load check). | done | gap wave 2 |
| OWN-044 | 2026-12-13 | `/plan` sidebar of Claude Code 2.1.346 (S346-09): mimic it, writing the plan to a plan file with a Start prompt, without plan mode. | done | worktree-agent-gw-p6 |
| OWN-043 | 2026-12-13 | Build Claude Code 2.1.346's McpEvents tool now (S346-06..08): the tool, the approval card, the notices and `disableMcpEvents`. | done | worktree-agent-gw-p1b |
| OWN-042 | 2026-12-13 | MCP channel permission relay: add an off switch, a setting off by default, as Claude Code's `tengu_harbor_permissions` gate (amends OWN-029). | done | worktree-agent-gw-p1b |
| OWN-041 | 2026-12-13 | Build `IS_DEMO` (demo-mode folder trust) and `TERMUX_*` (Termux runtime folders) as Claude Code (gap wave §3 q14, 16:34, 16:38). | in progress | worktree-agent-gw-p3 |
| OWN-040 | 2026-12-13 | Build `processWrapper` / `CLAUDE_CODE_PROCESS_WRAPPER`: prefix the daemon autostart and the processes it starts (gap wave §3 q13, 16:21). | in progress | worktree-agent-gw-p4 |
| OWN-039 | 2026-12-13 | `CLAUDE_CODE_PROJECT_DIR_NAME` is read from each session's environment (gap wave §3 q11, 02:47). | in progress | worktree-agent-gw-p4 |
| OWN-038 | 2026-12-13 | Build all of Claude Code's fleet and runner flags: `--hard-fail`, `--exec`/`-m`, `--routine`, `--nested-model-access`, `--nested-model-call-budget` (gap wave §3 q12, 09:137). | in progress | worktree-agent-gw-p8 |
| OWN-037 | 2026-12-13 | autoInstallIdeExtension installs the IDE extension as Claude Code when on (gap wave §3 q10, 01:103). | in progress | worktree-agent-gw-p8 |
| OWN-036 | 2026-12-13 | Generate the model-written `detail` of background sessions in state.json as Claude Code; no `spare` key is adapted (gap wave §3 q9, 06:220). | in progress | worktree-agent-gw-p4 |
| OWN-035 | 2026-12-13 | Build iTerm2 teammate panes as Claude Code (macOS; unit tests plus a manual check) (gap wave §3 q8, 06:160). | in progress | worktree-agent-gw-p4 |
| OWN-034 | 2026-12-13 | Linear mode is brought up to Claude Code's screen-reader mode: MCP forms, `/diff`, Ctrl+C clearing the line (gap wave §3 q7, D345-29). | in progress | worktree-agent-gw-p7 |
| OWN-033 | 2026-12-13 | Port Claude Code's gated-off bundled skills (commit, pr, explain-usage, setup-claude, eval-builder), off by default with the same switch (gap wave §3 q6). | done | worktree-agent-gw-p2 |
| OWN-032 | 2026-12-13 | `holdsTools` is honoured for Anthropic's official security-guidance plugin only, as Claude Code (gap wave §3 q5, 05:119). | in progress | worktree-agent-gw-p2 |
| OWN-031 | 2026-12-13 | Through an LLM gateway, send `metadata.user_id` with `cc_entrypoint` as Claude Code, honouring `CLAUDE_CODE_ATTRIBUTION_HEADER=0`; the 2026-12-10 rule for api.anthropic.com is unchanged (gap wave §3 q1, D346-03). | in progress | worktree-agent-gw-p3 |
| OWN-030 | 2026-12-13 | Auto mode sends the afk-mode beta header and the `safeguards` field, as Claude Code (gap wave §3 q15). | in progress | worktree-agent-gw-p3 |
| OWN-029 | 2026-12-13 | MCP channel permission relay: follow Claude Code; a server that declares the capability may answer permission prompts (gap wave §3 q2, 08:13). | in progress | worktree-agent-gw-p1 |
| OWN-028 | 2026-12-13 | Auto-mode classifier: follow Claude Code; a go-ahead saved in auto memory can authorize, after a live probe (gap wave §3 q4, D345-33). | in progress | worktree-agent-gw-p5 |
| OWN-027 | 2026-12-13 | Hook approvals in auto mode: follow Claude Code 2.1.345; only skill, command and agent hooks lose "allow" (gap wave §3 q3, D345-36). | in progress | worktree-agent-gw-p5 |
| OWN-026 | 2026-12-13 | Backfill the ~164 earlier ANSWERS.md instructions into REQUIREMENTS.md? "Skip": track only instructions from 2026-12-12 on. | done | OWN-002 closed by this decision |
| OWN-025 | 2026-12-13 | Start the deferred gap-closing wave now, after v0.1.87: re-measure against 2.1.346, then parallel Fable agents by area, merging and releasing as each lands. | in progress | supersedes the deferral in OWN-017 |
| OWN-024 | 2026-12-13 | Keep the 13 old worktrees whose branches are not merged into dev (do not delete them). | done | listed in PROGRESS.md; OWN-R15 unchanged |
| OWN-023 | 2026-12-13 | Keep sxh's 300000-tracked-file limit on bashEditDiff (terminal Claude Code has none); a deliberate difference. | done | docs/differences-from-cc.md "bashEditDiff on very large repositories"; 03-tools.md status deliberate |
| OWN-022 | 2026-12-13 | "Complete the 4 follow ups from the ports." (salvaged-worktrees.md "Port status": the other per-turn attachments under CLAUDE_CODE_DISABLE_ATTACHMENTS; a tests/tui scenario for the P2 cancel rewind; teammate plan rows with the daemon's teammate plan submission; bashEditDiff `shared` and `skipped` set by the daemon) | done | all four merged: 1 and 4 in 855a68aa (fu-daemon), 2 and 3 in the fu-team merge. Found on the way: plain team mail drawn with the raw `<teammate-message>` tag, on worktree-agent-teammail. Open for the owner: the 300000-tracked-file limit of bashEditDiff (03-tools.md "partial") |
| OWN-021 | 2026-12-12 | "Add to the rule that ONLY worktree changes that have been pushed and merged into remote dev branch then the worktree can be deleted." | done | OWN-R15 reworded in CLAUDE.md/AGENTS.md |
| OWN-020 | 2026-12-12 | "One way to look at the diffs fast between different claude code is to look at its official changelogs." | done | method in KNOWLEDGE.md "Start with the official changelog"; verbatim excerpt `docs/cc-parity/changelog/`; used for `diff-2.1.341-2.1.346.md` |
| OWN-019 | 2026-12-12 | Plan result rows say "sxh's plan" (Approved sxh's plan / Rejected sxh's plan: / Interrupted · no decision saved on sxh's plan:). | done | P1 merged (58109ed2): `Approved sxh's plan`, `Rejected sxh's plan:`, `Interrupted · no decision saved on sxh's plan:` |
| OWN-018 | 2026-12-12 | LSP: mark not applicable (no LSP client or tool in sxh). | done | EXT-23 n.a.; differences-from-cc.md "LSP code intelligence" |
| OWN-017 | 2026-12-12 | Re-measure and close the remaining partial and gap items: "Not now". Finish the work in flight and release first. | superseded | by OWN-025 (start the wave now) |
| OWN-016 | 2026-12-12 | "How far are we on complete claude code parity?" | done | ANSWERS.md 2026-12-12 (requirements 98.3 %, facts about 86 % settled; target five releases behind) |
| OWN-015 | 2026-12-12 | Move the parity target from Claude Code 2.1.341 to 2.1.346 now; the diff and the fixes follow. | in progress | target moved in KNOWLEDGE.md; changelog triage done (`diff-2.1.341-2.1.346.md`, 77 items apply wholly or in part, 1 to check); bundle confirmation, bundle string diff and fixes to follow |
| OWN-014 | 2026-12-12 | (from OWN-011) Port the wanted, still-missing work found in the old worktrees: P1–P10 in `docs/cc-parity/knowledge/salvaged-worktrees.md` "Decisions". | done | all of P1–P10 merged: daemon half f4b2d1fe, TUI half 58109ed2. Open follow-ups, tracked in salvaged-worktrees.md "Port status": the other attachments under CLAUDE_CODE_DISABLE_ATTACHMENTS, a P2 e2e scenario, teammate plan rows, bashEditDiff shared/skipped from the daemon |
| OWN-013 | 2026-12-12 | "Add a standing rule to always clean stale worktrees." | done | rule OWN-R15, tightened by OWN-021; cleanup applied at every merge (PROGRESS.md) |
| OWN-012 | 2026-12-12 | "Whatever instructions I give, they must all be recorded in REQUIREMENTS.md and tracked." | done | this file; rule OWN-R14 |
| OWN-011 | 2026-12-12 | "Are all the dead subagents in the worktrees saved their findings or research on claude code in the repository?" Check the old agent worktrees and recover findings that were never recorded. | done | merged 11bd8ad8: all 13 preserved on their branches, 34 Claude Code facts added; decisions in `salvaged-worktrees.md`; ports are OWN-014 |
| OWN-010 | 2026-12-12 | "Have you noted down your research on claude code?" Record this session's Claude Code probe (mid-input `/` menu) in the repository. | done | `docs/cc-parity/captures/cc-2.1.341/midinput-slash/`, `docs/cc-parity/knowledge/14-tui.md` |
| OWN-009 | 2026-12-12 | Add to CLAUDE.md and AGENTS.md: always write down findings and research about Claude Code in the repository. | done | a8bd5013; rule OWN-R13 |
| OWN-008 | 2026-12-12 | In Claude Code, a `/` command later in the input (`/goal … /usage`) still opens the command picker; sxh does not. Verify, then align sxh with Claude Code. | done | verified live on 2.1.341 (captures `midinput-slash/`); fixed and merged in 985b359d (COMP-15) |
| OWN-007 | 2026-12-12 | Record `sxh config` as a marked deviation from Claude Code, which has no `claude config`. | done | plan.md D22; `differences-from-cc.md` §4d, `cc-parity/cli-flags.md`, `configuration.md`, `cli.md`; "(sxh only)" in help; parity tests; merged in c77a91e9 |
| OWN-006 | 2026-12-12 | Study how sxh can make configuration easier to manage: `sxh config set …`, good guides in `docs/`, `sxh config init` writing a detailed `~/.sxh/settings.json`. | done | study `docs/tui/research/config-management.md`; `sxh config` (12 verbs, `init` writes `~/.sxh/settings.json` and `settings.example.jsonc`) and guides merged in c77a91e9; ships in v0.1.86 |
| OWN-005 | 2026-12-12 | Pick up and finish the work where `released-0.1.85.txt` left off. | done | v0.1.85 had been released and nothing was in flight; the leftover 3F-c commit was pushed to dev (723c52e4) |
| OWN-004 | 2026-12-11 | Small terminals: "follow Claude Code" (no minimum terminal size, TERM-11). | done | v0.1.85 |
| OWN-003 | 2026-12-10 | Parity target is Claude Code 2.1.341. | done | `docs/cc-parity/diff-2.1.339-2.1.341.md` |
| OWN-002 | before 2026-12-12 | Earlier one-off instructions, answered in `ANSWERS.md` (164 entries from 2026-12-03 on), not yet copied here one by one. | done | closed by owner decision OWN-026 (skip the backfill) |

## Standing rules

Each is written out in `CLAUDE.md`/`AGENTS.md` (or the file named);
this table tracks that they exist and are followed.

| ID | Date | Rule | Where it is written |
|---|---|---|---|
| OWN-R15 | 2026-12-12 | Always clean stale worktrees. A worktree may be deleted ONLY when all its changes are pushed and merged into remote `dev` (`git merge-base --is-ancestor <branch> origin/dev`), it is clean and its findings are recorded; dropped or unmerged work keeps its worktree. | CLAUDE.md/AGENTS.md "Git and worktrees" |
| OWN-R14 | 2026-12-12 | Record every owner instruction in REQUIREMENTS.md and track it until done. | CLAUDE.md/AGENTS.md "Owner instructions" |
| OWN-R13 | 2026-12-12 | Always write down Claude Code findings and research in the repository; every brief repeats it; no merge until a branch's findings are recorded. | CLAUDE.md/AGENTS.md "Claude Code findings and research" |
| OWN-R12 | 2026-12-11 | Agents record everything they find (knowledge base, commands audit, captures with notes). | agent briefs; now part of OWN-R13 |
| OWN-R11 | 2026-12-10 | Scrub captures (home path, host name, keys, e-mail; same-length placeholders) before merging. | CLAUDE.md/AGENTS.md "Claude Code findings and research" |
| OWN-R10 | 2026-12-09 | Release order: push main, wait for its `ci` to pass, then tag; keep main quiet meanwhile; a failed release deletes the tag and retags the same version. | CLAUDE.md/AGENTS.md "Git and worktrees" |
| OWN-R9 | 2026-12-09 | `dev` is the integration owner's backup branch: push every integration commit there at once. | CLAUDE.md/AGENTS.md |
| OWN-R8 | 2026-12-09 | The full suite runs once, in `ci` on main; no local re-runs, no `ci` on agent branches. A passing CI means sxh is production ready. | CLAUDE.md/AGENTS.md "Acceptance checks" |
| OWN-R7 | 2026-12-07 | Implementers test only what they changed, and finish the job (no "left different" list except owner decisions). | CLAUDE.md/AGENTS.md "Acceptance checks" |
| OWN-R6 | 2026-12-06 | Every agent commits and pushes often (every logical step, at least every ~15 minutes); never force-push. | CLAUDE.md/AGENTS.md "Git and worktrees" |
| OWN-R5 | 2026-12-03 | Every answer to the owner also goes in ANSWERS.md. | CLAUDE.md/AGENTS.md "Answers to the owner" |
| OWN-R4 | 2026-12-02 | Implementation agents run on Fable; on a Fable rate limit, relaunch on Opus 5.5 in the same worktree. | CLAUDE.md/AGENTS.md "Implementation agents" |
| OWN-R3 | — | Parallel work in git worktrees, one branch per implementer; only the integration owner merges into main, bumps the version, tags and checks the release. | CLAUDE.md/AGENTS.md "Git and worktrees" |
| OWN-R2 | — | PROGRESS.md is the running progress log, updated at every merge or milestone. | CLAUDE.md/AGENTS.md "Progress log" |
| OWN-R1 | — (target 2.1.346 since 2026-12-12) | Follow Claude Code; deliberate differences are owner decisions listed in `docs/differences-from-cc.md`. | `docs/cc-parity/KNOWLEDGE.md`, `docs/differences-from-cc.md` |
