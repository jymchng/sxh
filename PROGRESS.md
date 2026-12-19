# sxh-tui progress log

Running log of the sxh-tui build (Claude Code parity terminal client for sxh).
Newest entry first. Plan and ownership: `docs/tui/plan.md`. Requirement status:
`docs/tui/traceability.md`. Working rules: `AGENTS.md` / `CLAUDE.md`.

## 2026-12-19 09:51 CET — Handoff note for future agents: WebSearch engines, v0.1.108 release in progress

Read this before touching WebSearch, the daemon's stop path, or the v0.1.108 release.

- **State when written:**
  - v0.1.108 is NOT tagged yet.
  - The first `ci` run on main (50459026221, release commit eacf81ef1) failed on two pre-existing flakes, both now fixed at their cause (below).
  - `main` and `dev` are at f2929f9c1, and `ci` run 50467254722 is checking it.
  - Next steps:
    1. If that run passes, tag `v0.1.108` on f2929f9c1 (`git tag v0.1.108 f2929f9c1 && git push origin v0.1.108`).
    2. Check that release.yml publishes the release.
    3. Push this PROGRESS/ANSWERS to main after the tag.
    4. Remove the worktree `.claude/worktrees/searxng-study` (branch `study/searxng-web-search`, fully merged into origin/dev).
  - If that run fails, fix the cause on main and tag the same version on the fixed commit.
