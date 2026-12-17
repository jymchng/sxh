# sxh design: Claude Code UI/UX parity in Go (workstream 3)

Status: design proposal, 2026-12-02. Target: a new binary `cmd/sxh` and packages under
`internal/tui/...` in module `github.com/sxh-io/sxh`. The TUI uses charm.land/bubbletea/v2 v2.2.0,
charm.land/lipgloss/v2 v2.1.1, charm.land/bubbles/v2 v2.2.2 where it helps,
github.com/alecthomas/chroma/v2 and github.com/yuin/goldmark. It talks to the headless daemon
`sxh-daemon` only through JSON-RPC, using the SDK in `pkg/client`.

## 0. Conventions and sources

Evidence labels used on every claim that matters:

- **[O] Observed.** A capture or hands-on trial of Claude Code 2.1.333. The capture setup was tmux
  3.6, `TERM=tmux-256color`, classic renderer unless the capture says otherwise. Only 256-colour
  SGR was emitted, even with `COLORTERM=truecolor`.
- **[D] Documented.** Claude Code documentation as digested in
  `docs/cc-parity/handoff/digest-*.md` and `docs/cc-parity/research/claude-code-tui-features.md`,
  or the source of a Go library in the module cache. Library facts carry the word "src".
- **[I] Inferred.** A design decision made in this document, or a conclusion drawn from evidence
  rather than seen directly.

Capture citations are relative to `docs/cc-parity/captures/`:

| Short form | Path |
|---|---|
| `tui/NN` | `captures/tui/NN-*.txt` (or `.ansi` when colours are cited) |
| `cc/NN` | `captures/claude-code/NN-*.txt` |
| `msg/NN` | `captures/tui/messaging/NN-*.txt` |
| `sub/live/NN` | `captures/tui/subagents/live-craft-session/NN-*.txt` |
| `mem/NN` | `captures/tui/memory/NN-*.txt` |

Other sources:

- "ux §N", "anim §N" and "hub" refer to `docs/cc-parity/ux-research.md`,
  `animation-research.md` and `agent-hub-research.md`.
- "survey #N" refers to `docs/cc-parity/handoff/survey-sources.md`.
- The Rust implementation paths and status claims in `docs/cc-parity/` are ignored.

