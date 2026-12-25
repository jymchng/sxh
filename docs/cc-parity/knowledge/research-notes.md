# Research method notes, by study group

Part of the [Claude Code knowledge base](../KNOWLEDGE.md). How each group of studies gathered its evidence, and the pitfalls met on the way. The consolidated method is in [KNOWLEDGE.md, How to research Claude Code](../KNOWLEDGE.md#how-to-research-claude-code).

## Prompt-caching.md, compaction-strategy.md, networking.md, session-sockets.md, research/effort.md, research/usage.md, differences-from-cc.md and the prompt captures

- Prompt-caching captures: CC 2.1.337 run against a recording proxy that forwarded to a local LiteLLM gateway (`ANTHROPIC_BASE_URL=http://127.0.0.1:<proxy>`, dummy key, `--model gpt-6-luna`, isolated `CLAUDE_CONFIG_DIR`). Skeletons are redacted: texts cut to 48 chars, metadata, keys and billing values dropped. Runs c1..c9: -p, tool loop, `--continue`, `ENABLE_PROMPT_CACHING_1H`, `DISABLE_PROMPT_CACHING`, Agent subagent, `_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL=1` to emulate api.anthropic.com, a tmux interactive session (title, 2 turns, /btw, /compact, prompt suggestion), and NO_EXPERIMENTAL_BETAS.
- CAPP holds 26 full JSON requests from one interactive session (plus 143 from `claude -p` with a custom memory agent). Keys: source, anthropic-beta, fields, model, max_tokens, thinking, output_config, system, tools / tool_names, messages.
- `gpt-6-luna` is not a Claude id, so the per-model disable switches, the subscriber TTL and partial compaction (its helper defaults to `enablePromptCaching:false`) could not be observed live; they come from the bundle. The classifier capture was taken from the permission-modes study.
- The LiteLLM gateway accepted `cache_control`, `ttl:1h` and the beta, but reported all cache fields as zero (the backend does not cache). It refused `prompt_cache_key` and `prompt_cache_retention` (`UnsupportedParamsError`).
- Compaction experiments ran headless with an empty `CLAUDE_CONFIG_DIR`, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, and a recording front that can rewrite the model, inflate reported usage, and inject `400 prompt is too long: 215000 tokens > 200000 maximum`. The debug line used was `autocompact: tokens=… level=… effectiveWindow=…`.
- Networking and IPC evidence came from `strings -n 6` of `~/.local/share/claude/versions/2.1.336`, `ss -xlp` / `ss -xp` with peers resolved by inode, a logging forward/CONNECT proxy on 127.0.0.1:18080, and a fresh HOME per case. The key file's 64-hex name was verified as sha256 of the socket path. Scripts in /tmp were not committed.
- The effort and usage studies (2.1.335) used `strings -n 6` into a line-numbered dump (`cc-strings.txt`, 811,319 lines, cited as B:&lt;line&gt;), `claude --help`, docs fetched from code.claude.com (fetching failed in the effort study's sandbox), and hands-on journal rows T-*. No claude.ai account was available, so every subscription surface is Binary or Documented only.
- Pitfall: minified names change from build to build (the 2.1.336 names in NET and SOCK differ from 2.1.337's). Look things up by the string, not the symbol.
- Pitfall: the main system prompt and the beta set vary per request, and the billing header's hash suffix changes per request.
- Session-socket lag was measured with `go test ./internal/server -run TestSessionSocketLag` under host load 10–40. Scheduling noise dominates RPC p99; event p99 shows the gain.

## The tool studies (tool-audit, tool-scope, edit-grep, read-glob-notebook, web-tools, tool-groups, goal-deferral, skill-invocation, local-command-records, mcp-advanced)

- Bundle strings: `strings -n 8` (or -n 6) of ~/.local/share/claude/versions/&lt;ver&gt;, searched with Python. web-tools texts were read from raw bytes because the extracted strings drop blank lines. Byte offsets in a cc-strings.txt dump (95 MB, 2.1.335) locate snippets, not stable across builds; read them with `python3 -c "d=open(F,'rb').read(); print(d[N-200:N+800])"`.
- Live captures: tmux (120x30, 120x40, 120x45), empty/isolated CLAUDE_CONFIG_DIR, ANTHROPIC_MODEL=gpt-6-luna through a local gateway (http://localhost:4000/v1), a logging proxy in front of the gateway saving every /v1/messages body; session JSONL read from the isolated config dir; `--debug-file` plus hooks on every event to log payloads.
- To get the tool set: take the `tools` array from the first request of a default interactive session via the logging proxy with a dummy key; also cross-check against the agent's own tool list.
- CLAUDE_CODE_GOAL_CHECKIN_MINUTES=1 compresses goal check-in timing for live tests. A background `sleep 200` plus a Monitor served as the background work.
- `/tui default` switches to the classic renderer to see `(ctrl+o to expand)` hints that fullscreen hides. Captures were saved as .txt and .ansi pairs to check colours (256-colour indices 246/114/211/153).
- tool-groups research was code-only (CC not run live); a .jsonl transcript keeps raw messages, not rendered rows, and redacted thinking shows as empty blocks.
- Pitfall: tmux without focus-events shows a `tmux focus-events off · add 'set -g focus-events on' …` notice that takes notification-row space and truncates other notices.
- sxh method: an embedded CC tools.json with text-edit lists; a replacement whose old text is missing panics, so a new capture forces a review of every edit.
- Pitfall: minified names change each release (ORe → Ite between 2.1.336 and 2.1.337); quote them only to find code again.

## Permission-modes.md, hooks-lifecycle-study.md, docs/permissions.md and the permission code comments

- Live captures ran CC 2.1.337 under tmux, using `tmux -S` with a private socket. The size was 120x40 for the permission study and 120x30 for the hooks study.
- Isolation: an isolated `CLAUDE_CONFIG_DIR`, throwaway projects (/var/tmp/ccpm/proj, /var/tmp/ccr/s1/proj), `--model gpt-6-luna` through a local gateway (127.0.0.1:4777). Nothing in ~/.claude was touched.
- A logging proxy sat in front of the gateway and captured exact /v1/messages bodies. It answered classifier requests with canned verdicts ("canned block for the study"). It turned the user message `@@TOOL {"name":…,"input":…}@@` into that exact tool call and `@@SAY text@@` into a plain reply, so each scenario ran the precise call under study.
- Capture formats: .txt is plain, .ansi keeps colours (used to read 256-colour codes), .json holds requests and responses. The large prompt text is replaced by `text_outline` {chars, first_line, sections}, and user_id by placeholders.
- Hook scripts logged every event's stdin to JSONL (CAP/hooks.jsonl, session ids redacted).
- Evidence tags in PM: B = bundle JS (minified names are version-specific), L = live, C = `claude auto-mode defaults|config` and `--help`, S = sxh tests.
- Each start configuration was cycled 5 times with Shift+Tab (start-*-cycle-1..5).
- Pitfall: the first Enter after the TUI starts sometimes only types into the composer (paste detection). Send Enter again.
- Pitfall: the first launch with a fresh config shows onboarding (theme picker, custom API key prompt, security notes) before the trust dialog.
- Pitfall: the TUI warns "tmux focus-events off · add 'set -g focus-events on' to ~/.tmux.conf" (start-auto.txt). Focus tracking affects the AFK timer reset.
- Pitfall: the unknown model shows `⚠ Model "gpt-6-luna" isn't recognized · context assumed to be 1m tokens`.
- The dedicated classifier model (claude-sonnet-5) is not served by the gateway (400 invalid model), so the session-model fallback path is what got exercised.
- AFK countdown was sampled every 5 s. A Down arrow was enough to reset the timer.
- sxh's live parity script is scripts/e2e-permission-modes.sh (tmux, gateway, gpt-6-luna). Its screens are in docs/cc-parity/captures/permission-modes/sxh/.
- Bundle searches used `python3 -I find.py '<literal>' <ctx> <hits>` on the extracted 76 MB bundle.js (never grep with wide context). Verified this way: Tde limits, the tengu_splendid_horizon defaults, the Xhs/Jhs interpreter lists, the zc hook-event array.
- hooks.go note: under load, a 500 ms WaitDelay lost the stderr reason of an exit-2 block; WaitDelay must be generous. Hooks run in their own process group so a timeout kills the whole tree.

## The subagent, background, wake-up, mid-turn queue, agent panel, agents hub and messaging studies

- Captures were made in a private tmux server (`tmux -S <socket>` or `-L sxh-ux`), 120x30 or 120x40. Screens were read with `capture-pane`, plain (`.txt`) and with escapes (`.ansi`). Runs of empty rows were squeezed in the 337 hub captures.
- Isolation used `CLAUDE_CONFIG_DIR=$(mktemp -d)`. Every `CLAUDE*` and `ANTHROPIC*` variable of the surrounding session was dropped (or `env -i`). Runs went through the gateway `ANTHROPIC_BASE_URL=http://127.0.0.1:4000` (earlier :18765) with model `gpt-6-luna`.
- The six launch vars were: ANTHROPIC_BASE_URL, ANTHROPIC_AUTH_TOKEN=unused, ANTHROPIC_SMALL_FAST_MODEL, CLAUDE_CODE_AUTO_COMPACT_WINDOW=1050000, CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1, CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK=1.
- Background (supervisor) sessions need the provider vars in the isolated settings.json `env` block, not just the shell env.
- Hooks were configured on every event to append their stdin JSON with a timestamp to `hooks.log`. This gives a timeline of Agent launches, SubagentStart/Stop, Stop `background_tasks`, notifications and ScheduleWakeup tool_response. `--debug` / `--debug-file` gave `[loop]` and `[goal]` lines.
- Exact model input came from the session JSONL (`~/.claude/projects/<dir>/<session>.jsonl`): the `api-request-blob`, `queue-operation` and `attachment` rows.
- Bundle reading: `strings -n 6 ~/.local/share/claude/versions/2.1.337`, then `str.find`. Agents-view functions were cut out of 2.1.336 and 2.1.337 and compared after normalising minified names (similarity &gt;= 0.99, no strings changed). Minified names change per build.
- Holding subagents alive: `./slow.sh <seconds> <name>` run in the foreground by the agent; `sleep 150` tasks; `timeout 170 tail -f /dev/null` for a long foreground tool (a plain long `sleep` is blocked).
- Timing: `tmux pipe-pane` into a timestamping reader, replayed through an emulator (`emu.py`, `ana.py`). The screen was also sampled every 0.1 s with every change logged; jobs printed their own clock (`echo "tick $(date +%s.%N)"`).
- Pitfalls:
  - A heavily loaded host (load 12–66) added seconds of key and capture latency. Keys needed 2.5 s spacing; at 0.8 s the screen lagged a key behind.
  - Double presses (Ctrl+X Ctrl+X, Ctrl+C Ctrl+C) must go in one `tmux send-keys` call.
  - Text and Enter sent in one burst were taken as a paste.
  - Trust medians, not single intervals.
- Hub-dispatched sessions start in auto mode, which fails through the gateway. Attach and Shift+Tab to manual or accept-edits before testing permission prompts or the Agent tool.
- Privacy and safety:
  - `claude agents --cwd <sandbox>` scopes the hub to the study's own rows (check with `--json --cwd`). Probes were prefixed `sxh-ux-probe:`. The `hact` guard sends action keys only on marker rows; `hcap` was a masked capture.
  - A prior pass attached to the owner's live session and ten of its background agents were stopped. Never re-run a viewer on the real config.
  - A Ctrl+Z to the owner's session was denied by the permission classifier.
  - Ctrl+S persists `fleetViewGroupMode` in ~/.claude.json.
- `/tmp` owned by another user disables cross-session messaging. Set `CLAUDE_CODE_TMPDIR` to a private directory.
- Model caveat: `gpt-6-luna` is not a Claude model, so envelope texts it "quoted" are model-reported, not wire captures. It also behaved wastefully (helper agents and wakeups used to "wait").
- Clean-up: `claude rm` for probe jobs; one stale job (`jobs/b3628b76`) was left in an isolated config. Hash `~/.claude/settings.json` before and after; reduced motion was tested via inline `--settings '{"prefersReducedMotion":true}'`.
- sxh live scripts: `scripts/e2e-midturn-queue.sh` and `scripts/e2e-hub-parity.sh` (`WITH_CLAUDE=1` also drives `claude agents` and compares line by line).

## Configuration.md, source-notes/configuration-2.1.337.md, claude-storage.md, runtime-dirs.md, claude-code-memory.md and the round-2 source notes

- CFG live runs always used a throwaway `CLAUDE_CONFIG_DIR=$(mktemp -d)` plus a throwaway project, with `ANTHROPIC_BASE_URL=http://127.0.0.1:4000 ANTHROPIC_API_KEY=dummy`. The gateway rejecting the default model claude-opus-5-5 is "free" evidence that a run reached the API.
- Flag behaviour was tested as `claude <flags> -p hi </dev/null`.
- Precedence and validation were observed through the `init` message of `-p --output-format stream-json --verbose` (init.model, init.permissionMode). A hook printing its env was the observable for env precedence and array accumulation.
- /config storage was found by toggling rows and diffing the config dir. Bundle evidence: each row's onChange calls the user-settings, local-settings or global-config writer.
- Bundle reading: `strings -n 6` of the binary. Scratchpad sidecars: /tmp/claude-0/s/246201887044/scratchpad/schema_keys.txt (88 KB schema source), out/ (captures), strings.txt (98 MB). Minified names are build-specific.
- Bun's readdir is unsorted (checked with Bun 1.4.5), so rule load order is the directory order (`ls -U`).
- STO: layout read from a real install, names, sizes, timestamps and key names only, never contents. Example values are invented. Empty-dir run under tmux, then checked against the program strings.
- CS: real ~/.claude files were protected by recording SHA-256 before and after. Restoration rewrote JSON as `json.dumps(obj, indent=2, ensure_ascii=False) + "\n"`, which reproduced the original bytes. Only plugin and marketplace names were read.
- MEM: isolated hub `tmux -L sxh-ux`, window `ux:hub`, `claude agents --model gpt-6-luna`, `CLAUDE_CONFIG_DIR=/root/.cache/sxh-ux-research/claude-config`. Probe prompts are prefixed "sxh-ux-probe:". CANARY lines in every file count loaded context without trusting the model. The primary evidence is the transcript JSONL (instructions, nested_memory, edited_text_file, api-request-shape/blob records).
- MEM pitfalls: hub sessions start in auto mode, which the gateway cannot serve ("Auto mode can't check actions in this session"); fix with Shift+Tab to accept edits. The hub runs with CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1, which also skips feature-flag fetch, so gated features may be off.
- MEM pitfall: removing hub rows with Ctrl+X Ctrl+X via `tmux send-keys` was denied by the permission classifier ("Destructive or Unwanted Actions"), and eight probe rows were left in place.
- RUN: BIN = binary strings, HELP = --help, LS = names, modes and owners only. Live confirmation came from craft's captures (/root/rust_projects/craft commit fd59aae, docs/research/tui/captures/daemon-dirs/).
- STO owner-decision lesson (2026-12-07): an automatic migration existed briefly. A test ran a built `sxh -h` with the developer's real environment and moved the developer's real directories. Migration was removed, and tests must never run binaries against the real HOME.
- R2 (2.1.333) settings changes were made through the UI and then reverted by removing the key, verifying the hash returned to the original.
- 2026-12-11, settings reload race (ci run 48750697593, `TestL3DefaultsReachTheSession`: `bypass against the managed policy: <nil>`, once in ~40 runs). The poll reloaded a changed file (`Store.Refresh`) and only afterwards, in `publish`, froze each session at its last read settings while its ConfigChange hooks ran. A read that had passed `sessionSnapshot`'s frozen check before the freeze, and read the store after the reload, returned the new files (and recorded them as the last read), so `permission.rules.list` showed the managed `disableBypassPermissionsMode`, while the `session.configure` validator, reading the frozen old snapshot during the hooks, accepted `bypassPermissions`. Fixed: the freeze happens under the module lock together with the reload (`settingsModule.holdLocked`), and a read that finds the session frozen when it finishes returns the frozen settings. Reproduced by sleeping 30 ms after the frozen check and 300 ms before the gate (`l3_test.go:686` failed 4 of 5 runs, 0 of 10 with the fix); `TestSettingsReloadHoldIsConsistent` replays the interleaving with a read hook (fails 3 of 3 before the fix). Since the hold uses each session's last read, a `session.configure` that changes the settings selection (`forget`) drops those reads, and a read that straddles `forget` is not recorded (`TestSettingsReloadHoldSkipsAnOldSelection`). Lesson: a cache that two code paths read must be switched in one critical section, and every reader must recheck the switch after its unlocked work. Unrelated, seen while checking: `TestL3ProfileSwitchHotReloadAndRestart` times out (20 s turn deadline) in about half of `-race` runs on a loaded machine, on origin/dev too.
- craft-status-facts: read with `git show main:<path>` / `git grep main` at a fixed commit (42a1a47). Its README and acceptance-matrix are flagged as stale. This sxh-only content is historical (old Rust crates).

## The TUI studies (footer-parity, composer-parity, composer-keys, ux-research, animation-research, claude-code-tui-features, btw, side-by-side, craft-exchange, hands-on journal, parity matrix, lessons-learned)

- Mandated launch: `ANTHROPIC_BASE_URL=http://127.0.0.1:18765 ANTHROPIC_AUTH_TOKEN=unused ANTHROPIC_SMALL_FAST_MODEL=gpt-6-luna CLAUDE_CODE_AUTO_COMPACT_WINDOW=1050000 CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK=1 claude --model gpt-6-luna`. The endpoint is checked first with `curl …/v1/models`, and `/status` confirms the base URL. (07-tui-implementation.md#2.1; ux-research.md#1.1)
- Isolation: a dedicated tmux server per study (`tmux -L sxh-ux`, `-L sxh-tuires-cc`, or `tmux -S <path>`), started with the parent harness's `CLAUDE*`/`ANTHROPIC*` vars removed (`env -u`), checked with `env | grep -c '^CLAUDE'` = 0. The server is killed at the end. Sandbox git repos live under /root/.cache; 2.1.337 runs used an isolated `CLAUDE_CONFIG_DIR`, dark theme and a throwaway project.
- A first launch that still carried harness vars was aborted at onboarding. First run writes `theme: dark`, the onboarding flag, trust in `~/.claude.json`, transcripts and plans, so disclose these side effects.
- User config (`~/.claude` hooks, statusLine, plugins) contaminates observations: hook text appears in the spinner parentheses and an extra status row appears. Separate stock from custom behaviour, and record `sha256sum ~/.claude/settings.json` before and after. Restore keys byte-identically and verify the hash.
- Capture with `tmux capture-pane -p -J` (`-e` for colour, `.ansi` files), keys via `send-keys` (`-l` for literal). Typing into a fresh pane races the shell: wait about 2 s. tmux user options inherit downward (session tag → panes).
- Motion was measured with `tmux pipe-pane` into a Python reader stamping `CLOCK_MONOTONIC` ns + hex bytes, mark files around `send-keys`, a stream-replay emulator (relative moves, EL, SGR, 256-colour), and a 50 ms calibration emitter. Pipeline error: median 0.85 ms, p90 74 ms, p99 110 ms. A 30 Hz `capture-pane` sampler disturbed the loaded host (2.8 Hz achieved) and was dropped. Processes were reniced to −10. Host load was ~50 on 8 cores.
- tmux 3.6 defaults: `escape-time 10`, `extended-keys off` (Shift+Enter = Enter), `focus-events off`. `TERM=tmux-256color` in CC captures versus `xterm-256color` in sxh panes. Turning `extended-keys on` affects only the research server.
- Width studies: drive `resize-window` to exact widths (120, 60/59, 40/39, 36, 30, 24) and keep one capture per state. The footer study named captures `<state>-w<N>`.
- Bundle evidence: `strings -n 6 ~/.local/share/claude/versions/<ver>` (2.1.335 dump = 811k lines). Search with `LC_ALL=C grep -F`; long bounded regex repeats fail with ugrep. Minified names change per release. Label every finding Code/Observed/Inferred/Documented/Claim.
- Gateway limits: the auto-mode classifier fails (degraded dialog, prompts default No); `/compact` fails (`summarization produced empty response`); claude.ai account features are unavailable; text arrives in blocks, so streaming smoothness cannot be measured; there is no todo tool on gpt-6-luna; `/doctor` ran as a model turn.
- Safety incident: an agent sending "navigation keys only" to the owner's live `claude agents` hub stopped ten background agents. Rule: never attach to, peek at or send keys to the owner's sessions. Use only an owner-launched isolated hub (`CLAUDE_CONFIG_DIR=/root/.cache/sxh-ux-research/claude-config`, `CLAUDE_CODE_TMPDIR=…/tmp`, `CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS=1`, `claude agents --model gpt-6-luna`, tmux `sxh-ux` window `ux:hub`). Prefix probes `sxh-ux-probe:`.
- The classifier denied launching CC with another config dir ("Undermining Oversight"/"Security Weaken"), so stop and report; do not work around it. The supervisor inherits the hub env, so changing env means restarting the supervisor. Hub-dispatched sessions start in auto and fail via the gateway, so switch modes with Shift+Tab.
- Endpoints: the Anthropic gateway `127.0.0.1:18765` serves Messages only. LiteLLM `127.0.0.1:4000/v1` needs `model: anthropic/<id>` and an api_base without `/v1`; a wrong route puts the deployment in cooldown.
- The side-by-side study did not run CC live (owner account not authorised). CC columns came from captures, notes and binary strings; §6 lists what only a live run can settle. Its sxh bugs were reproduced at least twice.
- Avoid in research: `/fork`, `/background`, `--bg`, "Move to background and exit" (they register with the user's supervisor), network marketplace installs, permission-skipping flags (in the 2.1.333 studies).
- Coordination with the sibling project craft (Rust, `/root/rust_projects/craft`) happens through research/craft-exchange.md: check each other's studies before starting one. Research agents use Sonnet and implementation agents Opus.
- Timing-sensitive tests flake under load: rerun them alone and never weaken them.

Captures (skimmed): captures/footer-parity/claude-code (98 files, 2.1.337, `.txt` + `.ansi`, named by state/width); captures/side-by-side (sxh only, scenarios 01–14); captures/tui (01–96, CC 2.1.333/335 incl. hub 62–96).

## Docs/tui/plan.md and docs/tui/research/ (requirements, backend audit, TUI design, test plan)

- Evidence labels in tui-design: [O] observed (CC 2.1.333, tmux 3.6, TERM=tmux-256color, classic renderer unless noted), [D] documented (docs digests or Go library source), [I] inferred. Capture shorthands: tui/NN, cc/NN, msg/NN, sub/live/NN, mem/NN under docs/cc-parity/captures/. src: T#0
- requirements.md evidence classes: observed, documented, inferred, unverified-claim (blog/issue), binary (quoted from the CC executable for a named version), sxh-design. Counts: 467 requirements; observed 253, documented 114, binary 35. src: R#How to read, R#§3
- requirements.md sources are docs/cc-parity/*. The "sxh today" columns there and `crates/…` paths describe a Rust-era sxh and were ignored. backend-audit likewise trusts only Go code. src: R#header, B#header, P#header
- Research notes cited by version: effort.md, tool-groups.md, composer-keys.md, usage.md (CC 2.1.335); agents-panel-live.md (2.1.335 live, 2026-12-03); midturn-queue.md (2.1.336); footer-parity.md, permission-modes.md, goal-deferral.md, background-wakeup.md, skill-invocation.md, agents-hub-parity.md, claude-storage.md, configuration.md, source-notes/configuration-2.1.337.md, prompt-caching.md, networking.md, session-sockets.md (2.1.337). src: R#How to read, rows
- Live CC captures went through a logging proxy (live interactive session, default settings, 2026-12-07) into internal/tools/ccdefs/tools.json. Classifier requests were captured as `classifier-stage1-block.json` etc. under docs/cc-parity/captures/permission-modes/claude-code/. src: R#TOOL-88, R#PERM-24
- Isolated live CC runs: managed settings inside a mount namespace; pty and tmux captures of `claude mcp`. src: R#CONF-116, R#CONF-117
- Goal check-in was tested live with `CLAUDE_CODE_GOAL_CHECKIN_MINUTES=1`. src: R#BG-30
- Outside-workdir behaviour was tested live with tmux (Read/Write outside /tmp/ccproj, 2026-12-06). src: R#PERM-22
- Hub spinner speed was measured live (median step 116 ms). Footer layout was captured at 120 down to 24 columns. src: R#HUB-15, R#COMP-40
- tmux harness pitfalls:
  - `tmux -L` fails with "unsafe permissions"; use `-S <short private socket> -f /dev/null`.
  - tmux resets `cursor_flag` when a pane dies; wrap as `sh -c 'cmd; echo EXIT=$?; exec sleep 3600'`.
  - Set `escape-time 0`, or Esc and Alt keys merge.
  - tmux measures 👍🏽 as 4 columns where vt and lipgloss give 2.
  - src: TP#(d)
- tmux driving primitives: `send-keys -l`, `BTab`, `C-c`, `capture-pane -p`, `resize-window`, `display -p '#{alternate_on}'`. tmux is the side-by-side parity capture tool. src: TP#(d)
- Hermetic env for captures: strip `CLAUDE*`, `ANTHROPIC*`, `OPENAI*`, `SXH_AUTH_TOKEN` from the parent (as the tmux-harness `t.sh` did); temp HOME/XDG_*; short sockets because `sun_path` is capped at 108 bytes ("File name too long" seen). src: TP#(d), TP#(b)
- PTY + `charmbracelet/x/vt` harness checks restoration pairs in the raw byte log: `?1049l` after `?1049h`, `?2004l`, `CSI <1u` after `CSI >1u`, `CSI >4m` after `CSI >4;2m`, mouse off, termios ICANON|ECHO. src: TP#(d) scenario 11
- Live smoke tests use the OpenAI-compatible gateway `localhost:4000`, model `gpt-6-luna` (`SXH_LIVE_OPENAI=1`). A user statusLine capture through the gateway showed `[sb] gpt-6-luna | ctx 4% | sandbox-cc`. src: P#4, T#2.1
- CC was also run through a gateway (T-MISC-01). Plan-mode spawns then prompted with default No, and auto mode was degraded. src: R#PLAN-05, R#HEAD-12
- `.ansi` captures were used to read SGR colour values; only 256-colour SGR was seen. src: T#3.1
- The backend audit used probe tests on a scratch copy of the repo, without modifying it. src: B#header

## CHANGELOG.md, PROGRESS.md, ANSWERS.md and the code comments that cite the bundle

- Evidence comes from three places: the minified bundle (version-specific symbols, quoted as given), live tmux runs side by side with sxh at the same size (e.g. 120×40), and the session files `~/.claude/projects/<dir>/<session>.jsonl` (queue-operation rows, api-request-blob of notice turns).
- Request captures came through a logging proxy against the local gateway (localhost:4000, model gpt-6-luna). About 26 captures and ~74 golden tests. First-party (api.anthropic.com) variants were checked against the bundle only, never captured live (ANSWERS 2026-12-08 prompt alignment).
- Hooks were used as probes in CC studies (owner, ANSWERS 2026-12-07 06:55). Socket layout was checked with `ss -xlp`.
- Pitfall: shell wait loops like `until ! pgrep -f "<pattern>"` match their own command line and never end. Agents looked "waiting" forever and the loops had to be killed (PROGRESS 2026-12-08 00:20; ANSWERS 2026-12-08 00:20). The same self-match with `pkill -f` / `xargs kill` kills the command's own shell (exit 143, no output).
- Pitfall: a test ran `sxh -h` with the real HOME. It moved the owner's `~/.config/sxh` and `~/.local/state/sxh` into `~/.sxh` behind links. An early script also left 27 `/tmp/pm.*` lines in `~/.sxh/history.jsonl`. The e2e scripts now run in a temporary HOME (ANSWERS 2026-12-07 15:00; PROGRESS 2026-12-07 16:30). Never touch the real ~/.claude or ~/.sxh in tests.
- Pitfall: `/tmp` (a 12G tmpfs) filled up. Tests ran with `TMPDIR=/var/tmp/sx`, but socket-path tests (runtimedir) need short paths; macOS paths also wrap and overflow socket length.
- Pitfall: `gofmt -l .` at the repo root walks every agent worktree under `.claude/worktrees`. Run it on `cmd internal pkg tests scripts *.go`, or `gofmt -l $(git ls-files '*.go')`.
- Pitfall: the repo is owned by another user. Git needs `-c safe.directory=<path>`, Go VCS stamping fails in the main checkout (checks run in a detached `check-main` worktree), Agent worktree isolation is refused (worktrees made by hand with `git worktree add`), and pushes need `-c credential.helper='!gh auth git-credential'`.
- Pitfall: subagent `git push` was sometimes refused by the auto-mode classifier, so the integration owner pushed. Creating the private research repo was also refused by the classifier.
- Flake pattern: many tests fail only under load average 30-90 and pass alone (TestEventLanesLag, TestLiveTUI5CtrlBPromotes and others). Never push before the full run's results are read (main was red for 20 minutes once).
- A release build failed because `.scheduled_tasks.json.tmp.*` was taken for the socket staging dir (TestUnixSocketIsPrivate). Another failed on SQLite's final checkpoint writing after close (outbox dispatcher not stopped).
- Live e2e scripts: scripts/e2e-hub-parity.sh (WITH_CLAUDE=1 exits at once in tmux), e2e-goal-parity.sh (CC=1 runs CC with the same steps), e2e-midturn-queue.sh, e2e-session-sockets.sh (restart with `-drain 1s` and kill -9).
- Model limits: implementers fall back from Fable to Opus 5.5 at the Fable limit (resets 2026-12-11 20:00 CET), and are relaunched in the same worktree after 5-hour or weekly usage limits and API 529s.
- A separate research repo, jymchng/claude-code-parity-research, holds requirements, traceability and findings (ANSWERS 2026-12-03 15:05).

## The documentation digests in handoff/ (Claude Code docs, 2.1.333)

- The digests were built from markdown copies of official pages in `/tmp/cc-docs-fetch/` (96 pages). On 2026-12-01 each page was re-fetched from `https://code.claude.com/docs/en/<slug>.md` and compared byte for byte. Section headers say "Verified ... against &lt;slug&gt;" where flags, keys, env vars and limits were grepped against the live page.
- The CLI-flag table was checked in both directions against cli-reference. `--capacity`, `--spawn` and `--sandbox` come only from remote-control.
- The env-var section is a curated set of ~170 out of ~400 variables. Provider, auth, OTel and proxy variables were left out. Per-key settings detail was not re-read.
- Not read: hooks-guide, managed-mcp, channels-reference, mcp-quickstart, and the full mods API pages. The "TUI-visible behaviours" list in E was not run live.
- survey-sources.md holds 110 non-official sources dated up to 2026-12-01 for 2.1.333. Rows 1–63 come from an earlier pass. All rows were read through a fetch-and-summarise tool, so every claim is second-hand except the CHANGELOG (row 38), which was grepped raw. The kinds of source:
  - Anthropic support, engineering and blog posts (rows 1, 8, 22, 23, 52), e.g. the auto-mode classifier (Sonnet 4.6, two-stage, 3/20 denials) and sandboxing (84% fewer prompts).
  - Blogs and tutorials: dev.to, Builder.io, Zenn, ytrofr, claudefa.st, buildthisnow, DevelopersIO, havoptic release digests.
  - Leak-based reverse-engineering from the 2.1.88 era (rows 4, 5, 31, 32, 44, 66), rated low reliability.
  - Security write-ups on plugin and marketplace hijacking (rows 12–14, 58).
  - A raw CHANGELOG.md (1.0.71→2.1.333).
  - About 45 GitHub issues (anthropics/claude-code) on TUI flicker, tmux and sync output; background tasks dying, notification loss and TaskOutput; Monitor flooding and stderr loss; plugin scope and marketplace bugs; `/goal` and `/btw` interactions; vim mode; plan-mode exit; rewind/resume.
- The survey ends with a list of 25 "claims to test by hand" against 2.1.333.
- Survey cautions:
  - Most issues were closed by a stale bot, so closed does not mean fixed. Fix versions are quoted only where stated (2.1.311, 2.1.319, 2.1.328).
  - Weak rows: 88 (retracted by its reporter), 85 (odd version "2.2553.1"), 66 (undated reconstruction).
  - Could not be fetched: claudeissues.com (DNS failure), marktechpost (403), paulund (404).
- Pitfall for checking the bundle: use find.py slicing only. A cheap check settled the Stop cap and the cron constants; see CONTRADICTIONS.

## Changed in 2.1.352 and 2.1.353 (OWN-094, recorded 2026-12-21)

Sources: the triage of [diff-2.1.351-2.1.353.md](../diff-2.1.351-2.1.353.md) and the implementers' probes; captures under [captures/cc-2.1.353/](../captures/cc-2.1.353/).

- 2.1.353 memory selector (not sent in any capture): a second prompt, `Return a list of filenames for the memories that Claude Code needs in order to handle the query correctly (up to 5).` with 12 rules and `Reply with only a JSON object of the form {"selected_memories": ["<filename>", ...]}`; the 351 prompt (`…that will clearly be useful…`) is still in the bundle.<br>bundle: `needs in order to handle the query correctly` 0/0/1<br>source: [strings-2.1.351-2.1.353.md](../strings-2.1.351-2.1.353.md) S353-10<br>sxh: matching: Claude Code does not send it by default. Evidence (OWN-120, 2026-12-25): memory recall itself is behind the server flag `tengu_moth_copse`, off by default (internal/application/memory_recall.go), so no selector request is in any capture, with either prompt; which of the two prompts 2.1.353 uses when recall is on is in compiled code. sxh's opt-in recall (`SXH_MEMORY_RECALL`) keeps the 2.1.351 prompt, the last one whose use could be read (internal/memory/recall.go)
- 2.1.353's workflow journal starts `{"type":"launched","inputSha256":"<hex>"}`: the hex sha256 of `JSON.stringify([script, args])` (args undefined → `null`). Settled 2026-12-21 (OWN-098) by a probe of six runs differing in the script or args only; 416 candidate encodings tried, only this one matches all (and the two earlier captures). The bundle has the field name only (compiled code). Capture [workflow-input-sha](../captures/cc-2.1.353/workflow-input-sha/NOTES.md); sxh: done (internal/workflow/journal.go `InputSha256`; TestInputSha256MatchesClaudeCode353, TestWorkflowRunsAgentsAndNotifies).
- 2.1.353's violation text variant `… Say that this prompt is in the terminal, since no app shows it.` (bundle string): its condition is not captured; sxh has no app surface that hides the prompt.