- **What the WebSearch work is** (OWN-081..088, PR #14):
  - Where the code is:
    - `internal/web/searchapi.go`: HTTPSearcher, the brave/tavily/searxng `Presets`, CommandSearcher, MCPSearcher, LinksIn.
    - `internal/config/web.go`: settings types and validation, `ParseJSONPath`, `EnvRefs`.
    - `internal/application/web.go`: picks the backend; refill rate (`refillRate`, `interactive`); scrub registration.
    - `internal/extensions/module/mcp_calls.go`: `CallSessionMCPTool`, the bridge for the `mcp` backend, behind `application.MCPToolCaller`.
    - `internal/web/tools.go`: `Budget`, a leaky bucket as in Claude Code 2.1.337.
  - User docs: `docs/daemon-settings.md#web`. Requirements: TOOL-123..127.
  - The backends are a deliberate difference from Claude Code (OWN-088, `docs/differences-from-cc.md`). Claude Code has no search-engine setting; its route to a custom engine is an MCP tool plus `permissions.deny ["WebSearch"]`.
  - Study and Claude Code facts: `docs/cc-parity/web-search-searxng.md`, `docs/cc-parity/knowledge/03-tools.md`.
  - Things that trip people up:
    - The `daemon` block is read only at daemon start (`sxh daemon restart` after editing it). The settings `env` block is read again by each session.
    - `${NAME}` keys from `env` reach the model's Bash commands unless `SXH_SUBPROCESS_ENV_SCRUB` is set; they are now registered for the scrub.
    - Test harnesses built with `NoRegisteredModules` (internal/extensions/module) must add `&application.WebModule{}` themselves, and need a client attached as `approver` to answer the WebSearch prompt (see `websearch_mcp_e2e_test.go`).
  - The owner's `~/.sxh/settings.json` uses the `searxng` preset with the Bearer token in `env.SXH_SEARXNG_API_KEY` (file mode 600, backup in `~/.sxh/backups/`). Never copy that token into the repository.
- **Flake 1, `TestStopHandlesQueuedJobs`** (race job; fixed in de4e3a4d6, `internal/workers/manager.go`):
  - `Stop` cancels handles in map order. A running job cancelled first freed its slot, and the queued job got the slot before its own cancel landed, so it ran with a live context.
  - A job that gets its slot after `Stop` began now cancels itself first.
- **Flake 2, `TestHubDaemonStopReadsStoppedLikeClaudeCode`** (coverage job; fixed in f2929f9c1, `internal/application/daemon.go`):
  - Cause: the executions' context (`execCtx`) derived from the daemon's signal context. SIGTERM cancelled running turns before `Close` called `Shutdown()`, so `reportTurnEnd` recorded CANCELLED instead of INTERRUPTED with "daemon shutdown", and the hub showed the row as Working or cancelled instead of stopped.
  - Fix: `execCtx` now uses `context.WithoutCancel(ctx)`, so only `Close` cancels executions, with its cause (stop or handover). Test: `TestSignalLeavesExecutionsToClose`.
  - c2b42cf8c (v0.1.107) had only covered a lost end report; this was the remaining cause.
  - How it was found, for the next flake of this kind:
    - It failed about once in 50 runs, only under load: five parallel loops of a `-coverpkg` test binary.
    - A `t.Cleanup` that dumps `turn.list` and `session.overview` only when the test failed (the timing stays untouched) showed the turn CANCELLED.
    - Temporary `DEBUGCANCEL` logging in `turnCancel` and `reportTurnEnd` showed `cause="terminated signal received" shutdown=false`.
    - Ruled out on the way: a lost end report, stale primes or the hub feed (rows always come from `session.overview` polls, at least every 10 s), terminate and detach paths, `ErrInterrupted`.
  - After the fix: 180 runs under the same load passed.

## 2026-12-19 08:20 CET — WebSearch any search engine merged (v0.1.108)

- Landed: study/searxng-web-search, PR #14 (merge 9f41967ca), done by the integration owner at the owner's request (OWN-081..088):
  - WebSearch backends `http` (any JSON API from settings: URL/body templates, `${NAME}` headers, result paths, site filter), `command` (a helper program, daemon settings only) and `mcp` (a tool of the session's MCP server). `brave`, `tavily` and `searxng` are now presets of `http`, with unchanged requests and errors. A deliberate difference from Claude Code (OWN-088, docs/differences-from-cc.md).
  - Claude Code's refill budget: about 100 searches an hour come back in an interactive session (`SXH_WEB_SEARCH_REFILLS_PER_HOUR`, `web.search.refills_per_hour`).
  - `US-only.` is left out unless Anthropic's search runs.
  - The web-search keys are now in the subprocess scrub.
  - Requirements TOOL-123..127.
- Study: docs/cc-parity/web-search-searxng.md (the owner's SearXNG instance, Claude Code 2.1.353 WebSearch); knowledge in docs/cc-parity/knowledge/03-tools.md.
- Owner setup: ~/.sxh/settings.json searches the owner's SearXNG (Bearer token from `env`); live `sxh -p` searches pass through the preset and through a hand-written `http` description.
- Tests: gofmt, vet, build clean; internal/web, internal/config, internal/envx whole; application and extensions/module web/MCP tests, including the new TestWebSearchMCPBackend (real daemon and mcptest server).
- In flight: nothing of this owner; other worktrees untouched.

## 2026-12-19 05:35 CET — v0.1.107 tagged (ci 50443033562)

- ci on main failed twice before passing, both on flakes unrelated to the session id change, each fixed at its cause:
  - TestHubDaemonStopReadsStoppedLikeClaudeCode (ci 50436733739, ~1 in 15 locally under load): a stop could lose a worker's turn-end report; the turn stayed RUNNING and the next daemon resumed it as a crash. Close now interrupts leftover turns after the actors drain, except on a planned restart (c2b42cf8c, TestStopInterruptsLeftoverTurns).
  - TestContextCachedEqualsFresh (ci 50441160782, coverage job): a late watcher invalidation between two reads; one of up to three reads must hit (fbbf7d19a).
  - Earlier: TestOverviewIntentAndPrompt race (7e6e05b1b).
- Tag v0.1.107 on fbbf7d19a; release workflow 50444005516 succeeded: v0.1.107 published (10 assets).
- Knowledge: Claude Code 2.1.353 does not expand variables in ANTHROPIC_CUSTOM_HEADERS; its header helper gets no session id (42c9a995f).

## 2026-12-19 04:40 CET — Session id headers merged (v0.1.107)

- Landed: worktree-agent-sessid (8a6c917fb, c299c72e8, cd2821fd0), implemented by the integration owner itself at the owner's request: X-Claude-Code-Session-Id (not to api.anthropic.com), X-SXH-Session-Id and X-Session-Id on every model request (OWN-078, NET-31). Claude Code 2.1.353 captured live (docs/cc-parity/captures/cc-2.1.353/session-id).
- Also: main and dev had diverged (an ANSWERS.md commit pushed to main directly on 2026-12-19); merged back into dev (d17290470).
- Tests: internal/providers/..., internal/application (metadata, session env), tests/parity plain and agent runs; live sxh run against a recording stub (main, --continue, subagent).
- In flight: nothing of this owner; other worktrees (close351, sandbox, sdk2, sdk3, signedin) untouched.

## 2026-12-18 — Hub follow-up merged (v0.1.106)

- v0.1.105 released (ci 50314809637, first attempt).
- Landed: worktree-agent-hubfollow (respawn, background dispatch, stop, sandbox needs texts). The agent emptied the shared Go build cache during cleanup (slower builds only).
- Tests: whole changed packages, tests/parity, -race on application and runtime/agent, hub e2e pass.
- In flight: sdk2 (SDK protocol leftovers).

## 2026-12-18 — SDK control protocol merged (v0.1.105)

- v0.1.104 released (ci 50308059863; the first run failed on a hub test that read the job state too early, fixed).
- Landed: worktree-agent-sdkctl. 26 host request subtypes answered (mcp_call is claude.ai-internal), 5 of 30 capabilities listed; left as class a: send-now/requeue, lifecycle idle/wakeup, unanswered questions, SDK MCP list changes, rewind replaces restart, init hook promises, the merged user message after an interrupt.
- Tests: whole changed packages, tests/parity, -race on the SDK tests pass.
- In flight: hubfollow.

## 2026-12-18 — Agents hub groups fixed (v0.1.104)

- v0.1.103 released (ci 50294857806; the first run failed on an init field change from the signed-in probe, reverted for API keys).
- Landed: worktree-agent-hubstate (owner report: hub classification). Root cause: the overview ignored the job-state classifier.
- Tests: whole changed packages, tests/parity, hub/agents-view/clear e2e pass.
- In flight: sdkctl (SDK control protocol for -p). Next: hub follow-up (respawn a killed worker's turn; every hub dispatch a background session), as Claude Code.

## 2026-12-18 — Attribution, screens, races merged (v0.1.103)

- Landed on dev: worktree-agent-attrib, worktree-agent-screens, worktree-agent-races (with 2 signed-in Claude Code runs, of 10 allowed).
- Owner decisions: keep sxh's logo and the word "sxh" in the auto-mode notice; build the SDK control protocol for -p.
- Tests: whole changed packages pass; -race on mods, hooks and server passes (one server test failed once under load average 30, passed twice re-run).
- In flight: hubstate (the agents hub's groups against Claude Code, owner report). Next: SDK control protocol; narrow b-attribution and b-product-adaptation; D347-44 design-sync, D347-15 revocation; full comparison re-run.

## 2026-12-18 — Side-by-side comparison fixes merged (v0.1.102)

- Landed on dev: worktree-agent-harness4 (comparison re-run and fixes), worktree-agent-aliases (model aliases, owner decision 2026-12-18), worktree-agent-classa (remaining class-a findings).
- Comparison against 2.1.351: class a 1,139 → 184 of 4,772 differences, 0 unclassified. Left in class a: a-attribution 151, a-tui 29, a-local-command-transcript 3, a-slash-print 1 (the last two after the aliases merge, to re-check).
- Owner decisions: model aliases added; SubagentHandback stays on (b-handback).
- Tests: whole changed packages pass; -race finds test-only races where several daemons in one process write package globals (render.Attached in internal/server/routes_mods.go and others); one fixed, the rest noted (CI's race job does not cover those packages).
- Open owner questions from classa: confirm the init's SDK capabilities and flag plugins against a logged-in Claude Code; claude-code-guide's fifth domain now that `sxh plugin eval` exists.

## 2026-12-17 — Claude Code 2.1.351 parity rounds 2 and 3 merged (v0.1.101)

- v0.1.100 released (ci 50098227236 on the third run after two test-only fixes; release 50100662635, 10 assets).
- Merged into dev: r2-gaps-a, r2-gaps-b, r2-probe-tui, r2-probe-dmn, r2-plugopts, r3-dmn, r3-tui, sendnowflake (+ auth login flag hidden as Claude Code). Every changed package's whole test run passes locally.
- Owner decisions: rm guard kept; @-mentioned PDFs named; plugin options added; plugin.json mcpServers probed and matched.
- Not observable offline: "[Tool call refused by user]" marker, auto-mode subagent card, sandbox probes (socat missing), managed-hook wording.
- Next: side-by-side comparison re-run against 2.1.351.

## 2026-12-17 — v0.1.99 released; Claude Code 2.1.351 parity merged (v0.1.100)

- v0.1.99 released (ci 50044328947, release 50046057533, 10 assets) after v099fix: Monitor hooks per daemon (TestSQLCountGuard), mods.list read after the stream is live (TestModsSamplesPane). Overhaul OWN-070 closed (phases 0–3, v0.1.96–v0.1.99).
- Merged into dev: cc351-wire, cc351-behav (+ print-mode /compact text fix), cc351-tui (+ server tests updated to 2.1.349's sleep). Tests of every changed package and the scenarios of each stream pass locally (pty; tmux by the agents).
- Owner decisions: cyber beta sent; title request repeated; Claude Code's auto-mode notice; trust dialog copied; Ctrl+] as Claude Code; stall by colour only (A11Y-04 exception); after-turn cards and MCP sign-in built from the bundle.
- Open: 22 gaps, 12 partial, 37 unchecked rows of 2.1.347–2.1.351; side-by-side re-run after v0.1.100.

## 2026-12-17 — OWN-075/076: phase 3 merged; Claude Code 2.1.351 parity started (v0.1.99)

- v0.1.98 released (phase 2) after three ci fixes at their cause: stophang (handover listener made blocking; bounded stop), sqlhook (marker rounds counted apart, budget 10 → 7; race hook budget 250 µs per owner), plus histslash on dev.
- Merged into dev: p3-guard (perf workflow, manual only per owner), p3-wire, p3-boot, p3-dmn, ctxflake (trust invalidation at once; schedule prune no longer bumps RowsGen), cc351-diff (record), harness351 (re-run; nine wire fixes), cc351-perm.
- Owner decisions: follow-up on daemon writes (found to be machine scheduling, not daemon work); chroma stays out; perf manual only; parity checks now; send the cyber-verification beta; send the title request twice; Claude Code's auto-mode notice.
- Running: cc351-wire (prompts and requests), cc351-behav (sleep, compaction, skills, hooks, /code-review, rewind, plugins).

## 2026-12-17 — OWN-074 overhaul phase 2 merged (v0.1.98)

- v0.1.97 (phase 1) released after two ci failures fixed at their cause (p1-cifix: memory hook path, stop during start; modsstatus: overtaken mods.list answer). Release run 49895398445, 10 assets.
- Merged into dev: worktree-agent-p2-wire, -p2-tui, -p2-hist.
- Decisions under the away rule (OWN-073): merged deltas for old clients too; first delta of a stream stays a full frame (turn id); O-TUI-1 app-side dirty flag; search in slices on the UI goroutine; linear resume from the last compaction (Claude Code classic renderer); search bar as Claude Code; page sizes 200 (scroll) and 1,000 (whole-history features).
- Next: phase 3 (start-up and session open) per docs/perf/.

## 2026-12-16 — OWN-072 overhaul phase 1 merged (v0.1.97); phase 2 started

- Merged into dev: worktree-agent-p1-boot, -p1-wire, -p1-state, -p1-tui, -p1-ws (migrations renumbered 0057/0058), -p1-stalelabel, -p1-state2.
- Owner decisions: O-DMN-1 keep every write immediate (PERF-DMN-13 dropped); stale label fixed as Claude Code; away rule OWN-073 (follow Claude Code, decide performance, Claude Code wins). Taken under it: file inputs of the cached preview keep their exact check rather than the fact cache's generation (could be stale for unwatchable files).
- Budgets met: session.context ≤ 5 ms and Enter→request ≤ 80 ms at 2,000 items; new item and tool output flat to 5,000 items; read behind another session's write ≤ 20 ms. Not met: time to the prompt (phase 3, session.open).
- Phase 2: P2-TUI running (O-TUI-1 app-side dirty flag); P2-WIRE and P2-HIST next. Summary for the owner: docs/perf/results/SUMMARY.md.

## 2026-12-16 — OWN-071 overhaul phase 0 merged (v0.1.96)

- Merged into dev: worktree-agent-p0-boot (without PERF-BOOT-09, left out by the owner), worktree-agent-p0-wire, worktree-agent-p0-dmn, worktree-agent-p0-tui, and two flake fixes found on the way: worktree-agent-modsflake (a late pane state reopened a closed mod pane) and worktree-agent-agentsflake (a monitor's queued end notice started a second subagent run).
- Results against the PRD budgets: docs/perf/results/phase0-{tui,wire,dmn,boot}.md. Met: one delta ≤ 1.5 ms flat to 2,000 items; read behind slow read ≤ 20 ms; SDK decode 1.0×; `-p` tail ≤ 0.1 s; idle daemon 0 statements/s. Not met (later phases): 30 statements per tool call (about 100; homestore sync PERF-DMN-14 and batched writes PERF-DMN-13), new item and tool output at 5,000 items (PERF-TUI-11/12), cold search at 5,000 items (PERF-TUI-17), time to prompt (PERF-BOOT-10/11), first-run migrations (consolidated schema), session.context ≤ 5 ms on long sessions (PERF-DMN-12).
- Owner decisions: PERF-BOOT-09 vendored chroma copy left out; context figures refresh per model call (PERF-WIRE-06); D3 protocol note added to docs/protocol.md § Framing.
- Traceability: section 1.26 PERF in docs/tui/research/requirements.md; scripts/gen-traceability.py accepts multi-part IDs.
- Checks: each merge ran gofmt, vet, build, the changed packages' tests and the related e2e scenarios; full suite in main's ci.

## 2026-12-16 — OWN-070 performance PRDs and overhaul plan written

- Merged the four studies (perf-wire 8a4c61d0, perf-startup dfd65b89, perf-tui, perf-daemon) into dev; their benchmarks run only with -bench and their e2e probes only with SXH_PERF=1. Worktrees removed.
- D4 checked live: Claude Code 2.1.346 `claude -p hi` exits 0.02–0.10 s after the answer with no background work (knowledge 15).
- Written: docs/perf/README.md (index, headline numbers, decisions D1–D4), PRD-01 TUI rendering, PRD-02 wire, PRD-03 daemon state, PRD-04 start-up, PRD-05 history paging, PRD-06 perf guards, overhaul-plan.md (phases 0–3 with streams, file ownership, risks, open decisions O-DMN-1, O-TUI-1, O-TUI-2, linear-mode resume).
- No product code changed. Next: owner go-ahead for phase 0.

## 2026-12-16 — OWN-070 performance study started

- Owner: sxh "is feeling very laggy"; study the repository and write PRDs to greatly increase its performance (OWN-070).
- In flight: four study agents (Opus 5.5; research agents), each measuring and writing docs/perf/research/<area>.md: `worktree-agent-perf-tui` (rendering, input latency, idle CPU), `-wire` (events, streaming, snapshots, round-trips), `-daemon` (SQLite, agent loop, hooks, extensions, watchers), `-startup` (launch, daemon boot, attach, resume, headless).
- Next: the integration owner writes the PRDs in docs/perf/ from the merged findings.

## 2026-12-15 — v0.1.95 released (OWN-068, OWN-069)

- main ci 49622595289 (e56bfe92) passed on its first attempt; tag v0.1.95; release run 49625709343 passed with 10 assets.

- Merged `worktree-agent-skillrowgap` (merge 59a9769b, OWN-069): skills and agent-types rows hang under the prompt as in Claude Code 2.1.341; stored `skills.announced`/`agents.announced` (feature `announced_rows`); resume replay fix (CONF-137); linear mode row. OWN-068 (merged earlier) is in this release too.
- Merge checks: gofmt, vet, build; tests of extensions/module, application, server, tui/app (-timeout 30m), tui/transcript, linear, state, domain/event, codemode; ARCH-01; e2e TestSkillsAvailableRowUnderThePrompt: all pass.
- Open (knowledge 14-tui.md): the model-fallback warning row is placed by the event sequence and can sort below later items; a skill added mid-turn shows under that turn's prompt (Claude Code: probably at that point of the turn). Not compared with a capture yet.

## 2026-12-15 — v0.1.94 released (OWN-067 Code Mode)

- First main ci (49605649782, fb2e90d6) failed in shard 1: TestConfigChangeSkillsSource wrote a skill before the skill watcher's first look (a test race from v0.1.92). Fixed in 0d25ae4e (the test writes again until the watcher reports); ci 49608620871 passed on its first attempt; tag v0.1.94 on 0d25ae4e; release run 49612510991 passed with 10 assets.
- Owner confirmed Code Mode decisions O1–O7. OWN-068 (subagent "what they were answering" block, inferred) merged into dev, ships in v0.1.95.
- In flight: OWN-069 (no blank row above `⎿  N skills available`), `worktree-agent-skillrowgap`.
- Cleanup: 86 merged local `worktree-agent-*` branches deleted; 11 unmerged, pushed branches kept.

## 2026-12-15 — OWN-067 Code Mode merged (v0.1.94)

- Merged `worktree-agent-codemode` (18 commits, merge ec2031ad, Opus 5.5 because Fable is rate-limited until Dec 19): CODEMODE-01..15. The switch and opt-in; the REPL tool on a goja VM per session; inner calls through the model's tool path with permissions and hooks under their own names; auto-mode script review; Code row in ctrl+o; background lane with Poll and /tasks; resume, fork and subagents; protocol `session.code_mode*` and feature `code_mode`.
- Agent's checks: changed-package unit tests (also -race for internal/codemode), every Code Mode e2e scenario on pty and on tmux (SXH_E2E_REQUIRE_TMUX=1), and a live run against localhost:4000 gpt-6-luna (TestLiveCodeMode: one script, Bash then Edit, inner Bash prompt, the Code row in ctrl+o).
- Integration checks: gofmt and vet clean, build passes; changed packages and ARCH-01 tests run at merge.
- Decisions O1–O7 are provisional integration-owner defaults (REQUIREMENTS OWN-067, docs/differences-from-cc.md "Code Mode"). Not done: the "[Code Mode — what they were answering]" block of a subagent's framing, whose layout Claude Code's code does not show.

## 2026-12-15 — OWN-067 Code Mode: study started

- The owner accepted a study of Claude Code 2.1.346's experimental Code Mode, then an implementation in sxh (OWN-067).
- In flight: research agent (Opus 5.5) on `worktree-agent-codemode-study`. Deliverables: docs/cc-parity/code-mode-2.1.346.md (switching on, REPL tool contract, permissions and hooks inside scripts, terminal rendering, sxh reuse map and plan), knowledge-base lines, live captures under docs/cc-parity/captures/cc-2.1.346/code-mode/.
- Implementation follows the study. Fable is rate-limited until Dec 19, so the implementation agent runs on Opus 5.5 (CLAUDE.md rule).

## 2026-12-15 — v0.1.93 released (OWN-066: approvals and protected paths as Claude Code)

- First main ci (49533738996, e24d87b8) failed: the permission goldens still showed the old Bash command box. They were regenerated in 6173e55d; ci 49536805035 passed on its first attempt; release run 49538959375 published all 10 files.

- Merged `worktree-agent-skillprompt` (11 commits, merge 051bcf5a). It implements R1–R10 of docs/cc-parity/protected-paths-2.1.346.md with the owner's decisions:
  - Claude Code's protected names, checked on every path component without case;
  - auto mode leaves protected writes to the classifier;
  - Claude Code's prompt texts, with no "High risk" label for protected writes;
  - the plan file and memory allowed in every mode, plus Claude Code's read exemptions;
  - file-history, sessions and ~/.sxh.json ask instead of being refused;
  - the AUTH-08 read guard removed (key files are ordinary outside reads; writes refused);
  - the sandbox list as Claude Code's.
  - The skill script false alarm is gone; its cases are kept as tests.
- Remaining documented differences: writes to the daemon's socket, runtime folder, pid, log, http.token, database, shell snapshots, session-env and procs stay refused (they have no Claude Code equivalent); the sandbox's empty `.sxh` mount; "High risk" kept for high-risk commands and critical removals.
- Merge checks: gofmt clean, build and vet pass. permissions, tui/dialogs, application (targeted), tui/app (targeted) and the pkg/client boundary tests pass. internal/runtimedir TestResolveFallsBackFromRootOwnedXDGRuntimeDir fails on this machine also before the merge (2465a589) and passed in ci for v0.1.92: local environment.

## 2026-12-15 — v0.1.92 (OWN-064 merged; OWN-065 study merged; OWN-066 in flight)

- Released v0.1.92. The first main ci (49525314517, c9c64d16) failed: TestSourceNamesHaveAliases (no SXH_ alias for CLAUDE_CODE_AUTOMOUNT_ROOTS) and TestSettingsMainThreadAgent (it wrote an agent after the folder was read; agents are now held as in Claude Code). Fixed in 2652b788; ci 49528343614 passed on its first attempt; release run 49530460879 published all 10 files.

- Merged `worktree-agent-skillwatch2` (merge c9e82223). It watches exactly Claude Code's skill, command and agent folders, adds the git worktree fallback and the project folder walk up to the git root or home, holds agents and output styles per workspace as Claude Code does, and makes agents follow `--project-config-root`.
- Merged `worktree-agent-protstudy` (docs only, 21498c0d): docs/cc-parity/protected-paths-2.1.346.md, with 12 differences and plan R1–R10.
- Owner decisions: align fully, including stored API keys (AUTH-08) and the daemon state files (OWN-066).
- In flight: `worktree-agent-skillprompt` (Opus 5.5; Fable limited until Dec 19) implements R1–R10, including the skill script false alarm.
- Merge checks: gofmt clean, build and vet pass. The changed tests pass: module, extensions, outputstyles, application, server, tui/app, pkg/client boundary, and e2e skill watch. internal/agents failed once after 566 s at load average 36 and passed on rerun in 97 s; CI will confirm.

## 2026-12-15 — v0.1.91 released (OWN-063: skills join the / menu live)

- main ci 49486262713 (1cc34e7e) passed on its first attempt; tagged v0.1.91; release run 49488209456 succeeded with all 10 files.

- Merged `worktree-agent-skillmenu` (5 commits, merge 9646a389) into dev. Fable hit its limit at once (resets Dec 19); the work ran on Opus 5.5.
- Daemon: new skill and command folder watcher (`internal/extensions/module/skills_watch.go`; fsnotify, poll fallback, 300 ms debounce, ConfigChange hooks with blocking honoured). It sends `extensions.reloaded` with reason `files_changed`, and `skills_activated` when a `paths:` skill joins. `paths:` skills stay out of the `/` menu until activated, as in Claude Code. Nested skill folders are withheld once the sandbox has been on (`nested_withheld`). New feature `skill_watch`.
- TUI: the `/` menu fetches `commands.list` again on `extensions.reloaded` and when `/skills` loads it. Older replies are dropped, and failed fetches are retried with backoff.
- Findings: docs/cc-parity/knowledge/07-skills-and-plugins.md, plus captures in docs/cc-parity/captures/cc-2.1.346/skill-watch/ (scrubbed, checked).
- Merge checks: gofmt clean, build and vet pass. The changed tests pass: module skill-watch tests, tui/app menu and skills tests, dialogs/skills, extensions, pkg/client boundary tests, and e2e TestSkillOnDiskJoinsTheMenu and TestReloadSkillsFillsTheMenu.
- Watch in ci: the agent saw TestMonitorHooksAsShell fail once (untouched area; it passed 8/8 on rerun) and a `-race` report at module.go:278 that predates this branch (73a3926d).
- Machine: /tmp (12 GB tmpfs) was full and the linker failed; builds now use GOTMPDIR in the job folder.

## 2026-12-14 — v0.1.90 released

- main ci, 4 runs:
  - 49230154065 (2b2db30c) failed: TestAsyncAgentStallWatchdog, and TestConfig346Keys on tmux (Esc sent with letters as one bare ESC).
  - 49232240645 (52387437) failed in the coverage gate: TestMcpEventsPushAndServerEnd (a pushed event woke the session; the input is now queued).
  - 49234195346 (91060806) failed in the coverage gate: TestAsyncAgentStallWatchdog (finishRun takes the fired mark before the test reads it).
  - 49237030894 (a69a2780) passed on attempt 1. All three faults were in tests, fixed at their cause.
- Tagged v0.1.90 on a69a2780 through scripts/release-gate.sh; release run 49238994496.

## 2026-12-14 — gap wave 3 and /config merged; v0.1.90 in main ci

- Merged into dev:
  - W3-A: code-review targets settled; CMD-44 bundled skills as 2.1.346.
  - W3-B: D346-11 changed-files notes; titles, auto memory, hook funnel and mods toast settled; plugin test report.
  - W3-C: open rows re-measured; lenient plugin agents; async hook rows; debug logs dir.
  - W3-D: thinking replay across restarts with Claude Code's probe; OWN-059.
  - W3-E: OWN-061 held reload.
  - config346: OWN-060 /config as 2.1.346; OWN-062.
- Checks, all pass:
  - gofmt; builds on Linux and darwin; `go vet ./...`; ARCH-01.
  - Every changed package; application, extensions/module, server, tui/app and history in full.
  - tests/parity; the tests/tui scenarios for linear, hub title, workflows and config.
  - `TestDaemonRestartCarriesKeys` failed once at load ~20 and passed twice alone.
  - New captures scrub-checked.
- Owner decisions OWN-059..062 recorded and done.
- Still open for parity: none of the rows re-measured by W3-C; the remaining differences are owner decisions (docs/differences-from-cc.md).

## 2026-12-13 21:50 — v0.1.89 released

- The first main ci run (49146234937, 7d28928d) failed TestSourceNamesHaveAliases:
  - the holdsTools gate variables had no SXH_ aliases;
  - the linear /focus text quoted CLAUDE_CODE_NO_FLICKER, which sxh does not read.
  Both were fixed in 11acef58.
- Main ci run 49147943236 passed on attempt 1. Tag v0.1.89 pushed; release run 49149474011 succeeded, and https://github.com/jymchng/sxh/releases/tag/v0.1.89 has 10 assets.
- Gap waves 1 and 2 are both released. Next step proposed to the owner: a re-measure pass over the ~27 open and unknown knowledge rows, then a small gap wave 3.

## 2026-12-13 20:45 — gap wave 2 merged; v0.1.89 in main ci

- Merged into dev: W2-C (OWN-048 slash commands in linear mode; OWN-053 editor; OWN-054), W2-A (OWN-045 MCP skill versions, x-mcp-header, cursor file), W2-B (OWN-046 early send, OWN-051/056 raise for load in print/SDK sessions, D346-12 matching), W2-D (OWN-050 failed --bg launches, 01:104 IDE selection, OWN-047/055 grant notice probed and left out). Only CHANGELOG conflicted.
- Checks on the merged tree all pass:
  - gofmt; build on Linux and darwin; `go vet ./...`; ARCH-01.
  - Unit packages: permissions, mcp, runtime/agent, history, tui/composer, dialogs, transcript, linear, plugins, settings, agents, homestore, tools.
  - Larger packages: extensions/module, application, server, cmd/sxh, internal/cli, tui/app.
  - tests/tui: linear, hub title, workflows.
  - New captures scrub-checked.
- Owner decisions OWN-053..058 recorded. The wave-2 worktrees are removed.
- v0.1.89 pushed to main; the tag waits for main ci.

## 2026-12-13 17:40 — v0.1.88 released

- Main ci passed on attempt 1: run 49132960209, commit 41cb23bd. The commit before it, ab13bdb4, had failed only TestAsyncAgentStallWatchdog: the module's real-time stall loop raced the test's own clock. The test now pauses that loop.
- Tag v0.1.88 pushed. Release run 49134587983 succeeded, and https://github.com/jymchng/sxh/releases/tag/v0.1.88 has 10 assets.
- Gap wave 2 (W2-A..D) still running on Opus 5.5.

## 2026-12-13 16:20 — main ci of v0.1.88 failed; fixed on dev

- Run 49125088400 (c58c5e6d) failed on attempt 1. Eight breakages came in with the merges:
  - account storage wired (STORE-13);
  - unclassified cc_entrypoint in the parity comparison;
  - an fd double close in a config test;
  - TestWheelProfile on macOS;
  - linear-mode Ctrl+C window across a submitted line;
  - the fake provider's title rule missing the 2.1.346 helper marker;
  - the /workflows e2e test waiting for the old footer;
  - the coverage gate (from the parity failure).
- All fixed on dev. Checked locally: sxhhome, application, config (-count=3), tui/app TestWheelProfile, the tests/parity subset, cmd/sxh Linear, and tests/tui for the three scenarios.
- main pushed again for a fresh ci run. The v0.1.88 tag waits for it.

## 2026-12-13 15:30 — gap wave merged; v0.1.88 in main ci; gap wave 2 started

- Landed on dev: gap-wave P1, P7, P3, P2, P4, P5, P6, P8, P1b and the 2.1.346 string diff. Conflicts in the shared docs were settled row by row: a row's better status wins, ties go to the package that owns it, traceability.json merged per field. In `internal/tui/composer/tui2_test.go` both tests are kept. In envx, `CLAUDE_CODE_DEBUG_LOGS_DIR` follows P8: a file path, despite the name.
- Checks on the merged tree:
  - gofmt clean; `go build ./...` and `GOOS=darwin go build ./...` OK; `go vet ./...` OK; ARCH-01 boundary tests OK.
  - composer, envx, settings/... and config OK. `internal/config` failed once on a "bad file descriptor" in the scratch GOTMPDIR, then passed.
- Release: v0.1.88 (commit c58c5e6d) pushed to main; ci run 49125088400 is running. The tag waits for it.
- Owner decisions OWN-045..052 recorded (REQUIREMENTS.md). OWN-049 and OWN-052 are recorded as differences.
- Gap wave 2 started on Opus 5.5 (Fable is out until Dec 19):
  - W2-A: OWN-045 MCP skill versions, x-mcp-header, the event cursor file;
  - W2-B: OWN-046 early send, OWN-051 compact raise, D346-12;
  - W2-C: OWN-048 linear-mode commands;
  - W2-D: OWN-050 --bg failed-before-start, 01:104 IDE selection, OWN-047 grant probe.
  Branches are `worktree-agent-gw2-{a,b,c,d}`.

## 2026-12-13 — OWN-022 port follow-ups

- **Merged** worktree-agent-fu-daemon (855a68aa):
  - `CLAUDE_CODE_DISABLE_ATTACHMENTS` gates the per-turn notices as Claude Code; simple mode sends none.
  - Bare mode uses Claude Code's bare system prompt.
  - bashEditDiff `skipped` and `shared` are set by the daemon.
  - Checks: runtime/agent, application, envx, server, settingskeys, tui/transcript, extensions/module, history and cmd/sxh pass.
- **Merged** worktree-agent-fu-team:
  - Teammate plan approval: `plan_approval_request`, the lead's review, the rows and panels, feature `team_plan_approval`.
  - Cancel-rewind scenarios in tests/tui.
  - Checks: permissions, teams, providers/fake, interactions, tui/hub, runtime/agent, application, agents, server and tui/app pass, plus the tests/tui scenarios TestScenarioScript*, TestTeammatePlanApproval, TestEsc*Prompt and TestPlan*.
- **In flight:** worktree-agent-teammail (Fable). Plain team mail is drawn with the raw `<teammate-message>` tag; draw every mail kind as Claude Code.
- **Merged** worktree-agent-teammail (9ea73d32 and the follow-up merge):
  - team mail drawn as Claude Code, with invisible characters spelled and ansi colours;
  - the daemon sends `task_assignment` and `teammate_terminated`;
  - teammates get the task tools;
  - SendMessage refuses protocol frames.
  - Checks: teams, tools/builtin, tui/hub, messaging, tasks, application, tests/parity, agents and server pass, plus tests/tui TestTeammatePlanApproval, TestTaskListPanel and TestTeam*.
- **Owner decisions** (OWN-023..026): keep the bashEditDiff limit (deliberate); keep the 13 old worktrees; start the gap wave after v0.1.87; skip the backfill.
- **Released v0.1.87** (main 437284b2, tag v0.1.87; release 49072226266, 10 assets).
  - Earlier ci attempts failed on a boundary violation (fixed with internal/peerframe) and on three test races (memory guard, cancel gate, midturn Esc on tmux), all fixed in the tests.
  - One tag was deleted unpublished after the gate refused a re-run.
- **Gap wave (OWN-025):**
  - Re-measure merged (e6998206).
  - Eight Fable package agents are in flight on worktree-agent-gw-p1..p8.
  - The owner's 15 decisions (OWN-027..041) were handed to them.
  - 09:30: all eight agents (and the P2/P4 sub-agents) stopped at the account's usage limit, with work pushed on every branch and uncommitted work in p2-guard, p2-plug, p3, p4, p4-b, p4-c, p6 and p7.
  - 10:35: relaunched on Fable (the limit had reset), one takeover agent per package on the same worktrees, with an addendum: rescue the uncommitted work first, no sub-agents, one test process at a time. P2 and P4 fold their sub-branches into gw-p2 and gw-p4.
  - §4 follow-ups done on dev (4f846847): stale differences-from-cc.md text, MEM-07, /model price labels recorded as an sxh addition; the print-mode unknown-model line went to P8. The 2.1.341→2.1.346 bundle string diff runs on worktree-agent-gw-strdiff (research agent).

## 2026-12-12 — sxh config (in flight)

- **Landed on dev:** 3F-c comment/docs commit (cherry-picked from worktree-agent-bg3f-c, 723c52e4); study `docs/tui/research/config-management.md` and plan.md D22 (CFG-18..23): an sxh-only `sxh config` command (path/init/get/set/unset/add/remove/list/keys/describe/edit/validate) over internal/settings, `init` writing a working ~/.sxh/settings.json and the annotated example from the binary. Marked deviation from Claude Code, which has no `claude config` (owner, 2026-12-12).
- **Rules added** (owner, 2026-12-12): record Claude Code findings in the repository (a8bd5013); REQUIREMENTS.md tracks every owner instruction (b47fa357); always clean stale worktrees (f30d86ea).
- **Mid-input "/" menu** verified against Claude Code 2.1.341 (captures midinput-slash, 3678658f): sxh v0.1.85 differs in 4 ways (COMP-15).
- **Worktrees:** 13 stale ones removed (audit12, buddy, bypassrace, diff346, keys, midturncmd, mods3, mods5, slashal, slashmid, slashmz, tasktools-rf, bg3f-c); 4 leftover tmux test servers of deleted worktrees stopped. 11 old worktrees are being salvaged.
- **Salvage merged** (11bd8ad8): the 13 old worktrees preserved on their branches, 34 Claude Code facts recovered, report `docs/cc-parity/knowledge/salvaged-worktrees.md`; decisions c9a3c61e (P1–P10 to port, drops recorded). Removed: a8f43, partd, salvage; a6874, ac64e, ccgaps, a7f64 and the two /tmp worktrees are unregistered and their local branches deleted, but their folders belong to other accounts (ai-slave3, root) and need `sudo rm -rf` by the owner. Kept until the ports land: a4d96, a7ddb, aad22, abe17, bg3f-b.
- **Merged** (2026-12-12 evening): worktree-agent-midslash (COMP-15, 985b359d; composer, app and the three slash-menu tui scenarios pass); worktree-agent-configcli (`sxh config`, c77a91e9; settings, configcli, cli, config, cmd/sxh, cmd/sxh-daemon, FirstRun, client boundary pass); worktree-agent-bg3f-c recorded as merged (no file changes).
- **Worktree rule tightened** (owner, OWN-021, 97bbafb5): a worktree is deleted only when its branch is an ancestor of origin/dev. Eight branches removed earlier today after a recorded drop are not merged, so their worktrees were recreated from the remote branches: agent-a8f4336a79dd1b01c, agent-partd, agent-a6874176a7a5e6ff6-kept, agent-ac64ec364cd4ec0a4-kept, agent-ccgaps-kept, agent-a7f64b7d0ae6dec58-kept, agent-gh-docs-kept, agent-private-installer-kept. They stay, with a4d96, a7ddb, aad22, abe17 and bg3f-b, until merged or the owner says otherwise. Removed and merged: midslash, configcli, salvage.
- **Merged:** worktree-agent-salvport-daemon (f4b2d1fe) and worktree-agent-salvport-tui (58109ed2); all salvage ports P1–P10 are in. Each merge passed gofmt, vet, linux and darwin builds, and the tests of its changed packages; the TUI merge also passed tests/tui TestToolApprovalAmend, TestRuleLoadedLine, TestPlan* and TestMidInputSlashMenu.
- **Released v0.1.86** (main 14f233bf, tag v0.1.86). The first ci run on main (49025270863) failed in shard 1/4 on a racy assertion in TestSubagentStartOnEveryStart; the test now checks the input's own agent_type (8/8 local runs pass). ci 49026611566 passed; release 49027741676 published 10 assets.
- **Kept worktrees** (branches not merged into origin/dev; OWN-R15): a4d96, a7ddb, aad22, abe17, bg3f-b, a8f43, partd, a6874-kept, ac64e-kept, ccgaps-kept, a7f64-kept, gh-docs-kept, private-installer-kept.
- **Open for the owner:** the deferred gap-closing wave (OWN-017); the follow-ups in salvaged-worktrees.md "Port status"; the OWN-002 backfill.

## 2026-12-11 — v0.1.85 (small terminals)

- **v0.1.84** released (tag at 14693fd8; ci passed on the first attempt; 10 assets).
- **v0.1.85 landed** (worktree-agent-slashal at 1abb4877), owner decision "follow Claude Code": no minimum terminal size (TERM-11). Main view, header, footer, permission prompt, startup trust dialog, /model, /export, /config, /resume and the agents view drawn as Claude Code 2.1.341 at heights 14..1 and widths down to about 13. New tests/tui TestSmallTerminal; capture docs/cc-parity/captures/cc-2.1.341/small.
- **Remaining difference** (in differences-from-cc.md): at 2 rows or fewer, and in the agents view, Claude Code's rows depend on the order of earlier resizes; sxh draws the first-shrink rows.
- **Tests:** format, vet, linux and darwin builds, internal/tui and cmd packages, and the related tests/tui scenarios pass.
- **Released:** v0.1.85 tagged at 1c51c176; 10 assets. The first ci (e7c22313) failed on TestSmallTerminal under tmux only: the focus-events notice adds a footer row, so the composer and the prompt sat one row higher than the test's fixed rows. sxh drew correctly; the test now finds them (1c51c176), and ci passed on the first attempt.
- **In flight:** nothing; both slash-command agents are finished.

## 2026-12-11 — v0.1.84

- **Landed** (branches worktree-agent-slashal and worktree-agent-slashmz, plus the bypassrace fix):
  - `/clear` as Claude Code 2.1.341 (CMD-110), with follow-ups: background shells fold into `Ran 1 shell command` (CMD-112), the prompt `❯` colour (CMD-113), one agents-view row.
  - The workspace trust prompt (CMD-111) and the `/cd` and `/add-dir` trust prompts (CMD-120); a folder trusted only through a parent no longer gets its own allow rules or added directories until trusted itself (CMD-121, feature `inherited_trust_rules`).
  - `/add-dir` loads skills, commands and agents of added folders (CMD-114..117, feature `add_dir_extensions`).
  - The agents view as Claude Code: header and its /model, /effort, /fast (HUB-10, HUB-16); footer and `?` grid (HUB-11); the "/" menu with all 80 entries checked live; Ctrl+X on the attached session stops, then removes without deleting, and `sxh --resume <id>` works (HUB-12, feature `overview_removed`).
  - MCP tool-list checks (CMD-107, CMD-108), /release-notes from the embedded CHANGELOG (CMD-109), the settings reload race fix.
- **Integration fix:** tests/tui TestHubMultilineDispatch waited for the old header text ("new worktree"); it now waits for "New sessions:" (2d0b610d).
- **Tests:** format, vet, linux and darwin builds, the changed packages and the related tests/tui scenarios pass. TestSessionMoveCdRules fails only when TMPDIR is under $HOME (the daemon shortens the path to `~`); it passes with a short /tmp path, as in CI.
- **Open, needs the owner:** below 12 rows sxh shows "Terminal too small" for the whole TUI (TERM-11), while Claude Code still draws the agents view at 8 rows. /login and /logout are refused in the agents view (account commands are owner decisions).

## 2026-12-11 — v0.1.82 and v0.1.83 released

- **v0.1.82** (tag at 45911382) contains:
  - /artifacts and /skill-doctor run mid-turn;
  - tools as Claude Code 2.1.341: unread edits (TOOL-118), truncated reads with count_tokens (TOOL-20), tool-result key order and `<tool_use_error>` (TOOL-119), the Shell line (TOOL-120);
  - soft line breaks (REND-29).
  
  ci first failed on a race in TestAutofixPRWatchesAndStops (the test changed CI state before the watcher's first poll). The test now waits for the poll.
- **v0.1.83** contains:
  - **API-key management** (AUTH-01..10):
    - `sxh auth set|status|remove`, with the Keychain or secret service, or a 0600 file;
    - restart passes keys on;
    - warnings in doctor, the TUI and /model.
    
    Four security reviews closed every finding: session-isolation guard (accident prevention, fails closed), Bash floor on the key files, salted ids, secret-tool from system folders, env refused over HTTP/WS, key bound to its origin, cross-origin redirects refused.
  - **Silence nudge** (TOOL-121) and **`-p` 3 s stdin wait** (HEAD-24).
  - **Ctrl+X Ctrl+S with slash commands** (COMP-41, 14 live cases), and the mid-turn class of every command re-checked.
  - **Slash commands a–l** (CMD-84..92) and **m–z** (CMD-93..106): every command compared live with Claude Code 2.1.341 and aligned. Records are in commands-audit.md §11–§13 and the knowledge base, with captures under docs/cc-parity/captures/cc-2.1.341/slash-a-l, slash-mz, sendnow-commands and midturn-commands.
  - **One ← opens the agents view** (HUB-01), and the `← for agents` hint follows Claude Code's 10 s rule.
- **In flight** (m–z agent): the MCP `"required": null` quirk, copied from Claude Code, and /release-notes as Claude Code, both owner decisions.
- **Tests:** format, vet and the linux and darwin builds pass, as do the changed packages and the related tests/tui scenarios. The full suite runs in ci.
  - Under load (average about 100), TestSendHeaderTimeout, TestRequestShapes (daemon "still starting" on stderr) and TestLiveQueueTakeBack failed and then passed when rerun.
  - The runtimedir and TestSessionMoveCdRules failures come from the long TMPDIR here.

## 2026-12-10 22:00 CET

**Landed:**
- **v0.1.79** (tag on 1be0bf69): mods areas 2–5 and the Claude Code 2.1.341 retarget. ci passed on the first attempt after the envx alias fix; released with 10 assets.
- **v0.1.80** (7565341d), pushed to main; ci is running, then the tag. It contains:
  - mods area 3's final work (b7c0a650): session.load at a branch or rewind point, plugin rows reaching the next request, the prompt box only for readers;
  - the background-hint fix (wlhint): `HintDeadline` looked only at drawn blocks, so a command started in the same Update never armed its 3 s hint. A product bug, older than v0.1.78; 20/20 runs pass on pty and tmux;
  - mods area 5: the caret as Claude Code 2.1.341 draws it (reverse cell, hidden cursor parked on it; plan A3 rewritten); hub placeholder and empty-state paragraph;
  - the env vars (owner decision): Claude Code's variables plus `SXH_VERSION` and `AI_AGENT=sxh_<v>_agent` for Bash, hooks, MCP stdio and statusLine (`session.child_env`); one stdio MCP process per session, stopped when the last client detaches or its connection drops (2 s grace); subagent hooks read the main session's id;
  - the retry notice (owner question): a permanent transcript row in Claude Code too, now placed where /permissions closed; the idle `/permissions` record; the Recently blocked "esc to …" line;
  - slash commands mid-turn (owner question): studied per command live. No transcript row in Claude Code; the outcome is a notice. Aligned `/diff` and unknown names (queued), dismissal notices, `/model` and `/effort` notices, and one-row cut of long notices.
  - test hardening: TestCallMetaAndIdleLimit's progress margin.

**In flight:** the `/btw` panel as Claude Code 2.1.341's modal pane (worktree-agent-midturncmd).

**Tests:** gofmt, vet and build are clean; the changed packages and the e2e scenarios pass. `internal/history` and two `internal/agents` tests timed out once at load 86–105 and passed on rerun.

**Decisions:** the owner's description of mid-turn `/model` rows did not reproduce on 2.1.341 or 2.1.337; we asked the owner for a screen. Hub: "New ones default to a git worktree" is left out, because sxh's hub defaults to the shared workspace.

## 2026-12-10 15:30 CET

**Landed:**
- **v0.1.78** (`/goal @file` mentions; mods area 4, protocol and daemon UI), released with 10 assets.
- **On dev:**
  - area 4's follow-up (ui.resolve, pane memory, refusal texts, in-order calls);
  - the 2.1.341 study (docs/cc-parity/diff-2.1.339-2.1.341.md);
  - mods area 3 (daemon wiring, session, turn, prompt, model, agents, built-ins, memory guard).

**Parity target:** now Claude Code 2.1.341.

**In flight:**
- mods area 2, merging dev in after conflicts with area 4, plus its follow-ups;
- area 3's follow-ups;
- area 5 (the TUI);
- wave 11 (non-mod 2.1.341 retarget).

**Decisions:** the defaults for `-p --resume` under another key (refuse) and `/buddy` (skip for now); see ANSWERS.md.

## 2026-12-10 12:30 CET: v0.1.77 released; mods area 1 merged; mods areas 2 to 5 running

- **v0.1.77 released** (d1282b39; ci run 48509817428; release run 48511497768; 10 assets). It contains:
  - `@` mentions as in Claude Code 2.1.339 (at10):
    - the list above the prompt, the ranking and path completion;
    - the request layout and the Read rows;
    - deny-only permissions, with the owner's "Like Claude Code" decisions confirmed live;
    - the `ReadMcpResourceTool` deny and the whole-file line count;
  - the mods studies and their index (`docs/mods/README.md`, knowledge-base area 22).
- **Mods area 1, the core runtime and loader** (mods1), is merged into dev. It covers:
  - `internal/jsrt`, factored from workflow, whose behaviour is unchanged;
  - `internal/modjs`: the esbuild bundle and the static scan, with the refusal texts verbatim;
  - `internal/mods/host`: goja runtimes, tiers and matchers, `next`, budgets plus the watchdog (M1), the hook-skipped row (M4), reload, and `$.state`, `$.store` and `$.clock`;
  - plugin discovery, `sxh plugin validate`, and `sxh plugin test` in bun's reporter format.
  
  Checks: its packages pass, as do the boundary test and TestRequestShapes. Costs are in `docs/mods/sxh-plan.md` §2.4: a load takes about 12 ms, and an unhooked event check about 100 ns.
- **Running, in parallel, each in its own worktree:**
  - **mods2:** tools, commands, config, classic hooks, and fs, http, process, env, settings and vcs. It also settles live area 1's two guesses: the marker for a plugin folder, and the userConfig and test failure texts.
  - **mods3:** session, turn, prompt, model, agents and MCP. It also does the daemon wiring area 1 left: Collect, Sessions.Open, /clear, Hold/Flush at turn ends, and hot reload.
  - **mods4:** the protocol (`mods.*` methods and events, the capabilities, the Sink to durable notices), the daemon side of the UI, themes (`isDrawn: false`), and `$.ui.mount` in the test kit.
  - **mods5:** the TUI. Every surface is to match the 55 live captures: toasts, status entries, the band, panes, placed rows, render sites, the hot-reload dialog, key routing and Client modules.
- **Follow-up queued:** Claude Code runs a stricter MCP check for prompts not typed in the composer. sxh's `turn.submit` cannot tell where a prompt came from yet.

## 2026-12-10 10:05 CET: v0.1.72 to v0.1.76 released; Mod API studied; mods area 1 and the @ mentions agent running

- **Released**, each with 10 assets:
  - **v0.1.72** and **v0.1.73**: ci fixes for wave 7. A new `internal/claudemodel` package keeps ccprompt off providers; whole-line streaming; the homestore delete tombstone.
  - **v0.1.74**: env aliases.
  - **v0.1.75**: wave 8, the CLI aligned to Claude Code 2.1.339.
  - **v0.1.76**: wave 9 (misc9):
    - read-only shell commands run without asking;
    - a command's result during a turn is a brief notice;
    - request and message ids in stream-json, `--name`, and `/init`;
    - the away recap at column 0.
- **The v0.1.76 ci failures**, fixed on main and passing on run 48490989859:
  - Approval tests used `echo` and `sleep` to trigger a prompt. Those now run without asking, so the tests use `env echo` and `env sleep`.
  - My blanket replace also changed three settings tests whose rules must match `echo`; they use plain `echo` again.
  - `TestAutofixPRWatchesAndStops` failed once in ci and passed 3 of 3 locally. It is being watched as a load flake.
- **Mod API studies merged** under `docs/mods/`:
  - official docs: `spec-from-docs.md` and `changelog-mods.md`;
  - code: `spec-from-code.md`, `api-surface.md`, `event-shapes.md` and `sxh-plan.md`;
  - live tmux: `live-captures.md`, 55 captures and 12 sample mods.
  
  The decisions are settled by the follow-Claude-Code rule (`sxh-plan.md` §6.1). The research worktrees are removed and the `worktree-agent-modlive` branch is deleted.
- **Privacy:** the live captures held this machine's account home path. It is replaced with a placeholder of the same length in the merged files, but the original commits stay in `dev`'s history (no force-push).
- **In flight:**
  - **at10:** `@` mentions as Claude Code. The menu above the prompt is done; the rest is in progress.
  - **mods1:** area 1, the core runtime and loader. It covers jsrt, modjs, the mod host and chain, the test kit, validate and test, and the Noun and Dispatcher interfaces.
  
  Areas 2 to 5 start once mods1 publishes those interfaces.
- **Local-only failure:** `TestSessionMoveCdRules` fails here, probably because this machine's temp folder is under the home directory. It is not seen in ci.

## 2026-12-10 02:10 CET: v0.1.70 and v0.1.71 released; wave 7 (5 agents) running

- **v0.1.70** (26195009) released after main's ci passed (run 48393243115); release run 48430711058, 10 assets.
- **v0.1.71** (4a79850e) contains:
  - the parity harness (wave 5);
  - wave 6B (headless, configuration, memory, permissions);
  - the owner's two decisions recorded: no Claude Code identity toward api.anthropic.com, and streaming by whole lines.

  Main's ci needed three runs:
  1. **First run:** `TestRequestShapes` errors/auth and errors/credit failed. Claude Code's stream-json result reports `api_error_type`; sxh's had neither it nor the status, because `turn.failed` carried only the text. **Fixed** (cb5ba7e9): `turn.failed` carries `error_api`, `error_status` and `error_type`. The tmux test `TestEscRunsWaitingPromptsAsOneTurn` also timed out once; it passes locally and is treated as a flake for now.
  2. **Second run:** `TestL3ProjectSettingsEnvReachesModelRequests` failed, about 1 in 15 locally. The test waited on the workspace's settings while the session keeps its prior ones until its ConfigChange hooks decide. **Fixed** (4a79850e): the test waits on `SettingsForSession`; 40 runs in a row pass.
  3. **Third run** (48439176847) passed; tagged v0.1.71.
- **In flight, wave 7** (Opus 5.5, branches `worktree-agent-{wire7,headless7,sessions7,tui7,teams7}`) fixes the 27 harness findings by area:
  - wire: effort, betas, prompt, tool texts, fallback, retries;
  - `-p` output and exit codes;
  - compaction, title, `/model`, trust, daemon start, agent-memory place;
  - TUI screens and whole-line streaming;
  - agent teams and background Agent.
- **Worktrees removed:** tui3e, agents6, headless6, harness5.

## 2026-12-10 00:15 CET: v0.1.70 pushed to main (ci running), 3E and 6A merged

- **3E (89700b95):**
  - the Ctrl+R history picker;
  - argument completions for `/plugin` (main's framework for the rest);
  - the working line as 2.1.339: the running call's description in the -ing form, no "(ctrl+o to expand)", the timer parenthesis only after tokens or 16 s, "thought for Ns", and the background hint at 3 s (frame captures in docs/cc-parity/captures/working-line);
  - the " · auto-compact is off" error suffix, j and k in the /plugin search, and a valid first-run provider example.
- **6A (35f71c7e):**
  - AGENT-01/07/08/17/19, SESS-13/21/23, HUB-17/18 and MSG-03 done;
  - schedules.maxPerSession enforced;
  - the never-emitted worker.* and turn.dequeued events removed;
  - the agent descriptions token warning;
  - foreground subagent shells end with their run;
  - job state file fields.
- **Integration fix:** the bypass hint and the daemon error now name `daemon.permissions.allowBypass`.
- **Open:**
  - agent teams (AGENT-16, MSG-22), which need their own work package;
  - Agent tool background by default (Claude Code 2.1.339);
  - streaming text by whole lines (owner question).

## 2026-12-09 23:45 CET: v0.1.69 published, the first release under the new process

- **First main ci failed** on 7ba205f3: the /plugin Installed tab e2e under tmux, where two back-to-back Esc keys merge into one Alt+Esc. The test was fixed to wait between them.
- **Main ci passed** on 74a6b14f (run 48386761723), which also has the docs refresh and the 404 display name.
- **Tagged v0.1.69 on 74a6b14f.** The release run 48388722899 took under 2 minutes: gate 7 s, four builds ~1 min, publish 15 s, 10 assets.
- **The `dev` branch** (no CI) now holds every integration commit; main moves forward to it for releases.
- **Removed worktrees:** gaps3 and its forks, and docs.
- **Running:** 3E (TUI), 6A (agents and sessions), 6B (headless, config, memory, permissions) and the Wave 5 harness.

## 2026-12-09 23:00 CET: v0.1.69, the gaps wave

- **Merged `worktree-agent-gaps3`** (45bf4dba, with its forks -mcp, -plug, -tab and -err). It is the first merge under the new process: no branch ci; the full ci runs on main, and the tag comes after it passes.
  - **Best-guess features** (differences-from-cc.md §10):
    - `CLAUDE_CODE_MANAGED_SETTINGS_PATH` (process environment only);
    - running policy helpers;
    - plugin dependencies and `sxh plugin eval`;
    - MCP 2026-07-28 (`server/discover`, MCP-served skills, `WaitForMcpServers`);
    - the env variables sxh did not read, including `proxyAuthHelper`.
  - **The /plugin Installed tab** as 2.1.339, with plugin, skill and MCP usage.
  - **PR worktrees** fetch with the user's git credentials.
  - **Claude Code's API error texts** for every provider (`providers.DescribeAPIError`, 37 cases): "Credit balance is too low" instead of raw JSON.
- **Main ci on 0e17b98f passed** (run 48379094012).

## 2026-12-09 22:30 CET: new release process, wave 6 and the harness started

- **v0.1.67 and v0.1.68 published.** v0.1.68 was the last release that ran ci inside the release workflow.
- **Release process (owner decisions):**
  - ci runs once, on main after a merge;
  - agents never run ci on their branch;
  - a version is tagged only on a commit whose main ci passed;
  - the release gate (`scripts/release-gate.sh`) checks that instead of running ci again;
  - a failed release's tag is deleted and the same version retagged after the fix.
- **Main ci on the v0.1.67 commit** failed once on `TestTranscriptFactRows`. The cause is not found: it passed in the release ci and in 20 local runs. The test now reports the second turn's status, the fact tail and the last rows when it fails.
- **Agents running:**
  - 3E: terminal interface, main merge, the spinner description, the newest animations;
  - the gaps agent with the /plugin tab and API error text helpers;
  - docs: README, docs refresh, settings example;
  - new: 6A (agents, sessions, hub), 6B (headless, config, memory, permissions) and the Wave 5 harness.
- **Parity:** 896 done, 27 n.a., 43 open requirement rows.

## 2026-12-09 CET: v0.1.68, commands as Claude Code's (wave 3H)

- **Merged `worktree-agent-cmds3h`** (6dda60a0). Its branch ci, run 48367607060, passed every job.
  - `/auto-mode-setup` and `/autofix-pr`. The autofix watcher is local: a background agent plus `sxh-daemon autofix-watch` polling gh, with nothing sent to Anthropic.
  - The full command list diff (docs/cc-parity/commands-audit.md §10): 27 missing names, each given a treatment.
  - Cd rule roots.
  - `agent.cancel` stops a waiting agent's shells.
- **README:** a warning about the v0.1.57–v0.1.66 Anthropic API key bug.
- **New 3E item (owner):** study the latest Claude Code's run-time screen and animations, and align sxh's.

## 2026-12-09 CET: v0.1.67, Anthropic API keys work again

- **Owner report:** "credit balance too low" with a working key. Bisected against the live API: the `claude-code-20250219` beta (added in v0.1.57) makes Anthropic refuse the key. It is no longer sent to api.anthropic.com.
- **Print mode:** the unknown-model line only shows for a complete list; dated ids match.
- **New 3E item:** the working line shows the running tool's description, as Claude Code 2.1.339+ does.

## 2026-12-09 CET: v0.1.66, storage and sessions as Claude Code's (wave 3G)

- **Merged `worktree-agent-store3g`** (40259688). Its branch ci, run 48356881783, passed all 11 jobs.
  - Transcript fact rows and request records as Claude Code 2.1.339 writes them.
  - `compact_boundary` and the instruction, memory and prompt-snapshot attachments.
  - Global file keys and project defaults.
  - The system prompt snapshot on by default (removed on `session.delete`).
  - The client mark on another client's prompt (`prompt_client`).
  - The rewind limit of 100 checkpoints; hook rows before the first turn.
  - Migration 0054.
- **Bugs it fixed:**
  - A transcript file deleted during a pass was recreated with only that pass's rows.
  - A settings-cache race could serve a session's old settings for up to 200 ms after `session.configure`.
- **In flight:**
  - 3E: re-merging main (23 conflicts), plus the follow-ups.
  - 3H: commands, `/autofix-pr`, the command-list diff.
  - Gaps agent: best-guess features, the `/plugin` Installed tab, PR worktree credentials.

## 2026-12-09 CET: v0.1.65, Anthropic system-message placement (owner report)

- **v0.1.64 published** (run 48351171570, the macOS job on Intel): 10 assets.
- **Fix (owner report):** after a turn that failed before the model answered, `/model`'s notice sat between two prompts as a mid-conversation `system` message, and Anthropic refused every later request. `providers.PlaceSystemMessages` keeps a system message only right before an assistant message or at the end, and turns the others into system reminders. Test: `TestPlaceSystemMessages`.
- **Owner decision:** `/autofix-pr` gets a local version, built by 3H, which is also diffing Claude Code's whole command list against sxh.

## 2026-12-09 CET: v0.1.64, wave 3F (agents, background, sandbox) and Intel macOS ci

- **v0.1.63 not published:** GitHub cancelled its macOS job three times ("not acquired by Runner … capacity constraints"); the other 10 ci jobs passed. Owner decision: the macOS ci job runs on `macos-15-intel`.
- **Merged `worktree-agent-bg3f`** (3c29d498):
  - sandbox: the host prompt ("Network request outside of sandbox"); refused-write reports (seccomp on Linux, `log stream` on macOS); `sandbox.violation`;
  - plan mode after bypass;
  - `CLAUDE_CODE_MAX_TOOL_USE_CONCURRENCY` limits the parallel MCP calls;
  - goals re-prompt and the impossible verdict; background command limits; cron ids and jitter, `/loop` jittered and kept across `/clear` (`schedule.move`);
  - subagents: `agent.cancel_all`, report scanning, API-error texts, budget halt;
  - agents view preferences.
  - Its end-to-end tests found and fixed two sandbox bugs: refusing a host cancelled the turn, and the shell call showed "Not run · rejected".
  - Branch ci (run 48345900790): every job passed except macOS, which was cancelled before it ran; macOS passed on the previous commit.
- **Fable limit** until 2026-12-12 10:00 Berlin; 3E, 3G and 3H continue on Opus 5.5.

## 2026-12-09 CET: v0.1.63, wave 3B released; procs test race fixed

- **v0.1.62 release failed in its ci** (run 48339382877):
  - `TestLogCapIsReported` failed in the coverage gate. The test read events right after `Get` said "exited"; the event is stored just after. Fixed in the test, in both tests that had the pattern.
  - The macOS job was cancelled again for lack of a runner.
- **Release gate:** an attempt to reuse main's ci result instead of running ci in the release was reverted at the owner's request; doing it safely means reading every attempt of every run. The release runs the whole ci again. Locally only gofmt, vet, build and the changed code's tests.

## 2026-12-09 CET: v0.1.62, skills, plugins and MCP as Claude Code's (wave 3B)

- **Merged `worktree-agent-skills3`** (35cabe80). It failed its own full ci run (48323569646) only on the two tests v0.1.61 fixed.
  - Skills: arguments, discovery, rule forms, usage counts, transcript rows.
  - Plugins: marketplaces and the plugin CLI; `/plugin` with four tabs.
  - MCP: protocol 2025-11-25, URL elicitation, resource tools, parallel read-only calls, Claude Code's call limits.
  - `/skill-doctor` shows Claude Code's line.
- **v0.1.61 release:**
  - The first attempt had the macOS job cancelled (no GitHub macOS runner); rerun, it passed.
  - Publishing then failed because ci's test artifacts landed in `dist/`; fixed with `pattern: dist-*`.
  - Republished by `workflow_dispatch` (run 48335976505), the full ci gate included: 10 assets.
- **Fable limit hit** (resets 2026-12-12 10:00 Berlin). 3E, 3F, 3G and 3H were relaunched on Opus 5.5 in their own worktrees.
- **Owner answers:** build unverifiable features from a best guess; build the richer `/plugin` Installed tab; keep Claude Code's MCP limits; pull request worktrees fetch with the user's git credentials.

## 2026-12-09 CET: v0.1.61, ci green with the full suite

- **Merged `worktree-agent-cigreen`** (77413666). Its full `ci` passed 3 times in a row (runs 48322186742, 48323692543, 48325466870; 11/11 jobs each).
- **Product bugs found by the full suite, fixed:**
  - Esc read as Alt+Esc when tmux 3.4 delivers several ESC bytes at once; dialogs did not close.
  - A permission decision committed just before a turn cancel lost to the cancel.
  - `sxh daemon start` said "started" while the daemon died on a taken HTTP port; the HTTP transport now starts before the control socket.
  - `timeline.jsonl` missed the "working" line of short turns.
- **Test bugs fixed:**
  - `TestWorkflowsDialog` now waits for each dialog level.
  - `TestQueuedCommandAndShellRunAfterTurn` runs at 120x40, where the output it checks stays on screen.
- **Checks:** local gofmt, vet and build pass. The full suite is left to `ci` in the release workflow.

## 2026-12-09 CET: CI is the release gate

- **Owner decision (2026-12-09):** a passing CI must mean sxh is production ready.
- **`ci` runs the full suite:**
  - no `-short` anywhere;
  - unit and integration tests split into 4 shards (`scripts/ci-shard.sh`, the slowest packages one per shard);
  - race, coverage and macOS without short mode, with longer timeouts.
- **`release`** calls the whole `ci` workflow (`workflow_call`) on the tag instead of its own lighter verify job.
- **Rules:** written into CLAUDE.md and AGENTS.md.
- **Found:** `ci` on main had failed on every push since 2026-12-08 08:55; 27 of the last 40 runs failed and 7 were cancelled. Every failed run had `TestWorkflowsDialog/120x40` (tmux backend), most had `TestQueuedCommandAndShellRunAfterTurn` (pty backend). Releases still shipped because the release workflow ran only `go test -short`, which skips those scenarios. A Fable agent (`worktree-agent-cigreen`) is fixing them at the cause, until ci passes twice in a row.
- **Wave 3B** (`skills3`, 3deb5888) is merged with v0.1.60 and waits for a green ci.

## 2026-12-09 CET: v0.1.60, worktree sweep fix for git 2.56

- **v0.1.59 release failed** in CI verify: TestStaleAgentWorktreesSwept. CI has git 2.56, which matches `--exclude` against short branch names, so `WorktreeIdle` did not exclude the worktree's own branch and the sweep removed a worktree with unique commits (a real data-loss bug on newer git). Fixed by passing both forms. v0.1.59 has no release files; its tag stays.
- **Checks:** gofmt, vet, build and the changed packages pass locally. The full suite is left to the CI verify job (owner instruction, 2026-12-09: the full suite is not run locally and again in CI).
- **In flight:** 3B (merging main), round 2 groups 3E, 3F, 3G, 3H.

## 2026-12-09 CET: v0.1.59, headless, configuration and launch as Claude Code's (wave 3C)

- **Merged `worktree-agent-launch3`** (4b7589f5):
  - `-p` stream-json and json output in Claude Code's shape (sxh events behind `--include-sxh-events`);
  - slash commands and skills in `-p`;
  - mistyped subcommand answers; the 2 MiB settings cap;
  - `--worktree "#N"` / PR URL (`worktree_pull_request`);
  - the untrusted-project env allowlist;
  - `advisorModel`, `crossSessionInbound`, managed `modelPricing`, `opusplan`;
  - safe mode loads no instruction files;
  - `CLAUDE_CODE_EXTRA_BODY` and other env variables (with aliases);
  - the first-run theme chooser;
  - `/model` "did you mean"; the hub `/new` form fields and the worktree question on removal.
  - Checked live: Claude Code 2.1.339 does not read project settings from ancestor folders (recorded).
- **Merge:** conflicts in CHANGELOG, differences-from-cc.md and `cmd_model.go`. The unknown-model warning now has 3A's "context assumed to be …" text with 3C's "did you mean" when a listed name is close.
- **Full suite:** passed with no failures.
- **Decisions (default rule):**
  - Unread variables whose behaviour the bundle does not show stay listed as differences.
  - `CLAUDE_CODE_MANAGED_SETTINGS_PATH` and `policyHelper` stay unbuilt until their semantics can be verified.
  - `crossSessionInbound` unset keeps D13.
  - `opusplan` uses the provider aliases.
  - PR worktrees fetch without the user's git credentials.
  - `CLAUDE_CODE_MAX_TOOL_USE_CONCURRENCY` moves to 3F, now that 3B runs read-only calls in parallel.
- **Next:** merge 3B (`worktree-agent-skills3`) as v0.1.60.

## 2026-12-09 CET: v0.1.58, permissions, sandbox and shell as Claude Code's (wave 3A)

- **Merged `worktree-agent-perms3`** (b6584402; PERM-01, 17, 22, 24, 27, 34, REND-20 partial):
  - every Claude Code sandbox key applied, with its per-file rules;
  - Claude Code's permission prompt answers, including "don't ask again" written to `.sxh/settings.local.json` (owner decision, question 6);
  - plan and mode texts;
  - the JSONL permission fields;
  - shell wrappers stripped before matching; the relative-path check;
  - Monitor removed with a Bash deny;
  - the outside-file edit preview; auto-mode classifier details;
  - `/diff` as a panel; feature `permission_local_grants`; migration 0053.
- **Owner decisions (2026-12-09):**
  - Sandbox `mask` credentials and `network.tlsTerminate` stay fail-closed (no TLS termination or credential injection).
  - Sandbox violations are built as Claude Code (refused-write monitor, proxy prompt for an unlisted host) in round 2, group 3F.
  - Plan-after-bypass applies to sessions that entered bypass; checked in 3F. The side diff panel stays in 3E.
- **Full suite:** TestMonitorHooksAsShell and TestL3GrantScopesAcrossRestart failed. They pass 8/8 and 5/5 alone (load).
- **In flight:** 3B skills/plugins/MCP (`skills3`) and 3C headless/config/launch (`launch3`).

## 2026-12-09 CET: v0.1.57, wire, memory, tools and code review as Claude Code's (wave 3D)

- **Merged `worktree-agent-wire3`** (e13e63a6, W3D-01..09):
  - request wire shape (`?beta=true`, betas per call kind, `thinking.display`);
  - the thinking budget clamp; effort `auto`, the downgrade and the clamp;
  - instruction controls and @import rules;
  - memory frontmatter stamp, index size notice, age reminder (MEM-15's checker dropped) and recall (off, `SXH_MEMORY_RECALL`);
  - Edit curly quotes; Grep time limit; CronCreate `durable`;
  - ExitWorktree refusing while another live session works there;
  - deferred tools across compaction;
  - `/code-review` flags `--include-nits` / `--include-pre-existing` parsed.
  - The agent checked 2.1.339 live against a local stand-in API (no login, nothing sent to Anthropic). Its filter and second look are server-switched off, so sxh does not build them.
- **Owner report:** `/compact` failed with "not_found_error: model: sonnet".
  - Cause: `ModelSettings` kept an alias as the model (from a main-thread agent's `model:` or settings), and only the agent loop's `beforeModelCall` resolved it. Compaction, `/btw` and summaries sent the alias.
  - Fix: `modelSettings` resolves it once for every request: Claude Code's alias table via `aliasModel`, then the catalog (TestCanonicalModelResolvesAliases). The config keeps the alias.
- **Fixed during the merge:**
  - TestLiveTUI5CtrlBPromotes failed about 2 runs in 5. Cause: `tool.background` arrived before the foreground process registered. The daemon now waits up to 3 s; the test passes 10/10.
  - The MEMORY.md byte cap is now 25000.
- **Full suite:** the failures (FileChanged, routes_shell, the server package timing out at 10 min, Ctrl+B, composer paste) came while the three other wave 3 agents ran tests at load 50–75. On rerun the server package passes (421 s), as do FileChanged and composer paste; Ctrl+B was the real bug above.
- **Decisions (default rule):**
  - The `/code-review` filter and second look are left out (off in Claude Code without its server).
  - Memory recall is off by default.
  - Session-only cron jobs end at a daemon restart (changelog "Changed").
  - "Live session" for ExitWorktree means a client attached or a turn running or queued.
- **In flight:** wave 3 round 1 groups 3A (`perms3`), 3B (`skills3`) and 3C (`launch3`).

## 2026-12-09 CET: v0.1.56, error causes and the ConfigChange veto race

- **Owner report** (sxh v0.1.53 screen): `/btw` answered "Side question failed: internal error".
  - The daemon sends -32603 with the cause in `data`, but `RPCError.Error()` showed only the message, and the cause is not logged.
  - The TUI now appends the cause to an internal error (TestRPCErrorShowsInternalCause). Recorded in ANSWERS.md.
- **Fixed:** TestConfigChangeVetoesExternalEdit failed in the full suite.
  - Cause: the session read the refused file while the ConfigChange hook ran (the hook's events arrive before the decision), and such a read became the "prior" settings.
  - Fix: the prior settings are frozen before the hooks run and thawed only when they accept. The test passes 10/10.
- **Full suite:** that test was the only failure. Packages rerun after the fix: application, extensions/module and settings all pass. A settings netenv test timed out once at load ≈ 50 and passed on rerun.
- **In flight:** wave 3 round 1, four agents on Fable:
  - 3A permissions/sandbox/shell (`worktree-agent-perms3`);
  - 3B skills/plugins/MCP (`worktree-agent-skills3`);
  - 3C headless/config/launch (`worktree-agent-launch3`);
  - 3D wire/memory/tools/code review (`worktree-agent-wire3`).

## 2026-12-09 CET: v0.1.55, agents and rendering as Claude Code's (wave 2D); wave 2 complete

- **Merged `worktree-agent-agents2`** (7f692f96; AGENT-01/04/06/07/08/09/10/11/15/18, MEM-04, CMD-25, REND-14, SESS-16, TOOL-52):
  - subagent limits (depth 3, 20 running) and no AskUserQuestion in subagents;
  - agent memory in the project;
  - frontmatter keys and the managed source;
  - agent colours and the spawn block;
  - the waiting notice;
  - tasks rows and agent detail;
  - commands in an agent's view;
  - worktree branch display and the stale sweep;
  - fork rules and `/subtask`;
  - `sxh -w --tmux` and ExitWorktree with tmux;
  - foreground child tokens in the spinner.
  - The agent dropped its duplicate of agent-definition `hooks:` in favour of main's (group A).
- **Fixed during the merge:**
  - TestShellEscStopsCommand failed about 1 run in 12, also on v0.1.54. Cause: Esc's `session.shell_cancel` could reach the daemon before `session.shell` had tracked the command. The daemon now keeps such a cancel for 30 s and applies it in `trackShell` (TestShellCancelBeforeStart). Result: 0 failures in 24 runs.
  - TestSlashCommandMenu checked `/model`'s "(currently …)" before the session's model was known; it now waits for it.
- **Full suite:** those two were the only failures.
- **Decisions:**
  - The "Stop this agent?" confirmation is kept as an sxh addition.
  - The tmux session name follows sxh's `sxh/<name>` branches.
  - Both are recorded in `docs/differences-from-cc.md` §8.
  - The Agent tool `cwd` question goes to 3F.
  - The ExitWorktree other-session check stays in 3D.
  - TERM-24 stays n.a. (D18).
- **Wave 2 is complete.** All four groups (A hooks, B input, C usage and sessions, D agents and rendering) are on main. The leftovers each group named are listed in the wave 3 rows of `docs/cc-parity/remaining.md`.
- **Next:** wave 3, the partials (two rounds of four).

## 2026-12-09 CET: v0.1.54, input as Claude Code's (wave 2B)

- **Merged `worktree-agent-input2`** (29f389aa; COMP-10/17/18/24/25/30, PERM-05, EXT-06, CMD-48, CMD-55/56, KEY-05/15, SESS-22, REND-23 partial):
  - image paste and image turn input (`[Image #N]`, `input.image.upload`);
  - amend before approve, re-validated (`permission_amend`);
  - `@` mentions attach file and MCP resource content;
  - several skills in one message (`command_stack`);
  - prompt suggestions off by default, as Claude Code;
  - thinking toggle, effort keys and `CLAUDE_CODE_EFFORT_LEVEL`;
  - the warm-cache confirmation, now gated on the daemon's prompt-cache state;
  - Ctrl+Enter, Ultracode and spell check.
- **Fixed during the merge:** TestConfigWritesTheUserSettings failed about one run in three even on a quiet machine, and had also failed at v0.1.52.
  - Cause: the Config tab sent its change as an async message, so an Esc typed right after could close the panel first, losing the change and its summary.
  - The tab now applies the change synchronously (`Settings.OnChange`). The test passes 8/8.
- **Full suite:** that test was the only failure.
- **Decisions (default rule):**
  - `promptSuggestionEnabled: true` alone turns suggestions on.
  - The example placeholder takes `<file>` from `workspace.files`.
  - The Attachments key context for the question dialog's "Other" field moves to 3E.
  - The reduced modes stay in 3C; Alt+V stays "expand paste".
- **Open checks for wave 5:** mention attachment order and MCP resource wrapping need a live capture. The real clipboard readers are untested on a desktop.
- **In flight:** wave 2 agents and rendering (`worktree-agent-agents2`, finished; merges next as v0.1.55).

## 2026-12-09 CET: v0.1.53, usage and sessions as Claude Code's (wave 2C)

- **Merged `worktree-agent-usage2`** (3e52b8d9; SESS-17, SESS-20, SESS-23, SESS-25, SESS-26, CMD-13, HEAD-22, EXT-08):
  - prompt-cache state (daemon, `/usage` line, status line `prompt_cache`);
  - usage attribution with Claude Code's "Approximate · sessions on this machine only" text;
  - provider rate-limit headers (Limits block, footer warning, status line `rate_limits`);
  - the resume size notice;
  - `/context` categories as Claude Code;
  - `/metrics` token, cost and request series;
  - the MCP output limit (`MAX_MCP_OUTPUT_TOKENS`, saved file).
- **Fixed during the merge:**
  - `/metrics` now uses valid Prometheus text format: label values are quoted, and histogram `_count`, `_sum` and `_bucket` come before the labels.
  - SXH_ aliases and doc rows were added for `CLAUDE_CODE_RESUME_TOKEN_THRESHOLD` and `CLAUDE_CODE_RESUME_THRESHOLD_MINUTES`.
- **Decisions:**
  - SESS-22 has one dialog, group B's, which will use usage's `state.CacheMissNeedsConfirm` gate once B merges main.
  - The resume notice triggers without a subscription quota (recorded in `docs/differences-from-cc.md` §6).
  - SESS-23's verbose size clause is dropped, since Claude Code has none.
  - The `/context` on-demand marker form is left to wave 5's side-by-side check.
- **Full suite:** failures were TestSourceNamesHaveAliases (fixed) and TestScreenReaderUserSettingAndTurnMarks, which passes 3/3 alone (load flake; load average was about 34).
- **In flight:** wave 2 input (`worktree-agent-input2`) and agents/rendering (`worktree-agent-agents2`).

## 2026-12-09 CET: v0.1.52, hooks as Claude Code's (wave 2A)

- **Session restart:** the four wave 2 agents had stopped at the weekly usage limit (04:49). Their uncommitted work was saved as WIP commits on their branches, and all four were relaunched on Fable in the same worktrees.
- **Claude Code bundle text** for 2.1.337 and 2.1.339 is now kept in `.cc-bundles/` (local, in `.git/info/exclude`; UTF-8 and UTF-16 runs), so agents stop re-extracting it.
- **Merged `worktree-agent-hooks2`** (69f29751; EXT-01, EXT-02, EXT-03, EXT-24):
  - http, prompt, agent and mcp_tool handlers; async, asyncRewake and onFailure;
  - every event's JSON answers; parallel, deduplicated dispatch;
  - frontmatter hooks; the ConfigChange veto;
  - hook rows in the transcript and JSONL (`stop_hook_summary` and the rest);
  - notification types and dialog hooks; CLAUDE_EFFORT; Stop `background_tasks` and `session_crons`.
- **Fixed during the merge:** two tests outside the agent's `-run` set.
  - envx's alias scan: the http-hook credential deny list moved to `internal/hooks/credential_names.go` (data, not reads).
  - The plugins test now expects Claude Code's "Unknown hook event".
- **Full suite:** the failures were those two plus TestDispatcherIsolation, TestLiveTUI5CtrlBPromotes and TestConfigWritesTheUserSettings. The last three pass alone (load flakes).
- **Hook decisions (default rule: Claude Code, with sxh's limits):**
  - URL elicitation notifications go to wave 3B.
  - Login notifications stay unwired (privacy decision).
  - `agent_needs_input` and `agent_completed` map to background subagents.
  - `${CLAUDE_EFFORT}` in skill bodies goes to 3B.
  - Hook rows before the first turn go to 3G (check Claude Code).
  - Interval schedules give `@every` (sxh addition).
- **In flight:** wave 2 input (`worktree-agent-input2`) and agents/rendering (`worktree-agent-agents2`). Usage and sessions (`worktree-agent-usage2`) is finished and merges next as v0.1.53.

## 2026-12-09 CET: v0.1.51, slash commands as Claude Code's

- **Merged `worktree-agent-commands`** (26d8839d, CMD-60..73; groups A–F under one coordinator):
  - every command's description, hints, aliases and behaviour as Claude Code 2.1.337;
  - the "/" menu as an overlay with Claude Code's fuzzy ranking;
  - the Settings dialog tabs; new commands; bundled skills in the daemon;
  - the loops pane removed;
  - skill precedence as Claude Code;
  - `/sandbox` writes `.sxh/settings.local.json`, and sessions read sandbox config from merged settings.
- **Fixed during the merge:** `--forward-subagent-text` now waits for background children; this bug was on main since v0.1.49.
- **Full suite:** the failures were TestFileChangedWatchesTrees, TestCommandTurnQueued, TestL3LongHistoryResume, TestLiveTUI5CtrlBPromotes and runtimedir; all pass alone (load flakes; runtimedir is the long-TMPDIR one).
- **Owner rule:** implementers run only the tests for what they edit (CLAUDE.md/AGENTS.md).
- **In flight:** wave 2 hooks (`worktree-agent-hooks2`) and agents/rendering (`worktree-agent-agents2`). Input and usage start now.

## 2026-12-09 CET: v0.1.50, wave 1 (measure) merged

- **Merged `worktree-agent-measure`** (173698e3, docs only):
  - statuses refreshed: requirements 838/940 = 89.1 % done or n.a.; knowledge facts 68.9 % matching or deviation (79.6 % with adapted and n.a.);
  - the 2.1.339 diff;
  - remaining.md with the wave 2 and 3 groups.
- **Owner decisions:**
  - the default is to match Claude Code;
  - plugin marketplaces as Claude Code;
  - skill allowed-tools and `!cmd` as Claude Code;
  - http hooks with Claude Code's trust model;
  - the loops pane removed;
  - `/exit` keeps sxh's lines;
  - skill clashes follow Claude Code;
  - `/sandbox` writes project-local settings.
- **`worktree-agent-commands` not merged yet:** the full suite found 3 real failures (TestForwardSubagentText, TestGenerateNameAndRecordMeta, TestQueuedCommandAndShellRunAfterTurn); the agent is fixing them together with the owner decisions.
- **Next:** wave 2 (hooks, input, usage and sessions, agents and rendering).

## 2026-12-08 CET: v0.1.49, parity fixes from the knowledge base

- **Merged `worktree-agent-parity2`** (7d791214):
  - 35 hook events, with Claude Code's matchers and no glob fallback;
  - background-only subagents;
  - deferred-tools wire format;
  - Glob and Grep opt-in;
  - auto-dream (off by default), with the permission pre-check and the prompt notes;
  - PreModelSwitch `ask` confirmation;
  - the FileChanged fsnotify watcher.
- **First suite run:** found real failures. The agents tests read child requests before the background children ran, and the spinner's span split changed the goldens. Both were fixed on the branch.
- **Second run:** only the known flakes failed (runtimedir with the long TMPDIR, TestLiveTUI5CtrlBPromotes, TestDaemonStartHonoursDaemonSettings, TestConfigWritesTheUserSettings), and all of them pass alone.
- **v0.1.48:** the release CI flaked once on TestRetentionDefaultAndPause, which passed 5/5 locally; it passed on rerun and was published.
- **In flight:**
  - the command groups (the coordinator is merging main);
  - wave 1 ("measure", `worktree-agent-measure`): refresh every status, diff 2.1.337 against 2.1.339, write remaining.md.

## 2026-12-08 CET: v0.1.48, task tools, user memory, reviews

- **Merged `worktree-agent-tasktools`** (TOOL-94..111, MEM-19):
  - TaskCreate, TaskGet, TaskList and TaskUpdate, with Claude Code's gates (TodoWrite in tasks=false mode), the panel, reminders and hooks;
  - `~/.sxh/CLAUDE.md` and the user memory index shown to the model;
  - ReportFindings, `/code-review` (`/review`), `/simplify`, `/security-review` and REVIEW.md, all on main's bundled-skill registry.
- **Full suite:** two history tests were over their threshold because of the extra bundled skills; their setup now disables bundled skills, and the package passes. Everything else is clean.
- **Next:**
  - parity2 (0bb764f1): owner decisions 1–4 done;
  - the command groups A–F;
  - the gap-closing wave proposed to the owner (87% of 889 requirements done).

## 2026-12-08 CET: v0.1.47, output limit and recovery, cloud tools, Workflow

- **Merged:**
  - **`worktree-agent-outlimit`** (OUT-01..14): per-model output limits on every provider, Claude Code's output-limit recovery, Claude Code's input validation texts, and every model call site audited.
  - **`worktree-agent-cloudtools`** (PUSH, ART, DSYNC, BUNDLED-01): PushNotification (ntfy, webhook or desktop), Artifact (the daemon's HTTP server or a static directory), DesignSync (a local store), the companion skills, and the ctrl+] key.
  - **`worktree-agent-workflow`** (WF-01..15): the Workflow tool (goja runtime), /workflows with Claude Code's controls, and multi-block turn input.
- **Integration fixes:**
  - SXH_ aliases for CLAUDE_CODE_DISABLE_ARTIFACT and CLAUDE_CODE_DISABLE_NOTIFICATION_PRESENCE_CHECK;
  - Skill's legacy `name` accepted by the input check;
  - slash-menu goldens.
- **Full suite** (TMPDIR=/var/tmp, because /tmp is full of other projects' files): four failures, all passing alone. runtimedir fails only because of the long TMPDIR path; the others are load (around 66) and the known TestLiveTUI5CtrlBPromotes flake.
- **Next:** tasktools (with ReportFindings, /code-review, /simplify, /security-review), parity2 (owner follow-ups under way), and the command groups A–F.

## 2026-12-08 CET: v0.1.46, output limit stopgap

- **Hotfix on main** (ff24e97f): the Anthropic default max_tokens goes from 4,096 to 32,000.
  - Root cause of the owner's three reports: empty subagent results, Write "path is required", and turns ending while thinking.
  - Audit: 20 of 272 turn calls were cut at 4,096.
- **Short suite:** clean.
- **Still to come:** the full fix on `worktree-agent-outlimit` (per-model limits, recovery, OpenAI providers, side calls).
- **Ready to merge:** `worktree-agent-cloudtools` (PushNotification, Artifact, DesignSync). The agent is applying the owner's decisions first.

## 2026-12-08 CET: v0.1.45, remote approvals relayed, no small models

- **Merged `worktree-agent-agentremote`** (54316a46, AGENT-34, REMOTE-15..18):
  - remote agents' permission prompts are relayed to the local session, as Claude Code does;
  - `CLAUDE_CODE_SUBAGENT_NO_SMALL_MODELS` / `SXH_SUBAGENT_NO_SMALL_MODELS` work on every provider (an owner decision and a deviation).
- **Full suite** under load (up to 64): 5 failures in internal/agents, history and procs. Each passes when rerun alone, so they are load flakes.
- **In flight:**
  - `worktree-agent-outlimit`: the output limit and recovery, which fixes the empty subagent reports. It covers all providers and adds `SXH_MAX_OUTPUT_TOKENS`.
  - parity2, tasktools, workflow, cloudtools, commands.

## 2026-12-08 CET: v0.1.44, the Agent model parameter and remote isolation

- **Merged `worktree-agent-agentremote`** (f91c4a3d, AGENT-30..33, REMOTE-01..14):
  - the Agent `model` enum, precedence and alias mapping;
  - `CLAUDE_CODE_SUBAGENT_MODEL_FORCE`;
  - `isolation: "remote"` on a configured remote sxh daemon (`daemon.remotes`), using `agent.remote_start` and `agent.remote_finish`.
- **Full suite:** under load (about 40) internal/server and tests/tui hit the 10-minute timeout. Rerun alone, both pass (430 s and 818 s). Everything else is clean.
- **Found:** a bug where subagent reports are empty.
  - The Anthropic adapter sends max_tokens 4096 whenever a turn leaves it unset, and turns always do.
  - The final response is cut at 4096 tokens and dropped, so the turn ends with an empty result.
  - Claude Code uses the model's output limit and its output-limit recovery instead.
  - The fix goes to a separate agent.
- **In flight:** parity2, tasktools, workflow, cloudtools, commands, and agentremote follow-ups (approval relay, no small models).

## 2026-12-08 CET: v0.1.43, the Claude Code knowledge base (docs only)

- **Merged `worktree-agent-ccnotes`** (d10af22d): docs/cc-parity/KNOWLEDGE.md plus 20 area files (823 KB), and a link in AGENTS.md and CLAUDE.md. No code changed; build checked.
- **Parity gaps found** (contradictions resolved against the bundle), to be fixed:
  - Glob order (oldest first);
  - auto-mode classifier without a verdict fails closed (the automode.go comment says it asks);
  - 35 hook events (the study had 28);
  - deferred tools as a `DeferredToolPlaceholder` with `defer_loading`;
  - stream idle timeout floor and cap;
  - the root refusal of `--dangerously-skip-permissions` (`CLAUDE_CODE_BUBBLEWRAP`);
  - the Stop-hook cap of 8;
  - the 2.0 s spinner loop;
  - Glob and Grep opt-in, Monitor deferred, TodoWrite opt-in in 2.1.337;
  - subagents background-only (plan D7).
- **In flight:** tasktools, workflow, agentremote, cloudtools.

## 2026-12-08 CET: v0.1.42, compaction strategy as Claude Code 2.1.337 (COMPACT-01..24)

- **Merged `worktree-agent-compaction`** (1978db55). The study is docs/cc-parity/compaction-strategy.md. Changes:
  - reactive compaction on prompt-too-long (Anthropic, OpenAI-compatible, 413), with a retry;
  - waiting for the refusal for known windows on all providers (owner decision); unknown models at 1M (owner decision);
  - the warn, compact and blocked levels and the TUI warnings;
  - DISABLE_COMPACT and DISABLE_AUTO_COMPACT, CLAUDE_AUTOCOMPACT_PCT_OVERRIDE and the blocking limit override;
  - the round-based cut point;
  - partial compaction with Claude Code's prompts;
  - restored files and skill budgets after a compaction;
  - `clear_thinking` context_management;
  - the failure and thrash breakers;
  - the summary-block retry, which then accepts the reply (owner decision, a deviation).
- **Full suite:** clean.
- **In flight** (owner decisions of 2026-12-08), all on Opus:
  - `worktree-agent-tasktools`: Task tools in place of TodoWrite, user memory shown, ReportFindings.
  - `worktree-agent-workflow`: the Workflow tool.
  - `worktree-agent-agentremote`: the Agent `model` parameter, and `isolation: "remote"` on a remote sxh daemon.
  - `worktree-agent-cloudtools`: PushNotification, the artifact tools and DesignSync on self-hosted backends.
  - `worktree-agent-ccnotes`: docs/cc-parity/KNOWLEDGE.md, everything learned about Claude Code.

## 2026-12-08 CET: v0.1.41, bypass permissions in the Shift+Tab cycle (owner decision)

- `cmd/sxh/tui.go` sets `BypassInCycle: true` for every launch. The deviation is recorded in docs/differences-from-cc.md §8.
- Tests: internal/tui/app, cmd/sxh and the tests/tui ShiftTab/Mode/Bypass/Footer scenarios pass.
- Next: merge `worktree-agent-compaction` (29e408fe) as v0.1.42.

## 2026-12-08 CET: v0.1.40, prompts as Claude Code 2.1.337, part 2 (PROMPT-16..29)

- **Merged `worktree-agent-prompts2`** (737ccf9a):
  - ToolSearch on by default (MCP tools deferred);
  - the MCP authenticate and complete_authentication tools;
  - the ListAgents text;
  - generate_session_title titles;
  - plan slugs;
  - agent_summary progress labels;
  - the post-compaction order and the transcript path line;
  - the coordinator and cross-session message texts;
  - `-p` trust, and the plan and question tools in `-p`;
  - pasted_content tags;
  - fast mode (`/fast`, `session.fast_mode`, speed and service_tier);
  - the built-in agents claude, claude-code-guide and statusline-setup;
  - no attribution guidance (owner decision).
- **Merge fixes (tests only):**
  - the fake `titler` rule for the generate_session_title JSON answer;
  - sentence-case titles in the hub test;
  - plan slug file names.
- **Checks:**
  - The full suite failed only on those two tests, both now fixed.
  - `go test -short ./...` failed once in TestDomainPreflight (internal/web, unchanged), which passes 3 of 3 alone: a flake.
- **In flight:** `worktree-agent-compaction`, the compaction strategy as Claude Code's (owner request 05:00).

## 2026-12-08 04:00 CET: v0.1.39, prompts as Claude Code 2.1.337 (PROMPT) and the Anthropic 400 fix

- **Merged `worktree-agent-prompts`** (031c8224): system prompt, user context and notices, plan mode, compaction, fork, Skill results, headless Agent and Bash texts, and refusal texts, word for word with Claude Code 2.1.337. Its captures are under docs/cc-parity/captures, with golden tests.
- **Merged `worktree-agent-scopefix`** (4d0a8b0b), the fix for the owner's error: "cache_control.scope global ... not a true prefix" on api.anthropic.com.
  - No global scope when MCP tools are inline (Claude Code's tool_based layout), plus one retry without the scope after a refusal (CACHE-18..21).
  - The total tokens reminder is off unless the model's catalog entry allows it, and the TUI hides it (CONF-180, REND-25).
- **Merge fixes:**
  - one list of the context sources only the model reads (a name clash between the two branches);
  - test expectations: a plain denial is CANCELLED; a cancelled turn does not wake for messages; CLAUDE.md and memory are in the user context; the btw script and the deny-guard matches; the gateway breakpoint count.
- **Checks:**
  - Full suite: only TestConfigWritesTheUserSettings failed, a flake (it failed in the v0.1.37 run too, passes 1 in 3 here, and passes on main).
  - `go test -short ./...` is clean.
- **Owner questions:** prompts Q1-12, MCP tool deferral default, and the `mcp__<server>__authenticate` tool (see ANSWERS).

## 2026-12-08 CET: v0.1.38, fix for the failed v0.1.37 release

- **v0.1.37:** the release `verify` job failed in `TestPermissionSettingsSources`, with "TempDir RemoveAll cleanup: directory not empty". v0.1.37 was not published.
- **Cause:** `Services.Close` never stopped the outbox dispatcher, which ran on the caller's context. A query still in flight held a SQLite connection past `db.Close`, and its final checkpoint wrote `sxh.db` after Close had returned.
- **Fix:** the dispatcher runs on its own cancellable context, and Close cancels it and waits on `Done()` before closing the database (`internal/application/daemon.go`).
- **Checks:** the CI-equivalent `go test -short ./...` is clean. v0.1.38 carries the v0.1.37 changes (CACHE-13..17).

## 2026-12-08 CET: v0.1.37, prompt caching over OpenAI-compatible providers (CACHE-13..17)

- **Merged:** `worktree-agent-cachegaps` (head bd7a603e).
- **Settings added:**
  - `providers.<name>.cacheControl` (auto/true/false; a model entry can override it): `cache_control` marks over gateways. Under `"auto"`, ids containing `claude` get them.
  - `promptCacheKey` (auto/true/false): the session id, shared with subagents. Under `"auto"` it goes to OpenAI, Azure, OpenRouter, xAI, Moonshot and Fireworks.
  - `promptCacheRetention` (`"in_memory"` or `"24h"`).
- **Usage and prices:** cache read and write tokens parsed from the gateway usage fields; Claude cache prices behind gateways.
- **Full suite:** TestLiveTUI5CtrlBPromotes and TestConfigWritesTheUserSettings failed under load; both pass alone (flakes).
- **In flight:** `worktree-agent-prompts`, the prompts aligned with Claude Code 2.1.337 (owner goal).
- **Owner questions:**
  - Should the classifier keep its breakpoints?
  - OpenAI `prompt_cache_breakpoint`/`prompt_cache_options` settings?
  - Per-session or fixed `prompt_cache_key`?

## 2026-12-08 00:20 CET: v0.1.36, configuration as Claude Code's (CONF)

- **Merged:** `worktree-agent-config` (head 260b5c65), which includes its four sub-branches:
  - `config-cli` 998861e6;
  - `config-mcp` 0cbe8be1;
  - `config-schema` 6a2d35a2, plus the `cfgk-*` helper branches;
  - `config-tui` 9ca0a1c6.
- **What it does:**
  - Settings files as Claude Code (`~/.sxh/settings.json`, project, local, `--settings`, `/etc/sxh/managed-settings.json`, `~/.sxh.json`).
  - Any number of providers with `/models` discovery and/or whitelists.
  - Claude Code's command line and `sxh mcp`, `/config`, the `/model` picker, and `defaultView: "chat"`.
  - No migration code; `docs/configuration.md` is the guide.
- **Fix at merge:** `TestSessionAgents` failed, because the v0.1.35 agent-types notice listed only file agents. Fixed: `internal/application/agents.go` now lists `--agents` session agents too, and the test uses `Agent` with `run_in_background: false`.
- **Full suite:** only that failure, now fixed. gofmt, vet and build are clean.
- **CHANGELOG.md:** the "Unreleased" headings are now labelled with the release that shipped them (v0.1.1, v0.1.29, v0.1.30, v0.1.32, v0.1.35, v0.1.36).
- **Agents:**
  - The config lead and config-tui agents finished.
  - Their last "waiting" state was only shell wait loops (`until ! pgrep -f …`) that matched their own command line and never ended. I killed them; no work was lost.
  - The `/tmp/bgw.sock` tmux probe was stopped.
- **Owner decisions open:**
  - The five tool-rename decisions (ReportFindings/Workflow, Task* tools, user memory, Agent model/remote, DesignSync/artifacts/PushNotification).
  - The config judgement calls ("Fix with sxh", goal tools, `--managed-settings` filter, `--system-prompt` replace).
- **Next:** align the system prompt, tool descriptions and other prompts with Claude Code 2.1.337 (owner goal, 00:20).

## 2026-12-07 17:50 CET: agents in flight

All implementers run on Opus 5.5 since every Fable agent stopped at the Fable limit (resets 2026-12-11 20:00 CET). Worktrees are under `/root/golang_projects/sxh/.claude/worktrees/`; every branch is pushed to `origin` under the same name.

| Agent | Branch | Worktree | Head | Progress |
|---|---|---|---|---|
| Prompt caching | `worktree-agent-promptcache` | `agent-promptcache` | `05eddce7` (16:31, pushed) | Claude Code 2.1.337's breakpoints, lifetimes, betas, disable switches, side requests, auto mode classifier blocks, cache pricing (CACHE-01..10, 13 golden cases). Now: first-party global scope with the scope beta and a static/dynamic system split; environment and deferred-tool notices as mid-conversation system messages. |
| Background wake-ups | `worktree-agent-bgwake` | `agent-bgwake` | `bb6a4724` (16:43; 1 commit unpushed, 29 files uncommitted) | Claude Code's background shell, Monitor and subagent texts ("do not poll or sleep"), `<task-notification>` wake-up turns, study `docs/cc-parity/background-wakeup.md`, BG-33..36. Now: its own test run, then report. |
| Config lead | `worktree-agent-config` | `agent-config` | `9928513e` (15:15, pushed) | Settings files, precedence, keys and `apiKeyHelper` as Claude Code; many providers with `/models` discovery and whitelists. Coordinates the four sub-branches below and merges them here. |
| Config: CLI | `worktree-agent-config-cli` | `agent-config-cli` | `675b949a` (16:43, pushed) | Commander-style parser and help, Claude Code's flags and subcommands (CONF-40..56); no `sxh config` command (Claude Code removed `claude config`). |
| Config: MCP | `worktree-agent-config-mcp` | `agent-config-mcp` | `ed894f1c` (16:43, pushed; 1 file uncommitted) | MCP scopes, entry schema, `--mcp-config`/`--strict-mcp-config`, `headersHelper` trust for local/project servers. |
| Config: schema | `worktree-agent-config-schema` | `agent-config-schema` | `84896c8c` (16:38, pushed) | Settings schema and validation; `/doctor` lists invalid settings as Claude Code's doctor. |
| Config: TUI | `worktree-agent-config-tui` | `agent-config-tui` | `c93db662` (16:44, pushed; 3 files uncommitted) | `/config` and `/model` as Claude Code (model records, picker headers grouped by provider), preferences in the settings files and `~/.sxh.json`. |

**Integration worktree** `integration` (`/root/golang_projects/sxh/.claude/worktrees/integ`): `worktree-agent-ci` (CI green on Linux; macOS runner had a corrupt Go cache) and `worktree-agent-emptyerr` follow-up (TOOL-87: SIGTERM then SIGKILL after 1.5 s, one output stream, Claude Code's notes, transcript texts; trap tests wait for the trap) merged; full `go test ./...` running for v0.1.32.

**Owner's machine:** ai-slave3's files moved by hand into `/home/ai-slave3/.sxh` (backup `/home/ai-slave3/sxh-backup-20261207-163942`, database byte-identical), project memory moved for two repositories, `cleanupPeriodDays: 90`; its 0.1.27 daemon is stopped and v0.1.31 is not yet installed there.

## 2026-12-07 22:30 CET: Claude Code's tool set and names (v0.1.35)

**Landed on `main`:** `worktree-agent-toolset` (TOOL-88..93; owner decisions: remove tools Claude Code lacks, rename every tool to Claude Code's names). Loaded: Agent, AskUserQuestion, Bash, Edit, ListAgents, Read, ScheduleWakeup, Skill, ToolSearch, Write; deferred: CronCreate/Delete/List, EnterPlanMode, ExitPlanMode, EnterWorktree, ExitWorktree, Monitor, NotebookEdit, SendMessage, TaskStop, WebFetch, WebSearch; opt-in (`tools.opt_in`): Glob, Grep, TodoWrite. Removed: git_status, git_diff, git_commit, create_worktree, remove_worktree, list_directory, process_output, monitor_stop, mcp_task_stop, memory. Definitions from captured Claude Code tool definitions (`internal/tools/ccdefs`); plan file written with Write/Edit; memory through Read/Write/Edit; ScheduleWakeup clamped 60-3600 s; Agent always background, `fork`. Stored history maps old names; no config migration (rules, hooks, agent `tools` lists with old names match nothing; mapping in `docs/tools.md`). Integration fix: two scenario rules still called `task`.

**Tests:** gofmt, vet, build and the full `go test ./...` green.

**Open owner decisions:** ReportFindings/Workflow not built; TodoWrite vs TaskCreate/Get/List/Update; user memory hidden from the model (overrides D12); Agent without model enum, `isolation: "remote"` refused; product tools (DesignSync, Artifact*, PushNotification) not offered.

**In flight:** config lead with four sub-branches.

## 2026-12-07 19:45 CET: MCP OAuth callback page (v0.1.34)

**Landed on `main`:** cherry-pick of `0cbe8be1` from `worktree-agent-config-mcp`: the loopback `/callback` handed the code over before writing the page, and the token exchange closed the server mid-response (the EOF that failed v0.1.32's first release build; a browser could show a broken page). The page (Claude Code's texts) is written and flushed first; the server shuts down gracefully (3 s). `TestOAuthCallbackPageSurvivesShutdown`, -count=50 -race.

**Tests:** gofmt, vet, build clean; `go test ./...` at load 80-90 failed `TestClaudeCodeShapedFiles`, `TestSessionSocketRequiresAuthFirst` (package timeout) and `TestDaemonRestartReconnect` (package timeout); each passes alone.

## 2026-12-07 21:00 CET: prompt caching as Claude Code (v0.1.33)

**Landed on `main`:** `worktree-agent-promptcache` (CACHE-01..12): Claude Code 2.1.337's cache breakpoints (system blocks, last two messages), lifetimes (5m default, 1h by its env vars and settings, `extended-cache-ttl-2025-04-11`), disable switches, side requests (helpers uncached, `/btw` and compaction fork the conversation's request), auto mode classifier blocks, cache pricing; first-party base URL: identity + static part with `scope: global` + session part, `prompt-caching-scope-2026-01-05` and `cache-diagnosis-2026-04-07`; environment, model, deferred tools, skills and date as mid-conversation `role:"system"` notices (`<system-reminder>` for older Claude models and OpenAI-compatible providers). Captured Claude Code request skeletons and goldens per case.

**Tests:** gofmt, vet, build and the full `go test ./...` green.

**Release runs:** v0.1.32's release build failed once on `TestMCPOAuthSignInAndLocalScope` (EOF on the OAuth loopback callback; 30/30 locally); rerun started; the race goes to the config/MCP sub-agent.

**In flight:** config lead with four sub-branches; `worktree-agent-toolset` (owner: remove tools Claude Code lacks, e.g. `git_commit`, and rename every tool to Claude Code's names).

## 2026-12-07 20:00 CET: shell results, background wake-ups, CI (v0.1.32)

**Landed on `main`:**
- `worktree-agent-emptyerr` follow-up (TOOL-87): a timeout sends SIGTERM to the group, then SIGKILL after 1.5 s (exit 143); stdout and stderr in one stream for the model; Claude Code's notes (`Shell cwd was reset to …`, `<sandbox_violations>`); a stop keeps the output written before it (new `execution.OutputReader`, shim `S`/`z` frames); transcript texts as Claude Code.
- `worktree-agent-bgwake` (BG-33..36): Claude Code's background texts word for word; monitor, agent and stopped-task notices as `<task-notification>` in Claude Code's frames; idle sessions woken by a notification turn; `schedule_wakeup` refuses only wake-ups under 1200 s while subagents run.
- `worktree-agent-ci`: CI fixes (macOS socket path lengths, handover race, golden `-update` scope, flaky tests).

**Tests:** gofmt, vet, build and the full `go test ./...` green.

**In flight:** `worktree-agent-promptcache` (done, next release), config lead with four sub-branches.

## 2026-12-07 18:00 CET: release build fixed (v0.1.31)

**Landed on `main`:** `TestUnixSocketIsPrivate` took the home store's `.scheduled_tasks.json.tmp.*` file for the socket's staging directory (both start with `.s`), which failed the release builds of v0.1.29 and v0.1.30 (no binaries published for them). The check now matches only the staging directory. v0.1.31 carries everything of v0.1.29 and v0.1.30.

## 2026-12-07 17:30 CET: failed tool calls are never sent empty (v0.1.30)

**Landed on `main`:** `worktree-agent-emptyerr`: root cause of the owner's stuck sessions (`tool_result: content cannot be empty if is_error is true`): a command that killed its own shell (`pkill -f`, `xargs kill`) with no output gave the model empty text with `is_error: true`. Now as Claude Code 2.1.337: `Exit code N`, `Command timed out after …`, then the output; `Command failed with no output` / `(<tool> completed with no output)` in both adapters; exit code 1 of grep/diff/test is no error; stored empty results are rebuilt from `exit_code`/`timed_out`/`timeout_ms`, so stuck sessions recover on their next turn (TOOL-85, TOOL-86).

**Tests:** gofmt, vet, build clean; `go test ./...` failed `TestShimAdoptEndedAndStopAdopted` and `TestCtrlCTwiceExitsAndRestoresTerminal/40x12` under load; both pass alone.

**Fable limit:** every Fable agent stopped (limit resets 2026-12-11 20:00 CET); relaunched on Opus 5.5 in their worktrees (owner rule): promptcache, emptyerr follow-up (SIGTERM timeout, stream joining, notes), config lead with four sub-branches (WIP saved), bgwake (WIP saved), ci (WIP saved).

## 2026-12-07 16:30 CET: ~/.sxh storage and auto mode (v0.1.29)

**Landed on `main`:** `worktree-agent-ccstore`: sxh's files live in `~/.sxh`, `~/.sxh.json` and `<project>/.sxh`, laid out as Claude Code's `~/.claude` (STORE-01..15; `storage.status`, `storage.cleanup`); no migration in code (owner decision: not at 1.0, new places enforced; the move by hand is in `docs/cc-parity/claude-storage.md` §7); sessions idle for more than 30 days are removed by default (`cleanupPeriodDays`); Claude-Code-shaped files written from the database; e2e scripts run in a temporary HOME. `worktree-agent-automode`: sessions start in auto mode (`⏵⏵ auto mode on (shift+tab to cycle)`), classifier-gated in the daemon, blocked-action notices, `/permissions` Recently blocked and Auto mode tabs, bypass with Claude Code's rules (PERM-07/10/15/23..36, LAUNCH-09; `subagent.blocked`, `permission.auto_mode.*`).

**Tests:** gofmt, vet, build clean; `go test ./...` failed only `TestLiveTUI5CtrlBPromotes` (known load flake, passes alone).

**Upgrade warnings:** a first start of 0.1.29 sees no files of 0.1.27 until they are moved by hand, and removes sessions idle for more than 30 days unless `cleanupPeriodDays` is set.

**In flight:** `worktree-agent-config`, `worktree-agent-emptyerr`, `worktree-agent-bgwake`, `worktree-agent-promptcache`, `worktree-agent-ci`.

## 2026-12-07 15:00 CET: agents hub jobs, names, replies (v0.1.28)

**Landed on `main`:** `worktree-agent-hubjobs`: rows without a name show the first three words plus `…`, then a daemon-generated 2-4 word title typed over it; Enter on a shell job opens its raw output full screen on a pty (keys go to the job, Ctrl+C interrupts, Ctrl+Z returns); a reply to a running job is its input, a finished job refuses (`That session isn't running — restart it first`); `starting…` until the first output; a job waiting at a prompt is under `Needs input`; a finished `✻` retires to `∙` after an hour; Esc in a root hub exits; Ctrl+C arms the exit, `Cleared · ctrl+y to restore`; exit 127 text as Claude Code (HUB-29..36; features `shell_terminal`, `overview_intent`, `session_auto_name`, `overview_shell_waiting`). Integration fix: the scenario-script test allows the daemon's `namer` rule.

**Tests:** gofmt, vet, build clean; `go test ./...` failed `TestShellTerminalInterrupt` under load (passes alone 3/3) and `TestScenarioScriptIsValidJSON` (fixed on merge).

**Held back:** the `~/.sxh` storage branch (failing tests, and the owner dropped automatic migration: new paths only, migration as docs); `worktree-agent-automode` (done, waits for storage because it contains its earlier commits).

**In flight:** `worktree-agent-ccstore` (no migration code, retention default 30 days, Claude-Code-shaped files, hermetic e2e scripts), `worktree-agent-config` (settings and CLI as Claude Code, many providers and models), `worktree-agent-emptyerr` (empty error tool_result rejected by Anthropic), `worktree-agent-bgwake` (background work wakes the model as Claude Code).

## 2026-12-07 13:00 CET: denied and interrupted calls (v0.1.27)

**Landed on `main`:** `worktree-agent-wakeint` follow-up: denied and interrupted call rows as Claude Code 2.1.337 (BG-32).

**Tests:** full `go test ./...` green apart from load flakes that pass alone.

## 2026-12-07 12:30 CET: wake-ups and the interrupt (v0.1.26)

**Landed on `main`:** `worktree-agent-wakeint`: root cause of the owner's "Interrupted" wake-up rows: a wake-up due during a turn was queued and started as soon as Esc stopped the turn, and the other pending wake-ups stayed armed. Now, as Claude Code 2.1.337: a due wake-up waits for an idle session; Esc/Ctrl+C stopping a turn (and Esc/Ctrl+C on an idle session with an empty composer) cancel pending wake-ups with `Pending wakeup cancelled`; a draft or a repeat within 1 s keeps them; goal check-ins and recurring schedules are kept; the wake-up turn reads `∷ Agent resuming /loop wakeup (<time>)`; interrupted rows dim (BG-32; `schedule.wakeups.cancel`, `schedule.wakeups_cancelled`, feature `wakeup_interrupt`).

**Tests:** gofmt, vet, build clean; `go test ./...` failed only `TestApprovalDecidedBySDKClient/approve` under load; passes alone 3/3.

**In flight:** `worktree-agent-automode`, `worktree-agent-hubjobs`, `worktree-agent-ccstore` (`~/.sxh` mirrors `~/.claude`), `worktree-agent-wakeint` follow-up (interrupted row after a denied permission, to verify against Claude Code).

## 2026-12-07 11:00 CET: agent panel and footer pills (v0.1.25)

**Landed on `main`:** `worktree-agent-agentpanel` (Fable, relaunched on Opus 5.5 after repeated 529s): the agent panel under the footer (`● main`, one row per subagent: type, description, elapsed, tokens; ↓ to the pill, `main`, the agents; Enter views an agent; `x` stops; Esc back), footer pills as Claude Code 2.1.337 (`1 shell`, `N background tasks` once agents run beside shells, a subagent's shells counted; `← N agents` counts other sessions waiting, not subagents), `subagent.shells` event (feature `subagent_shells`), tasks dialog lists a subagent's shells (AGENT-20; AGENT-06, AGENT-07, BG-02 updated).

**Tests:** gofmt, vet, build clean; `go test ./...` failed only `TestDaemonStartHonoursSXHConfig` and `TestHubRowGlyphsLikeClaudeCode` under load; both pass alone 2/2.

**Owner decisions:** auto mode stays Claude Code's (classifier-gated; the auto = bypass idea was reverted); bypassPermissions is kept because Claude Code 2.1.337 has it, with its rules. No `√ Update installed` row.

**In flight:** `worktree-agent-automode`, `worktree-agent-hubjobs`, `worktree-agent-wakeint` (automatic turns after an interrupt all read `Interrupted`).

## 2026-12-07 09:30 CET: hub shell jobs, stopped sessions, start state (v0.1.24)

**Landed on `main`:** `worktree-agent-hubshell` (Fable, resumed after an API 529): `!cmd` jobs dispatch asynchronously (`session.shell {async}`), live under Working with the last output line, end with `∙` and Claude Code's texts (`exit 3 — bad`, `SIGKILL (137)`), Ctrl+X stops them (`session.shell_cancel`); stopped sessions read `stopped`; plain `sxh agents` sits on a hidden `hub_holder` session and starts on `nothing running`; finished model sessions show a steady `✻` with their final text (HUB-25..28; features `shell_async`, `overview_shell`, `overview_stopped`, `overview_result`, `hub_holder`; migration 0034).

**Tests:** gofmt, vet, build and the full `go test ./...` green.

**In flight:** `worktree-agent-automode`, `worktree-agent-agentpanel` (relaunched on Opus 5.5 after repeated Fable 529s), `worktree-agent-hubjobs` (job names, Enter opens the output view, replies to finished jobs refused, the rest of §9.7). Owner rule: agents must close every difference; no leftover lists.

## 2026-12-07 08:30 CET: /goal status rows as Claude Code (v0.1.23)

**Landed on `main`:** `worktree-agent-goalrow`: `◯ Goal not yet met… continuing` (dim), `✔ Goal achieved (1m · 3 turns · 953 tokens)` with the largest duration unit, Ctrl+O adds `Goal:` and `Reason:` lines, rows above the turn summary, the `Continuing toward the goal` row removed (BG-31). The `◎ /goal active (48m)` indicator already matched.

**Tests:** gofmt, vet, build clean; `go test ./...` failed only `TestEventLanesLag` (latency under load), which passes alone 2/2.

**In flight:** `worktree-agent-automode` (auto mode, labels word for word), `worktree-agent-hubshell` (live shell jobs, stopped state), `worktree-agent-agentpanel` (agent panel, footer pills). The last two stopped on an API 529 overload and were resumed.

**Open for the owner:** the `(ctrl+o to expand)` hint on goal rows (Claude Code's fullscreen renderer hides it, its classic renderer shows it); `✘ Goal couldn't be achieved` needs an `impossible` verdict in the daemon's evaluator.

## 2026-12-07 06:40 CET: skills, question timeout, trust default, hub and footer alignment merged (v0.1.19 to v0.1.22)

**Landed on `main`:**
- v0.1.19, `worktree-agent-skillinvoke`: `/my-skill` runs as a command turn. The transcript keeps `/name args`; the model gets Claude Code's `<command-message>`/`<command-name>`/`<command-args>` tags plus the SKILL.md body as a hidden block (`turn.submit {command}`, feature `command_invocation`; CMD-57..59). Template positional arguments now count from 0 (`$0` first), as in Claude Code.
- v0.1.20, `worktree-agent-askafk`: `askUserQuestionTimeout` (`never`|`60s`|`5m`|`10m`, default none) with the `auto-continue in Ns · any key to stay` countdown and Claude Code's "No response after Ns" text (TOOL-80, TOOL-81); `workspace.require_trust` defaults to true, `-p` and non-interactive creates pass `untrusted: "allow"`, the home folder's Yes lasts one run (TOOL-82..84).
- v0.1.21, `worktree-agent-hubalign`: selection after a removal as `claude agents` 2.1.337 (same index, clamped; HUB-23); footer, `?` grid, find, peek, headers and empty state aligned (HUB-24). Ctrl+R rename re-verified on 2.1.337 (unchanged).
- Study: `docs/cc-parity/hooks-lifecycle-study.md` (Claude Code hooks on skills, AskUserQuestion, trust).

**Tests:** gofmt, vet, build clean at each version. Full `go test ./...` failures were load flakes that pass alone 3/3 (`TestStalledRunningTurn`, `TestMonitorHooksAsShell`, `TestTypedDecodingOfRealTraffic`, `TestLiveTUI5CtrlBPromotes`).

**Blocker:** the release workflow does not start for v0.1.19 onward: GitHub refuses the jobs ("recent account payments have failed or your spending limit needs to be increased"). Owner to fix billing, then re-run the release runs.

- v0.1.22, `worktree-agent-footer`: session footer as Claude Code 2.1.337: mode indicator always shown (`⏸ manual mode on`), dim `(shift+tab to cycle)` after a non-default mode, hint order and draft rule, narrow-width cuts (COMP-38..40; study `docs/cc-parity/footer-parity.md`). Full `go test ./...` green.

**Open:** hub `!` shell jobs dispatch synchronously and show `idle` while running; stopped sessions read `idle` (Claude Code: `stopped`); Claude Code's interactive default permission mode is `auto`, sxh's is not.

## 2026-12-06 22:05 CET: past session's Claude Code gaps closed (v0.1.18)

**Landed on `main`:** `worktree-agent-ccgaps` (fast-forward): `/add-dir <path>` asks "Yes, for this session / Yes, and remember this directory / No" after `session.add_dir {check}`, remember saves to local settings (TOOL-75); Tab completion in the /add-dir dialog (TOOL-76); `/cd` moves the whole session with `session.move` and Claude Code's trust prompt (TOOL-77); `ask_user_question` extended questions (text, number, title, skip) behind `tools.ask_user_question.extended` (TOOL-78) and HTML previews behind `tools.ask_user_question.preview_format` (TOOL-79). New features: `add_dir_check`, `session_move`, `extended_questions`.

**Tests:** gofmt, vet, build clean; `go test ./...` fully green (slash-menu goldens regenerated for the new /cd description).

**Open:** /cd does not port Claude Code's project MCP approval after the move; directory completion reads the client's file system; subagent isolation still starts from HEAD; `exit_worktree` does not check other live sessions or tmux.

## 2026-12-06 21:25 CET: past-session worktree work and two owner requests merged (v0.1.17)

**Landed on `main`:** `worktree-agent-ccgaps` (fast-forward): `exit_worktree remove` refuses while a task runs in the worktree (TOOL-72); `worktree.base_ref` fresh|head for `enter_worktree` (TOOL-73); `.claude` no longer a protected directory (TOOL-74); ToolSearch accepts Claude Code tool names (TOOL-70); troubleshooting note on the provider key coming from the daemon's environment.

**Tests:** gofmt, vet, build clean; `go test ./...` fully green on the branch head.

**Open:** subagent isolation and `session.create` worktrees still start from HEAD; other-live-session and tmux checks in `exit_worktree` not done.

## 2026-12-06 18:15 CET: remaining tool gaps merged (v0.1.13 to v0.1.16)

**Landed on `main`:** `worktree-agent-toolsearch` (v0.1.13: rarely used built-ins deferred behind ToolSearch, `tools.defer_builtins`; TOOL-55..59), `worktree-agent-cmdnoarg` (v0.1.14: /output-style list, /add-dir dialog, silent /rewind, /add-dir and /cd texts; TOOL-65..69), `worktree-agent-worktree` (v0.1.15: `enter_worktree`/`exit_worktree` move the session, `task` `isolation: "worktree"`; TOOL-50..54), `worktree-agent-askweb` (v0.1.16: `ask_user_question` previews and annotations, `web_fetch` domain safety check; TOOL-60..64). Implementers ran on Fable. Conflicts only in requirements.md and traceability.json/md, resolved by keeping both sides.

**Tests:** gofmt, vet and build clean for each version. `go test ./...`: v0.1.13 and v0.1.14 fully green; v0.1.15 failed only `TestEventLanesLag` (latency threshold, under load; 3/3 alone), v0.1.16 only `TestParentPollingIsRefusedAndNoticeIsSingle` (load timing; 180 runs at -cpu 1,2,8 and 20 with -race pass). Live on the gateway (gpt-6-luna): the model loaded `web_fetch` with ToolSearch `select:web_fetch`, the domain check passed, and it returned "Example Domain".

**Decisions:** `web_fetch`'s domain check is on by default, as in Claude Code (`web.fetch.skip_preflight` turns it off). New rule: always commit and push often.

## 2026-12-06 12:52 CET: tool alignment merged (v0.1.9 to v0.1.12)

**Landed on `main`:** `worktree-agent-readnb` (v0.1.9: read_file/Read, search_files/Glob, notebook_edit; TOOL-20..27), `worktree-agent-web` (v0.1.10: web_fetch, web_search; TOOL-10..17), `worktree-agent-toolaudit` (v0.1.11: remaining tools, enter_plan_mode, Claude Code call aliases; TOOL-30..41), `worktree-agent-localrec` (v0.1.12: twenty slash commands keep their outcomes as Claude Code does; feature local_command_display). Merge conflicts in requirements.md, traceability.json, tools.md, loop.go and aliases.go were resolved by keeping both sides.

**Tests:** gofmt, vet and build are clean. `go test ./...` passes with `TMPDIR=/var/tmp/sx`, except `internal/runtimedir` (socket path too long there), which passes with the default `/tmp`. Two TUI tests no longer depend on the temp path's length.

**Blockers:** `/tmp` tmpfs full (12G); see ANSWERS.md. The Fable model needs usage credits; implementers ran on Opus 5.5.

## 2026-12-06 (later): implementers relaunched after usage limit

The four implementers stopped on the 5-hour usage limit at about 07:08. Their branches hold partial work: `worktree-agent-web` (8966101, plus uncommitted route and docs), `worktree-agent-readnb` (c4ca0ef, plus three untracked tests), `worktree-agent-localrec` (42635b3, plus uncommitted TUI edits), `worktree-agent-toolaudit` (e6720d1 audit doc, plus uncommitted alignment edits). Four new Fable agents took over the same worktrees and branches to finish them.

## 2026-12-06 06:45 CET: full tool alignment started

**In flight:** `worktree-agent-web` (web_fetch, web_search; TOOL-10..19), `worktree-agent-readnb` (notebook_edit, read_file, search_files; TOOL-20..29), `worktree-agent-localrec` (local command records for twenty commands as Claude Code keeps them), `worktree-agent-toolaudit` (remaining tools; TOOL-30..49).

## 2026-12-06 06:25 CET: read-before-write and Grep parity (v0.1.7); /export local command records (v0.1.8)

**Landed on `main`:**
- v0.1.7, `worktree-agent-editgrep`: `edit_file`/`write_file` require a prior read (TOOL-01, refusal before the gate, read state forgotten on compaction); `search_text` is Claude Code's Grep (TOOL-02). Features `tool_read_before_write`, `tool_grep`; `docs/cc-parity/edit-grep.md`.
- v0.1.8, `worktree-agent-localcmd`: `session.record_local_command` (feature `local_commands`, item `local_command`, event `local_command.deferred`); `/export` outcomes stay in the transcript and reach the model (CMD-20).

**Tests:** gofmt clean; vet, build and the full `go test ./...` pass on merged main at both versions.

**Blockers/decisions:** both Fable/Opus agents stopped on the weekly usage limit; the integration owner finished both branches. Open for the owner: which other commands should record their output instead of a notice; web tools, notebook editing and `read_file` line numbers/images.

## 2026-12-06 02:10 CET: /export menu and `!` naming, model-facing texts name sxh (v0.1.6); edit/grep and local command records in flight

**Landed on `main`:** v0.1.6, `worktree-export-parity2` (c0f0f53; merge 9506cfc).
- The `/export` menu hides option numbers and lists descriptions in a column, as Claude Code does (`dialogs.Select` HideIndexes/DetailColumn).
- A session holding only `!` commands is named after the first one (`<bash-input>cmd</bash-input>` slug).
- Owner decision: texts given to the model name sxh: the idle check-in pause, the `!` command caveat, the preview escape note.

**Tests:** gofmt clean; vet, build and the full `go test ./...` pass on merged main.

**In flight:**
- `worktree-agent-editgrep`: `edit_file`/`write_file` require a prior read, as Claude Code's Edit/Write do; `search_text` gets Claude Code Grep's options and output.
- `worktree-agent-localcmd`: durable local command records (`/export` results stay in the transcript and reach the model, as in Claude Code).

**Open:** no web fetch/search tools, no notebook editing; `read_file` has no line numbers and reads no images or PDFs (owner to decide).

## 2026-12-06 01:35 CET: /goal deferral while background work runs (v0.1.4); file tools outside the workspace (v0.1.5)

**Landed on `main`:**
- **v0.1.4:** `worktree-agent-goaldefer` (2f5bd7c, 31f59e6, a3ea44c; merge 5b62eed).
  - A turn that ends while background work runs (subagents, processes, command monitors) is no longer evaluated against the goal. sxh defers the evaluation, as Claude Code 2.1.336 does.
  - It sends Claude Code's "Goal check-in" texts as `<task-notification>` messages at 30, 60 and then every 120 min. After 3 idle check-ins they pause until the user sends a message.
  - The goal is evaluated normally once a turn ends with no work left (BG-30; events `goal.deferred`/`goal.checkin`; feature `goal_deferral`; config `goals.checkin_interval`).
  - Study: `docs/cc-parity/goal-deferral.md`.
- **v0.1.5:** `worktree-agent-toolscope` (d581d57, 0e1096b, 894509a; merge 2e5099d).
  - `read_file`, `write_file`, `edit_file`, `list_directory`, `search_files` and `search_text` reach any path, as Claude Code's tools do. A path outside the working directories (the workspace plus add-dirs) goes through the permission gate:
    - reads and edits ask in default mode, edits also ask in acceptEdits, writes are denied in plan mode;
    - bypassPermissions allows;
    - deny rules, protected paths and the daemon's state still win, checked both on the path as written and on where its symlinks land.
  - The search tools gained a `path` parameter. Shell commands that name an outside path ask even under a command grant (PERM-16, PERM-22; feature `tool_paths_outside`).
  - Study: `docs/cc-parity/tool-scope.md`.
  - The shipped rules allow reads only through the default effect, which does not cover paths outside, so outside reads ask by default.

**Tests:** gofmt clean; vet, build and the full `go test ./...` pass on merged main for v0.1.4 and v0.1.5. The traceability conflict from the merge was resolved by regenerating the table. The v0.1.4 and v0.1.5 releases are published (Linux and macOS, amd64 and arm64).

**Open:**
- Goal deferral state is kept in memory, so a daemon restart forgets it.
- A check-in at a turn end starts a new queued turn instead of continuing the same turn.
- Deferral also applies to subagent sessions.
- There is no "turn ended early" re-prompt.
- The model-facing paused check-in text names "Claude Code" (copied word for word).
- Outside paths: a search outside, or a symlink escape, can only be approved once; no diff preview for outside edits; shell checks miss `../` paths; there is no `blockReadsOutsideWorkingDirectories` setting.

## 2026-12-05 20:55 CET: /export in the session's directory, `!` command parity, question and hub rename dialogs; v0.1.1 to v0.1.3

The two agents of the 15:30 batch stopped on the usage limit. They were relaunched on Fable in the same worktrees and finished.

**Landed on `main`** (each merge bumps the version and is tagged, per the new rule in `CLAUDE.md` / `AGENTS.md`):
- **v0.1.1:** `worktree-export-cwd` (466f32d, d5b27e8). Owner bug report: `/export` wrote the file outside the working directory. The cause was that a relative name was resolved against the directory the TUI started in (`--workspace`/launch cwd). It is now resolved against the session's current directory (where `!` commands run; `/cd` and `!cd` move it), which the TUI tracks from `shell.cwd_changed` (`state.Session.Cwd`). This was checked live against Claude Code 2.1.336 in tmux, and the rest of `/export` now behaves the same way: `.txt` is added to a name with no extension and parent folders are created; `/export <file>` refuses an existing file (`Couldn't export conversation: the file already exists · run /export to overwrite it`); the menu asks `Overwrite this file?` (No, change the name · Yes, overwrite); Esc in the name field returns to the menu; the result reads `Conversation exported to <path>`; the default name is `<YYYY-MM-DD-HHMMSS>-<first prompt slug>.txt` (CMD-20).
- **v0.1.2:** `worktree-agent-bangparity` (f59079d, 95c8ce9, ad5f0be, 2da5370). Exit notices use Claude Code's `<task-notification>` XML inside the `[SYSTEM NOTIFICATION - NOT USER INPUT]` frame. Messages about backgrounded `!` commands use Claude Code's exact wording; `TaskStop` and `Read` are hidden aliases of `process_stop`/`read_file`. `read_file` can read the session's own process logs and saved output by absolute path, and takes line `offset`/`limit`. Older `!` outputs collapse to 3 rows plus `… +N lines`, and ctrl+o expands them (BG-05, BG-29, COMP-19; features `task_notification_xml`, `tool_aliases`). f59079d does not build on its own. Also in v0.1.2: CI test fixes (a46812f).
- **v0.1.3:** `worktree-agent-tuidialogs` (6b4845f, 8ab1479, e8b6f54, f17b1d3, 9c4d126, 05bbaa3).
  - The footer label for bypassPermissions is now `⏵⏵ auto on` (owner decision, PERM-08).
  - The question dialog's "Type something." row sits at the options' column with a drawn inverse caret, and its hint reads `ctrl+g to edit in Vim` (PLAN-06/07).
  - The hub Ctrl+R rename prefills only a name the user chose: a derived name gives an empty field. This uses metadata `name_source: user`, set by `session.update` and `--name` (feature `session_name_source`; HUB-22).

**Release:** the v0.1.1 release failed in `verify` on `TestDaemonFallsBackFromUnusableXDGRuntimeDir`. That is a test bug which has failed CI since earlier today: where XDG_RUNTIME_DIR is a file, the reason quotes `<xdg>/sxh`. The fix is in v0.1.2. The tag was not moved, so v0.1.1 has no published release. macOS CI also failed `TestExportToFile` because a long temp path wraps (fixed). Two older macOS failures remain: `TestConfigBrokenFileIsNotOverwritten` and `TestDaemonContext`.

**Tests:** gofmt clean; vet and build pass. The full `go test ./...` on merged main passed for v0.1.2 and v0.1.3. The v0.1.2 and v0.1.3 releases are published (Linux and macOS, amd64 and arm64). For v0.1.1, three tests failed under load (load average 37 to 75, two agents testing at once): `TestEventLanesLag`, `TestSubmitStreamedAnswer` and `TestScreenReaderUserSettingAndTurnMarks`. All three passed on re-run.

**In flight:** none.

**Open:**
- Older macOS CI failures (above).
- The Claude Code half of `scripts/e2e-hub-parity.sh` (`WITH_CLAUDE=1`) exits at once in tmux.
- `!` parity gaps listed in `docs/cc-parity/midturn-queue.md`: sxh task ids and paths; aliases shown under the sxh names; no "still running" check-ins or monitor XML.
- `/export` option descriptions show after ` · ` instead of in a column.

## 2026-12-05 15:20 CET: @-mention space, session-first history, footer shells pill merged

**Landed on `main`:** `worktree-agent-tuialign` (merge 8ac7841; 444a9b4, e9d8e70, 852b5c6, 7a5849d), checked against Claude Code 2.1.336 (bundle and live):
- Accepting an @-mention row (file or directory) with Enter or Tab inserts `@path ` with a trailing space and closes the menu. Tab first completes the rows' common prefix. Directory rows read `+ dir/` (COMP-17).
- Up/Down history: the workspace's 100 newest prompts, this session's first, then the workspace's other sessions; other workspaces never appear (Claude Code `readForProject`). Ctrl+R starts everywhere, Ctrl+S cycles session/project/everywhere, wording `search prompts:` / `no matching prompt:` (COMP-05, COMP-06).
- Footer: the tasks pill (`N shells`) comes right after the mode and is never dropped before the hints, with `↓ to manage` last, as in Claude Code. Root cause: the pill was the lowest-priority segment and was cut first on narrow rows. The label stays `⏵⏵ bypass permissions on` (Claude Code's bypassPermissions indicator; "auto on" is not a Claude Code label, `auto mode on` is a mode sxh does not have). `dontAsk` now reads `don't ask on` (BG-02, PERM-08).

**Tests:** gofmt clean; vet, build and `go test ./... -count=1` pass on merged main.

**In flight:** none.

**Open (footer/composer):** agents pill order and first-Down target with two pills; narrow rows drop whole hints instead of cutting them with `…`; the @ menu starts with the first row selected (Claude Code: none); `workspace.files` does not list the queried directory itself (the TUI adds it); history uses the TUI's `--workspace` for sessions opened from another workspace in the hub.

## 2026-12-05 14:45 CET: running turns and background shells survive daemon restart and crash

**Landed on `main`:** `worktree-agent-turnsurvive` (merge 7f8250d; d0c5cb0, 8277cc9, ea5e32f, dc83ee2, 33830ee):
- Turns (ARCH-18, feature `turn_resume`): on a planned restart a turn still running when the drain expires is suspended (`turn.suspended`) and the successor resumes it (`turn.resumed`). After a crash the next daemon resumes RUNNING and WAITING_FOR_APPROVAL turns. A tool call left without a result gets an interrupted error result and is not re-run, except read-only calls and calls still waiting for approval. At most 2 crash resumes; the 3rd crash leaves the turn INTERRUPTED (`daemon_crash`).
- Background shells (ARCH-19, feature `shell_adopt`): each runs under a `__sxh_procshim` process in its own session, with a ring log and a status file. The next daemon adopts it: output, completion notice, stop and kill keep working.
- Live: `scripts/e2e-session-sockets.sh` steps 5-6 (restart with `-drain 1s` and kill -9, gateway gpt-6-luna): 49 PASS, 0 FAIL.
- Merge conflicts (requirements, traceability, `internal/application/doc.go` recovery list) resolved by keeping both branches' changes; ARCH-17 and ARCH-18/19 stay side by side.

**Tests:** gofmt clean; vet, build and `go test ./... -count=1` pass on merged main.

**In flight:** `worktree-agent-tuialign` (space after an accepted @-mention, per-session/project prompt history, `N shells` footer pill and permission-mode label as in Claude Code).

**Open:** a model call in flight at a restart is made again; a foreground tool call or `!` command still running ends with the daemon (reported as interrupted); monitors are not re-armed; HTTP listener not handed over; systemd Type=simple.

## 2026-12-05 13:55 CET: per-session event lanes merged; docs PR #6 on main

**Landed on `main`:** `worktree-agent-evlanes` (merge 203898d; e02129d, a8f7559, 2de1392, branch merge 8d87df3): one delivery lane per session in `internal/events/dispatcher` (commit hand-off, outbox read only for gaps and recovery, worker pool round-robin, 64 entries per turn), and a FIFO in-process gate in front of SQLite `BEGIN IMMEDIATE`. Under another session's flood, B's commit-to-bus p99 dropped from 0.6-1.25 s to 0.2-5 ms. The requirement was renumbered ARCH-17, because ARCH-16 is the socket restart work. Owner's docs PR #6 (00458aa: getting started, installation, adding skills, troubleshooting, SDK, ANSWERS entries) fast-forwarded first. The main checkout's older uncommitted drafts of those files were a subset of the PR and were set aside.

**Tests:** gofmt clean; vet, build pass; `go test ./... -count=1` pass on the merged tree, except `internal/tui/app`, which failed once under load (~13) and passed on rerun.

**In flight:** `worktree-agent-turnsurvive` (Fable, relaunched after the 5-hour limit stopped it with no commits): running turns survive a crash or a drain timeout (ARCH-18), and session background shells run outside the daemon and are re-adopted (ARCH-19).

**Note:** checks now run in a detached worktree (`.claude/worktrees/check-main`). In the main checkout Go's VCS stamping fails because the repository belongs to another user, and the wildcard safe.directory override is no longer allowed. Git commands use `-c safe.directory=<path>`.

## 2026-12-05 18:40: session sockets survive daemon restart and crash

**Landed on `main`:** `worktree-agent-sockrestart` (merge 2ce0e45; 61a03b7, 0c00cfb, 4f2484b): planned restart (`sxh daemon restart`, `runtime.restart`, SIGHUP, autostart upgrade) hands the control and session listening sockets to the new process by fd inheritance (same inodes, no refused connection; ~0.2 s); after kill -9 the daemon rebinds each open session's socket at the same path with the same token; TUI and SDK reconnect and resume from the last sequence, silent under 2 s. Feature `daemon_restart`. ARCH-16; `scripts/e2e-session-sockets.sh` restart and kill -9 steps PASS live.

**Tests:** gofmt clean; vet, build, `go test ./... -count=1` pass (98 packages ok).

**In flight:** `worktree-agent-evlanes`.

**Open:** a turn running in the daemon is interrupted by a crash or by a restart longer than `-drain`; session background shells stop at restart; HTTP transport not handed over; systemd Type=simple needs Type=forking/pid file for restart.

## 2026-12-05 18:10: SXH_* twins and per-project network env merged

**Landed on `main`:** `worktree-agent-envalias` (merge f4fdeaa; a0a8702..48070e5): `internal/envx` alias table, SXH_ wins, every CLAUDE_CODE_/CLAUDE_/ANTHROPIC_ name read or set by sxh has an SXH_ twin (source scan test) (NET-22); per-session environment for the daemon's own requests (model calls, discovery, MCP HTTP/SSE/OAuth, retries, headers, CA/mTLS, proxy) from user < project < local < managed settings env, without touching the process env (NET-23); live case H (two workspaces, two proxies, one direct) PASS.

**Tests:** gofmt clean; vet, build pass; `go test ./...` pass except `internal/extensions/module` TestMonitorHooksAsShell once under full load (3/3 alone).

**In flight:** `worktree-agent-evlanes`, `worktree-agent-sockrestart`.

**Note:** another session has uncommitted doc edits in the main checkout (ANSWERS.md, README.md, docs/getting-started.md, docs/installation.md, docs/adding-skills.md); left for it to commit.

## 2026-12-05 16:55: one-daemon differences and SXH_* aliases in flight

**In flight (Fable):** `worktree-agent-evlanes` (per-session event lanes), `worktree-agent-sockrestart` (sockets survive daemon restart, client resume), `worktree-agent-envalias` (SXH_* twins for CLAUDE_CODE_*/CLAUDE_*/ANTHROPIC_*; project settings env for the daemon's own requests).

**Note:** Agent worktree isolation is refused here (repo owned by another user, safe.directory); worktrees are created by hand with `git worktree add`.

## 2026-12-05 16:40: networking aligned with Claude Code 2.1.336 (both branches merged)

**Landed on `main`:**
- `worktree-agent-netout` (merge 0711a03; 1ed7d15..e4b86e9): one outbound transport for providers, model discovery, MCP HTTP/SSE and OAuth: Claude Code proxy order, NO_PROXY matcher, NODE_EXTRA_CA_CERTS, CLAUDE_CODE_CLIENT_* mTLS, API_TIMEOUT_MS, retries (10, max 15, Retry-After, x-should-retry), X-Client-Request-Id, ANTHROPIC_* vars, settings-file `env` for the daemon, sandbox proxy chaining and SOCKS5. NET-01..21; `docs/cc-parity/networking.md`; live proxy check cases A-G PASS.
- `worktree-agent-sessionsock` (merge 4222806; af72917..66732e0): one socket per open session (`<runtime>/s/<short>.sock`, token auth, /tmp fallback, sibling names, reaping), session registry and key files in `<data_dir>/sessions`, Claude Code runtime-dir refusals and wording; graceful stop. ARCH-15; `docs/cc-parity/session-sockets.md`; lag benchmark (event p99 for the other session 5-67 ms -> 0.3-0.44 ms quiet, 109 -> 2.6 ms under load); `scripts/e2e-session-sockets.sh` PASS live.
- Traceability conflict resolved (both sides kept), regenerated: 468 requirements.

**Tests:** gofmt clean; `go vet`, `go build`, `go test ./... -count=1` pass on merged main (97 packages ok).

**In flight:** none.

**Open:** per-server MCP `timeout` field; CLAUDE_CODE_DISABLE_PROXY_SCHEME_REPAIR and CLAUDE_CODE_DISABLE_MTLS_RELOAD_ON_STALE_CONNECTION not read; no proxy auth helper; "config: config:" double prefix on fatal config errors; "(retrying)" logged on the last attempt; durable events of all sessions go through one dispatcher (0.3-5 s late under a flood, any socket mode). `tests/e2e` TestCompleteCodingAgentWorkflow failed once under load ~30 on the branch (10/10 alone; passed in the merged run).

## 2026-12-05 15:35: networking parity agents relaunched

**Landed on `main`:** nothing since 7072fcf.

**In flight (relaunched on Fable after the 5-hour rate limit stopped both at ~05:15, each taking over its own worktree and uncommitted edits):**
- `worktree-agent-sessionsock` (af72917..285e3e0 pushed): local sockets and IPC as Claude Code 2.1.336 (control socket, one socket per open session, messaging socket with `/tmp` fallback, session registry, lag benchmark, `docs/cc-parity/session-sockets.md`).
- `worktree-agent-netout` (1ed7d15, 67cc323 pushed): outbound network as Claude Code (proxy, NO_PROXY, CA, mTLS, timeouts/retries/headers, non-essential traffic, MCP HTTP/OAuth, web tools, sandbox proxy, `docs/cc-parity/networking.md`, live proxy check).

**Tests:** main unchanged since the last full pass.

## 2026-12-05: `!` Ctrl+B and large output merged; all four open items closed

**Landed on `main`:** `worktree-agent-midturn` (8a179d6, 83749a7, 9ab3df3), matching Claude Code 2.1.336 (live session .jsonl captures and bundle code):
- Ctrl+B on a running `!` command moves it to the background (new `session.shell_background`, feature `shell_background`; runs through the process manager with `StartedBy` user); no answer at once, the model answers on the completion notice. At `tools.shell_timeout` a `!` command moves to the background instead of being killed.
- Output over 30000 characters of a successful command is saved to a file; the model gets Claude Code's `<persisted-output>` block with a 2KB preview. Failed commands are cut at 30000 with no note. sxh's timeout/cut `<bash-note>` removed.
- COMP-19, BG-06; tests in internal/server/shell_background_l3_test.go, internal/application/shell_output_test.go, internal/tui/app/shell_background_test.go; `scripts/e2e-midturn-queue.sh` PASS live (steps 1-10).

**Tests:** gofmt clean; `go vet`, `go build`, `go test ./...` pass on the merge.

**In flight:** none.

**Open:** remaining `!` differences: report texts name sxh's tools (`process_stop`, `read_file`); completion uses sxh's exit notice, not `<task-notification>` XML; TUI does not collapse older previews; without the process manager a timeout still kills. `internal/extensions/module` TestMCPTaskStop ("session busy") failed once more in a loaded full run (passes alone).

## 2026-12-05: cascade delete and flaky-test fix merged

**Landed on `main`:**
- `worktree-agent-ab58962638a149110` (941fab8): a late durable item (tool call or assistant message) of an earlier model call no longer wipes the next call's streamed text; keyed by `item_id` on `message.delta` / `tool.started` (daemons without it keep the old behaviour). Root cause of the TestLiveQueuedSubagentNoticeIsHidden flake (2/120 before; 200/200 after, alone and under load). Reducer test TestLateDurableItemKeepsNextCallText; docs/protocol/turns.md notes event ordering.
- `worktree-agent-hubparity` (1f99433, bd46e2d): `session.delete` deletes the subagent tree (running subagents stopped first; refused with nothing deleted if one does not stop or a client is attached to any of them), answers `deleted_ids`; feature `session_delete_tree`. Hub drops the child rows. HUB-12; TestSessionDeleteTree, TestHubRemovedDropsSubagentRows, TestTUI5HubDeleteDropsSubagentRows; `scripts/e2e-hub-parity.sh` step 8 PASS live.

**Tests:** gofmt clean; `go vet`, `go build`, `go test ./...` pass after each merge.

**In flight:** `worktree-agent-midturn` (Fable): `!` with Ctrl+B, long `!` output saved to a file, timeout note, as Claude Code 2.1.336.

**Open:** under heavy parallel load `internal/agents` TestStalledRunningTurn and `internal/extensions/module` TestMCPTaskStop each failed once (pass alone and in clean full runs); not yet checked on earlier main.

## 2026-12-05 00:45: `!` as Claude Code merged; all agents done

**Landed on `main`:** `worktree-agent-midturn` (06aec70):
- `!` follows Claude Code 2.1.336: after the command the model answers (session.shell `respond`, turn source `shell`, no ❯ row; feature `shell_respond`); new `session.shell_cancel` (Esc cancels the command, restores it in `!` mode, records nothing); the model sees `<bash-input>` / `<bash-stdout>` / `<bash-stderr>` as Claude Code (no exit-code tag); `Running… (Ns)` row, `(No output)` on failure; queued `!` commands each wait for the previous answer. Documented in docs/protocol/workspace.md and docs/protocol.md.
- sxh-only commands run at once mid-turn (owner decision), pinned by TestSxhOnlyCommandsRunMidTurn.
- Live script `scripts/e2e-midturn-queue.sh` PASS (steps 1–8).

**Tests:** gofmt clean; `go vet`, `go build`, `go test ./...` pass on the merge.

**In flight:** none; all three agents finished and are merged.

**Open:** deleting a parent session leaves its subagent sessions (no cascade in the daemon); TestLiveQueuedSubagentNoticeIsHidden fails about 2 in 30 (TUI streaming); `!` gaps left: Ctrl+B does not background a user `!` command, no `<persisted-output>` for long `!` output.

## 2026-12-05 00:15: background-tasks follow-ups merged

**Landed on `main`:** `worktree-agent-ab58962638a149110` (0e3ba85):
- Flaky `internal/server` TestShellCwdPersistsInsideRootsAndSurvivesRestart fixed (20/20): the product was right (BG-29 hands an exit notice to the running turn, as Claude Code); the tests raced it. Same fix in TestShellDescriptionInApprovalAndBackgroundNotice and TestLiveQueuedSubagentNoticeIsHidden.
- `sxh daemon stop` stops the daemon of the given `--config`/`--socket` and no other: flags before a command apply to it, the pid file is `<socket>.pid`, and stop waits for the process to exit. Behaviour change: `sxh --config X <command>` runs the command (use `sxh -- <text>` for a prompt). LAUNCH-20.
- A foreground shell moved to the background (Ctrl+B) is reported to the model once. BG-29.

**Tests:** gofmt clean; `go vet`, `go build`, `go test ./...` pass on the merge.

**Open:** TestLiveQueuedSubagentNoticeIsHidden still fails about 2 in 30 (streamed text possibly cleared by a late message.created; TUI streaming).

**In flight:** mid-turn agent (`!` identical to Claude Code; sxh-only commands pinned as immediate).

## 2026-12-04 23:30: hub uses Claude Code's words; Ctrl+X deletes; footer without model

**Landed on `main`:**
- Footer: no model name (cceb655; owner decision, plan A2, CFG-09).
- `worktree-agent-hubparity` (a462c35): groups `Needs input` / `Working` / `Completed` (failed and stopped sessions under `Completed`, as Claude Code), counts `N awaiting input · N working · N completed`, title `N awaiting input · sxh agents`, conversation footer `← N agents`; the second Ctrl+X deletes the session (archive then session.delete); `/archive` in the peek still archives. Live script 21/21.

**Tests:** gofmt clean; `go vet`, `go build`, `go test ./...` pass on the merge.

**In flight:** mid-turn agent (`!` identical to Claude Code with the follow-up model turn; sxh-only commands pinned as immediate); background-tasks agent (flaky shell-cwd test, `sxh daemon stop` with `-config`, Ctrl+B-moved shell reported once). All three agents were stopped by the usage limit at about 19:00 and resumed at 22:37.

**Open:** deleting a parent session leaves its subagent sessions (the daemon does not cascade).

## 2026-12-04 18:30: agents hub and mid-turn queue merged; background-tasks agent relaunched

**Landed on `main`:**
- `worktree-agent-hubparity` (bdb66e6, merge ad2cb91): `sxh agents` aligned with `claude agents` 2.1.336: Ctrl+R rename in place, Ctrl+T/S/X, `?` grid, `/rename` from the peek, Claude Code's row glyphs (spinner `· ✢ * ✶ ✻ ✽` at 120 ms, steady `✻`, `∙` when done), colours, age frozen at the end, Ctrl+↑/↓ group jumps. Study `docs/cc-parity/agents-hub-parity.md`; live script `scripts/e2e-hub-parity.sh` (18/18).
- `worktree-agent-midturn` (d1d33dc): queued commands and `!` input run at turn end in order (async-command ordering bug fixed), queued prompts as one turn, `/goal` mid-turn, send-now cut, Ctrl+X Enter queues, `/clear` keeps the permission mode. Study `docs/cc-parity/midturn-queue.md`; live script `scripts/e2e-midturn-queue.sh` (17/17).

**Tests:** gofmt clean; `go vet`, `go build`, `go test ./...` pass on each merge.

**In flight:** background-tasks agent (Fable, `worktree-agent-ab58962638a149110`): flaky server shell-cwd test (BG-29 interaction), `sxh daemon stop` with `-config`, Ctrl+B-moved shell result delivered twice.

**Owner decisions pending:** hub group and count wording (`Needs you`/`Running`/`Idle` vs Claude Code's `Needs input`/`Working`/`Completed`), Ctrl+X archives rather than deletes; sxh-only commands that still run at once mid-turn; the model on the footer's right (A2).

## 2026-12-04 17:55: composer parity: goal indicator and notices above the composer

**Landed on `main`:** the notifications row (Claude Code 2.1.336): the row above the composer carries notices and `◎ /goal active (…)`, right-aligned; footer keeps mode and hints; the exit double-press replaces the footer; `? for shortcuts` only without the cycle hint; no `Goal set` / `Goal cleared` toasts. Study `docs/cc-parity/composer-parity.md`; rows BG-26, COMP-35.

**Tests:** gofmt clean; `go vet`, `go build` pass; `go test ./internal/tui/...` and `tests/tui` pass; full `go test ./...` passes apart from `internal/server` TestShellCwdPersistsInsideRootsAndSurvivesRestart, which is flaky under load and passes alone (package not touched). Live tmux check against Claude Code captures.

**In flight:** mid-turn queue agent (`worktree-agent-midturn`) and agents hub agent (`worktree-agent-hubparity`), both relaunched on Opus 5.5 after the usage limit, finishing their checks.

**Notes:** `gofmt -l .` at the root walks every agent worktree under `.claude/` and takes minutes; run it on `cmd internal pkg tests scripts *.go`.

## 2026-12-04 13:20: /goal parity, background notices (BG relaunch), footer cursor

**Landed on `main`** (167190c → 1519a41):
- /goal parity with Claude Code 2.1.336: a cancelled turn keeps the goal (unevaluated), a failed turn pauses it (`goal.paused` cause `turn_error`); "Goal set:" only for the goal's own prompt (messages delivered mid-turn or steered render by their own origin, `noticeTurn`); rows `❯ /goal <cond>` + `⎿  Goal set: …`, `❯ /goal clear` + `⎿  Goal cleared: …`; turnless marks skip item-less queued turns. Live script `scripts/e2e-goal-parity.sh` (CC=1 compares with Claude Code), passing.
- BG relaunch (fef37da, merged 13feff5): task notices handed to the running turn at the next tool round; queued notices run as one turn; `deliverNotice` retries and holds instead of dropping (paused sessions, shutdown, slow turn-start hooks); Esc restores only the user's own prompt (the cause of notices shown as queued `❯` prompts). Feature `notice_mid_turn`, row BG-29.
- Footer focus hides the composer cursor (BG-02), as Claude Code.

**Tests:** gofmt clean; `go vet`, `go build`, `go test ./...` pass on the merge; `make tui-e2e` passes; goal parity script PASS live (gpt-6-luna).

**In flight:** mid-turn queue / send-now parity study and alignment (Opus 5.5, `worktree-agent-midturn`).

**Notes:** pushes from this machine need `-c credential.helper='!gh auth git-credential'` (session user has gh login only). Agent worktree isolation is refused because of git dubious ownership; worktrees are created by hand.

## 2026-12-03 19:45: QUEUE-MT, PART-C, PART-X messaging, BG, hub notices, EXT-10, send-now, tool groups merged

**Landed on `main`** (4e8dcc8 → 778c5c9):
- QUEUE-MT: queued prompts are delivered mid-turn after each tool batch, in Claude Code's system-reminder wrapper.
- /btw panel: scrolling, browsing the last 5 exchanges, copy, fork and clear (Claude Code's keys and footer).
- PART-C: keys and commands (typing never answers a prompt, "Did you mean", workspace history, Ctrl+X Ctrl+K), headless key names.
- PART-X: cross-session messaging. Every live session can be addressed, rows read `name [ref]`, feature `message_any_session`.
- BG: every BG row done (BG-24 n.a.).
  - `cron_create`/`cron_list`/`cron_delete` are the only recurring tools.
  - Also landed: idle reaping, WebSocket monitors, plugin monitors, and the Background dialog's Scheduled and Goal sections (BG-27, BG-28).
- Hub notices: Claude Code's notification queue (8 s default, immediate preempts, fold, invalidates) and the 2.5 s footer timings (HUB-14, HUB-21).
- EXT-10: MCP elicitation, ToolSearch (deferred tools, `mcp.tool_search` auto), MCP tasks (auto-background after 2m), channels.
- Send-now: `turn.send_now` moves running shells and subagents to the background without stopping them; falls back to cancel while the model is answering (COMP-30).
- Tool groups: Claude Code's collapsed read/search/shell/MCP groups, reconciled with PART-R's hints and flash (REND-24, MEM-13).
- `sxh daemon stop`/`status` work without a pid file; `sxh plugin validate` runs inside sxh-daemon (ARCH-01 boundary).
- sxh-test rebuilt at `0.1.0-778c5c9`.

**Status:** 405 rows: 281 done, 83 partial, 27 gap, 4 planned, 10 n.a.

**In flight:**
- PART-D (priority from the owner): subagents run in the background by default, as in Claude Code. The main agent goes idle and the turn line reads `✻ Waiting for N background agents to finish`. Also: fix the flaky TestParentPollingIsRefusedAndNoticeIsSingle, then the routed HUB/EXT-01 gaps.
- PART-C follow-up.

**Tests:** 778c5c9: `make tui-e2e` exit 0, traceability clean, req-counts OK.
- Short suite: green except TestParentPollingIsRefusedAndNoticeIsSingle, which is flaky even unloaded (about 1 in 3) and was routed to PART-D.
- Two merge fixes: the elicitation golden takes the bold group count, and the MCP auto-background test tolerates 1s of elapsed time.
- Load flakes that passed on rerun: TestCtrlCTwiceExitsAndRestoresTerminal, TestHardTimeoutKillsTheProgram.
- Process note: efc55fb was pushed before its check results were read; the three failures each passed 3/3 on rerun.

## 2026-12-03 14:25: TUI-5, PART-X, goal indicator, limits, headers merged; agents revived

**Landed on `main`** (since 08:50):
- RUNDIR-1 (socket in the runtime dir), CFG-1 profiles and redaction, provider `headers`/`header_env`/`custom_headers_env`, and the REL-1 rename (`sxh` + `sxh-daemon`).
- No iteration limits by default (tool loop and `/goal`, uint64, 0 = none), the darker user band (252 on 235), PLAN-08 todo clearing, the BG-26 `/goal` indicator, and the SHELL-1 launcher.
- PART-X: MSG rows (handles, @reply, in_reply_to, notify_when_idle, guards, expiry, cancel, refusal banner, inbox), MEM-05/07/14, and MEM-01 in Claude Code's exact order. MEM-08..11 are n.a. (owner: D12 files).
- TUI-5: agent panel parity, child view without the "esc to return" line, HUB rows 05..16.
- CLI: `sxh daemon stop` works without a pid file (`runtime.shutdown` on the socket), and `-config` may follow the subcommand.
- ANSWERS.md started (owner rule) and kept current.

**In flight** (Opus 5.5; Fable is rate-limited until Dec 9, 21:00 Berlin):
- QUEUE-MT: mid-turn queued delivery at tool boundaries; the owner asked twice.
- Tool-group collapse ("Ran N shell commands"; research in `docs/cc-parity/research/tool-groups.md`).
- BG: background-task rows BG-06/08/15/19/20/21/22, plus a dialog audit.
- PART-C (with MSG-21, MEM-17), PART-R (with MEM-13), PART-D (with BG-26 paused, hub launch env), CFG-1B, EXT, and TUI-5 (MSG-18).
- All agents that died on API errors (connection refused, zlib) were resumed with SendMessage.

**Tests:** cb2925e: short suite and `make tui-e2e` exit 0, traceability clean, req-counts OK. Known load flakes: TestProcessLifecycleAndLogs and TestShellLaunchEnvironment (pass on rerun).

**sxh-test:** rebuilt at 69801f8 (`/root/golang_projects/sxh-test/bin`).

## 2026-12-03 08:50

**Landed on main (pushed, `5cb4a78`):**
- TUI-4: `/model`, the `/effort` slider, `/usage`, `/context`, `/status` with CC names, `/config`, `/rewind`, `/resume` picker, `/export`, status line, `ultrathink` → xhigh, `-w`/`--effort`/`--add-dir`. An accidentally committed binary was filtered out of the merged copy; `.gitignore` now covers root binaries.
- Softer user band (252 on 236); the sticky header is drawn on the band (owner).
- COMP-Q: queued-message keys at CC parity; system notices are no longer queued prompts.
- SHELL-1 phase B: bubblewrap sandbox for `execute_shell`, `sandbox.status`, `dangerouslyDisableSandbox`. The macOS backend is untested.
- Traceability audit: 41 rows gained statuses; CMD-04 is done.
- Side-by-side research (48 differences, 10 bugs).
- `craft-exchange.md`: dedupe with craft. Craft replied (its `docs/research/sxh-exchange.md`); sxh's RUNDIR-1 is the reference for the daemon-dir study.

**Parity:** 426 rows: 190 done, 153 partial, 33 gap, 29 planned, 21 n.a. All 80 P0 rows are started.

**Checks:** short and `make tui-e2e` pass. Known load flakes (load average around 60): `TestE1SchedulePauseUpdateDelete` (PART-D fixes it), harness tmux timeouts.

**In flight:**
- Owner asked to work harder on partial rows. New streams, each with a row list:
  - PART-X: EXT, MEM, MSG (33 rows);
  - PART-R: REND, TERM, A11Y (23);
  - PART-D: daemon-side SESS, ARCH, STANCE, CFG, PERM, BG, AGENT (42), plus bugs (`sxhd` ignores `SXH_CONFIG`, SQLITE_BUSY, the schedule flake, subagent polling).
  - PART-C: CMD, COMP, KEY, LAUNCH, HEAD (42) and the side-by-side bugs start after REL-1 merges.
  - TUI-5 takes the 13 HUB rows after agent-panel parity.
- REL-1: merging current `main` (many `cmd/` rename conflicts), then merges into `main`.
- CFG-1: profiles (daemon side) done; redacting env values in `session.get`. Phase B (CLI and TUI) follows REL-1.
- RUNDIR-1: CC runtime and socket directory study and implementation.

**Blocked on the owner:** creating the private research repo (the permission classifier refused it). The command is in the chat.

## 2026-12-03 07:15

**Landed on main (pushed, `d4ec721`):**
- Integration merge `5049c93`: TUI-6 (transcript rendering, motion, focus view), SEC-2 (socket 0600, dirs 0700, db 0600, `transports` capability), CFG-1 phase A (layered settings managed > local > project > user, CC rule syntax, `settings.*`, hot reload).
- `afd82bb`: `transcript.fitPrefix` skips whole escape sequences. Styled override lines were cut about 20 columns early after TUI-5 and TUI-6 met. The TUI-5 goldens gained only TUI-6's closing row.
- `06c4d90`: hub cursor stays on the input when a hint shows; `x` on the attached session never arms an archive.
- `aa143b4`: SHELL-1 phase A, the daemon's user shell (snapshot, persistent cwd, per-call timeout, description, launch environment, large output saved to a file).
- `053d11b`: flaky `TestShellLargeOutputGoesToAFile` fixed (stdout and stderr ordering).
- `07af774`: `/usage` research (`docs/cc-parity/research/usage.md`). 11 rows refined, 7 new (SESS-23..27, HEAD-22, EXT-24); 423 requirements. `scripts/req-counts.py` recomputes the §3 counts.
- `263fc8c`: live Claude Code agent-panel run, owner-requested (`research/agents-panel-live.md`, captures); AGENT-07/08 refined, now partial.
- `d4ec721`: bypass always in the Shift+Tab cycle (owner decision, D5). A refused bypass moves on to default.

**Checks:** gofmt clean; vet, short suite and `make tui-e2e` exit 0; traceability fresh; counts verified.

**sxh-test:** binaries rebuilt at `0.1.0-d4ec721`. The running daemon is the old build; restart it (`./sxh daemon stop`, then `./tui`).

**In flight:**
- TUI-5 (Opus): hub multi-line inputs, then agent-panel parity (panel stays in a child view, `main` row, focus stays after Enter).
- COMP-Q: Up/Down with queued messages, plus system notices no longer shown as queued prompts. Restarted after an API error.
- TUI-4: `/effort`, `/usage`, settings dialog, `/status` relabelled to CC's Status tab.
- CFG-1: Profiles, daemon side. Profiles are an sxh feature on CC's `--settings` flag scope; CC has none.
- SHELL-1 phase B: sandbox, Opus takeover after two Fable API errors.
- Research: sxh in tmux compared with CC captures.
- REL-1 (rename): merges last.

**Decisions:** bypass always offered by Shift+Tab (owner). Profiles built as the flag-settings scope (`managed > flag > local > project > user`).

## 2026-12-03 03:55: SEC-1 and TUI-5 merged; connect fix; CFG-1 and SHELL-1 started

**Landed on `main`** (`cf51e67`; gofmt, vet, the short suite and `make tui-e2e` pass; traceability is current):

- **`68b631a`, connection fix.** The launcher gave sxhd 2 s to accept the
  connection *and* answer `runtime.health`. At load 90 the owner saw "cannot
  reach sxhd … check the socket path and its permissions" while the daemon
  was healthy. Dialling keeps its 2 s; the answer now gets 15 s, and a
  timeout after connecting reads "sxhd … is not answering", with the log
  path. Two E2E races under load are also fixed: the slash menu waits for the
  typed `/mo`, and SDK fixture submits wait for the previous turn to end.
- **`3f72ed5`, SEC-1 merged: the HTTP/WS transport is hardened.**
  - It is off by default.
  - Requests pass Host and Origin checks, need a bearer token (generated
    into `<data_dir>/http.token`, mode 0600) and must be
    `application/json`.
  - A non-loopback listen without `auth.tokens` refuses to start.
  - Live curl checks: the reported cross-origin `text/plain` drive-by now
    gets 403.
- **`cf51e67`, TUI-5 merged:**
  - the hub runs on `session.overview`;
  - the agents view and child views;
  - `/goal` matches Claude Code capture 23, with daemon-sourced elapsed time,
    turns and tokens;
  - the hub peek decides a child's approvals;
  - live tests for subagents and messaging.

**Traceability** (402 requirements): 101 done, 125 partial, 22 gap,
141 planned, 19 n.a. Once TUI-4 and TUI-6 merge, their own files put it at
about 173 done, 118 partial and 78 planned.

**In flight:**

| Stream | Scope | State |
|---|---|---|
| TUI-4 | commands, `/config`, the model at launch | final checks |
| TUI-6 | transcript, terminal, toasts; user band on 16-colour terminals (owner report) | finishing |
| REL-1 | rename (`sxh` = TUI plus CLI subcommands, `sxh-daemon`), `install.sh`, release workflow, config discovery | merges last |
| CFG-1 (new) | layered settings like Claude Code: managed, CLI, local, project, user; `Tool(specifier)` rules; hot reload; `settings.*` protocol; later `sxh config` and `/config` and `/permissions` | phase A |
| SHELL-1 (new) | the model's shell like Claude Code's Bash tool: user shell plus snapshot, persistent cwd, timeout per call, `description`, launch environment; later the bubblewrap/Seatbelt sandbox | phase A |

**Owner reports and decisions:**

- **"User messages should be highlighted like Claude Code".** The band
  exists (colour 237), but the 16-colour theme drops it; `TERM=xterm`
  selects that theme. Sent to TUI-6.
- **"Does sxh have a local workspace to run scripts?"** Yes:
  `execute_shell` runs in the session workspace. The gaps against Claude
  Code (it runs `/bin/sh`, which is dash here; no persistent cwd; one fixed
  60 s timeout) are SHELL-1's work.
- **"Complete parity with Claude Code".** Next wave, after the merges:
  1. headless CLI and providers (16 HEAD rows planned);
  2. the remaining commands and keys;
  3. sessions;
  4. extensions (hooks, skills, MCP, plugins);
  5. the agent and hub daemon methods TUI-5 listed.

**Open follow-ups:**

- The SEC-1 report says unix socket and data-dir modes are not audited.
  Here the socket is group-writable (`srwxrwxr-x`) and the database is
  world-readable (`0644`).
- `runtime.capabilities.transports` still lists `http` and `ws` when HTTP
  is off.

## 2026-12-03 02:20: BE-E2 merged; live bugs fixed; owner decisions; REL-1 and SEC-1 started

**Landed on `main`** (`41be4db`; the short suite and `make tui-e2e` pass):

- **BE-E2 merged** (`99f9a84`):
  - `hub_child_decisions`: a client attached to an ancestor session decides
    a subagent's approvals and questions. Only subagent links count, and
    observers, siblings and unrelated sessions are refused, with tests.
  - The `agent.definitions.list` contract and `@agent` mentions.
  - Messaging goes through `AtToolRoundBoundary`.
- **Live bug fixes:**
  - `00ea0d9`: rejecting a tool call with "No, and tell sxh what to do
    differently" lost the call's result. The turn was cancelled, and the
    SQLite store refuses a cancelled context. Every later turn then failed
    at the provider. The loop now records results with
    `context.WithoutCancel`, and history repairs any stored call left
    without a result.
  - `b6814a3`: `--dangerously-skip-permissions`, `--permission-mode` and
    `--model` were ignored. `session.configure` was sent before attaching
    and came back "unauthorized", and the warning was hidden behind the
    fullscreen view. Verified live that bypass mode now runs without
    prompts.
  - `41be4db`: the monitor batching test is robust at load 40.
- **Security finding: HTTP transport.** HTTP is on by default at
  `127.0.0.1:7600` with no authentication, and it accepts cross-origin
  `text/plain` POSTs. Any local user, or a web page in the browser, can
  drive the daemon. **SEC-1** is hardening it: off by default, Host and
  Origin checks, a JSON-only content type, and a token file even on
  loopback.

**Owner decisions** (saved in memory):

- Binary names follow Claude Code's style. `sxh` is the TUI, with the old
  CLI as subcommands; `sxhd` becomes `sxh-daemon`.
- **REL-1** does the rename, adds `install.sh`, fixes the release workflow
  and makes first run work: config discovery, provider auto-detection, and
  no silent `fake` model. It merges last.
- Visual identity: the Geometric glyph set (▸ ◆ ╰ ◐ ◇ » ┄) and sxh's own
  spinner verbs. This lands after TUI-4/5/6, because it regenerates every
  golden.

**In flight:** TUI-4, TUI-5 (`/goal` fidelity note sent), TUI-6, REL-1,
SEC-1.

**Traceability:** 80 done, 126 partial, 18 gap and 165 planned, out of 408.
Parity is far from complete. After the current streams land, the planned
rows need a new phase of streams.

## 2026-12-03 02:10: live smoke fixes; four streams relaunched on Opus 5.5

**Live smoke test** (sxhd + sxh-tui in tmux against `gpt-6-luna` on the
local gateway):
- Edit approval: five grant options. Choosing "Yes, and switch to accept
  edits" applied the edit and changed the mode.
- Shell approval: three options.
- `-c` resume restored the transcript and mode.
- Esc interrupted the turn and killed the running `sleep`.
- The daemon log showed no errors.

**Fixes on `main`:**
- `b400ea2`, which fixes two misleading labels:
  - A planned command no longer says "needs sxhd X support" when the daemon
    advertises X. It now says "not yet in sxh-tui".
  - An approval reason names an effect-scoped rule ("config rule for
    write-effect tools") instead of `config rule "*"`.
- Composer: Enter on an unavailable menu command now clears the draft, as
  Ctrl+C does (Up restores it). Before, the next command typed was glued
  onto it ("/context/cost").

**Relaunched:** the integration session restarted, which stopped TUI-4,
TUI-5, TUI-6 and BE-E2 mid-work. Their worktrees kept the uncommitted work:
TUI-4 and TUI-6 were mid-merge of `main`, BE-E2 had `hub_child_decisions`
in progress, and TUI-5 had hub tests in progress. Each stream is relaunched
on Opus 5.5 and takes over its own worktree and branch, as the owner
instructed. TUI-4 also merges its helper TUI-4Z, which adds `/export`,
`/copy`, `/memory`, `/init`, `/remember`, `/output-style` and `/add-dir`.
Integration briefs and helper scripts now live in `.integration/` at the
repository root; the directory is git-excluded.

## 2026-12-03 01:30: TUI-2 merged

**Landed on `main`** (`7aeaea7`; the short suite and `make tui-e2e` pass):
- **TUI-2 composer and keys:**
  - Editing: undo/redo, kill ring with Alt+Y, clear and recover.
  - History and search: persisted history that never loses the draft
    (property test), Ctrl+R search, stash.
  - Paste: large pastes collapse with Alt+V, invisible characters are
    stripped.
  - Vim mode and the `$EDITOR` draft.
  - Keymap: chords, `command:` bindings, keybinding diagnostics and hot
    reload, `?` panel generated from the keymap.
  - Slash commands: suggestions, did-you-mean, argument hints.
  - `@` file and MCP mentions.
  - Session commands: `!` shell via `session.shell`, custom commands,
    `/color`.
  - Queue take-back and `/unqueue`.
  - Send-now via `turn.steer`: a "Sent" row that becomes a user message at
    `turn.steered`.
- **Strict E2E gaps closed:** `launch-prompt-ignored`, `shortcuts-while-busy`.
- **Strict E2E gaps still open:**
  - `no-summary-after-tool-result` (TUI-6)
  - `toast-dropped-narrow` (TUI-6)
  - `model-at-launch` (TUI-4)

**Traceability:** 73 done, 99 partial, 13 gap.
- New gaps: COMP-10 image paste (no daemon image input), COMP-24 prompt
  suggestions and COMP-25 spell check (P3, not implemented).
- Partial: COMP-17 (mentions sent as plain text), COMP-19 (no model turn
  after `!`), COMP-30 (no Ctrl+Enter).

**In flight:**
- BE-E2: messaging on `AtToolRoundBoundary`. Parent sessions deciding a
  child's approvals and questions (`hub_child_decisions`), with denial
  tests. `agent.definitions.list` already matches the TUI's `@agent` gate.
- TUI-4: also applies `session.updated` name/metadata live and shows
  `pending_steers` on attach.
- TUI-5, TUI-6.

## 2026-12-03 00:40 — TUI-3 merged; timing tests hardened

**Landed on `main`** (`a86d023`; short suite and `make tui-e2e` green):
- **TUI-3:** Shift+Tab mode cycle that waits for the daemon. The default
  footer shows `? for shortcuts`.
  - Approval panes with the daemon's grant scopes and `then_mode`.
  - Compact layouts at 60x20 and 40x12.
  - Plan mode and the plan approval pane, with Ctrl+G editing through
    `plan.get`/`plan.update`.
  - Question pane with tabs and multi-select; todos under the spinner.
  - Commands and dialogs: `/permissions` (including Recently blocked),
    `/approvals` with opt-in bell/OSC notifications, the workspace trust
    prompt, and project MCP approval.
  - Goldens at four sizes, L2 and daemontest tests. Strict E2E passes for
    the mode and plan scenarios.
- **`fix-timing-tests` (BE-E1):** monitor and submit tests now synchronise
  explicitly instead of sleeping. They pass with `-count=20` at load
  average 58.
- **Docs:** the authorization table now covers models/usage and
  processes/monitors/schedules/goals, and `docs/protocol.md` indexes all ten
  area pages.

**Traceability:** 49 done, 99 partial, 10 gap. Most partial rows have the
daemon side done and are waiting for TUI-2/4/5/6.

**In flight:** BE-E2, TUI-2, TUI-4, TUI-5, TUI-6.

**Backend needs raised by TUI-3:**
- PERM-05: an amend-before-approve call.
- PERM-14: hook denials recorded in `permission.blocked`, and
  approve-and-retry.
- Answering a child's request from the root session; asked of BE-E2.

## 2026-12-02 23:55 — six of seven backend streams and the E2E harness merged

**Landed on `main`** (each merge checked with gofmt, vet, build, traceability,
the short suite and `make tui-e2e`):
- BE-D2 extensions: custom commands, skills, hooks, MCP client/pool/tools,
  plugins (off until enabled, digest-bound). Project extensions fail closed
  without workspace trust.
- BE-A permissions: five modes, explicit rule order, grants with scopes and
  `then_mode`, recently blocked, questions and plan mode, workspace trust.
  Shipped defaults: shell, write-effect and network-effect tools ask.
- BE-C models and usage: catalog plus `/v1/models` discovery, effort levels
  (OpenAI `reasoning_effort`, Anthropic thinking), usage and cost per call in
  the same transaction, model fallback, reconnecting SDK `SessionStream`.
  Live against gpt-6-luna: streaming tool calls, five effort levels, 922k
  window discovered, priced daemon turn.
- E2E harness: `tests/tui` on pty+vt and tmux (`-S` sockets), 4 sizes, real
  `sxh-tui` + `sxhd`; tmux scenarios skip cleanly without tmux.
- BE-E1 background work: managed processes, `run_in_background`,
  `tool.background`, monitors, schedules (`/loop`), wake-ups, goals. A restart
  never starts a model turn; lost work becomes held notices.
- BE-B turns and history: `turn.steer`, compaction (manual, automatic,
  ranged), context accounting, fork, rewind with file snapshots and conflict
  detection, export, side query, `session.snapshot`, live tool-output tails,
  `AtToolRoundBoundary` hook. Live checks against gpt-6-luna pass.

**Integration fixes made while merging**
- Workers and artifacts tests used a constant in-memory DB name, so tests
  shared one database.
- Hook runner: 2s stderr drain window. 500ms lost a blocking hook's reason
  under load.
- `pkg/client`: BE-A's and BE-C's duplicate `Approval`/`PermissionList`
  were reconciled.
- BE-E1's turn tag moved from `metadata.kind` to `metadata.trigger`. BE-B
  reserves `kind` for turn runners.
- Several test-timing assumptions hardened. E2E mode-cycle scenario now
  passes at all four sizes.
- Process note: I pushed the BE-C merge once before its full run finished.
  `main` was red for about 20 minutes and is fixed in `faba37d`. Since then
  every push waits for the checks.

**In flight**
- BE-E2 (subagents, messaging, hub backend): switching to BE-B's hook.
- TUI-2…TUI-6 (composer/keys, approvals/modes/plan, sessions/model/context,
  background/agents/hub, transcript/terminal/a11y): all have the merged
  protocols.
- BE-E1 follow-up: three tests that flake only at load average 60+.

**Known gaps** (recorded in `docs/tui/traceability.json`): PERM-05 amend
before approve, PERM-17 OS sandbox, MEM-15 memory staleness, MEM-17 memory
CLI, EXT-02 non-command hooks, EXT-15 plugin install, BG-19/20/21, side-query
usage totals, `/rename` auto-name.

## 2026-12-02 21:45 — BE-D1 merged

- `1561647` BE-D1: workspace file listing (`@` mentions), git status/diff
  (`/diff`), `!` user shell (busy-session output held durably in migration
  0009 and appended at turn end, exactly once, across restarts), instruction
  discovery with imports/rules/on-demand activation, memory file store and
  tool, `todo_write`, output styles, extra roots, worktree sessions. SDK
  helpers, `docs/protocol/{workspace,memory}.md`, L3 tests incl. restart and
  authorization. Gaps recorded in traceability (MEM-15 staleness, MEM-17
  memory CLI/viewer, role-gated `/add-dir`, no per-turn diff sources).
- Checks on `main`: gofmt (tracked files), vet, build, traceability and full
  `go test ./...` pass. Note: run `gofmt -l $(git ls-files '*.go')` at the
  repo root locally, because agent worktrees live under `.claude/worktrees/`.
- TUI-2/3/4 notified with the merged API.

## 2026-12-02 20:25 — Phase 0, TUI-1 and docs pass 1 merged; agents relaunched on Opus 5.5

**Landed on `main`**
- `dc58eba` Phase 0: blocker fixes B1–B18, extension seams (modules, route
  modules, feature registration, commit hooks, coded errors, caller identity,
  session-create checks, turn-start hooks, event listeners, generic
  `session.configure`), turn queue, lineage, lossless SDK streams,
  single-instance lock, `internal/testutil/daemontest`, seams guide.
- `63dbc85` TUI-1: `sxh-tui` foundation vertical slice (`internal/tui/**`,
  `cmd/sxh-tui`). Live-checked in tmux against `gpt-6-luna`: streaming, tool
  call, real approval pane, Ctrl+O expand, resize, resume, interrupt, clean exit.
- `bfbaf33` `daemonlink.RegisterGate` for per-feature capability gates.
- `74c4213` docs pass 1 (Sonnet): `doc.go` for every package, SDK examples.
- `770b536` rules: relaunch on Opus 5.5 when Fable is rate-limited.
- Checks on `main`: gofmt clean, vet, build and full `go test ./...` pass.

**In flight**
- The Fable rate limit stopped all 14 implementation agents at ~20:15; per owner
  instruction they were relaunched immediately on **Opus 5.5**. The seven
  backend streams and E2E take over their previous worktrees and branches;
  TUI-2…6 (composer/keys, approvals/modes/plan, sessions/model/context,
  background/agents/hub, transcript/terminal/a11y) start fresh.
- Subagent `git push` is sometimes refused by the auto-mode classifier; the
  integration owner pushes worktree branches.

## 2026-12-02 19:45 — all backend streams pre-staged; waiting on Phase 0

- All seven Phase 1 backend streams finished their seam-independent work
  (pure packages, storage, migrations 0003–0013, unit tests, protocol doc
  drafts) and pushed; each is paused with a `WAITING FOR PHASE 0` report.
- Phase 0 landed route modules, authz fixes, lossless outbound queue, gap
  backfill, single-instance lock (B17); finishing `daemontest`, seams guide,
  and follow-up seams requested by the streams (feature registration, coded
  errors, caller identity in validators, pre-create check, generic
  `session.configure` keys, turn-start hook, session listener, usage-event
  enrichment, effort `xhigh`, cross-key validation, module pattern).
- Decisions recorded: file edits ask in default mode (Claude Code parity);
  rewind restores to before the chosen prompt; no automatic model turns after
  a daemon restart; busy-session `!` output persisted durably; plugins off
  until enabled and bound to a digest.
- New on `main`: GitHub workflows (`ci.yml` with pty/tmux/no-tmux TUI E2E,
  race, coverage, golden and traceability checks; `release.yml`; `live.yml`;
  dependabot). tmux is the first-class E2E backend; tests skip cleanly
  without tmux.
- Also running: TUI-1 foundation, E2E harness (Fable), package docs pass 1
  (Sonnet).

## 2026-12-02 19:20 — Phase 1 launched; foundations in flight

**On `main`**
- `414e51f` agent prompt (`docs/cc-parity/SXH-TUI-AGENT-PROMPT.md`).
- `435213c` integrated plan (`docs/tui/plan.md`), research
  (`docs/tui/research/`: 408-row requirements checklist, backend audit with
  defects B1–B18 and protocol contract D1–D25, TUI design, test plan),
  traceability matrix generator (`scripts/gen-traceability.py`).
- Working rules in `AGENTS.md` and `CLAUDE.md`; this log.

**Research (done)**: requirements, backend audit, TUI design, test plan.
Key findings: the Go repository had no TUI; the daemon lacked modes, plan,
questions, usage, queue, fork/rewind, processes, subagents, messaging,
memory, extensions; several blocker bugs (approval-wait events, wedged
sessions after crash, zombie connections on long replay, SDK dropping
durable events, debug `println` on stderr). PTY harness (`creack/pty` +
`x/vt`) proven; renderer decision: fullscreen alt screen + linear mode.

**In flight (worktree branches, all pushed to origin)**

| Stream | Branch | State |
|---|---|---|
| Phase 0: blocker fixes, seams, queue core, lineage schema, fake scripts, `daemontest` | `worktree-agent-a946669ad89ba982e` | 12 commits; finishing route modules, actor seams, loop hooks, seams guide; 4 seam gaps reported by BE-C forwarded |
| TUI-1: foundation vertical slice (`cmd/sxh-tui`, `internal/tui/**`) | `worktree-agent-af81bb463cede3a2f` | 3 commits (term/theme/anim/layout/state, composer, keymap) |
| BE-A permissions, modes, plan, questions, trust | `worktree-agent-ab317fbb15b43e57b` | building pre-seam parts |
| BE-B turns, steering, compaction, fork/rewind, snapshot | `worktree-agent-a84516e8ac0140295` | building pre-seam parts |
| BE-C models, effort, usage/cost, SDK | `worktree-agent-a4920ada80c48a82f` | **waiting for Phase 0** (catalog, discovery, fallback, pricing, usage store done) |
| BE-D1 workspace, `!` shell, instructions, memory, todos, styles | `worktree-agent-aa4d0997c39ba568e` | building pre-seam parts |
| BE-D2 commands, skills, hooks, MCP, plugins | `worktree-agent-ac40406cc83807352` | building pre-seam parts |
| BE-E1 processes, monitors, schedules, goal | `worktree-agent-a896fb3c5a0faf16c` | building pre-seam parts |
| BE-E2 subagents, messaging, hub data | `worktree-agent-a8415fa757b1822b0` | building pre-seam parts |

**Next**: merge Phase 0 → notify BE-* to merge `main` and wire seams;
merge TUI-1 → launch TUI-2…TUI-6 (Fable); then E2E (PTY, tmux, live
gateway `gpt-6-luna`).

**Tests**: baseline `go test ./...` green (46 packages) before work started.