Substitution rule for strings [I]: sxh keeps Claude Code's wording, glyphs and key names. Where
a string names Claude, it says "sxh" instead (coordinator 2026-12-11; slash-command descriptions keep the audit's "the model", see docs/differences-from-cc.md §9). Example: "What should sxh do instead?"
Where a string names the product, it says "sxh". Branding (logo, product line) is sxh's own and is
an open question (Appendix A).

Daemon facts this design relies on (read from the repo, src):

- **Event envelope.** `{id, type, version, session_id, sequence, occurred_at, correlation,
  causation, payload}`.
- **Durable events.** `session.*`, `turn.*`, `message.created|updated`,
  `tool.execution.started|completed|failed`, `permission.requested|approved|denied|expired`,
  `worker.*`, `agent.started|completed|failed`, `checkpoint.taken`, `artifact.stored`.
- **Ephemeral events.** These have sequence 0 and cannot be replayed: `agent.thinking`,
  `message.delta` (`{turn_id, delta}`), `tool.output`, `process.output`, `agent.progress`
  (`{phase, tool, call_id}`), `worker.heartbeat`.
- **One active turn per session.** `turn.submit` while a turn is active fails with
  "session … already has an active turn" (`internal/application/actors.go:140`). The prompt queue
  is therefore client-local in v1.
- **No usage in events.** The agent loop computes provider usage, but neither `agent.completed`
  nor the `Turn` DTO carries it (`internal/runtime/agent/loop.go:211`, `dto.Turn`). Token
  counters and context % have no data source yet.
- **Attachment roles.** `observer`, `controller`, `approver`, `admin`
  (`internal/domain/attachment`).
- **SDK `pkg/client`.**
  - Results are `map[string]any`; `Do(ctx, method, params, result)` takes typed results.
  - `Subscribe(ctx, session, cursor, buffer)` returns an `EventStream`.
  - On local overflow the stream drops frames and records a gap; recover with `events.replay`
    from `Cursor()`.

---

## 1. Renderer decision

### 1.1 Decision

sxh has **one interactive renderer: fullscreen on the alternate screen**
(`tea.View.AltScreen = true`). It has:

- a virtualised transcript;
- in-app scrolling;
- mouse support;
- in-app selection with copy over OSC 52 and native fallbacks.

It has **no classic (inline, main-screen) renderer** for the interactive UI.

A separate **linear mode** covers screen readers, `TERM=dumb`, non-TTY stdout, and users who need
native scrollback (§6.1). Linear mode is append-only: it never moves the cursor above the current
input line. It is a second output path over the same state, not a second layout engine.

### 1.2 Evidence

| Criterion | Classic (main screen, inline) | Fullscreen (alt screen) | Verdict for sxh |
|---|---|---|---|
| Resize | [O ux §8.3, anim §4.9] One repaint about 310 ms after a resize, 3.6–4.0 kB: each row is cleared and repainted. [D survey #16, #17] Each resize leaves a stale frame in scrollback. A bisected regression; closed "not planned", with fullscreen as the workaround. | Only the viewport is repainted, and scrollback is untouched. [I] No debounce is needed. | Fullscreen |
| Scrollback duplication | [O ux §8.3] Ctrl+O and switching into a subagent view re-print the transcript, so scrollback holds duplicate headers. | The transcript is app-owned, so nothing is duplicated. | Fullscreen |
| Composer overflow | [O ux §11.1] A 45-line draft pushed the composer off screen, with the hint `scroll wheel is sending arrow keys · PgUp/PgDn to scroll`. PgUp did nothing. | [I] The layout reserves composer rows and caps their height (§2.2). | Fullscreen |
| Selection and copy | [D survey #87] Native selection works; `/tui default` restores it. | [D survey #45, #87] Breaks native selection and tmux copy mode. Claude Code compensates with copy-on-select, Ctrl+Shift+C, and clipboard by native tool, then tmux buffer, then OSC 52 (fullscreen docs). | Classic wins. Mitigated in §1.4. |
| Native find | Works. | [D survey #7] Broken. | Classic wins. Mitigated by `/` search (§1.4.4). |
| Multi-client reattach | Rows already in scrollback cannot be edited. The renderer must re-print, which duplicates. | [D] Attached background sessions always render fullscreen (fullscreen docs). [O tui/93, tui/94] Pill `1 new message (ctrl+End) ↓` over the last row; scroll position kept on reattach. | Fullscreen |
| Items that change after they appear | Same problem. Examples: a permission decided by another client must vanish; tool output arrives after its header; a background completion updates an earlier row; a streamed partial is replaced by the committed item after replay. | Rows are re-rendered in place. | Fullscreen |
| Long sessions | [D survey #21] The full-height buffer is rebuilt and diffed every frame: 48% CPU in 2.1.12, about 6 fps. [D survey #19] Typing lag grows with session length. | [D] Only visible messages are rendered (fullscreen docs). | Fullscreen |
| Flicker under tmux | [D survey #15, #18] Unsynchronised multi-write redraws under tmux 3.4–3.6, which lacks DECSET 2026. | Same terminal limits, but the diff is bounded by the viewport. [D src] The bubbletea v2 cursed renderer diffs cells and uses mode 2026 when supported. | Fullscreen |
| Screen readers | [D] Screen-reader mode forces classic. | Hostile to linear reading. | Linear mode (§6.1) |
| Precedent | — | [D] Default for accounts first seen on or after 2026-05-06. [O hub] The hub enables `?1049h`. The Rust sxh chose alt-screen only. | Fullscreen |

### 1.3 Costs accepted, and the compensation for each

| Lost with alt screen | Compensation (each is in scope for v1) |
|---|---|
| Native drag-select | In-app selection with copy on release, Ctrl+Shift+C, and `/copy` (last reply). Shift+drag passes through to the terminal in most emulators, because mouse reporting is bypassed. Opt-outs: `SXH_TUI_DISABLE_MOUSE=1` and `SXH_TUI_DISABLE_MOUSE_CLICKS=1` (names mirror Claude Code's) [D]. |
| Native find | Transcript mode `/` search with `n`/`N` (§1.4.4). |
| tmux copy mode and terminal scrollback | `[` prints the transcript to the main screen (§1.4.5); `v` opens it in `$EDITOR`; `/export [path]`. |
| Screen-reader friendliness | Linear mode (§6.1). |
| Output left in the shell after exit | On exit the TUI prints one line to the main screen [I]: `Session <name> keeps running in sxh-daemon · resume: sxh --resume <id>`. Printed only if the session is still active; otherwise `Session <name> · <status>`. |

### 1.4 Implications

#### 1.4.1 Scroll model

- **Viewport anchor.** The viewport is anchored by `(itemID, lineOffset)`, not by an absolute row.
  The anchor survives width changes and items that grow above it [I].
- **Auto-follow.** On by default. Any upward scroll turns it off; reaching the bottom, Ctrl+End or
  sending a prompt turns it back on [D].
- **While follow is off:**
  - `Jump to bottom (ctrl+End) ↓` sits at the right edge of the last visible row [O T-FS-01].
  - Once new items arrive, the pill reads `N new messages (ctrl+End) ↓` (`1 new message …`
    when singular), centred over the last transcript row [O tui/93].
  - Only durable items count towards N [I].
- **Keys and wheel:**
  - PgUp/PgDn scroll half a screen [D] (PgUp observed working, T-FS-01).
  - Ctrl+Home and Ctrl+End go to the top and bottom.
  - The wheel scrolls 3 rows per notch, times `SXH_TUI_SCROLL_SPEED` (1–20) [D: the env var
    `CLAUDE_CODE_SCROLL_SPEED` exists; the value 3 is I].
- **Sticky prompt header [D].** When the last user prompt has scrolled out of view, one dim row at
  the top of the viewport shows it as `❯ <prompt…>`, truncated. Clicking it jumps to the prompt.
- **Live area.** The live area (queued prompts, spinner, tip or todo row; §2.2) is pinned above
  the composer and does not scroll [I]. Claude Code scrolls it with the transcript
  ([O tui/93]: no spinner row while scrolled up). sxh pins it because it is status, not history.

#### 1.4.2 Mouse

- **Mode [I].** `View.MouseMode = tea.MouseModeCellMotion`, which turns on `?1000h`, `?1002h` and
  SGR `?1006h`. The hub uses `?1003h` all-motion [O]. sxh skips all-motion: no hover
  interaction is specified, and all-motion multiplies events.
- **Click** [D fullscreen docs; O T-FS-01 for expanding a row]:
  - expands or collapses a collapsible row, such as `Thought for 7s` or `… +19 lines`;
  - chooses a dialog option;
  - activates the pill or the sticky header;
  - places the composer caret.
- **Ctrl+click** (Cmd+click on macOS terminals that forward it) opens a URL or file path through
  `xdg-open`/`open`. Local daemon only.
- **Drag** selects in-app; double-click selects a word, triple-click a line [D].
- **Wheel** over a dialog list scrolls the list, not the transcript.

#### 1.4.3 Selection and copy

- **Model [I].** The selection is a range over the plain-text projection of rendered lines. It
  is kept as `(itemID, line, col)` ranges, so it survives re-renders.
- **Highlight.** The `selectionBg` token (§3.1), or reverse video under NO_COLOR or ANSI-16.
- **Copy on release.** On by default (`ui.copyOnSelect`) [D]. Ctrl+Shift+C copies explicitly.
  Ctrl+C copies when a selection exists (§5.6).
- **Clipboard order [D fullscreen docs; order I]:**
  1. Native tool (`wl-copy`, `xclip -selection clipboard`, `pbcopy`), only when `$SSH_TTY` is
     unset and the tool exists.
  2. `tmux load-buffer -w -` when `$TMUX` is set.
  3. OSC 52 through `tea.SetClipboard` [D src].
- **Toast [I].** `copied 1,204 characters` for 2 s, right-aligned in the footer.
- **Copied text** is the sanitised display text (§6.4), with no ANSI codes and trailing spaces
  trimmed. Wrapped lines are joined unless the break was a hard newline.

#### 1.4.4 Transcript mode and search

Ctrl+O switches the main view to transcript mode [O tui/12, cc/25].

- It shows every item expanded, with thinking and timestamps. Timestamps are right-aligned as
  `01:00 PM <model>` [O tui/12].
- Footer: `Showing detailed transcript · ctrl+o to toggle · ↑/↓ to scroll · v to open in vi · ? for shortcuts`
  [O T-FS-01]. sxh substitutes `$EDITOR`'s basename for `vi`.
- `/` opens a search prompt in the footer. Matching is incremental and case-insensitive unless
  the query has an upper-case letter [I]. It runs over the sanitised plain text of all items,
  including collapsed content, not only rendered cells.
- `n`/`N` cycle matches; the footer shows `3/17` [I].
- `{`/`}` jump between user prompts [O cc/25].

#### 1.4.5 Export and print to scrollback

- `[` in transcript mode prints to scrollback [O cc/25: `[ to print to scrollback`; behaviour I]:
  1. Run a custom `tea.Exec` command. bubbletea releases the terminal: it leaves the alt screen
     and restores cooked mode [D src `exec.go`].
  2. The command writes the linear rendering (§6.1) of the whole transcript to stdout.
  3. It prints `── end of transcript · press Enter to return to sxh ──` and waits for Enter.
  4. bubbletea restores the alt screen.

  While the command waits, native scrollback, selection and tmux copy mode all work. `tea.Println`
  cannot do this: it prints nothing while the alt screen is active [D src `tea.go`].
- `v` writes the linear rendering to a temporary file under `$XDG_RUNTIME_DIR` and opens it with
  `tea.ExecProcess($EDITOR)`.
- `/export [path]` writes Markdown, or plain text if the path ends in `.txt`. The default name is
  `<session-name>-<yyyymmdd-hhmm>.md` in the workspace. The command confirms with
  `  ⎿  Exported 214 lines to <path>`.

#### 1.4.6 Render budget

- `tea.WithFPS(30)` [I]. This is the 33 ms content cap recommended in anim §8. bubbletea stops
  ticking after about half a second with nothing to draw [D src].
- Rendering is proportional to viewport size. Each item keeps a layout cache keyed by
  `(revision, width, themeGen, expanded)` (§7.5). Only items intersecting the viewport are
  styled; heights of the others come from the cache or an estimate.
- Stream deltas are coalesced in `daemonlink`, at most one batch per 16 ms per turn (§7.3).

#### 1.4.7 Terminal modes

The terminal modes set and restored by bubbletea [D src `cursed_renderer.go`, `tea.go`]:

| Mode | Set by | sxh value |
|---|---|---|
| Alt screen `?1049` | `View.AltScreen` | true (false in linear mode) |
| Cursor `?25` | `View.Cursor` | Real cursor shown at the caret: non-blinking block, hidden while a dialog has focus [I]. Claude Code draws a reverse-video cell and hides the real cursor [O anim §4.10]. sxh uses the real cursor because IMEs and screen magnifiers follow it [D: `CLAUDE_CODE_ACCESSIBILITY=1` exists for the same reason]. `SXH_TUI_CURSOR=cell` restores Claude Code's style. |
| Bracketed paste `?2004` | default on | on |
| Focus `?1004` | `View.ReportFocus` | on |
| Mouse `?1000/1002/1006` | `View.MouseMode` | cell motion, unless opted out |
| modifyOtherKeys `>4;2m` and kitty keyboard push | always on when input is enabled [D src] | `View.KeyboardEnhancements.ReportAlternateKeys = true`. Together with disambiguation this pushes flags 5, matching Claude Code's `>5u` [O anim §2]. |
| Synchronised output 2026, Unicode 2027 | auto when the terminal reports support [D src] | auto |
| Window title | `View.WindowTitle` | `sxh · <session name>`, sanitised, at most 60 cells [I] |
| Progress (OSC 9;4) | `View.ProgressBar` | indeterminate while a turn runs, off otherwise [I] |

---
## 2. Screen anatomy

### 2.1 Regions

The screen is a vertical stack. From top to bottom:

| # | Region | Height | Content and rules | Evidence |
|---|---|---|---|---|
| 1 | Sticky prompt header | 0–1 | Shown only when scrolled and the last prompt is out of view: dim `❯ <prompt>`, truncated. | [D] fullscreen docs |
| 2 | Transcript viewport | flex, min 3 | The welcome header is the first transcript item and scrolls away like any other. | [O] tui/03; [I] |
| 3 | Pill (overlay) | 0 | Drawn over the last viewport row: `Jump to bottom (ctrl+End) ↓` on the right, or `N new messages (ctrl+End) ↓` centred. | [O] T-FS-01, tui/93 |
| 4 | Live area | 0–9 | Queued prompts, then the spinner row, then one tip or todo block. Pinned above the composer (§1.4.1). | [O] tui/08, tui/21, msg/37 |
| 5 | Above-prompt panel | 0–½H | Non-modal bordered panels such as `/diff`. | [O] tui/53 |
| 6 | Composer top rule | 1 | Full-width `─`. Shows the session name right-aligned as `──── calc-mod ─`, a fork mark (`… ⑂ ─`), `History 26/26` while browsing history, or `▔` when a dialog sits above. | [O] tui/93, cc/19, msg/08; ux §11 |
| 7 | Composer or modal pane | 1–max | Composer: `❯ ` prompt, 2-column continuation indent, at most `max(3, min(12, H/3))` rows, then it scrolls internally [I]. A modal pane (permission, plan, question, pickers, help) replaces rows 6–9: "single modal surface". | [O] ux §6; tui/10 |
| 8 | Composer bottom rule | 1 | Full-width `─`. Colour 244, or 211 in shell mode. | [O] ux §8.4 |
| 9 | Footer | 1–2 | Left: mode indicator and hints. Right: status (model, context %). Toasts replace the right status while shown. | [O] tui/03, tui/21; right status [I] |
| 10 | Below-footer panels | 0–8 | One at a time: the `?` shortcut panel, the slash or `@` menu, the agent panel (`● main` plus at most 5 rows plus `↓ N more`), or a warning row (`⚠ …`). | [O] tui/04, tui/05, sub/live/03, tui/03 |

**Allocation when rows are short [I].** Fixed rows (6, 8, 9) and at least one composer row are
always kept. The transcript keeps at least 3 rows. The rest is shed in this order:

1. the tip row;
2. below-footer panels (the menu keeps at least 3 rows);
3. queued prompts, which collapse to one row `  ⎿  N queued · ↑ to edit`;
4. the blank rows around the live area;
5. extra composer rows, which scroll internally.

If a modal pane still does not fit, it takes the whole screen. Its list scrolls with
`↑ N more` / `↓ N more` [O tui/48, tui/26].

**Footer segments [O except where marked].** Segments are joined with ` · `. Left side, in priority
order (lowest-priority segments are dropped first at narrow widths):

| Priority | Segment | Dropped at narrow widths |
|---|---|---|
| 1 | Mode: `⏵⏵ auto mode on`, `⏵⏵ accept edits on`, `⏸ plan mode on` or `⏸ manual mode on` | never; hidden when the daemon does not report modes [I] |
| 2 | Turn state: `esc to interrupt` while a turn runs | after the mode |
| 3 | Agents: `← N agents` | — |
| 4 | Background tasks: `N background tasks` or `1 shell` | — |
| 5 | `↓ to manage` | — |
| 6 | `? for shortcuts` (idle only) | — |
| 7 | `(shift+tab to cycle)`, attached to the mode | dropped first [O tui/51 at 40 columns] |

Right side, in priority order: toast, then `ctx N%`, then the model name [I]. Claude Code's stock
footer has no model or context status. It appears only in a user statusLine:
`[sb] gpt-6-luna | ctx 4% | sandbox-cc` [O cc/24]. Context % is a gap, so sxh shows it only
when the daemon reports usage (Appendix A). The right status keeps 2 columns of right margin
[O tui/51]. It needs at least 2 spaces of gap from the left side, or it is dropped.

**Toasts [O ux §11, T-COMPOSER-01].** One at a time, right-aligned on the footer row. A newer
toast replaces the current one.

| Toast | Duration |
|---|---|
| `esc again to clear` | the 800 ms double-press window |
| `Press Ctrl-C again to exit` | the 800 ms double-press window |
| `ctrl+y to paste deleted text` | 5 s |
| `draft stashed` | until the next key |
| `paste again to expand` | until the next key |
| `copied N characters` [I] | 2 s |

Warnings that persist go on their own row below the footer, as `  ⚠ <text>` [O tui/03, tui/53].

### 2.2 Main screen mockups

Plain text only. Colour, the user-message background band (256-colour 237) and the cursor are
not shown. Lines end at their last visible character. Each mockup has exactly the stated number
of rows.

**M1: 120x40, idle, attached as observer.** The welcome header sits at the top of the
transcript. The composer is pinned to the bottom (fullscreen). The warning row reports the role.

```text
▄▀▀▚ ▞█    sxh v0.1.0 · sxh-daemon v0.1.0
▀▀▄ █ █▀▄  claude-sonnet-4-5 · anthropic
▀▀ ▞ ▚▀ ▀  ~/src/calc
































────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
❯
────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
  ? for shortcuts                                                                                    claude-sonnet-4-5
  ⚠ attached as observer · you can read this session but not send prompts or approve tools
```

**M2: 120x40, a turn running.** This shows a user prompt, a completed activity group, assistant
text, an edit with a numbered diff, a finished and a running tool call with a live output tail,
a queued prompt, the spinner with a tip, a composer draft, and the footer with mode, interrupt
hint and right status.

```text
▄▀▀▚ ▞█    sxh v0.1.0 · sxh-daemon v0.1.0
▀▀▄ █ █▀▄  claude-sonnet-4-5 · anthropic
▀▀ ▞ ▚▀ ▀  ~/src/calc


❯ add a mod() function to calc.py next to div(), then run the tests and tell me the coverage

  Thought for 6s, read 2 files (ctrl+o to expand)

● I'll add mod() directly under div() with the same zero check, then run the whole suite with coverage so the report
  includes the new function.

● Update(calc.py)
  ⎿  Added 4 lines
      15      return a / b
      16 +def mod(a, b):
      17 +    if b == 0:
      18 +        raise ZeroDivisionError("mod by zero")
      19 +    return a % b

● Bash(python -m pytest -q)
  ⎿  ........................                                                         [100%]
     24 passed in 0.31s

● All 24 tests pass. Now the coverage run.

● Bash(python -m pytest -q --cov=calc --cov-report=term-missing tests/)
  ⎿  Running… (9s · timeout 2m)
     tests/test_calc.py ........................

❯ also add a docstring to mod()
  ⎿  Queued · ctrl+x ctrl+s to send now

✽ Unfurling… (41s · ↓ 1.2k tokens)
  ⎿  Tip: ctrl+o shows the full transcript with thinking and timestamps

───────────────────────────────────────────────────────────────────────────────────────────────────────────── calc-mod ─
❯ and mention mod() in the README
────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
  ⏵⏵ accept edits on (shift+tab to cycle) · esc to interrupt                               claude-sonnet-4-5 · ctx 12%
```

Notes on M2:

- The `●` of a running tool call blinks 600/600 ms (§4.5). In Claude Code captures it is often
  caught in the off phase, as in tui/21: `  Bash(sleep 20 && echo finished)`.
- `(ctrl+b to run in background)` under `Running…` [O tui/20] is omitted. The daemon cannot
  background a running worker (gap).
- The live output tail line comes from ephemeral `process.output`/`tool.output`. It is replaced
  by the committed `tool_result` item when the call completes.

**M3: bottom 16 rows of a 120x40 screen.** Scrolled up, with the pill, a toast and the agent
panel. The agent panel needs sub-agent data (gap); it is shown here because it is part of the
parity surface.

```text
      17 +    if b == 0:
      18 +        raise ZeroDivisionError("mod by zero")
      19 +    return a % b

● Bash(python -m pytest -q)
  ⎿  ........................                                                               Jump to bottom (ctrl+End) ↓

✽ Unfurling… (1m 12s · ↓ 3.4k tokens)

───────────────────────────────────────────────────────────────────────────────────────────────────────────── calc-mod ─
❯
────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
  ⏵⏵ accept edits on · esc to interrupt · ← 2 agents · ↓ to manage                             copied 1,204 characters

  ● main
  ◯ general-purpose       Reading tests/test_calc.py                                            1m 02s · ↓ 8.1k tokens
  ◯ general-purpose (+1)  Waiting for approval                                                                     58s
```

**M4: 60x20, the same turn.** The tip is dropped, `(shift+tab to cycle)` is dropped, the model
is dropped from the right status, a long tool header wraps with a 6-column hanging indent
[O tui/10], and the composer wraps with a 2-column indent.

```text
● Bash(python -m pytest -q)
  ⎿  ........................                 [100%]
     24 passed in 0.31s

● All 24 tests pass. Now the coverage run.

● Bash(python -m pytest -q --cov=calc
      --cov-report=term-missing tests/)
  ⎿  Running… (9s · timeout 2m)

❯ also add a docstring to mod()
  ⎿  Queued · ctrl+x ctrl+s to send now

✽ Unfurling… (41s · ↓ 1.2k tokens)

───────────────────────────────────────────────── calc-mod ─
❯ and mention mod() in the README; keep the example short
  and runnable
────────────────────────────────────────────────────────────
  ⏵⏵ accept edits on · esc to interrupt            ctx 12%
```

**M5: 40x12, the minimum supported size [I; Claude Code was observed working at 40x12, tui/51].**
The transcript keeps 3 rows (2 text rows and 1 blank). The right status is gone.

```text
      --cov-report=term-missing tests/)
  ⎿  Running… (9s · timeout 2m)

❯ also add a docstring to mod()
  ⎿  Queued · ctrl+x ctrl+s to send now

✽ Unfurling… (41s · ↓ 1.2k tokens)

───────────────────────────── calc-mod ─
❯ and mention mod() in the README
────────────────────────────────────────
  ⏵⏵ accept edits on · esc to interrupt
```

**M6: small terminals** (here 36x9). There is no minimum size (TERM-11, owner decision
2026-12-11, as Claude Code 2.1.341). The conversation keeps drawing. The composer block gets at
most half the rows less one, cut from its end, so the footer goes first. Keys keep working.

```text

▄▀▀▀ ▀▄ ▄▀ █     sxh v0.1.0
 ▀▀▄   █   █▀▀▄  sxh-daemon v0.1.0
▀▀▀  ▄▀ ▀▄ ▀  ▀  ~/src/calc


────────────────────────────────────
❯
────────────────────────────────────
```

### 2.3 Transcript items: exact strings

Indentation rules are in §3.3. "dim" means the `subtle` token.

| Item | Rendering | Evidence |
|---|---|---|
| User prompt | `❯ <text>`. Background band `userMessageBg` across the full width; continuation indent 2. | [O] tui/06, ux §8.4 |
| Assistant text | `● <markdown>`. Bullet in `textStrong`; continuation indent 2; one blank row between blocks; full width by default. | [O] tui/06, tui/07 |
| Reasoning (collapsed) | Running: `● Thinking for 7s… (ctrl+o to expand)`. Done (dim, no bullet): `  Thought for 25s (ctrl+o to expand)`. Combined with reads: `● Thinking for 7s, reading 2 files… (ctrl+o to expand)` then `  ⎿  README.md`; done: `  Thought for 25s, read 2 files (ctrl+o to expand)`. | [O] tui/08 |
| Reasoning (transcript mode) | `∴ ` and the text as dim Markdown (faint, not italic), continuation lines at column 2, at most `maxProseWidth` wide; no `Thought for` header (live Claude Code 2.1.341, captures cc-2.1.341/prose-cap). | [O] tui/12, cc/24 |
| Tool call header | `● <Tool>(<summary>)`. Wraps with a 6-column hanging indent; after 2 lines the rest is cut to `…)`. | [O] tui/10 |
| Tool pending | `  ⎿  Waiting…` | [O] tui/10 |
| Tool waiting for approval | Header bullet steady (no blink) and dim; the permission pane is open. | [O] anim §4.5 |
| Tool running | `  ⎿  Running… (9s · timeout 30s)` | [O] tui/20, tui/21 |
| Tool output | First 3 lines, then `     … +19 lines (ctrl+o to expand)` | [O] tui/11 |
| Tool error | `  ⎿  Error: Exit code 2`, then output in `error` | [O] tui/17 |
| Tool denied with a comment (the turn goes on) | default view: `  Did not run 1 call (ctrl+o to expand)`, `  ⎿  $ rm scratch.txt`, `  ⎿  Not run · rejected` (`  ⎿  1 action not run · rejected` in a group with other calls); detailed view: `● Bash(rm scratch.txt)`, `  ⎿  Not run · rejected`. The comment is not drawn. For edits `  ⎿  Rejected update to README.md` with the diff kept | [O] tui/19, tui/44; CC 2.1.337 (BG-32) |
| Tool denied with Esc or `No` (the turn stops) | default view: `  Did not run 1 call (ctrl+o to expand)`, `  ⎿  $ rm scratch.txt`, `  ⎿  Interrupted · What should sxh do instead?`; detailed view: `● Bash(rm scratch.txt)`, `  ⎿  Interrupted · What should sxh do instead?`. No rejected row, no `∷` row. A rejected edit or write keeps its own rows and gets no interrupted row | CC 2.1.337 (BG-32) |
| Turn interrupted | a call that was running, default view: `  No result recorded for 1 call (ctrl+o to expand)`, `  ⎿  $ sleep 60`, `  ⎿  Interrupted · What should sxh do instead?` (dim); detailed view: `● Bash(sleep 60)` and the interrupted row; with no call in flight: `∷ Interrupted · What should sxh do instead?` (dim italics, left edge; BG-32) | [O] tui/22 (adapted); CC 2.1.337 |
| Edit result | `● Update(calc.py)`, then `  ⎿  Added 4 lines`, then the numbered diff `      16 +def mod(a, b):` | [O] tui/16 |
| Write result | `● Write(scratch.txt)`, then `  ⎿  Wrote 3 lines to scratch.txt`, then `      1 Placeholder…` | [O] tui/16 |
| Background completion | `● Background command "<cmd>" completed (exit code 0)` | [O] tui/30 |
| Turn summary | `✻ <PastVerb> for 10s · done 12:58 PM` (dim). With live workers, `· 1 shell still running` is appended. | [O] tui/08, tui/30, ux §8 |
| Turn failed | `  ⎿  Error: <daemon error text>` (`error`), then the summary row `✻ Failed after 12s · 12:58 PM` | [I] |
| Command trace | `❯ /help`, then `  ⎿  Help dialog dismissed`. Also `⎿  Kept model as …` and `⎿  Resume cancelled`. | [O] tui/23, tui/24, tui/29 |
| Unknown command | `● Unknown command: /nosuchcommand` | [O] tui/35 |
| Approval decided elsewhere | `  ⎿  Approved by <client> · 12:03 PM` or `  ⎿  Denied by <client> · <note>` under the tool header; the open prompt closes. | [I] (multi-client) |
| Connection gap | `  ⚠ Live output between 12:03 and 12:05 PM is not available (reconnected)` | [I] (honesty rule) |
| Recap | `※ recap: <text> (turn off recaps in /config)`. Only if the daemon emits recaps (gap). | [O] msg/29 |

### 2.4 Dialogs and overlays

Placement kinds [O ux §6, tui/53, tui/04; I for the naming]:

- **Pane**: a modal pane replaces composer, rules and footer.
- **Panel**: a bordered non-modal panel above the composer, or beside the conversation when
  `W ≥ 144` [D].
- **Below**: a panel under the footer.
- **Screen**: a full-screen view (transcript mode, hub).

Every dismissal leaves a one-line trace in the transcript [O tui/23].

Margins [O]:

- Permission and plan panes use a 1-column margin (tui/10, tui/47).
- The question pane uses 0 (tui/95).
- Pickers, help, tasks and settings use 2 (tui/24, tui/23, tui/35).

Overlay mockups are drawn at 80 columns unless labelled otherwise. Rules always span the full
width.

#### 2.4.1 Permission prompt (Pane)

Data: `permission.requested` `{approval_id, tool, operation, resource, expires_at}`. The TUI
joins it with the latest `tool_call` item of the same `turn_id` and `tool` to get the full input
[I]. The daemon persists the call before executing it (`loop.go`).

- **Options.** The daemon supports only approve or deny with a note, so the options are `1. Yes`
  and `2. No`. Claude Code's "don't ask again" and mode-switch options [O tui/10, tui/13] are a
  gap.
- **Tab to amend.** Tab turns the selected option into an inline field [O tui/19], which sets the
  resolution note.
- **Esc.** Denies with the note `cancelled by user` and then cancels the turn. Claude Code: a
  cancelled prompt stops the turn [O ux §7].

```text
────────────────────────────────────────────────────────────────────────────────
 Bash command
 Run the test suite with coverage
╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌
 python -m pytest -q --cov=calc --cov-report=term-missing tests/
╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌
 This command requires approval · expires in 4m 59s

 Do you want to proceed?
 ❯ 1. Yes
   2. No

 Esc to cancel · Tab to amend
```

After Tab on `No` [O tui/19 pattern]:

```text
 Do you want to proceed?
   1. Yes
 ❯ 2. No, run only tests/test_calc.py

 Enter to send · Esc to go back
```

Edit file with a diff [O tui/13]. The diff is computed locally from the tool input when the
workspace is local. Otherwise the tool input is shown as written.

```text
────────────────────────────────────────────────────────────────────────────────
 Edit file
 calc.py
╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌
 15      return a / b
 16 +def mod(a, b):
 17 +    if b == 0:
 18 +        raise ZeroDivisionError("mod by zero")
 19 +    return a % b
╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌
 Do you want to make this edit to calc.py?
 ❯ 1. Yes
   2. No

 Esc to cancel · Tab to amend
```

At 60 columns, long subjects get a `│ ` gutter [O tui/10] and long option labels wrap with a
hanging indent [O tui/43]. Hidden or format characters in the subject are shown escaped, in the
`error` colour, with a warning line [I] (§6.4).

```text
────────────────────────────────────────────────────────────
 Bash command
 Search for callers, then run the tests
╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌
 │ grep -RIn --exclude-dir=.git 'mod(' .\u{202E} || true;
 │ python -m pytest -q --cov=calc tests/
╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌
 ⚠ This command contains a hidden character (U+202E)
 This command requires approval

 Do you want to proceed?
 ❯ 1. Yes
   2. No

 Esc to cancel · Tab to amend
```

Observer, or any role without approval rights [I]: the options are dimmed and inert.

```text
 Do you want to proceed?
   1. Yes
   2. No

 Waiting for an approver · you are attached as observer
```

Other rules:

- **Title strings [O]:** `Bash command`, `Edit file`, `Create file`, `Tool use`, `Monitor`. A
  sub-agent request appends `· from the <agent> agent`.
- **MCP tools** use `<server> — <tool>: (MCP)` [O cc/03].
- **The expiry segment** appears only when less than 5 minutes remain, refreshed at 1 Hz [I].
- **On `permission.expired`** the pane closes and the trace reads `  ⎿  Approval expired`.

#### 2.4.2 Plan approval (Pane; gap: no plan protocol)

This is the shape to implement once the daemon has a plan item and an approval with choices
[O tui/47]. A rejected plan stays in the transcript inside a rounded box [O ux §9].

```text
────────────────────────────────────────────────────────────────────────────────
 Ready to code?

 Here is the agent's plan:
╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌
 Plan: Add mod() to calc.py

 Approach

 Add mod(a, b) under div() with the same zero check, then extend
 tests/test_calc.py with two cases.
╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌

────────────────────────────────────────────────────────────────────────────────
 The agent has written up a plan and is ready to execute. Would you like to
 proceed?

 ❯ 1. Yes, and auto-accept edits
   2. Yes, manually approve edits
   3. Tell the agent what to change
      shift+tab to approve with this feedback

 ctrl+g to edit in $EDITOR · ~/.local/state/sxh/plans/calc-mod.md
```

#### 2.4.3 AskUserQuestion (Pane; gap: no question tool or answer RPC)

From [O tui/95, cc/27]: header chip `☐ <topic>`, margin 0, option descriptions indented 5, a
free-text option, a rule, then `Chat about this`.

```text
────────────────────────────────────────────────────────────────────────────────
 ☐ Filename

Should I name the file gamma.txt or delta.txt?

❯ 1. gamma.txt
     Use gamma.txt as the filename.
  2. delta.txt
     Use delta.txt as the filename.
  3. Type something.
────────────────────────────────────────────────────────────────────────────────
  4. Chat about this

Enter to select · ↑/↓ to navigate · Esc to cancel
```

#### 2.4.4 Model picker (Pane)

Shape from [O tui/24]: numbered rows, a name column, a description column, `✔` on the current
model, and `❯` on the cursor. On Esc the trace reads `⎿  Kept model as <model>`.

The data is a partial gap: `runtime.capabilities` lists providers, but there is no model list or
per-session switch. The picker is read-only until `session.update{config:{model}}` is confirmed
(Appendix A). The effort row `◉ xHigh effort ←/→ to adjust` appears only if the provider
supports effort.

```text
────────────────────────────────────────────────────────────────────────────────
  Select model
  Applies to this session. New sessions use the daemon default.

    1. claude-sonnet-4-5 ✔   anthropic · daemon default
  ❯ 2. claude-opus-4-1       anthropic
    3. gpt-5                 openai
    4. fake                  fake provider (deterministic, for tests)

  Enter to switch · Esc to cancel
```

#### 2.4.5 Session picker / resume (Pane; also `sxh --resume` with no id)

Shape from [O tui/29, tui/52]: search box, workspace heading, two-line rows. Claude Code's
second line is `15 seconds ago · main · 23.1KB`. sxh shows the daemon-backed facts instead
(age, status, attached clients); branch and size are a gap.

- Empty state: `No sessions in this workspace yet`.
- Cancel trace: `⎿  Resume cancelled`.
- Data: `session.list`.

```text
────────────────────────────────────────────────────────────────────────────────
  Resume session
  ╭──────────────────────────────────────────────────────────────────────────╮
  │ ⌕ Search…                                                                │
  ╰──────────────────────────────────────────────────────────────────────────╯
    ~/src/calc

  ❯ calc-mod
    15 seconds ago · running · 2 clients attached

    fix flaky test
    2 hours ago · completed

    explore parser
    yesterday · paused
    ↓ 4 more

  Ctrl+A to show all workspaces · Space to preview · Ctrl+R to rename · Type to
  search · Enter to resume · Esc to close
```

#### 2.4.6 `?` shortcut panel (Below) and /help (Pane)

Three columns at 120 [O tui/04]. Claude Code's columns wrap badly at 60 [O tui/42]. sxh computes
the column count as `clamp((W-2)/26, 1, 3)`, fills columns first, and never wraps an entry
[I]. Entries for features the daemon cannot back (`! for shell mode`, `ctrl+v to paste images`,
`/btw`) are omitted until supported.

```text
────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
❯
────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
  / for commands              esc esc to clear input         ctrl+shift+_ to undo
  @ for file paths            ctrl+o to see full transcript  ctrl+z to suspend
  pgup/pgdn to scroll         ctrl+t to toggle tasks         alt+p to switch model
  ctrl+r to search prompts    \ then enter for newline       ctrl+g to edit in $EDITOR
  ctrl+end to jump to bottom  ctrl+s to stash prompt         /keybindings to customize
```

```text
────────────────────────────────────────────────────────────
❯
────────────────────────────────────────────────────────────
  / for commands                 \ then enter for newline
  @ for file paths               ctrl+s to stash prompt
  pgup/pgdn to scroll            ctrl+shift+_ to undo
  ctrl+r to search prompts       ctrl+z to suspend
  ctrl+end to jump to bottom     alt+p to switch model
  esc esc to clear input         ctrl+g to edit in $EDITOR
  ctrl+o to see full transcript  /keybindings to customize
  ctrl+t to toggle tasks
```

/help [O tui/23]. Tabs: `Help  General   Commands` (custom commands are a gap). On Esc the trace
reads `  ⎿  Help dialog dismissed`.

```text
────────────────────────────────────────────────────────────────────────────────
  Help  General   Commands

  sxh runs coding sessions in the sxh-daemon daemon. Sessions keep running after you
  quit; any number of clients can attach.

  Shortcuts
  / for commands                 \ then enter for newline
  @ for file paths               ctrl+s to stash prompt
  pgup/pgdn to scroll            ctrl+shift+_ to undo
  ctrl+r to search prompts       ctrl+z to suspend
  ctrl+end to jump to bottom     alt+p to switch model
  esc esc to clear input         ctrl+g to edit in $EDITOR
  ctrl+o to see full transcript  /keybindings to customize
  ctrl+t to toggle tasks

  For more help: sxh --help

  ←/→ to switch · Esc to close
```

#### 2.4.7 Todo list (live area; gap: no todo tool)

- Under the spinner: `  ⎿  ◻ …` [O msg/38]. Idle: `0/2 tasks done` then `◻ …` [O msg/37].
- Footer: `ctrl+t to hide tasks` [O].
- Glyphs for in-progress `◼` and done `✔` are [I]. Only `◻` (pending) is observed.

```text
✽ Unfurling… (41s · ↓ 1.2k tokens)
  ⎿  ✔ Read calc.py and the tests
     ◼ Add mod() under div()
     ◻ Run the suite with coverage

────────────────────────────────────────────────────────────────────────────────
❯
────────────────────────────────────────────────────────────────────────────────
  ⏵⏵ accept edits on · esc to interrupt · ctrl+t to hide tasks
```

#### 2.4.8 Tasks / background panel (Pane, from `↓` on the footer or `/tasks`)

Shape from [O tui/35, tui/31, cc/06]. Data: `worker.list`, `worker.cancel`, plus `process.output`.
`process.output` is ephemeral, so the detail view says what is missing after a reattach [I].

```text
────────────────────────────────────────────────────────────────────────────────
  Background
  1 shell

  ❯ ● python -m http.server 8000                                      running

      Earlier in this session (2)

  ↑/↓ to navigate · x to stop · Enter to view · Esc to close
```

```text
────────────────────────────────────────────────────────────────────────────────
  python -m http.server 8000
  shell

  Status:   running
  Runtime:  2m 14s
  Command:  python -m http.server 8000

  Output
  ╭──────────────────────────────────────────────────────────────────────────╮
  │ Serving HTTP on 0.0.0.0 port 8000 (http://0.0.0.0:8000/) ...             │
  │ 127.0.0.1 - - [02/Dec/2026 12:04:11] "GET / HTTP/1.1" 200 -              │
  ╰──────────────────────────────────────────────────────────────────────────╯
  Showing 2 lines · output before 12:03 PM is not available after reattach

  ← to go back · x to stop · Enter/Space to close · Esc to close
```

#### 2.4.9 Agents panel (Below) and hub (Screen)

- **Agent panel [O sub/live/03]:** `● main`, then rows
  `◯ <type>  <activity>  <age> · ↓ <tokens> tokens`, at most 5, then `↓ N more`. See M3.
- **Panel keys [O]:** `↑/↓ to select`, `enter to view · x to stop`.
- **Hub screen [O tui/62–64, hub]:** groups `Needs input` / `Working` / `Completed`. Each row is
  `glyph name  activity  age`. Glyphs:
  - `✻` (warning colour) needs input;
  - `✶` animated, for rows with output in the last 2 s;
  - `·` idle working;
  - `∙` completed or exited;
  - `⑂` marks a fork.
- **Dispatch composer:** `❯ describe a task for a new session`.
- **Data:** `session.list` plus a per-session pending-approval count. That count needs N
  `permission.list` calls; a daemon aggregate or a global event stream is a gap.

```text
▄▀▀▚ ▞█    sxh v0.1.0 · sxh-daemon v0.1.0
▀▀▄ █ █▀▄  New sessions: claude-sonnet-4-5 · ~/src/calc
▀▀ ▞ ▚▀ ▀  1 awaiting input · 2 working · 3 completed

  Needs input
❯ ✻ calc-mod                Bash command needs approval                     5m

  Working
  ✶ fix flaky test          Running tests/test_parser.py                    2s
  · docs pass               Waiting for model                              41s

  Completed
  ∙ explore parser          Done · 3 files changed                          2h
  ∙ bump deps ⑂             Failed · provider error                         1d

────────────────────────────────────────────────────────────────────────────────
❯ describe a task for a new session
────────────────────────────────────────────────────────────────────────────────
  enter to open · space to reply · ctrl+x to archive · ? for shortcuts
```

#### 2.4.10 Diff view (Panel)

Shape from [O tui/53, cc/16]: bordered panel, `✕` in the top border, file list, then per-file
diff. Data: there is no daemon RPC. The TUI runs `git diff HEAD` and `git status --porcelain`
locally when the workspace path exists on this machine. Otherwise `/diff` reports
`  ⎿  /diff needs a local workspace (daemon is remote)` [I].

```text
╭───────────────────────────────────────────────────────────────────────────✕─╮
│ Uncommitted changes (git diff HEAD)                                          │
│                                                                              │
│ 2 files changed +5                                                           │
│                                                                              │
│ ❯ calc.py                                                                 +5 │
│   notes.txt                                                        untracked │
│                                                                              │
│ ↑/↓ to select · Enter to view · Esc to close                                 │
╰──────────────────────────────────────────────────────────────────────────────╯

────────────────────────────────────────────────────────────────────────────────
❯
────────────────────────────────────────────────────────────────────────────────
```

```text
╭───────────────────────────────────────────────────────────────────────────✕─╮
│ Uncommitted changes (git diff HEAD)                                          │
│                                                                              │
│ 2 files changed +5                                                           │
│                                                                              │
│ calc.py                                                                      │
│ ──────────────────────────────────────────────────────────────────────────── │
│  15      return a / b                                                        │
│  16 +def mod(a, b):                                                          │
│  17 +    if b == 0:                                                          │
│  18 +        raise ZeroDivisionError("mod by zero")                          │
│  19 +    return a % b                                                        │
│                                                                              │
│ ↑/↓ to scroll · Esc to back                                                  │
╰──────────────────────────────────────────────────────────────────────────────╯
```

#### 2.4.11 Context grid (transcript output; gap: usage)

- Grid shape from [O tui/28]: 20x10 cells and a legend.
- Claude Code glyphs: `⛀` partly used, `⛁` used, `⛶` free, `⛝` compaction buffer.
- sxh shows only the categories the daemon reports. Until usage exists the command prints
  `  ⎿  Context usage is not reported by sxh-daemon 0.1.0` instead.

```text
❯ /context
  ⎿  Context usage
     ⛁ ⛁ ⛁ ⛁ ⛁ ⛁ ⛁ ⛁ ⛁ ⛁ ⛁ ⛁ ⛁ ⛁ ⛁ ⛁ ⛁ ⛁ ⛁ ⛁   claude-sonnet-4-5
     ⛁ ⛁ ⛁ ⛁ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶   24.1k/200k tokens (12%)
     ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶
     ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶   ⛁ Used: 24.1k (12%)
     ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶   ⛶ Free space: 175.9k (88%)
     ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶
     ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶
     ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶
     ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶
     ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶ ⛶

     Per-category breakdown is not available from sxh-daemon 0.1.0
```

#### 2.4.12 Usage (Pane, the Usage tab of Settings)

Shape from [O tui/25, T-MISC-01]: label/value columns. Values the daemon cannot supply are
written out as such, never estimated [I].

```text
────────────────────────────────────────────────────────────────────────────────
  Settings  Status   Config   Usage

  Session          calc-mod
  Turns:           7 (6 completed, 1 cancelled)
  Wall time:       14m 03s across turns
  Tool calls:      23 (1 denied)
  Tokens:          not reported by sxh-daemon 0.1.0
  Cost:            not reported by sxh-daemon 0.1.0

  ←/→ to switch · Esc to close
```

---
## 3. Visual system

### 3.1 Theme tokens

**Which values are observed.** Only the dark theme in 256 colours was observed. Its values come
from SGR codes in the `.ansi` captures (tui/07, tui/13) and from anim and ux §8.4. Every other
column is a proposal [I], built on these rules:

- The same roles and the same contrast targets: text-like tokens at least 4.5:1 against a
  typical background (#000000/#1c1c1c dark, #ffffff light).
- Daltonized themes swap the red/green pairs for blue/orange (Okabe–Ito style).
- ANSI-16 uses only the 16 named colours, so the user's palette decides the hue.

**Colour sources [I].**

- On truecolor terminals each 256 index is emitted as its exact xterm hex value. The two
  profiles then look identical and golden files are deterministic.
- lipgloss downsamples for ANSI-16 only when no explicit ANSI-16 value exists. Every token has
  one.
- The terminal default foreground and background are never overridden: body text has no
  colour SGR (`text = default`), and `View.BackgroundColor` stays nil.

| Token | Role | Claude Code token [D] | dark | light | dark-daltonized | light-daltonized | ANSI-16 |
|---|---|---|---|---|---|---|---|
| `accent` | logo, spinner glyph and verb | `claude` | 174 #d78787 [O] | 173 #d7875f | 174 | 173 | brightRed |
| `accentShimmer` | 3-cell sweep highlight | `claudeShimmer` | 216 #ffaf87 [O] | 166 #d75f00 | 216 | 166 | (no shimmer) |
| `text` | body text | `text` | default [O] | default | default | default | default |
| `textStrong` | assistant `●`, emphasis | — | 231 #ffffff [O] | 235 #262626 | 231 | 235 | default + bold |
| `subtle` | hints, summaries, footer, dim items | `inactive`/`subtle` | 246 #949494 [O] | 243 #767676 | 246 | 243 | brightBlack |
| `rule` | composer rules | `promptBorder` | 244 #808080 [O] | 247 #9e9e9e | 244 | 247 | brightBlack |
| `ruleDashed` | `╌` rules in panes | — | 239 #4e4e4e [O] | 251 #c6c6c6 | 239 | 251 | brightBlack + dim |
| `suggestion` | selected option, inline code, selected hub glyph | `suggestion` | 153 #afd7ff [O] | 25 #005faf | 153 | 25 | brightBlue |
| `link` | OSC 8 links | — | ANSI 94 (bright blue) [O tui/07.ansi] | 26 #005fd7 | 94 | 26 | brightBlue + underline |
| `success` | tool bullet ok, `✔` | `success` | 114 #87d787 [O] | 28 #008700 | 39 #00afff | 25 #005faf | green |
| `error` | tool bullet failed, errors | `error` | 211 #ff87af [O] | 161 #d7005f | 208 #ff8700 | 166 #d75f00 | red |
| `warning` | `⚠`, needs-input glyph, auto mode | `warning` | 220 #ffd700 [O] | 136 #af8700 | 220 | 136 | yellow |
| `modeAuto` | `⏵⏵ auto mode on` | `warning` | 220 [O] | 136 | 220 | 136 | yellow |
| `modeAcceptEdits` | `⏵⏵ accept edits on` | `autoAccept` | 147 #afafff [O] | 98 #875fd7 | 147 | 98 | magenta |
| `modePlan` | `⏸ plan mode on` | `planMode` | 73 #5fafaf [O] | 30 #008787 | 73 | 30 | cyan |
| `modeManual` | `⏸ manual mode on` | — | 246 [O] | 243 | 246 | 243 | brightBlack |
| `shellBorder` | composer rules in `!` mode | `bashBorder` | 211 [O] | 161 | 208 | 166 | red |
| `diffAddedBg` | added line background | `diffAdded` | 22 #005f00 [O] | 194 #d7ffd7 | 24 #005f87 | 153 #afd7ff | (none) |
| `diffAddedMarker` | `+` and line number of added lines | — | 77 #5fd75f [O] | 28 | 75 #5fafff | 25 | green |
| `diffAddedWord` | changed words in an added line | `diffAddedWord` | 28 #008700 [O] | 157 #afffaf | 31 #0087af | 117 #87d7ff | green + bold |
| `diffRemovedBg` | removed line background | `diffRemoved` | 52 #5f0000 [O] | 224 #ffd7d7 | 94 #875f00 | 223 #ffd7af | (none) |
| `diffRemovedMarker` | `-` and line number | — | 167 #d75f5f [O] | 160 #d70000 | 214 #ffaf00 | 166 | red |
| `diffRemovedWord` | changed words in a removed line | `diffRemovedWord` | 88 #870000 [I] | 217 #ffafaf | 130 #af5f00 | 216 #ffaf87 | red + bold |
| `diffContext` | context lines | — | SGR 2 dim [O] | SGR 2 | SGR 2 | SGR 2 | dim |
| `userMessageBg` | band behind user prompts | `userMessageBackground` | 237 #3a3a3a [O] | 254 #e4e4e4 | 237 | 254 | (none; `❯` bold) |
| `selectionBg` | mouse selection, search match | `selectionBg` | 24 #005f87 [I] | 153 #afd7ff | 24 | 153 | reverse |
| `searchCurrent` | current search match | — | 220 bg + 16 fg [I] | 220 bg | 220 bg | 220 bg | reverse + bold |
| `thinkingRamp` | escalation after 10.8 s | — | 180 → 179 → 215 → 215 bold → 220 bold [O] | 173 → 172 → 166 → 166b → 130b | as dark | as light | accent → yellow → yellow bold |
| `pulse` | grey triangle wave on the thinking phrase | — | 246 ↔ 250 [O] | 243 ↔ 239 | as dark | as light | (none) |
| `compactShimmer` | compaction spinner and sweep | — | 147 / 153 [O] | 98 / 62 | as dark | as light | magenta |
| `stall` | spinner glyph when the stream stalls | — | 210 #ff8787 [O once, anim §4.3] | 160 | 208 | 166 | red |
| `agent1…agent8` | sub-agent name colours | `*_FOR_SUBAGENTS_ONLY` | red 167, blue 75, green 114, yellow 185, purple 141, orange 215, pink 211, cyan 80 [I] | 160, 25, 28, 136, 98, 166, 162, 30 | blue/orange-safe set [I] | same | the 6 hues, then bright variants |
| `rateFill`/`rateEmpty` | usage bars | `rate_limit_fill`/`_empty` | 174 / 239 [I] | 173 / 251 | same | same | default / brightBlack |

**Code blocks.** Syntax colours use the 16 ANSI colours in every theme [O tui/07.ansi]:

| Element | Colour |
|---|---|
| keyword | 94 (bright blue) |
| function | 33 (yellow) |
| string | 31 (red) |
| number | 32 (green) |
| macro/builtin | 36 (cyan) |

sxh implements this as a chroma style that maps token classes to ANSI names. It is not a truecolor
chroma theme.

**High contrast.** `ui.highContrast: true` is an overlay on any theme [I]:

- `subtle` becomes 250 (dark) or 240 (light);
- `ruleDashed` becomes 244 or 245;
- `rule` becomes 250 or 240;
- the selected list row is also bold and underlined;
- diff backgrounds move to 28/88 (dark).

**Contrast checks [I]** (WCAG relative luminance):

| Colour | Against | Ratio |
|---|---|---|
| 246 | #000 | 6.9:1 |
| 246 | #1c1c1c | 5.8:1 |
| 243 | #fff | 4.5:1 |
| 239 | #000 | 2.5:1 (decorative rules only, never text) |

**Custom themes [D, Claude Code format adapted].**

- **Location.** `$XDG_CONFIG_HOME/sxh/themes/<slug>.json`, with the content
  `{"base": "dark", "overrides": {"accent": "#d77757", "subtle": "ansi256(247)"}}`.
- **Values.** `#rrggbb`, `#rgb`, `rgb(r,g,b)`, `ansi256(n)` and `ansi:<name>` are accepted.
- **Reload.** On `FocusMsg` and when `/theme` opens [I]. Claude Code hot-reloads [D].
- **Built-in names.** `auto`, `dark`, `light`, `dark-daltonized`, `light-daltonized`,
  `dark-ansi`, `light-ansi` [D].
- **`auto`.** Uses `tea.RequestBackgroundColor` and then `BackgroundColorMsg.IsDark()` [D src].
  It falls back to dark if there is no answer within 200 ms.

### 3.2 Typography and Markdown

| Element | Rendering | Evidence |
|---|---|---|
| H1 | bold + italic + underline (`1;3;4`) | [O tui/07.ansi] |
| H2–H6 | bold | [O tui/07.ansi] |
| Emphasis | bold `1`, italic `3`, bold-italic `1;3` | [O] |
| Strikethrough | Claude Code prints `~~text~~` literally [O]; sxh uses SGR 9 (deliberate deviation) | [I] |
| Inline code | `suggestion` colour, no backticks, no background | [O] |
| Blockquote | dim `▎` + space + italic text | [O] |
| Lists | `-` kept literally; nesting indent 2 per level; numbers `1.` kept | [O] |
| Horizontal rule | `---` printed literally | [O tui/07] |
| Links | `link` colour, OSC 8 with an `id=` parameter; URL hidden behind the text | [O tui/07.ansi] |
| Tables | Box drawing `┌─┬─┐`, a `├─┼─┤` separator between every row, padding 1. Cells wrap inside the grid, which is at most the width less 4; when the grid cannot fit, or a cell needs more than 4 lines, each row is a record of `Header: value` lines with a `─` rule between records (Claude Code 2.1.341, captures cc-2.1.341/tables) [I; D for screen-reader mode]. | [O tui/07] |
| Code blocks | No fence characters, no background. Indent = body indent (2). ANSI-16 syntax colours. Long lines hard-wrap, with no horizontal scroll in the transcript. | [O tui/07] |
| Raw HTML | Rendered as literal text (goldmark `html.WithUnsafe` off) | [I] |
| Images | `[image: alt]` dim | [I] |

### 3.3 Spacing and indentation

All measures are in terminal cells [O unless marked]:

| Element | Column(s) and spacing | Source |
|---|---|---|
| Item glyphs (`❯ ● ✻ ✽ ※ › ∴ ⚠`) | column 0, followed by 1 space; body at column 2; continuation at column 2 | |
| Tool result connector | `  ⎿  ` (2 spaces, `⎿`, 2 spaces); body at column 5; continuation at column 5 | tui/11, tui/16 |
| Numbered diff lines in transcript | line number right-aligned, ending at column 6 + digits − 1 (so `      16 +…`); then a space, the marker (`+`, `-` or space), the content | tui/16 |
| Numbered diff lines in panes | 1-column margin | tui/13 |
| Tool header wrap | hanging indent 6 | tui/10 |
| Blank rows | One blank row between top-level items. None between a tool header and its `⎿` rows. One before the live area, one after it. Two after the welcome header. | tui/03, tui/21 |
| Panes | margins as in §2.4; option rows `❯ 1. Label`; option description indent = option text column + 2 | tui/95 |
| Separators | ` · ` (U+00B7 with spaces) everywhere | |
| Footer | left margin 2; right margin 2 | tui/51 |
| Prose measure | Full width by default. `ui.maxProseWidth` (0 = off, minimum 40) wraps prose only; code, tables and diffs use the full width. | [D] `maxProseWidth` |

### 3.4 Wrapping, truncation, Unicode width

- **Width function.** `ansi.StringWidth` from `github.com/charmbracelet/x/ansi` is
  grapheme-aware (uniseg) [D src]. One function is used everywhere through
  `internal/tui/term.Width`, so layout and renderer agree. When the terminal reports mode 2027
  (grapheme clustering), bubbletea's renderer uses the same rule [D src].
- **Word wrap.** `ansi.Wrap(s, w, "")`, which wraps at spaces and hyphens and hard-breaks tokens
  longer than the line (URLs, paths).
  - It never splits a grapheme cluster.
  - Wide (CJK) characters break between characters.
  - Trailing spaces are trimmed.
  - Continuation lines get the item's continuation indent.
- **Truncation.** Single-line contexts end in `…` (U+2026, width 1) [O]. These are footer
  segments, menu descriptions, picker rows, hub rows, and tool headers after 2 lines.
  `term.Truncate(s, w)` uses `ansi.Truncate` with the tail measured by `term.Width`.
- **Paths.** Middle elision keeps `~` and the last segment: `~/…/sandbox` [O tui/51].
  Algorithm [I]: drop whole middle segments until the path fits; if the last segment alone does
  not fit, truncate it with a trailing `…`.
- **Glyph policy [I].**
  - Use only code points whose East Asian Width is N or A and that have no default emoji
    presentation.
  - `●` U+25CF (A) is the bullet; `⏺` U+23FA is avoided because some fonts render it as emoji.
  - Every glyph in this document was checked: all are width 1 under the default
    (ambiguous = narrow) rule.
- **Ambiguous-wide locales.** When `RUNEWIDTH_EASTASIAN=1`, or the locale is CJK and
  `ui.ambiguousWide` is not set to false, ambiguous characters (`●`, `·`, `…`, `─`, `│`, `◯`,
  `⛶`) may render 2 cells wide. sxh then switches to the ASCII glyph set below. Wrapping
  1-cell glyphs that render as 2 cells corrupts layout.

**ASCII fallback [I].** Selected by `SXH_TUI_ASCII=1`, `ui.glyphs: "ascii"`, or the rule above.
The `ascii` set is width-checked like the Unicode one.

| Unicode | ASCII | Unicode | ASCII | Unicode | ASCII |
|---|---|---|---|---|---|
| `❯` prompt/selected | `>` | `●` bullet | `*` | `⎿` connector | `L` (as Claude Code's own tree, mem/11) |
| `·` separator | `-` | `…` ellipsis | `...` | `─` rule | `-` |
| `╌` dashed rule | `- ` repeated | `│` gutter | `\|` | `╭╮╰╯┌┐└┘├┤┬┴┼` | `+` |
| `▔` upper rule | `-` | `▎` quote bar | `\|` | `✕` close | `x` |
| spinner `· ✢ * ✶ ✻ ✽` | `- \ \| /` | `✻` summary | `*` | `∴` reasoning | `:` |
| `※` recap | `#` | `›` message | `>` | `⏵⏵` | `>>` |
| `⏸` | `\|\|` | `⚠` | `!` | `✔` | `+` |
| `✘` | `x` | `◉` | `(*)` | `◯` | `( )` |
| `◻` pending | `[ ]` | `◼` in progress | `[~]` | `☐` | `[ ]` |
| `⑂` fork | `Y` | `∙` exited | `.` | `⛁` used | `#` |
| `⛶` free | `.` | `⛝` buffer | `x` | `⌕` search | `/` |
| `↑ ↓ ← →` | `^ v < >` | `↓` tokens | `v` | box logo | `sxh` in `accent` |

**NO_COLOR and colour profiles.** Detection uses `colorprofile.Detect` through bubbletea
[D src]:

- `NO_COLOR` (any true value) wins over `CLICOLOR_FORCE` and gives the `Ascii` profile.
- `TERM=dumb` gives `NoTTY`, which sxh maps to linear mode.
- tmux is special-cased.

Under NO_COLOR [I]:

- no colour SGR at all; bold, dim, italic, underline and reverse are kept;
- the user prompt has no band, and `❯` is bold;
- diffs rely on the `+`/`-` markers and line numbers, and changed words are underlined;
- selection and search use reverse video;
- the spinner still moves (motion is not colour), but shimmer, pulse, ramp and stall
  recolouring are off;
- status is always carried by text and glyph, never by colour alone (§6.3).

---

## 4. Animation spec

Everything here is driven by one frame clock and is a pure function of `(now, state)`.
Measurements are from anim §2–§4 [O] unless marked.

### 4.1 Frame clock [I, after anim §8]

- **One `anim.Clock` in the root model.** It is armed only while at least one animation is
  active. Idle produces 0 bytes of output [O anim: idle = 0 bytes].
- **Scheduling.** Each animation reports `NextDeadline(now)`. The root schedules one
  `tea.Tick(d)` for the earliest deadline, clamped to at least 50 ms, and tags it with a
  generation number so stale ticks are ignored.
- **Paint rate.** bubbletea renders at most 30 fps (`tea.WithFPS(30)`). Claude Code's paint grid
  is about 100 ms [O]; the 33 ms cap leaves headroom for streaming.
- **Time-based phases.** Phase is computed from elapsed time, not frame count. A late tick never
  slows the animation; it skips frames.
- **Blur.** On `BlurMsg`, animations freeze after 2 s and the clock disarms. On `FocusMsg` they
  resume at the time-correct phase.
- **Replay.** No animation runs while replaying history (attach, gap-fill). The first frame is
  drawn after replay finishes, so a reattached running turn starts directly in its steady state
  [I; anim §8].
- **Linear mode** has no clock at all.

### 4.2 Spinner glyph

- **Sequence [O].** Ping-pong `·` `✢` `*` `✶` `✻` `✽` `✽` `✻` `✶` `*` `✢` `·`: 12 steps per
  loop. The end glyphs therefore show for two steps [O: ends about 400 ms; inner glyphs
  100–200 ms].
- **Period.** 2.0 s in the conversation view [O], so about 167 ms per step [I]. 1.44 s in the
  hub (12 × 120 ms) [O: 1.4–1.5 s measured].
- **Colour.** `accent`; `compactShimmer` base during compaction [O].
- **Static uses.** The turn summary and waiting states use a static `✻`:
  `✻ Waiting for 2 background agents to finish` [O tui/34].

### 4.3 Verb, shimmer, pulse, escalation, stall

- **Verb.** Chosen once per turn. sxh picks it deterministically from a hash of `turn_id`, so
  every attached client shows the same verb [I]. It is rendered as `<Verb>…` with U+2026.
  - Verbs observed [O]: Finagling, Flibbertigibbeting, Frolicking, Tomfoolering, Unfurling,
    Generating, Slithering, Scampering, Sprouting, Wandering, Catapulting, Burrowing,
    Zigzagging, Fluttering. Compaction uses `Compacting conversation…` [O].
  - Past-tense summaries observed [O]: Worked, Cooked, Baked, Brewed, Sautéed, Crunched,
    Churned, Cogitated.
  - `ui.spinnerVerbs: "whimsical" | "plain"` [I]. Plain uses `Working…` and `Worked for`. It is
    an identity question (Appendix A).
- **Shimmer [O anim §4.2].**
  - A highlight 3 cells wide in `accentShimmer` moves right to left across the verb at about
    200 ms per cell. Sweeps start 6 s apart.
  - At the start of an operation there is one fast forward sweep (left to right, about 2 cells
    per 100 ms, for about 0.4 s).
  - During compaction the colours are `compactShimmer`.
  - Off under reduced motion, NO_COLOR and ANSI-16.
- **Pulse [O].** While the parenthetical ends in a thinking phrase, the phrase cycles through
  246 → 250 → 246 (a triangle wave, about 250 ms per step, 2 s period).
- **Escalation [O].**
  - When continuous reasoning reaches 10 s, 20 s, 30 s and 45 s, the wording changes (10 s
    gives a "still …" form).
  - From 10.8 s, the glyph and verb leave `accent` and step through `thinkingRamp`. They reach
    220 bold at 18.6 s and stay until thinking ends, then snap back in one frame.
  - Shimmer and pulse stop once the ramp starts.
  - sxh wording [I]: `thinking`, `still thinking`, `thinking hard`, `thinking very hard`,
    `thinking very hard (45s)`. Source: `agent.thinking` (ephemeral) or a running `reasoning`
    item.
- **Stall [I; O for the colour].**
  - If a running turn in a receiving phase gets no stream activity for 3 s, the glyph and verb
    interpolate from `accent` to `stall` over 2 s. Stream activity means a delta, progress or
    output event.
  - They snap back on the next activity. Claude Code was seen at 210 for 1.5 s before the first
    token [O anim §4.3].
  - A stall is never shown while the turn is `WAITING_FOR_APPROVAL`.

### 4.4 Spinner row and counters

**Format** [O tui/08, tui/21]:

```text
<glyph> <Verb>… (<elapsed> · ↓ <tokens> tokens · <phase>)
```

- Segments are omitted when unknown. With no data the row is `✽ Unfurling… (41s)`.
- Phases [O/I]: `thinking`, `thinking with high effort` [O form], `running <tool>`,
  `waiting for approval`, `retrying in 4s` [I].

**Elapsed** [O]:

| Range | Format |
|---|---|
| under 1 minute | `14s` |
| under 1 hour | `1m 27s` |
| 1 hour or more | `3h 31m 17s` |

- Updated at 1 Hz, with only the changed digits rewritten.
- Computed from server timestamps: `turn.started_at`, corrected by the client–server clock offset.
  The offset is estimated as `local receive time − envelope occurred_at`, taking the minimum over
  the last 20 live events [I]. Never computed from local wall time at first sight.

**Tokens** [O]: `↓ 172 tokens`, `↓ 1.8k tokens`, `↓ 496.6k tokens`, `1m tokens`.

- Below 1,000: exact.
- Below 1,000,000: one decimal and `k`, with `.0` trimmed.
- Otherwise `m`.
- Shown only if the daemon reports usage (gap). Never estimated from delta lengths [I, honesty
  rule].

**Interrupt hint** [O tui/08, tui/20, tui/21]: the footer segment `esc to interrupt`, not part of
the spinner row. It shows while a turn is `RUNNING` or `WAITING_FOR_APPROVAL` and the composer
has focus.

**Turn summary** [O] on `turn.completed`:

```text
✻ <PastVerb> for <elapsed> · done <h:mm AM/PM>
```

- `ui.clock: "12h" | "24h"`, default 12h for parity [I].
- Background work appends `· 1 shell still running` [O].

### 4.5 Tool lifecycle animation [O anim §4.5]

| Phase | Bullet `●` | Result row |
|---|---|---|
| pending / streaming input | blinking dim (`subtle`), 600 ms on / 600 ms off | `⎿  Waiting…` |
| waiting for approval | steady dim | (permission pane open) |
| running | blinking | `⎿  Running… (9s · timeout 30s)`, elapsed at 1 Hz |
| done ok | steady `success` (one frame, no flash) | output preview |
| done failed / denied | steady `error` | `⎿  Error: …` / `⎿  Not run · rejected` |

### 4.6 Other motion

- **Streaming text [O anim §4.7].**
  - Committed whole wrapped lines appear at most once per frame. A partial last line is shown as
    is, with no caret.
  - When the durable `message.created` arrives, it replaces the streamed text in place. If the
    two differ, the durable text wins.
- **Discrete changes [O].** Dialogs, toasts, panels and expand/collapse change in one frame.
  Nothing slides or fades.
- **Resize [I].** The layout recomputes on `WindowSizeMsg` and paints on the next frame.
  Claude Code waits about 310 ms [O]; the alt screen does not need that.
- **Hub rows [O].** The `✶` spinner animates only when the session produced output in the last
  2 s. All rows share one phase. Otherwise the row glyph is static.
- **Footer pill and toasts** appear and disappear in one frame [O].

### 4.7 Reduced motion and animations off

| Setting | Behaviour |
|---|---|
| `ui.motion: "full"` (default) | everything above |
| `ui.motion: "reduced"`, or `SXH_TUI_REDUCED_MOTION=1` | Static `✻` glyph; no shimmer, pulse, ramp, stall recolouring or bullet blink; the tool bullet is steady `subtle` while running. The elapsed counter still updates at 1 Hz [I]. This deviates from Claude Code, where it updated only when something else repainted (16 frames in 89 s) [O]. Elapsed time is information, and one digit per second is minimal motion. |
| `ui.motion: "off"` | As reduced, and elapsed counters refresh only when another change paints. Claude Code's reduced behaviour [O]. |
| linear mode | No in-place updates at all (§6.1). |

---
## 5. Input model

Key events arrive as `tea.KeyPressMsg`. `keymap` normalises each one to a string such as
`ctrl+x`, `shift+enter` or `alt+p`, then resolves it against the active context stack (§5.8).
Columns in the tables below:

- **Key**: the default binding.
- **Action**: the `namespace:action` name used in the config file.
- **Ev**: the evidence label.

### 5.1 Global (active in every context unless a modal pane consumes the key)

| Key | Action | Behaviour | Ev |
|---|---|---|---|
| Ctrl+C | `app:interrupt` | In order: copy the selection if one exists; else interrupt a running turn; else clear a non-empty draft (to the kill ring); else arm exit with the toast `Press Ctrl-C again to exit`. A second press within 800 ms exits. Not remappable. | O (ux §7); D |
| Ctrl+D | `app:exit` | Empty composer: arm exit, and a second press within 800 ms exits. Otherwise delete forward. Not remappable. | O/D |
| Esc | `app:escape` | The Esc stack (§5.5) | O |
| Ctrl+O | `app:toggleTranscript` | Prompt view ↔ transcript mode | O |
| Ctrl+T | `app:toggleTodos` | Show or hide the todo block (gap) | O |
| Shift+Tab | `app:cycleMode` | Cycle permission modes. Only when the daemon reports modes (gap); otherwise the toast `permission modes need sxh-daemon support`. | O |
| Alt+P | `app:modelPicker` | Open the model picker | D |
| Alt+T | `app:toggleThinking` | Toggle reasoning display (gap for request-side thinking) | D |
| Ctrl+L | `app:redraw` | `tea.ClearScreen` and a full repaint | D |
| Ctrl+Z | `app:suspend` | `tea.Suspend` (§6.5) | D |
| Ctrl+G | `composer:externalEditor` | `$VISUAL`/`$EDITOR` on the draft through `tea.ExecProcess` | D |
| Ctrl+X Ctrl+K (twice within 3 s) | `agents:stopAll` | Cancel the running turn and all workers of the session (`turn.cancel` + `worker.cancel`). The first press shows a toast. | D |
| Ctrl+X Ctrl+S | `composer:sendNow` | Send the head of the local queue now: cancel the running turn, then submit. sxh cannot inject mid-turn (gap), so the hint says so: `Queued · ctrl+x ctrl+s to interrupt and send`. | D (adapted) |
| Ctrl+Home / Ctrl+End | `scroll:top` / `scroll:bottom` | Ctrl+End also re-enables follow | O (T-FS-01) |
| PgUp / PgDn | `scroll:halfPageUp` / `scroll:halfPageDown` | Half a viewport | O/D |
| Wheel | (mouse) | 3 rows × `SXH_TUI_SCROLL_SPEED` | D |
| Ctrl+Shift+C | `selection:copy` | Copy the selection | D |
| `?` (empty composer) | `app:shortcuts` | Toggle the `?` panel | O |
| Down (empty composer, footer shows tasks or agents) | `footer:focus` | Move focus to the footer pill. Then Enter opens the tasks or agents pane, and ↑ returns. | O |
| Ctrl+X Ctrl+A | `abovePrompt:toggle` | Collapse or expand an above-prompt panel | D |

### 5.2 Composer

| Key | Action | Behaviour | Ev |
|---|---|---|---|
| Enter | `composer:submit` | Submit. While a turn runs, add to the local queue. A line ending in `\` inserts a newline instead. | O |
| `\` then Enter | (built in) | Newline | O |
| Ctrl+J | `composer:newline` | Newline | O |
| Alt+Enter | `composer:newline` | Newline | O |
| Shift+Enter | `composer:newline` | Newline, when the terminal disambiguates keys (§5.7) | O (tmux with extended-keys) |
| Ctrl+X Enter | `composer:queueSubmit` | Queue even when idle (deferred send) | D |
| Ctrl+A / Home, Ctrl+E / End | (fixed) | Line start / end | O |
| Alt+B / Ctrl+←, Alt+F / Ctrl+→ | (fixed) | Word left / right | O |
| Ctrl+W, Alt+Backspace | (fixed) | Kill word backwards (to the kill ring). A `[Pasted text …]` placeholder is killed whole. | O/D |
| Alt+D | (fixed) | Kill word forwards | O |
| Ctrl+K | (fixed) | Kill to end of line | O |
| Ctrl+U | (fixed) | Kill to start of line, with the toast `ctrl+y to paste deleted text` | O |
| Ctrl+Y / Alt+Y | (fixed) | Yank / yank-pop | O / D |
| Ctrl+_ (also sent for Ctrl+Shift+_ and Ctrl+/) | `composer:undo` | Undo, grouped by word | O |
| Up / Down | (fixed) | Move by line. At the first or last line, history previous or next. Up on an empty composer with a non-empty queue pulls the queue into the composer for editing [O tui/21: placeholder `Press up to edit queued messages`]. | O |
| Ctrl+P / Ctrl+N | `history:prev` / `history:next` | History, regardless of line | O |
| Ctrl+R | `history:search` | Reverse incremental search (§5.4) | O |
| Ctrl+S | `composer:stash` | Stash the draft (toast `draft stashed`); press again to restore | O |
| Ctrl+V | `composer:pasteImage` | Image paste is a gap (no attachment API). Text paste comes from the terminal's own paste. | D |
| Tab | `autocomplete:accept` | With a menu open: accept. Otherwise insert the ghost text if any. Otherwise nothing; a literal tab needs Ctrl+V Tab [I]. | O |
| `/` at column 0 | (menu) | Open the slash menu | O |
| `@` | (menu) | Open the file menu | O |
| `!` at column 0 of an empty draft | `composer:shellMode` | Gap (no direct exec RPC). Shows `! shell mode needs daemon support`. | O |

The fixed (text-editing) keys are not remappable, as in Claude Code [D].

### 5.3 Paste and multiline

- **Bracketed paste.** Always on (bubbletea default). sxh handles `PasteStartMsg`,
  `PasteMsg` and `PasteEndMsg` [D src].
- **Collapse rule.** A paste of more than 800 characters or more than 3 lines is inserted as one
  atomic placeholder `[Pasted text #N +L lines]` with the toast `paste again to expand` [O tui
  T-COMPOSER-01 (6 lines); ux §11 (30 lines); D for the thresholds].
  - Smaller pastes go in verbatim [O: 2 lines verbatim].
  - Pasting the same content again while the toast shows expands it in place [O].
  - Word deletes remove a placeholder whole [D].
  - On submit, placeholders expand to their content.
- **Paste sanitising** [D for the strip-on-Enter rule; details I]:
  - CRLF and lone CR become LF;
  - ESC and other C0 characters except TAB and LF are removed;
  - bidi and zero-width format characters are removed on submit, and the toast reports
    `removed N invisible characters`.
- **No bracketed paste.** Keys still arrive one at a time. An Enter inside the paste would submit,
  so the composer treats Enter as a newline when it arrives within 5 ms of the previous printable
  key [I]. This is a heuristic, and `ui.pasteHeuristic` can turn it off.
- **Height.** Multiline drafts grow the composer up to the cap in §2.1, then scroll internally,
  keeping the caret line visible.

### 5.4 History, Ctrl+R, menus

- **Prompt history** is stored locally in `$XDG_STATE_HOME/sxh/history.jsonl` [I], one record
  per submitted prompt: `{ts, workspace, session_id, text}`.
  - Up and Down browse entries for the current workspace first, newest first.
  - The composer top rule shows `History 26/26` while browsing [O].
  - Prompts from other clients of the same session are merged from `user_message` items when the
    session is attached, so history matches the transcript [I].
- **Ctrl+R.** The footer becomes `search prompts: <query>`, and the best match is previewed in the
  composer [O T-COMPOSER-01].
  - Ctrl+R again moves to the next older match.
  - Enter accepts the match into the composer without submitting [I].
  - Esc restores the original draft.
- **Slash menu** [O tui/05, tui/41, tui/35]:
  - It opens when `/` is the first character.
  - Prefix matches rank first, then substring, then fuzzy.
  - Two columns: the name column is `min(35, max(18, 30% of W))` wide (about 35 at 120).
  - The selected row has `❯`, and its description may wrap to 2 lines. Other rows are cut with
    `…`. A final row shows `↓ N more`.
  - Visible rows: `H/2 − 1`, which gives 19 at 40 rows and 9 at 20 rows [O].
  - Tab inserts `/<name> ` plus dim argument-hint ghost text such as `[who]` [O T-MCP-02].
  - Enter runs the command.
  - No match: `  No commands match "/x"` [O].
  - Commands the daemon cannot back are listed dimmed with their reason [I].
  - Sources: built-in client commands now; daemon-provided commands (skills, MCP prompts) when
    the protocol has them (gap).
- **`@` menu** [O T-COMPOSER-01; D for the marks]:
  - Workspace paths marked `+`.
  - Agents marked `*` and MCP resources marked `◇ server:uri` are a gap.
  - Data: a daemon file-listing RPC is a gap. For a local workspace the TUI uses
    `git ls-files -co --exclude-standard`, or a bounded walk when the directory is not a git
    repository [I].
  - Tab on a directory descends into it.

At 80 columns, with the second match selected:

```text
────────────────────────────────────────────────────────────────────────────────
❯ /c
────────────────────────────────────────────────────────────────────────────────
  /clear                  Start a new session in this workspace; the old one …
❯ /compact                Free up context by summarising the conversation so
                          far (needs daemon support)
  /context                Show context usage
  /copy                   Copy the last reply to the clipboard
  ↓ 12 more
```

```text
────────────────────────────────────────────────────────────────────────────────
❯ explain @tests/te
────────────────────────────────────────────────────────────────────────────────
  + tests/test_calc.py
  + tests/test_parser.py
  + tests/
  + testdata/golden/
```

### 5.5 Esc semantics (first match wins)

1. A mouse selection is active: clear it.
2. A menu is open (slash, `@`, history search): close it and keep the text. History search
   restores the original draft.
3. A modal pane is open: cancel it. A permission prompt is denied with the note
   `cancelled by user` and the turn is cancelled [O ux §7: a cancelled prompt stops the turn].
   Every pane leaves its dismissal trace.
4. Transcript mode or the hub is showing: return to the prompt view.
5. A turn is running: `turn.cancel`. If the turn produced no output and no tool call yet, its
   prompt is put back into the composer [O ux §7].
6. The draft is non-empty: first press shows the toast `esc again to clear`; a second press
   within 800 ms clears the draft (to the kill ring) [O].
7. The draft is empty: a double press opens Rewind in Claude Code [O]. In sxh this is a gap
   (no checkpoint restore), so it does nothing.

### 5.6 Exit, double Ctrl+C / Ctrl+D, background work

- **Exiting never stops the session.** It is daemon-owned, so Claude Code's exit guard
  `Background work is running` [O cc/12] is not needed.
- **On exit**, sxh:
  1. detaches (`session.detach`);
  2. restores the terminal;
  3. prints the one-line resume hint from §1.3.

  This matches the hub banner `… ctrl+c twice exits and it keeps running` [O hub].
- **Double-press window**: 800 ms for both Ctrl+C and Ctrl+D [D], with the toast described in
  §2.1.

### 5.7 Kitty keyboard, modifyOtherKeys, Shift+Enter

- **Enhancements.** bubbletea v2 always sends modifyOtherKeys 2 and pushes a kitty keyboard
  entry [D src `cursed_renderer.go`]. sxh sets
  `View.KeyboardEnhancements.ReportAlternateKeys = true`, which gives kitty flags 5 like Claude
  Code's `>5u` [O anim §2].
- **Detection.**
  - `tea.KeyboardEnhancementsMsg` arrives if the terminal answers.
    `SupportsKeyDisambiguation()` set means Shift+Enter, Ctrl+Enter and Ctrl+I versus Tab can be
    told apart.
  - Without it, Shift+Enter arrives as Enter and submits.
  - The first time a user presses Enter on a draft that contains a `\` + Enter newline, a
    one-time tip appears [I]:
    `shift+enter needs kitty keyboard or tmux extended-keys · use \ then enter, ctrl+j or alt+enter`.
- **tmux [O ux §7; D].**
  - When `$TMUX` is set, sxh runs `tmux show-options -gv extended-keys` and
    `show-options -gv focus-events` once at start-up.
  - It shows a warning row, in the same format as Claude Code's
    `⚠ tmux focus-events off · add 'set -g focus-events on' …` [O tui/53]. Wording [I]:
    - `⚠ tmux extended-keys off · add 'set -g extended-keys on' to ~/.tmux.conf for shift+enter`
    - `⚠ tmux focus-events off · add 'set -g focus-events on' to ~/.tmux.conf and reattach`
  - `set-clipboard` and `allow-passthrough` are checked the same way when OSC 52 is used.

### 5.8 Transcript, dialogs, lists, vim

**Transcript mode** [O cc/25 panel text; O tui/12]:

| Key | Action |
|---|---|
| q, Ctrl+O, Esc | `transcript:exit` |
| ↑/↓, j/k | `transcript:scroll` (1 row) |
| Ctrl+U / Ctrl+D | `transcript:halfPage` |
| Space / b | `transcript:page` |
| g / G | `transcript:top` / `transcript:bottom` |
| { / } | `transcript:prevPrompt` / `transcript:nextPrompt` |
| / | `transcript:search` |
| n / N | `transcript:nextMatch` / `transcript:prevMatch` |
| [ | `transcript:printToScrollback` (§1.4.5) |
| v | `transcript:openInEditor` |
| Ctrl+E | `transcript:toggleShowAll` (expand every collapsed item) [O tui/12 footer `ctrl+e to show all`] |
| ? | `transcript:help` (the panel in cc/25) |
| y | `transcript:copyItem`: copy the item under the cursor row [I] |

**Lists and panes** [O tui/23, tui/24, tui/29, tui/35, tui/95, tui/31]:

| Key | Action | Notes |
|---|---|---|
| ↑/↓, Ctrl+P/N, j/k | `select:prev` / `select:next` | j/k only in panes without a text field [I] |
| 1–9 | `select:choose` | numbered panes only |
| Enter | `select:accept` | |
| Esc | `select:cancel` | |
| Tab | `confirm:amend` | permission and plan panes |
| Shift+Tab | `plan:approveWithFeedback` | plan pane |
| ←/→ | `tabs:prev` / `tabs:next` | `effort:adjust` in the model picker |
| Type a character | `select:filter` | resume, config and permissions panes, which have a search box |
| Space | `resume:preview` | resume pane |
| Ctrl+R | `resume:rename` | resume pane |
| Ctrl+A | `resume:allWorkspaces` | resume pane |
| x | `tasks:stop` | tasks and agents |
| f | `agents:foreground` | agent detail |
| ← | `pane:back` | detail views |
| Enter/Space | `pane:close` | detail views |
| y / n | `confirm:yes` / `confirm:no` | linear mode only [D] |

**Vim mode** (`ui.editorMode: "vim"` [D `editorMode`]; O T-CFG-01 for what was tested):

- **Modes.** INSERT, NORMAL and VISUAL. The footer shows `-- INSERT --` and `-- VISUAL --`.
  NORMAL shows no label [O]; `ui.vimShowNormal` can add one for accessibility [I].
- **Commands.**
  - Motions: `h j k l w b e 0 ^ $ gg G`.
  - Operators: `d c y` with motions, plus `dd cc yy D C x X p P r`.
  - Inserting: `i a I A o O`.
  - Visual: `v`, then `d y c`.
  - `u` undoes and `.` repeats [I for `.`].
  - Observed working: `0 dw u v e x i A` [O].
- **Enter.** Submits in INSERT and NORMAL [D]. In NORMAL, `o`/`O` or Ctrl+J add a newline [D].
- **INSERT remap.** `ui.vimInsertModeRemaps: {"jj": "esc"}` [D `vimInsertModeRemaps`].
- **Esc in INSERT** goes to NORMAL. Esc in NORMAL falls through to the Esc stack (§5.5).

### 5.9 Keybindings config

Format adapted from Claude Code's `~/.claude/keybindings.json` [D; O T-KEY-01: hot reload, chords
and `command:<name>` confirmed]. Path: `$XDG_CONFIG_HOME/sxh/keybindings.json`.

```json
{
  "version": 1,
  "bindings": [
    { "context": "global",
      "bindings": {
        "alt+h": "command:status",
        "ctrl+x ctrl+d": "command:diff",
        "alt+p": null
      } },
    { "context": "composer",
      "bindings": { "ctrl+enter": "composer:queueSubmit" } },
    { "context": "transcript",
      "bindings": { "ctrl+f": "transcript:page" } }
  ]
}
```

**Contexts [I, mapped to Claude Code's 27 [D]].** Resolution order: the deepest active context
first, then its parents, then `global`.

| sxh context | Claude Code contexts |
|---|---|
| `global` | Global |
| `composer` | Chat |
| `autocomplete` | Autocomplete |
| `historySearch` | HistorySearch |
| `transcript` | Transcript, Scroll |
| `confirm` | Confirmation |
| `select` | Select, ModelPicker, EffortSlider, MessageSelector |
| `tabs` | Tabs, Settings, Help |
| `tasks` | Task, Footer |
| `agents` | Agents, Pane |
| `diff` | DiffDialog, DiffPanel |
| `plan` | (plan pane) |
| `question` | AbovePromptSelect |
| `hub` | (hub screen) |
| `vimNormal`, `vimVisual` | (vim) |

**Keystroke grammar.**

- A keystroke is `[mod+]*key`. Modifiers: `ctrl`, `alt` (alias `meta`), `shift`, `super`.
- Keys: `enter`, `esc`, `tab`, `space`, `backspace`, `delete`, `up`, `down`, `left`, `right`,
  `home`, `end`, `pgup`, `pgdown`, `f1`–`f12`, letters, digits, or a single punctuation
  character.
- Matching is case-insensitive, and the names are bubbletea's `Key.String()` forms.
- **Chords** are two keystrokes separated by a space. The first must be a non-printing key
  (Ctrl+X by convention). The chord times out after 3 s, as in Claude Code [D: keybindings help, "3-second timeout between keystrokes"], and the pending prefix shows in the
  footer as `ctrl+x …`.

**Values.**

- `"<namespace>:<action>"` binds an action.
- `"command:<name>"` runs a slash command.
- `null` unbinds the default.

**Reserved keys [D].** `ctrl+c`, `ctrl+d`, `ctrl+m`, `ctrl+[`, `ctrl+i` and `ctrl+h` cannot be
bound. Claude Code ignores such a binding silently [O T-KEY-01]. sxh reports it as a diagnostic
[I].

**Validation [I].**

- Load the file at start-up, on `FocusMsg`, and through `/keybindings`, which opens it in
  `$EDITOR` and reloads on return.
- Diagnostics: unknown action, unknown context, reserved key, conflict within a context, and a
  chord whose prefix is also bound alone.
- Report them in one warning row, `⚠ keybindings.json: 2 problems · /keybindings to fix`, and in
  `/keybindings`.
- A broken file never prevents start-up. The defaults stay in force for the broken entries.

**Introspection [I].** `sxh --print-keybindings` prints the effective table as JSON.
`/help` and the `?` panel are generated from that table, so they never disagree with the
bindings.

---
## 6. Accessibility

### 6.1 Screen-reader / linear mode

**Activation.** Any of these turns linear mode on:

- the `--linear` or `--screen-reader` flag;
- `SXH_TUI_SCREEN_READER=1`;
- `ui.screenReader: true`;
- automatically when stdout is not a TTY, or when `TERM` is `dumb` or unset.

Claude Code's equivalent forces the classic renderer and prints its activation reason first:
`[Screen Reader Mode: on via flag]` [D]. sxh does the same, with
`via flag | via env | via settings | via TERM=dumb | via pipe`.

**Output rules** [D for the Claude Code behaviour; I where marked]:

- **Append-only.** Each line is written once. No cursor addressing, no `\r` rewrites, no alt
  screen, no mouse, no spinner.
- **Labels.** Each item starts with a plain label: `you:`, `assistant:` (Claude Code: `claude:`),
  `thinking:`, `tool:`, `tool error:`, `error:`, `warning:`, `Permission Required:`.
  Tool rows read `tool: Bash(python -m pytest -q) → 24 passed in 0.31s` [I format].
- **Streaming** is buffered to whole sentences or lines. At most one line is written per
  250 ms [I].
- **Status** changes are announced as single lines: `status: running`,
  `status: waiting for approval`, `status: done in 41s`. BEL rings when a turn completes [D].
- **Mode changes** are announced as `[plan mode on]` [D].
- **Tables** become `Header: value` lines per row [D]. Diffs become `added line 16: def mod(a, b):`
  and `removed line 3: …` [I].
- **Menus and prompts** are numbered. The user types the number and Enter, or `y`/`n` for
  permission prompts [D].
- **OSC 133** prompt markers (`A`, `B`, `C`, `D`) wrap each prompt and output, so terminals with
  semantic navigation and screen-reader features can jump by turn [D].
- **Input** is a single-line editor with the real cursor kept visible [D:
  `CLAUDE_CODE_ACCESSIBILITY=1`]. Multiline uses `\` + Enter. Deletions are left to the
  terminal's own echo.
- **No colour by default.** Colour is opt-in with `--color`.
- **Implementation.** `internal/tui/linear` consumes the same `state.Session` and `Event` stream
  as the fullscreen app. It writes through a `LineWriter` with no bubbletea renderer. Input uses
  bubbletea with `tea.WithoutRenderer()` [D src option] or a plain line reader.

**Known Claude Code gap to avoid [D S106].** Arrow keys in the `/` menu are silent in
screen-reader mode. In sxh linear mode the slash menu is a numbered list printed once per query.

### 6.2 Motion, colour, contrast

- **Reduced motion and motion off:** §4.7. Animations never carry information that is not also
  in text. The elapsed time is the only ticking element under reduced motion.
- **Colourblind themes:** `dark-daltonized` and `light-daltonized` (§3.1) replace red/green
  pairs with blue/orange.
- **High contrast:** the `ui.highContrast` overlay (§3.1).
- **ANSI-16 themes** follow the user's terminal palette, which is often already tuned for
  accessibility.

### 6.3 No colour-only signals [I; checked against every observed colour use]

| Signal | Colour cue | Non-colour cue that must also exist |
|---|---|---|
| Tool succeeded or failed | bullet green/red | `⎿  Error: …`, `⎿  Not run · rejected` text |
| Diff added or removed | green/red backgrounds | `+`/`-` marker and line number |
| Changed words in a diff | brighter background | underline under NO_COLOR and ANSI-16 |
| Permission mode | mode colours | the text `auto mode on`, `plan mode on` |
| Selected option | `suggestion` colour | `❯` glyph |
| Needs input in the hub | yellow `✻` | the `Needs input` group heading |
| Thinking escalation and stall | colour ramp | wording (`still thinking`); stall adds `(no response for 12s)` to the parenthetical after 10 s [I] |
| Shell mode | pink rules | `!` prompt glyph and footer `! for shell mode` |
| Search match | background | the footer counter `3/17`, and bold |

### 6.4 Sanitising untrusted output

Model text, tool output, file names, session names, client ids and error strings all come from
the daemon and can contain control sequences. `internal/tui/term.Sanitize(s, ctx)` runs before
any text reaches layout. Layout never sees raw bytes [I].

| Input | Prose / Markdown | Tool output | Command or path shown in a permission pane |
|---|---|---|---|
| Invalid UTF-8 | → U+FFFD | → U+FFFD | → U+FFFD and the hidden-character warning |
| ESC sequences: CSI, OSC (title, OSC 52 clipboard, OSC 8), DCS (sixel, tmux passthrough), APC (kitty graphics), PM, SOS | removed | Removed, except SGR (`CSI … m`) when `ui.toolOutputColors` is true. Kept SGR is parsed with `x/ansi` and re-emitted normalised: only `0–9`, `22–29`, `30–37/39/40–47/49/90–97/100–107`, and `38;5`/`48;5`/`38;2`/`48;2`. | removed; escaped as `\e[…` visibly |
| 8-bit C1 (U+0080–U+009F, including U+009B CSI) | removed | removed | shown as `\u{009B}` |
| C0 except TAB and LF; DEL | shown as dim caret notation `^G` | Same, except `\r` and `\b` (next row) | shown as `\x07` |
| `\r` and `\b` in tool output | — | Simulated per line: text after the last `\r` overwrites from column 0, and `\b` deletes the previous cell. Progress bars collapse to their final state. | — |
| TAB | 4 spaces in code; spaces up to the next multiple of 8 in output | same | `\t` shown as `→` dim |
| Bidi controls U+202A–202E, U+2066–2069, U+200E/200F, U+061C | removed | removed | escaped `\u{202E}` in `error`, plus `⚠ This command contains a hidden character (U+202E)` (Trojan Source) |
| Zero-width U+200B–200D, U+2060, U+FEFF | removed, except ZWJ inside an emoji sequence | same | escaped |
| Very long lines | wrapped; a single logical line over 10,000 cells is cut with `… +N chars (ctrl+o to expand)` | same | always shown in full, wrapped with the `│ ` gutter (a user approving must see everything) |
| Very long items | first 3 lines + `… +N lines (ctrl+o to expand)` [O] | same | full |
| Links | Only from Markdown link syntax or bare `http(s)://`. URL control characters stripped; at most 2,048 bytes; schemes `http`, `https`, `file`, `mailto`. | not linkified [I] | never linkified |
| Raw HTML in Markdown | literal text | — | — |

The window title, notifications and OSC 9;4 progress text are built only from sanitised,
length-capped strings.

### 6.5 Terminal restore: panic, signals, suspend

| Event | Behaviour | Ev |
|---|---|---|
| Normal quit | bubbletea restores alt screen, cursor, kitty stack, modifyOtherKeys, bracketed paste, mouse, focus and raw mode. | D src |
| Panic in `Update`/`View` | bubbletea recovers (unless `WithoutCatchPanics`), restores the terminal, and prints `Caught panic:` and the stack to stderr. | D src `tea.go` `recoverFromPanic` |
| Panic in our goroutines (daemonlink readers, clipboard, git) | Not caught by bubbletea. Every goroutine starts through `term.Go(p, fn)`, which recovers, sends `PanicMsg{value, stack}` to the program and returns. The root model answers with `tea.Quit`. After `Run` returns, `main` writes `$XDG_STATE_HOME/sxh/crash-<ts>.log` and prints its path. | I |
| SIGINT (external `kill -INT`) | bubbletea turns it into `InterruptMsg`, which is treated like a double Ctrl+C (exit). In raw mode the Ctrl+C key is a key event, not a signal. | D src; I |
| SIGTERM | bubbletea sends `QuitMsg`, then the normal restore. | D src |
| SIGHUP | **Not handled by bubbletea** [D src]. Go's default would exit without restoring. `main` calls `signal.Notify(SIGHUP)`, then `p.Quit()`, persists the draft and queue, and calls `os.Exit(129)` if `Run` has not returned within 500 ms. Writes to a hung-up TTY fail with EIO and are ignored. | D src; I |
| SIGQUIT | Go's default (goroutine dump, no restore) is kept for debugging. The documented recovery string covers it. | I |
| Ctrl+Z key | `tea.Suspend`: bubbletea releases the terminal, sends SIGTSTP to the process group, and on SIGCONT restores it and delivers `ResumeMsg`. On `ResumeMsg` sxh requests the window size and background colour again and forces a full repaint. | D src |
| External SIGTSTP (`kill -TSTP`) | **Not caught.** bubbletea's own suspend stops the process by sending SIGTSTP to the process group (`tty_unix.go`). A `signal.Notify(SIGTSTP)` would swallow that signal and break Ctrl+Z. In raw mode ISIG is off, so the terminal never generates SIGTSTP; only an external `kill` does, and the process then stops with the terminal still in alt-screen/raw state. Mitigation: `signal.Notify(SIGCONT)` in `main` sends `ResumeMsg`-equivalent handling (re-request size, full repaint) so `fg` recovers the screen. | D src; I |
| Child processes (`$EDITOR`, `[` print) | `tea.Exec`/`tea.ExecProcess` release and restore the terminal. | D src |
| Daemon unreachable at start | Connect **before** creating the program, with a 3 s timeout and `Connecting to sxh-daemon at <addr>…` on stderr. On failure, print the error and exit 1 without touching the terminal modes. | I |
| Recovery for a wrecked terminal | Crash output and `sxh --help` print a one-liner: `printf '\e[?1049l\e[?25h\e[<u\e[>4;0m\e[?2004l\e[?1000l\e[?1002l\e[?1003l\e[?1006l\e[?1004l'; stty sane` | I |

**Draft persistence [I].** The composer draft and the local queue are written to
`$XDG_STATE_HOME/sxh/drafts/<session_id>.json`:

- on every change, debounced by 500 ms;
- on exit and on suspend.

They are restored on attach. Losing a typed prompt to a crash or SIGHUP is the failure users
notice most.

### 6.6 Minimum sizes

| Size | Behaviour |
|---|---|
| ≥ 40x12 | Supported (M5). |
| Below 40 columns or 12 rows | Drawn as Claude Code 2.1.341 draws it (M6, TERM-11, captures cc-2.1.341/small). There is no too-small notice. |
| Dialogs | Below about 24 rows a permission prompt takes the full screen and scrolls to its end under "↑ N more lines". Pickers leave the conversation two rows and are cut at the bottom. |
| Hub | Needs 60 columns; below that it shows a single-column list with no activity column. |

---

## 7. Architecture in Go / bubbletea

### 7.1 Package layout

```text
cmd/sxh/tui.go          flags, config, caps probe, dial daemon, signals, program, exit line
internal/tui/
  app/          root tea.Model: screen router (chat | transcript | hub), pane stack,
                focus, global keys, region allocation, composition of View
  state/        authoritative mirror of daemon state: Session, Turn, Item, Approval,
                Worker, Agent; pure reducer Apply(Envelope); ephemeral overlay
  daemonlink/   adapter over pkg/client: dial, attach, snapshot, subscribe, replay
                gap-fill, reconnect with backoff, RPC commands, delta coalescing,
                Msg types; Link interface + fake
  transcript/   item renderers (markdown via goldmark, code via chroma, diff, tool rows,
                reasoning groups), per-item layout cache, virtualised viewport, anchor,
                follow, selection, search, transcript mode, export/linear projection
  composer/     editor buffer (lines + placeholders + kill ring + undo), history store,
                paste handling, slash and @ completion, vim mode, stash, local queue view
  dialogs/      shared: Pane frame, Select list, Tabs, SearchBox, Field
    permission/ plan/ question/ model/ resume/ help/ shortcuts/ tasks/ agents/
    diff/ context/ usage/ status/ theme/ config/ keybindings/
  statusline/   footer segments and priorities, right status, toasts, warning row, pill,
                sticky prompt header
  hub/          hub screen (session list, groups, dispatch composer, peek)
  linear/       screen-reader / linear output path over state
  theme/        Token enum, Theme, built-ins, custom theme loader, profile handling
  layout/       Size, Rect, vertical allocator, rules (solid, dashed, titled), padding
  keymap/       key normalisation, contexts, actions, defaults, chords, JSON loader,
                diagnostics, help-table generation
  anim/         Clock, FrameMsg, Spinner, Shimmer, Pulse, Ramp, Blink, Elapsed, formats
  term/         Caps probe, Sanitize, Width/Truncate/Wrap/ElidePath, glyph sets,
                clipboard backends, safe goroutines, tmux option probe, recovery string
  testutil/     golden helpers, fake clock, fake caps, fake Link, fixture event streams
```

**Dependency rule [I].**

- `term`, `theme`, `layout`, `anim` and `keymap` import nothing else from `internal/tui`.
- `state` imports only `internal/events` (envelope type) and the standard library.
- `transcript`, `composer`, `dialogs/*`, `statusline`, `hub` and `linear` import the leaf
  packages and `state`, never each other, and never `daemonlink`.
- Only `app` and `cmd/sxh` import `daemonlink`.
- Nothing in `internal/tui` imports daemon internals (`internal/application`, `internal/runtime`
  and so on). Wire types are decoded in `daemonlink` from JSON (the SDK returns `map[string]any`).
  Contract tests compare them against `internal/protocol/dto` JSON fixtures.

This lets separate implementers own `transcript`, `composer`, `dialogs/*`, `statusline`/`hub` and
`daemonlink` in parallel. The contracts are the interfaces in §7.4.

### 7.2 State ownership

| State | Owner | Source of truth | Persisted by the TUI? |
|---|---|---|---|
| Sessions, turns, conversation items, approvals, workers, agents, attachments | `state` | Daemon: snapshot RPCs plus durable events, applied in sequence order | no |
| Streaming partials (deltas), live output tails, thinking indicator, progress phase | `state` (ephemeral overlay) | Ephemeral events. Discarded when the matching durable item arrives or the turn ends. | no |
| Connection state, cursor, gap markers | `daemonlink` → `state` | Local | no |
| Composer draft, kill ring, undo, stash | `composer` | Local | yes (drafts file) |
| Prompt history | `composer` | Local file plus merged `user_message` items | yes |
| Local prompt queue | `composer` (view) and `app` (dispatch) | Local, because the daemon allows one active turn | yes (drafts file) |
| Scroll anchor, follow flag, expanded items, selection, search | `transcript` | Local | no |
| Theme, motion, glyph set, keybindings | `theme`, `anim`, `term`, `keymap` | Local config | config files |

**Rules [I].**

- The UI never mutates `state` directly. User intents become RPC commands. Their effects appear
  only when the daemon's events come back. One exception: an optimistic "pending" decoration,
  such as a dim `submitting…` on a just-submitted prompt, which is removed when the event
  arrives or the RPC fails.
- A failed RPC produces a visible line or toast with the daemon's error text (§2.3).
- Duplicate decisions (`-32002`) mean another client won. They are shown as
  `Approved by <client>`, not as an error.

### 7.3 Message flow

```text
            ┌──────────── cmd/sxh ────────────┐
            │ dial → attach → snapshot → program  │
            └─────────────────────────────────────┘
pkg/client ──EventStream──▶ daemonlink.reader ──coalesce 16ms──▶ p.Send(EventsMsg / DeltaMsg / GapMsg / ConnMsg)
                                                                        │
tea.KeyPressMsg/Mouse/Paste/Focus/WindowSize ──────────────────────────▶ app.Update
                                                                        │
              ┌──────────────── app.Update ────────────────────────────┘
              │ 1. EventsMsg → state.Apply(each) → changed item ids → transcript.Invalidate(ids)
              │ 2. key → keymap.Resolve(contextStack) → Action → focused component or app
              │ 3. component intents (SubmitIntent, DecideIntent, CancelIntent…) → daemonlink cmd
              │ 4. FrameMsg → anim advance → next deadline → tea.Tick
              ▼
          app.View() = layout.Allocate(regions) → each component View(w, h) → composed tea.View
```

**Attach sequence (race-free) [I].**

1. `session.attach{role}`, then in parallel `conversation.history`, `turn.list`,
   `permission.list` and `worker.list`. The snapshot is the maximum `seq` seen.
2. `Subscribe(after = snapshot cursor)`. Events at or below the cursor are dropped, so
   application is idempotent by sequence.
3. On `GapMsg` (local overflow) or a reconnect: `events.replay{after: cursor}` in pages, then
   live again. During replay `app` sets `replaying = true`, which turns off animations and the
   pill's new-message counting.
4. A sequence jump in live events (`seq > cursor + 1`) triggers the same replay.

**Reconnect [I].** Exponential backoff: 0.5 s, 1 s, 2 s, 4 s, then 8 s (cap), with ±20% jitter.

- The footer shows `⚠ sxh-daemon connection lost · reconnecting in 4s` as a warning row.
- The composer stays editable, and submits are queued locally.
- Approvals stay visible but are disabled, with the reason `disconnected`.

**Coalescing [I].** `message.delta`, `tool.output` and `process.output` are merged per
`(turn_id | call_id)` for up to 16 ms, or 32 KiB, before one `p.Send`. bubbletea's message
channel is unbuffered, and per-token `Send` calls would serialise the reader behind `Update`.

### 7.4 Contracts (the interfaces implementers code against)

```go
// package layout
type Size struct{ W, H int }

// package app: every region and pane implements Component.
// View must be pure: no I/O, no time.Now(), no randomness; everything comes from
// the receiver's state and the arguments.
type Component interface {
	Update(msg tea.Msg) (Component, tea.Cmd)
	View(w, h int) string     // exactly min(h, Height(w)) lines, each <= w cells
	Height(w int) int         // natural height at width w
	Context() keymap.Context  // innermost key context while focused
}

// package dialogs
type Placement uint8 // Pane | Panel | Below | Screen
type Dialog interface {
	Component
	ID() string
	Placement() Placement
	Modal() bool              // modal: only global keys pass through
	Trace() (line string, ok bool) // dismissal trace for the transcript, e.g. "Help dialog dismissed"
}

// package state
type Session struct { /* read-only accessors */ }
func (s *Session) Apply(e events.Envelope) Change          // durable; idempotent by Sequence
func (s *Session) ApplyEphemeral(e events.Envelope) Change // sequence 0
func (s *Session) Items() ItemList                          // ordered, stable IDs, Revision per item
type Change struct{ Items []string; Turns, Approvals, Workers bool }

// package daemonlink
type Sender interface{ Send(tea.Msg) }
type Link interface {
	Attach(ctx context.Context, sessionID string, role Role) (Snapshot, error)
	Stream(ctx context.Context, sessionID string, after int64, out Sender) error // blocks; reconnects
	Submit(ctx context.Context, sessionID, input, idemKey string) (Turn, error)
	Cancel(ctx context.Context, sessionID, turnID string) error
	Decide(ctx context.Context, approvalID string, approve bool, note string) error
	Sessions(ctx context.Context, f SessionFilter) ([]Session, error)
	Create(ctx context.Context, name, workspace, idemKey string) (Session, error)
	Workers(ctx context.Context, sessionID string) ([]Worker, error)
	CancelWorker(ctx context.Context, workerID string) error
	Capabilities(ctx context.Context) (Capabilities, error) // feature gates for the UI
	Close() error
}
// Msgs: EventsMsg{SessionID; Events []events.Envelope; Replay bool}, DeltaMsg{TurnID, CallID, Text},
// GapMsg{After int64}, ConnMsg{State; Err error; RetryIn time.Duration}, RPCResultMsg{Op, Err}

// package theme
type Token uint8
type Theme struct{ /* … */ }
func (t *Theme) Style(tok Token) lipgloss.Style
func (t *Theme) Color(tok Token) color.Color

// package anim
type Animation interface {
	NextDeadline(now time.Time) (time.Time, bool)
}
type Clock interface{ Now() time.Time } // real or fake; components receive now via FrameMsg/state

// package term
type Caps struct {
	Profile colorprofile.Profile
	Glyphs GlyphSet          // Unicode or ASCII
	KittyKeys, SyncOutput, Focus, DarkBG, Mouse bool
	Tmux *TmuxOptions        // nil outside tmux
	Motion Motion            // Full | Reduced | Off
	Linear bool
}
func Sanitize(s string, c SanitizeContext) string // Prose | ToolOutput | Subject
func Width(s string) int
func Truncate(s string, w int) string
func ElidePath(p string, w int) string

// package keymap
type Context string
type Action string
type Resolver interface {
	Resolve(stack []Context, k tea.KeyPressMsg, now time.Time) (a Action, pending bool)
	Help(ctx Context) []Binding // drives /help and the ? panel
}
```

**Feature gates [I].** `daemonlink.Capabilities` maps the daemon's `runtime.capabilities` to
booleans: `PermissionModes`, `Plan`, `Questions`, `ModelSwitch`, `Usage`, `Todos`, `SubAgents`,
`ShellExec`, `FileList`, `Diff`, `Rewind`, `TurnQueue`, `MidTurnInput`. Every gap-dependent
surface in §2 checks its gate and renders the honest unavailable form. Nothing is faked.

### 7.5 Transcript virtualisation

- **Items** are rendered by kind-specific renderers into `[]Line`:
  `func Render(item state.Item, w int, th *theme.Theme, opts Opts) []Line`.
- **The cache** is keyed by `(itemID, item.Revision, w, th.Gen, expanded, glyphSet)`. Changing
  the width invalidates by key, not by sweep.
- **The height index** is a Fenwick tree over item heights. Unknown heights are estimated as
  `ceil(len/w) + chrome` and replaced when the item is first rendered. Mapping an offset to
  `(item, line)` is O(log n).
- **The viewport** renders only items that intersect `[top, top + h)`. Scrolling on resize
  preserves the anchor `(itemID, lineOffset)`.
- **Markdown** is parsed once per item revision with goldmark (GFM tables and strikethrough;
  HTML off) into a block AST, which is cached. Wrapping happens per width.
- **Chroma** lexes per code block and caches tokens.
- **Diffs** come from tool input and result for edits, using
  `github.com/aymanbagabas/go-udiff`, which is already in the bubbletea module graph [I]. Word
  highlights come from a second-level diff of each changed line pair.

### 7.6 Testability

- **Pure views.** Every `View(w, h)` is pure given its state. Time comes in through `FrameMsg.At`
  or a `Clock` stored at construction. Golden tests use `testutil.FakeClock` pinned to
  `2026-12-02T12:00:00Z`.
- **Golden files.** Use `github.com/charmbracelet/x/exp/golden` (in the module graph;
  `go test ./... -update` rewrites). Each case writes two files:
  - `*.plain.golden`: `ansi.Strip` output, so reviewers can read layout diffs;
  - `*.ansi.golden`: styled output with `colorprofile.ANSI256` and `theme.Dark`.

  Sizes: 120x40, 80x24, 60x20, 40x12. Themes: dark, plus one daltonized and NO_COLOR pass per
  screen.
- **Mockup parity.** M1–M6 and the §2.4 overlays become golden fixtures. A test checks every line
  of every golden against `term.Width(line) <= w` and the exact row count.
- **Reducer tests** feed recorded event streams from `testutil/fixtures/*.jsonl` (captured from a
  real `sxh-daemon` with the fake provider) to `state.Apply`. They assert idempotency (applying twice
  gives the same state) and order independence across a replay boundary.
- **End to end.** `teatest/v2` (in the module cache) runs the real `app.Model` against
  `testutil.FakeLink`. It sends keys, waits for frames and compares the final golden. One
  integration test runs the real `sxh-daemon` with the fake provider over a Unix socket.
- **Sanitiser fuzzing.** `go test -fuzz` on `term.Sanitize`. The invariant: output contains no
  ESC, C1, bidi or zero-width characters (prose context) and
  `term.Width(out) == len(cells)` stays consistent.
- **Animation tests** step the fake clock and assert glyph sequences and deadlines, for example
  `·` at 0 ms, `✢` at 167 ms, and `NextDeadline` being 167 ms ahead.

---

## Appendix A. Open questions and daemon gaps

**Product and design questions.**

1. **Identity versus parity.**
   - This design keeps Claude Code's whimsical verbs, glyphs and accent hue (174).
   - The Rust sxh research recommended its own identity: a braille spinner and literal verbs.
   - Undecided: whether sxh should change the accent token, the logo and the verb set. Theme
     tokens and `ui.spinnerVerbs` keep this a configuration decision.
2. **Logo.** The 3x9 block wordmark in M1/M2 is a placeholder.
3. **Footer right status.** Claude Code's stock footer has none (only a custom statusLine). Is
   `model · ctx N%` wanted by default, or should a statusLine-style hook command exist
   (`ui.statusLine.command`, JSON on stdin as in Claude Code [D])?
4. **The live area** is pinned (deviation from tui/93) and the real cursor is used (deviation from
   the reverse-cell style). Confirm both.
5. **The `[` print-to-scrollback flow** (release terminal, print, wait for Enter) is inferred.
   Claude Code's exact behaviour was not captured.
6. **Wire types.** Should `daemonlink` import `internal/protocol/dto` (same module) or keep its
   own decoded types with contract tests (this design)?

**Daemon gaps, in priority order for parity.** Each blocks the named surface. Until a gap is
closed, the surface shows its unavailable form.

| # | Gap | Blocks |
|---|---|---|
| G1 | Usage in `turn.completed` / `agent.completed` (input, output and cache tokens; context window size) | spinner token counter, `ctx N%`, `/context`, `/usage` tokens |
| G2 | Turn queue or mid-turn input (`turn.submit` while active → `PENDING`, and "send now") | daemon-visible queue across clients; true `ctrl+x ctrl+s` |
| G3 | `call_id` (and tool input) in `permission.requested` | unambiguous join of the permission pane to its tool call |
| G4 | Permission modes and persistent allow rules | `shift+tab`, mode footer, "don't ask again" options |
| G5 | Plan items and approval with choices; question tool with an answer RPC | plan pane, AskUserQuestion pane |
| G6 | Model list and per-session switch | model picker writes |
| G7 | Workspace file listing and git diff RPC (remote daemons) | `@` menu, `/diff` on remote |
| G8 | Global or multi-session event stream, or a pending-approval aggregate | hub "Needs input" without N polls |
| G9 | Replayable tail for `process.output`/`tool.output` (ring buffer per call) | live output after reattach |
| G10 | Sub-agent tree events (parent, type, activity, tokens) | agent panel, `← N agents` |
| G11 | Todo tool events | todo block, `ctrl+t` |
| G12 | Checkpoint restore RPC | Rewind (`esc esc` on an empty composer) |
| G13 | Direct shell execution as a recorded item | `!` shell mode |
| G14 | Daemon-provided commands (skills, MCP prompts) | slash menu extensions |
| G15 | Session metadata: branch, size, last activity, attached client names | resume rows, approval attribution |
