# Known quirks

Part of the [Claude Code knowledge base](../KNOWLEDGE.md). Facts are about Claude Code 2.1.337 unless a line names another version. Each fact gives the bundle symbol or string (minified names belong to the version they were read from), the study it comes from, and sxh's status. The facts are grouped by the set of studies they were collected from; the same fact can appear under two groups when two studies record it.

## From prompt-caching.md, compaction-strategy.md, networking.md, session-sockets.md, research/effort.md, research/usage.md, differences-from-cc.md and the prompt captures

### known quirks

- Effort levels are `low, medium, high, xhigh, max` plus `auto`. Unsupported levels are silently downgraded per model, and the level is clamped when thinking is off.<br>source: [research/effort.md#1](../research/effort.md)<br>sxh: gap (HEAD-14)
- `ultrathink` (regex `\bultrathink\b`) runs the turn at xhigh, and does nothing when the session is already at xhigh or max.<br>source: [research/effort.md#6](../research/effort.md)<br>sxh: differs (sxh maps it to max: wrong)
- `/effort` messages: "Set effort level to &lt;l&gt;" + " (saved as your default for new sessions)" | " (this session only)"; "Not applied: CLAUDE_CODE_EFFORT_LEVEL=&lt;v&gt; overrides effort this session"; "Your organization limits effort for &lt;model&gt; to '&lt;level&gt;'…".<br>source: [research/effort.md#2](../research/effort.md)<br>sxh: partial
- Output-limit hint: " Lower the effort level to leave room for a reply."<br>source: [research/effort.md#8](../research/effort.md)<br>sxh: gap (HEAD-21)
- Usage-limit warning: at 95% of the 5-hour window (99% / 99.75% on Max) "[Usage limit approaching. Checkpoint now: …]" is injected into the model's context.<br>source: [research/usage.md#2.9](../research/usage.md)<br>sxh: not applicable
- Agent result envelope seen by the model: `<usage><subagent_tokens>…</subagent_tokens><tool_uses>…</tool_uses><duration_ms>…</duration_ms></usage>`.<br>source: [research/usage.md#2.10](../research/usage.md)<br>sxh: ?
- SessionStart hook payload on relaunch adds `context_tokens`, `estimated_cache_write_usd`, `prompt_cache_likely_expired`, `seconds_since_last_response`.<br>source: [research/usage.md#2.10](../research/usage.md)<br>sxh: gap (EXT-24)

## From the subagent, background, wake-up, mid-turn queue, agent panel, agents hub and messaging studies

### known quirks

- The hub row lags 5–20 s after a permission prompt appears (stays Working/Completed first). A row's activity keeps a stale question after it is answered in the attached view<br>source: [agent-hub-research.md#13.2,#13.8](../agent-hub-research.md)<br>sxh: deviation (event-driven)
- A record goes stale when the hub closes during a turn (state.json stays `working`)<br>source: [agent-hub-research.md#13.9](../agent-hub-research.md)<br>sxh: -

## From configuration.md, source-notes/configuration-2.1.337.md, claude-storage.md, runtime-dirs.md, claude-code-memory.md and the round-2 source notes

### known quirks

- -p silently ignores broken settings. A broken --settings FILE is silently ignored, but broken inline JSON is fatal.<br>source: [source-notes/configuration-2.1.337.md#2.1,#6](../source-notes/configuration-2.1.337.md)<br>sxh: ?
- enabledPlugins false in user settings is overridden by project true. You must use settings.local.json.<br>source: [source-notes/configuration-2.1.337.md#5](../source-notes/configuration-2.1.337.md)<br>sxh: ?
- `--setting-sources ""` loses all hooks and project model and falls back to the built-in default.<br>source: [source-notes/configuration-2.1.337.md#3.1](../source-notes/configuration-2.1.337.md)<br>sxh: ?
- An unknown --model assumes a 1M context window.<br>source: [source-notes/configuration-2.1.337.md#8.7](../source-notes/configuration-2.1.337.md)<br>sxh: ?
- The documented "custom subagents don't get main auto memory" did not hold in an observation.<br>source: [research/claude-code-memory.md O18](../research/claude-code-memory.md)<br>sxh: ?
- (2.1.333) Exiting with a monitor running shows "Background work is running ... 1 Exit and stop tasks / 2 Move to background and exit / 3 Stay". `--continue` did NOT re-arm the monitor and said "● 2 background shell command tasks didn't finish before the previous session ended. Task ids: &lt;a&gt;, &lt;b&gt;."<br>source: [source-notes/round2-trial-notes-scratch.md T-MON-06](../source-notes/round2-trial-notes-scratch.md)<br>sxh: ?

## From the TUI studies (footer-parity, composer-parity, composer-keys, ux-research, animation-research, claude-code-tui-features, btw, side-by-side, craft-exchange, hands-on journal, parity matrix, lessons-learned)

### Known quirks (CC weaknesses)

- MCP prompt menu label `/toy:greet (MCP)` is not accepted: Enter gives `Unknown command`. The real name is `/mcp__toy__greet`.<br>source: [claude-code-hands-on-journal.md T-MCP-02](../claude-code-hands-on-journal.md)<br>sxh: n.a.
- Every Monitor batch costs a model turn even when the model is told to stay silent.<br>source: [claude-code-hands-on-journal.md T-MON-02](../claude-code-hands-on-journal.md)<br>sxh: ?
- Typing `q` after leaving transcript mode lands in the composer and gets submitted (`q/focus`).<br>source: [claude-code-hands-on-journal.md T-FS-01](../claude-code-hands-on-journal.md)<br>sxh: -
- `/plugin` detail omits monitors and output styles, and uninstall leaves the cache copy with `.orphaned_at`.<br>source: [claude-code-hands-on-journal.md T-PLUG-06/07](../claude-code-hands-on-journal.md)<br>sxh: -
- A background shell survived 150 s after its turn, contradicting the claim of a 30–90 s kill. A subagent waiting on its shell stays alive (`◯ line-counter  waiting on 1 shell · … · since <time>`).<br>source: [claude-code-hands-on-journal.md T-BG-03/04](../claude-code-hands-on-journal.md)<br>sxh: -

## From docs/tui/plan.md and docs/tui/research/ (requirements, backend audit, TUI design, test plan)

### known quirks

- Two terminals on one session: "messages can go missing" / transcript corrupts<br>source: [tui/research/requirements.md#SESS-02, R#STANCE-03](../../tui/research/requirements.md)<br>sxh: deviation
- Every Monitor batch costs a model turn even when told to stay silent; bursts collapse to first line, truncate ~200 lines<br>source: [tui/research/requirements.md#STANCE-04, R#STANCE-05](../../tui/research/requirements.md)<br>sxh: adapted
- Rewind list includes slash commands like `/config` with `No code changes`<br>source: [tui/research/requirements.md#STANCE-13](../../tui/research/requirements.md)<br>sxh: adapted
- `/diff` shows nothing for untracked files<br>source: [tui/research/requirements.md#STANCE-08](../../tui/research/requirements.md)<br>sxh: adapted
- Invalid keybindings fail silently<br>source: [tui/research/requirements.md#STANCE-06](../../tui/research/requirements.md)<br>sxh: adapted
- CC retires the queue hint after three uses<br>bundle: `queuedCommandUpHintCount`<br>source: [tui/research/requirements.md#COMP-28](../../tui/research/requirements.md)<br>sxh: deviation
- Child-agent "waiting on its own background work" notices repeat<br>source: [tui/research/requirements.md#AGENT-04](../../tui/research/requirements.md)<br>sxh: adapted
- `/agents` wizard removed in 2.1.333<br>source: [tui/research/requirements.md#CMD-24](../../tui/research/requirements.md)<br>sxh: adapted
- CC tolerates unknown settings keys<br>source: [tui/research/requirements.md#CONF-04, R#CONF-61](../../tui/research/requirements.md)<br>sxh: deviation for daemon keys

## From CHANGELOG.md, PROGRESS.md, ANSWERS.md and the code comments that cite the bundle

### known quirks

- CC's Bash killing its own shell (`pkill -f` or `pgrep -f … | xargs kill` matching its own command line) gives exit 143 and no output. An empty is_error result then breaks the session on Anthropic<br>source: [CHANGELOG.md#v0.1.30](../../../CHANGELOG.md); [ANSWERS.md#2026-12-07 15:00](../../../ANSWERS.md)<br>sxh: fixed
- CC refused `sleep 25` in the foreground during a live test, with no hooks configured<br>source: [ANSWERS.md#2026-12-04 18:10](../../../ANSWERS.md)<br>sxh: matching
- Classic vs fullscreen renderer: `(ctrl+o to expand)` on goal rows shows in classic and is hidden in fullscreen. "Config dialog dismissed" is dropped in fullscreen<br>source: [PROGRESS.md#2026-12-07 08:30](../../../PROGRESS.md); [internal/tui/app/cmd_config.go:L703](../../../internal/tui/app/cmd_config.go)<br>sxh: ?
- The `--settings`-tier "Profiles" in sxh have no CC counterpart<br>source: [PROGRESS.md#2026-12-03 07:15](../../../PROGRESS.md)<br>sxh: extension
