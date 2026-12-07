# sxh-tui and Claude Code side by side (2026-12-03)

- Research run, 2026-12-03, on the branch `worktree-agent-a6847e8a251be2cda`.
- Purpose: list the differences between sxh-tui and Claude Code (CC) that show up when the same scenarios are run, with a severity, a requirement ID and a suggested fix for each.
- The **sxh side was run live** in tmux. The **CC side was not run**: it comes from existing captures, research notes and the CC binary's text (§1.2).
- sxh captures for this study are in `docs/cc-parity/captures/side-by-side/<NN>-<scenario>-sxh.txt` (plain `capture-pane -p`, several screens per file, each with a header line) and `.ansi` (the last `capture-pane -e` screen of that scenario).

## Contents

1. Method
2. Results by scenario (1–14)
3. Bugs, with reproduction steps
4. Top 30 differences, prioritised
5. Proposed new requirement rows
6. What only a live Claude Code run can settle
7. Counts

## 1. Method

### 1.1 sxh side (live)

| Item | Value |
|---|---|
| Builds | Main: `sxh-tui`/`sxhd` **0.1.0-d405a57** from `/root/golang_projects/sxh-test/bin` (as instructed). Check build: **0.1.0-580e7d4** (this branch's base, three commits later, including TUI-5 "agents view, hub on session.overview"), built with `make build` into the scratch directory. Each sxh finding below names its build. Items checked on both builds say "both builds". |
| Daemons | One private `sxhd` per build, each started by `sxh-tui` (autostart) with its own config, `data_dir`, database, socket and artifacts under the job scratch directory `cmp2/`. `"http": {"enabled": false}`. Provider `local`: OpenAI-compatible, `http://127.0.0.1:4000/v1`, model `gpt-6-luna`, `api_key_env` `SXH_TEST_API_KEY` (unset). `"permissions": {"allow_bypass": true}`. The owner's `sxh-test/state` and running daemon were not used. Both daemons were stopped by PID at the end. |
| Workspace | Copy of `sxh-test/workspace` at its `sample` tag (`calc.py` with `average()` using `//` and no empty-list guard; `test_calc.py` with 1 failure and 1 error), then `git init` and one commit. |
| tmux | tmux 3.6, private server `tmux -S <cmp2>/t.sock`, server defaults (`escape-time 10`, `extended-keys off`, `focus-events off`). Panes 120x40, plus 80x24 for scenario 13. Keys sent with `send-keys`, screens read with `capture-pane -p`, and `-e` where colour matters. `TERM=xterm-256color` inside the pane (CC's captures had `tmux-256color`). |
| Sessions | `main` (default mode, d405a57), `byp` (`--dangerously-skip-permissions`, d405a57), `n80` (80x24, d405a57), `rs` (`-r` picker, d405a57), `head` (bypass, 580e7d4), `ta` (default mode, 580e7d4). |

### 1.2 Claude Code side (evidence only, no live run)

Claude Code was **not run**. An interactive run on the owner's account was not authorised. Every CC statement below comes from one of these sources:

| Tag | Source |
|---|---|
| `cap tui/NN` | `docs/cc-parity/captures/tui/NN-*.txt`: screens captured from CC 2.1.333 sessions in tmux (120x40, 80x24, 60x20, 160x50) |
| `cap cc/NN` | `docs/cc-parity/captures/claude-code/NN-*.txt` |
| `UX §n` | `docs/cc-parity/ux-research.md` |
| `FI §n` | `docs/cc-parity/research/claude-code-tui-features.md` |
| `EF §n` | `docs/cc-parity/research/effort.md` (CC 2.1.335) |
| `bin:L` | The CC 2.1.335 binary's strings, one per line, in the job's `cc-strings.txt`, line `L` |

So every CC column below describes CC 2.1.333/2.1.335 as captured or as written in its binary. It is not a fresh observation, and §6 lists what this leaves open.

### 1.3 Severity and columns

- **Severity**:
  - `bug`: sxh misbehaves against its own spec or code intent: wrong output, lost input, a false state.
  - `missing`: CC has it and sxh does not, or sxh only lists it as unavailable.
  - `different`: both have it but it behaves differently.
  - `cosmetic`: text, glyph or layout only.
- **Req**: the row in `docs/tui/research/requirements.md` that the difference falls under, or `new` (§5 proposes the rows).
- **sxh "extra" behaviour** that is a recorded deliberate choice (a STANCE row, or a row marked `n.a.`) is mentioned but not counted.

## 2. Results by scenario

### Scenario 1. Launch: welcome header, empty composer, footer, `?` shortcuts

- **CC evidence**: `cap tui/03`, `cap tui/04`, `cap tui/50`; UX §12.1.
  - Header: logo, `Claude Code v2.1.333`, `gpt-6-luna with xhigh effort · API Usage Billing`, cwd.
  - Footer: `⏵⏵ auto mode on (shift+tab to cycle) · ← 3 agents`, plus one warning row cut with `…`.
  - The `?` panel has three columns, including `shift+tab to cycle modes`, `/btw for side question` and `ctrl+v to paste images`.
- **sxh** (`01-launch-welcome-sxh.txt`, both builds):
  - Header: block logo `sxh v0.1.0-d405a57 · sxhd v0.1.0-d405a57`, then the cwd. There is no model or effort line.
  - Top rule of the composer: the generated session name (`ws-1203-0616`).
  - Footer at start-up: two rows of tmux hints (focus-events, then extended-keys). After the first key, the footer becomes `? for shortcuts` with `gpt-6-luna` right-aligned.
  - The `?` panel has three columns: `! for shell mode`, `/ for commands`, `@ for file paths`, `pgup/pgdn to scroll`, `ctrl+r to search prompts`, `ctrl+end to jump to bottom`, `esc esc to clear input`, `ctrl+o …`, `ctrl+t …`, `\ then enter for newline`, `ctrl+s …`, `ctrl+shift+_ …`, `ctrl+z …`, `alt+p …`, `ctrl+g …`, `/keybindings …`.

| # | Claude Code | sxh | Severity | Req | Suggested fix |
|---|---|---|---|---|---|
| 1.1 | Header row 2: `<model> with <effort> effort · <billing>` | No model or effort row; versions of TUI and daemon instead | missing | LAUNCH-17 | Add `<model> with <effort> effort · <provider>` from `session.get` (effort is advertised: capability `effort`) |
| 1.2 | `?` panel lists `shift+tab to cycle modes` | Absent, although Shift+Tab works. The `AppCycleMode` default binding has no `Help` text (`internal/tui/keymap/defaults.go:51`) | missing | COMP-22 | Give the binding `Help: "to cycle modes"` so the registry emits the hint |
| 1.3 | Start-up warnings on one row, cut with `…` (`tmux focus-events off · add …`) | Two rows (focus-events, then extended-keys); at 80x24 the second row is also cut | cosmetic | LAUNCH-18 | One row, cut with `…`; the extended-keys advice already shows as `\ then enter for newline` in `?` |
| 1.4 | Default ("manual") mode shows `⏸ manual mode on` in the footer (auto-mode build) | Default mode shows no indicator, only `? for shortcuts` | different | PERM-08 | Decide: PERM-08 lists `⏸ manual mode on`. Without auto mode CC may show nothing (§6); if sxh keeps nothing, note it in PERM-08 |

- **Parity**: the composer between two full-width rules, `❯`, and the empty composer three rows tall.
- **sxh extras, not counted**: the right-aligned model in the footer, and the `pgup/pgdn`, `ctrl+r` and `ctrl+end` hints (alternate-screen renderer, TERM-01/TERM-04).

### Scenario 2. Composer: multi-line, newline keys, history, Ctrl+R, Esc Esc, Ctrl+S

- **CC evidence**:
  - UX §7, §11.2–11.3; FI §2.3 (history "per working directory, across sessions").
  - COMP-08 records the 0.8 s double-press window.
- **sxh** (`02-composer-sxh.txt`, d405a57; the Esc timing was also measured on 580e7d4):
  - `\`+Enter, Ctrl+J and Alt+Enter each insert a newline.
  - Shift+Enter with tmux `extended-keys off` submits, as in CC.
  - Up shows `History 15/15`. Ctrl+R shows `search prompts (this workspace): two` and the match.
  - Ctrl+S stashes (`draft stashed`). A second Ctrl+S with new text swaps the two drafts (`draft stashed · stash restored`).
  - Esc Esc clears the draft, but only when the presses come quickly (see 2.2).

| # | Claude Code | sxh | Severity | Req | Suggested fix |
|---|---|---|---|---|---|
| 2.1 | Up walks this working directory's prompts | Up walks the **global** `~/.local/state/sxh/history.jsonl`. Entries come from five different workspaces (e.g. `//diff` from another project), while Ctrl+R filters to "(this workspace)". The history file also sits outside the configured `data_dir` | bug | COMP-05 | Filter Up/Down by workspace exactly like Ctrl+R (the `workspace` field is already stored) |
| 2.2 | Esc on text shows `esc again to clear`; a second Esc within 0.8 s clears. Ctrl+C/Ctrl+D double press: same window | The hint is visible for about 0.2–0.3 s. A second press 0.3–0.45 s later sometimes works and sometimes not; 0.6 s never works. Ctrl+D pressed again 0.3 s later did not exit. The code intends 800 ms (`internal/tui/app/app.go:144`) | bug | COMP-08, COMP-33 | Find what shortens the toast and the window. Add a test that drives real key timing through `Update` (see bug B6) |
| 2.3 | Ctrl+R footer `search prompts: make` | `search prompts (this workspace): two` | cosmetic | COMP-06 | Keep, or drop the scope once 2.1 is fixed |
| 2.4 | Esc Esc on an **empty** composer opens the rewind menu | Nothing happens | missing | SESS-07 | Open the rewind menu (the daemon advertises `session_rewind`, `checkpoints`, `file_snapshots`) |

- **Parity**:
  - Newline keys, and Shift+Enter submitting under `extended-keys off`.
  - `History N/M` in the top rule, and Up moving inside a multi-line draft first.
  - A cleared draft is recalled by Up (COMP-08).
  - Ctrl+U shows `ctrl+y to paste deleted text`.
  - `!` shell mode (`! for shell mode`; output under `⎿`), and `@` file list with `+` markers.

### Scenario 3. The `/` menu

- **CC evidence**:
  - `cap tui/05`: 19 rows, then `↓ 107 more`; the selected row is indented `  ❯ /…` and wraps to two lines.
  - FI §2.4: about 110 built-ins in the menu of that build.
  - `cap tui/35`: CC 2.1.333 prints a text notice for `/agents` (the wizard was removed).
- **sxh** (`03-slash-menu-sxh.txt`, d405a57):
  - 40 commands: 18 rows, then `↓ 22 more`.
  - 17 of the 40 are listed as unavailable: `(not yet in sxh-tui)`, `(coming soon)`, or for `/subtask` `(needs an sxhd method to start subagents)`.

| # | Claude Code | sxh | Severity | Req | Suggested fix |
|---|---|---|---|---|---|
| 3.1 | `/model` opens a picker with prices and effort arrows | `/model … (not yet in sxh-tui)`. The daemon advertises `model_switch`, `model_list` | missing | CMD-06 | Build the picker on `model.list`/session configure |
| 3.2 | `/effort` slider and `/effort <level>` | **Not listed at all**: `No commands match "/effort"`. The daemon advertises `effort` | missing | CMD-07, CMD-55 | Add `/effort` (EF §2–§3); list it dimmed at least (ARCH-05) |
| 3.3 | `/context`, `/usage` dialogs | `not yet in sxh-tui`. The daemon advertises `context_accounting`, `usage`, `cost` | missing | CMD-13, CMD-14, SESS-12, SESS-13 | TUI work only |
| 3.4 | `/compact` | `not yet in sxh-tui`. The daemon advertises `compaction`, `auto_compaction` | missing | CMD-11, SESS-11 | TUI work only |
| 3.5 | `/rewind` menu | `not yet in sxh-tui`. The daemon advertises `session_rewind`, `checkpoints` | missing | CMD-15, SESS-07 | TUI work only |
| 3.6 | `/diff`, `/export`, `/branch`, `/copy`, `/config`, `/theme`, `/rename`, `/memory`, `/hooks`, `/mcp` | Dimmed with `not yet in sxh-tui` / `coming soon`. Most have a daemon capability (`workspace_git`, `session_changes`, `session_export`, `session_fork`, `memory`, `hooks`, `mcp`) | missing | CMD-22, CMD-20, CMD-16, CMD-21, CMD-30, CMD-31, CMD-19, CMD-35, CMD-36, CMD-39 | Build them in the order of §4 |
| 3.7 | Further built-ins: `/btw`, `/add-dir`, `/cd`, `/fork`, `/background`, `/autocompact`, `/init`, `/doctor`, `/skills`, `/output-style`, `/plugin`, `/sandbox`, `/statusline`, `/terminal-setup`, `/recap` | Not listed | missing | CMD-26, CMD-41, CMD-17, CMD-18, CMD-12, CMD-35, CMD-43, CMD-37, CMD-34, CMD-38, CMD-40, CMD-33, TERM-19, CMD-29 | List them dimmed with their reason (ARCH-05 / COMP-13) so the menu shows the full surface |
| 3.8 | Selected row `  ❯ /cmd` (indented 2); its description wraps to a second line | `❯ /cmd` at column 0; the description is cut on one line | cosmetic | COMP-12 | Indent the marker; wrap the selected description |

- **Parity**:
  - Two-column list and a `↓ N more` line.
  - Wrap-around at the end.
  - Tab inserts the command.
  - `No commands match "/x"` while typing.
  - Unavailable rows are dimmed with a reason.
- **sxh extras, not counted (CMD-54)**: `/approvals`, `/hub`, `/interrupt`, `/steer`, `/unqueue`, `/msg`, `/list-agents`, `/todos`, `/vim` (CC removed `/vim` in 2.1.92, FI §2.4).

### Scenario 4. A tool-running turn ("run the tests")

- **CC evidence**:
  - `cap tui/11`, `tui/12`, `tui/17`, `tui/20`; UX §8.3, §9.1–9.3.
  - Spinner: `✻ <Gerund>… (26s · ↓ 460 tokens)`.
  - Rows: `● Bash(cmd)`, then `⎿  Waiting…`, then `⎿  Running… (9s · timeout 30s)` with `(ctrl+b ctrl+b (twice) to run in background)`.
  - Preview: 3 lines, then `… +N lines (ctrl+o to expand)`.
  - Turn summary: `✻ Worked for 10s · done 12:58 PM`.
  - Ctrl+O footer: `Showing detailed transcript · ctrl+o to toggle · ctrl+e to show all`.
- **sxh** (`04-tool-turn-sxh.txt`, d405a57; live tail and Ctrl+B in `10-background-sxh.txt`, 580e7d4):
  - Spinner: `✢ Scribbling… (3s · ↓ 19 tokens · running Read)`.
  - Rows: `● Bash(…)`, then `⎿  Waiting for approval…`. The failure is `⎿  Error: Exit code 1` + 3 lines + `… +23 lines (ctrl+o to expand)`.
  - Summary: `✻ Tidepooled for 1m 48s · done 6:36 AM`.
  - Ctrl+O shows the full output and stamps `06:36:55 AM · gpt-6-luna`. Its footer: `Showing detailed transcript · ctrl+o to toggle · ctrl+e to show all · v to open in vi · ? for shortcuts`.
  - A running command: `Running… (5s)` with a live tail. Ctrl+B Ctrl+B gives `Moved to the background (↓ to manage)`.

| # | Claude Code | sxh | Severity | Req | Suggested fix |
|---|---|---|---|---|---|
| 4.1 | `Running… (9s · timeout 30s)` and, after about 15 s, `(ctrl+b ctrl+b (twice) to run in background)` | `Running… (5s)`: no timeout and no Ctrl+B hint (the key itself works and toasts `ctrl+b again to run in the background`) | missing | REND-10 | Show the timeout from the tool input; add the hint after 15 s |
| 4.2 | Tool calls carry a one-line description (`Run project tests`). It is used in the prompt, the background-task title and the completion notice | No description anywhere: the prompt shows only the command; the task title and notice repeat the command | missing | PERM-01, BG-04, BG-05 | Daemon: add a `description` to the shell tool schema and to the approval; TUI: render it (new row PERM-21) |
| 4.3 | `⎿  Waiting…` | `⎿  Waiting for approval…` | cosmetic | REND-06 | Fine as an sxh choice; or match CC |
| 4.4 | Tools with pretty names (`ScheduleWakeup`, `SendMessage`) and a short argument | Some tools show raw ids and JSON: `schedule_wakeup({"delay_seconds":10,"prompt":"…"})`, `ListAgents` with session ids | cosmetic | REND-06, REND-16 | Add display names and a one-argument summary for the remaining tools |
| 4.5 | Ctrl+O stamp `01:00 PM gpt-6-luna` | `06:36:55 AM · gpt-6-luna`; extra `v to open in vi` | cosmetic | REND-15 | Keep (REND-15 asks for seconds) |

- **Parity**:
  - Tool-row grammar and the 3-line preview with the `ctrl+o` hint.
  - Error rows in the failure colour; grouped reads (`Read 1 file (ctrl+o to expand)`).
  - The turn summary grammar (`✻ <Verb>ed for … · done …`), and Ctrl+O toggling.
- **sxh extra, not counted (REND-14/ARCH-04)**: the activity label `· running Read`.

### Scenario 5. Permission prompts (shell and edit): options, keys, deny with feedback

- **CC evidence**: `cap tui/13`, `tui/14`, `tui/15`, `tui/18`, `tui/19`, `tui/44`; UX §10.
  - Anatomy: title, then the description, then a dashed rule, the subject and another dashed rule, then the reason `This command requires approval`, the question, the options, and `Esc to cancel · Tab to amend`.
  - Options: `Yes` / `Yes, and don't ask again for: make test *` / `No`.
  - Tab turns the focused option into `No, and tell Claude what to do differently`.
  - Rejected with a comment: `⎿  Not run · rejected`, and the model continues.
  - Binary: dialogs take an input grace option, `armInputGrace` / `shownAt` (`bin:750161`, `bin:774448`, `bin:774857`).
- **sxh** (`05-permission-shell-sxh.txt`, d405a57; `05-permission-typeahead-sxh.txt`, 580e7d4):
  - Layout matches.
  - Reason: `matched config rule "execute_shell" · expires in 4m 58s`.
  - Options, first command: `Yes` / `Yes, and don't ask again this session for this exact command` / `No, and tell sxh what to do differently (esc)`.
  - Options, later commands: `… this session for: python *` / `… in this workspace for: python *`.
  - Tab gives `Yes, ▏` or `No, ▏`.
  - Deny with comment: `⎿  Not run · rejected · pytest is not installed; use python3 -m unittest`, and the model switched to `python3 -m unittest`.
  - Esc: `⎿  Not run · rejected · cancelled by user`, then `⎿  Interrupted · What should the agent do instead?`.

| # | Claude Code | sxh | Severity | Req | Suggested fix |
|---|---|---|---|---|---|
| 5.1 | Dialogs have an input grace after they appear (`armInputGrace`, binary). Exact window is unverified (§6) | **Keys typed for the composer go into a prompt that just opened**: printable text is dropped, `j`/`k` move the selection, and Enter decides. `after the interrupt, say hello`+Enter **approved** a shell command. `thanks, also say hi`+Enter **rejected** one (`k` moved to `No`). The typed message is lost | bug | PERM-01, new PERM-20 | Ignore keys for ~500 ms after the prompt paints; ignore Enter and `j`/`k` unless an arrow key or digit was pressed in the prompt; keep printable keys typed before the prompt in the composer draft. See B1 |
| 5.2 | Reason `This command requires approval` | Internal rule names: `matched config rule "execute_shell"`, `matched config rule for write-effect tools` | different | PERM-01 | Daemon: send a human reason per rule; keep the rule id for Ctrl+O/details |
| 5.3 | Grant labels: `Yes, and don't ask again for: make test *` (project-scoped prefix rule); edit prompts have 3 options | First prompt: `… this session for this exact command`. Later: session and workspace prefix options. Edit prompt: 5 options including `Yes, allow all edit_file calls during this session` and `Yes, and always allow edit_file on calc.py in this workspace` (raw tool id). The golden test expects `allow all edits` | different | PERM-03, PERM-12 | Daemon: label scopes in user words (`edits`, not `edit_file`); offer at most the CC set by default (once / don't ask again / no) |
| 5.4 | Last option `No`; Tab turns it into `No, and tell Claude what to do differently` | The `No` row always reads `No, and tell sxh what to do differently (esc)` | cosmetic | PERM-04 | Label `No`; show the long text only in the Tab field |
| 5.5 | The Tab field shows a placeholder (`Yes, and tell Claude what to do next`) | `Yes, ▏`, with no placeholder | cosmetic | PERM-04 | Dim placeholder until the first key |
| 5.6 | Rejected-with-comment row: `⎿  Not run · rejected` | `⎿  Not run · rejected · <comment>` | different | PERM-04 | Keep: it is more informative (record it as an sxh choice). **Superseded 2026-12-07 (BG-32)**: the row is `⎿  Not run · rejected` as in Claude Code 2.1.337, without the comment; after Esc or `No` the call reads `⎿  Interrupted · …` (`docs/cc-parity/goal-deferral.md`, W10) |

- **Parity**:
  - Title `Bash command`, dashed rules, the subject with a `│` gutter when wrapped (80x24), and `Do you want to proceed?`.
  - `❯` focus, digits and arrows, `Esc to cancel · Tab to amend`.
  - Session and workspace prefix grants (`python3 *`) remembered: the next `python3 -m unittest` ran without a prompt.

### Scenario 6. Edit diffs

- **CC evidence**: `cap tui/13` (prompt) and `cap tui/16` (result).
  - Real file line numbers (`13 … 22`), 3 context lines on each side, and removed lines before added ones.
  - Syntax colours and word-level emphasis (UX §9.1).
  - Result: `⎿  Added 4 lines`, then the same numbered diff.
- **sxh** (`06-edit-diff-sxh.txt`, `.ansi`, d405a57):
  - The prompt shows four rows: `1 +    if not values:`, `2 +        return 0.0`, `3 +    return sum(values) / len(values)`, `1 -    return sum(values) // len(values)`.
  - Green 22 and red 52 backgrounds; no syntax colour; no context.
  - Result: `⎿  Added 3 lines, removed 1 line`, then `1 -` before `1 +`.

| # | Claude Code | sxh | Severity | Req | Suggested fix |
|---|---|---|---|---|---|
| 6.1 | Removed lines before added lines | In the **permission prompt** the added lines come **before** the removed line. Cause: the LCS walk in `internal/tui/dialogs/permission_diff.go` (`paneLineDiff`) prefers `+` on ties (`lcs[i][j+1] >= lcs[i+1][j]`). The transcript renderer orders them correctly | bug | REND-08 | Prefer `-` on ties (emit deletions first), or reuse the transcript's diff function; add a golden test for a replaced line |
| 6.2 | File line numbers and 3 context lines | Line numbers count from 1 within the snippet (`1 -`, `1 +`); no context. The code comment says the daemon does not report file offsets | missing | REND-08 | Daemon: return hunks with file offsets and context for `edit_file` approvals and results (from the pre-image it already snapshots); TUI renders them |
| 6.3 | Syntax colouring and changed-word emphasis | Neither | missing | REND-08, REND-04 | Add word-level emphasis first (cheap); syntax colours off the render path |

- **Parity**: the `Edit file` title, the path row, `Do you want to make this edit to calc.py?`, and `2. Yes, and switch to accept edits (… ) (shift+tab)`.

### Scenario 7. Modes: Shift+Tab cycle, plan mode and approval, bypass

- **CC evidence**:
  - `cap tui/47`; UX §10.4; PERM-08.
  - CC's `--allow-dangerously-skip-permissions` sets a flag that puts bypass in the cycle without starting in it (`bin:744809`, `bin:460579`). `--dangerously-skip-permissions` starts in `bypassPermissions`.
- **sxh** (`07-modes-sxh.txt`, d405a57):
  - Default mode cycles `default → ⏵⏵ accept edits on (shift+tab to cycle) → ⏸ plan mode on (shift+tab to cycle) → default`.
  - With `--dangerously-skip-permissions`: `⏵⏵ bypass permissions on → default → accept edits → plan → bypass`.
  - Plan approval dialog: `Ready to code?`, `Here is sxh's plan:`, options `1. Yes, and auto-accept edits / 2. Yes, manually approve edits / 3. Tell sxh what to change` + `shift+tab to approve with this feedback`, and `ctrl+g to edit in $EDITOR · <plan file>`.
  - After approval: the plan in a rounded box and `⎿  Plan approved · accept edits on`.

| # | Claude Code | sxh | Severity | Req | Suggested fix |
|---|---|---|---|---|---|
| 7.1 | `--allow-dangerously-skip-permissions`: bypass joins the cycle, the session starts in its normal mode | Only `--dangerously-skip-permissions` (starts in bypass) | missing | new LAUNCH-20 (PERM-08) | Add the flag; daemon already gates bypass with `allow_bypass` |
| 7.2 | After approval the transcript shows the plan and the approval | It also shows the **model-facing tool result**: `● Plan ⎿ The user approved the plan. Plan mode is off; the permission mode is now acceptEdits. You can start implementing. Approved plan: … +3 lines` above the box | bug | PLAN-04, new REND-24 | Render the plan tool result as `⎿ User approved the plan` (the box follows); keep the prose for the model only |
| 7.3 | (Plan mode blocks writes; how a blocked write renders is not captured) | The model tried `edit_file` while planning; the row shows red `Error: denied by permission policy: plan mode: edit_file is not allowed while planning; present your plan with exi…` | different | PLAN-01 | Render plan-mode refusals as a dim notice, not a failure; tell the model in its system prompt (fewer attempts) |
| 7.4 | Todo list cleared once all items are done (inferred, §6) | The fully checked list (`✔ ✔ ✔`) keeps showing under the spinner during the **next** turn | different | PLAN-08 | Hide a list whose items are all complete when a new turn starts |
| 7.5 | `/clear` keeps the permission mode (§6) | `/clear` from accept edits opens a new session in default mode | different | CMD-02, PERM-07 | Carry the mode into the new session (a daemon `session.create` option), or show a toast that it reset |

- **Parity**:
  - Cycle order and labels (PERM-08 adaptation), and bypass joining only when allowed at launch.
  - The plan dialog wording and options (PLAN-04), the plan file path with Ctrl+G, and accepting switching the mode.
- **Not reproducible**: twice, right after a turn ended, the footer showed the previous mode for over 1.5 s after a Shift+Tab, with the next press continuing from the real mode. 30 later presses (0.2 s to 1.5 s apart, idle and mid-turn, on both builds) were all correct, so it is not counted (§6).

### Scenario 8. Queueing while busy (brief; stream COMP-Q owns this)

- **CC evidence**: `cap tui/21`, `tui/22`; UX §11.4.
  - `⎿  Queued · ctrl+x ctrl+s to send now`; placeholder `Press up to edit queued messages`.
  - After the turn, **both queued lines are sent as one user message**.
- **sxh** (`08-queue-sxh.txt`, d405a57):
  - Same queue display and placeholder.
  - After the turn, `queued message one` and `queued message two` ran as **two separate turns**, each with its own reply and summary.

| # | Claude Code | sxh | Severity | Req | Suggested fix |
|---|---|---|---|---|---|
| 8.1 | Queued messages delivered together as one prompt | One turn per queued message | different | COMP-28, new COMP-36 | Deliver the queue as one user message (newline-joined) at turn end and after an interrupt |

### Scenario 9. Esc interrupt

- **CC evidence**: `cap tui/22`; UX §7.
  - The running row becomes `⎿  Interrupted · What should Claude do instead?` and the queued text is sent next.
- **sxh** (`09-interrupt-sxh.txt`, d405a57 bypass session):
  - The row shows `⎿  Error: context canceled`, then `⎿  Interrupted · What should the agent do instead?`.
  - The queued `after the interrupt, say hello` was sent next (`● Hello.`).

| # | Claude Code | sxh | Severity | Req | Suggested fix |
|---|---|---|---|---|---|
| 9.1 | Only `Interrupted · …` | An extra `⎿  Error: context canceled` row: a Go error string from the cancelled tool context | bug | COMP-32, new REND-25 | Daemon: finish an interrupted tool with an `interrupted` status (not an error result); TUI: never print `context canceled` |

- **Parity**: Esc cancels through the daemon, and the queued message is sent after the interrupt.

### Scenario 10. Background shell, footer pill, `/tasks`

- **CC evidence**: `cap tui/30`, `tui/31`, `tui/35`; UX §9.3.
- **sxh** (`10-background-sxh.txt`):
  - Row: `⎿  Running in the background (↓ to manage)`. Footer: `1 shell ↓ to manage`; after Down, ` 1 shell  enter to view tasks`.
  - Enter opens `Background · 1 shell · ❯ ● sleep 45 && echo bg-done   running · Earlier in this session (0) · ↑/↓ to navigate · x to stop · Enter to view · Esc to close`.
  - The detail view has `Status/Runtime/Command`, a bordered `Output` box, `Showing 1 line`, and `← to go back · Enter/Space to close · Esc to close`.
  - On exit: `● Background command "sleep 45 && echo bg-done" completed (exit code 0)` and a new model turn.
  - `/tasks` when idle: `No tasks currently running · ❯ Earlier in this session (1)`.

| # | Claude Code | sxh | Severity | Req | Suggested fix |
|---|---|---|---|---|---|
| 10.1 | `✻ Worked for 10s · done 12:58 PM · 1 shell still running` on one line | `· 1 shell still running` on its own line under the summary | cosmetic | REND-13 | Append to the summary line when it fits |
| 10.2 | Task title and notice use the tool description (`Run slow Make target in background`) | They use the command text | missing | BG-04, BG-05 | Same fix as 4.2 |

- **Parity**: this scenario is the closest to CC of all: pill, focus, list, detail, the completion notice, and the auto-started turn.

### Scenario 11. Subagents, agents view, hub

- **CC evidence**: `cap tui/33`, `tui/34`, `tui/36`, `cap cc/22`; UX §9.4; SUB.
  - Spawn: `● Explore(<description>)` and `⎿  Backgrounded agent (↓ to manage · ctrl+o to expand)`.
  - Panel: `● main` plus `◯ Explore  <description>  <elapsed>`.
  - The main turn ends with `✻ Waiting for 2 background agents to finish`.
  - Each completion: `● Agent "<description>" finished · 15s` and one new main turn.
  - The child view starts with `› From main` and the prompt; its composer reads `Message @Explore…`.
- **sxh**:
  - d405a57 (`11-subagents-sxh.txt`, `11-subagents-raw-notification-sxh.txt`):
    - Spawn `● general-purpose(Count calc tests) gpt-6-luna`, `⎿  Backgrounded agent (ctrl+o to expand)`.
    - Panel rows `◯ general-purpose  responding  12s · ↓ 1.6k tokens` (no description).
  - 580e7d4:
    - Spawn adds `↓ to manage`.
    - Panel rows `◯ general-purpose  Count calc.py functions  1s`.
    - `/agents` lists children and definitions.
    - Enter opens the child view: header reprinted; first row `❯ <delegated prompt>`; `› Viewing general-purpose · Count calc functions · subagent of ws-… · esc to return`; composer `Message @general-purpose…`.
    - `/hub` opens the hub (checked on d405a57).

| # | Claude Code | sxh | Severity | Req | Suggested fix |
|---|---|---|---|---|---|
| 11.1 | Child results reach the parent model as an automated notification; the user sees only `● Agent "…" finished` | d405a57: the queued-input area shows the raw notification as if the user had typed it: `<task_notification child_session="ses_…" status="completed" …>`, `This is an automated notice from sxh, not a message from the user…`. Both builds: `❯ [scheduled wake-up you set earlier] Check if …` appears as a queued user message | bug | AGENT-05, new REND-24 | Daemon marks these queue entries as system/notification kind; TUI renders them as notice rows (`● Scheduled wake-up · …` already exists for the turn itself) |
| 11.2 | Switching to a child and back keeps the connection | **Both builds**: entering or leaving a child view (and `/clear`, checked on d405a57) shows `⚠ sxhd connection lost · reconnecting…` / `custom commands unavailable: sxhd connection lost`, then `reconnected to sxhd`, every time | bug | ARCH-07, new ARCH-12 | See B3: closing the old session's stream is treated as a transport failure |
| 11.3 | Main turn ends with `✻ Waiting for N background agents to finish`; one completion gives one notice and one main turn | The model called `schedule_wakeup` twice and `SendMessage` to both finished children (which resumed them). Result: 2 extra `Agent "…" finished` notices and 6 extra main turns (`Scheduled wake-up · …`, `Confirmed again: …`) for a two-agent count | different | AGENT-02, AGENT-04, BG-23, new AGENT-20 | Daemon: end the parent's turn with a waiting marker; steer the model (tool descriptions) to wait for notifications; do not resume a finished child for a status ping; deduplicate a resumed child's second completion |
| 11.4 | Child view opens with `› From main` + the delegated prompt | Reprints the welcome logo; the first row is `❯ <prompt>` | cosmetic | AGENT-08 | Use `› From <parent>`; skip the header in child views |
| 11.5 | (No equivalent) | Daemon log, two parallel children: four `WARN outbox claim failed: database is locked (5) (SQLITE_BUSY)` in 5 s | bug | new | See B9 |

- **Parity at 580e7d4**: the spawn row and hint, panel rows with descriptions, `← N agents` in the footer, `● Agent "<description>" finished · 8s` with the result under `⎿`, and the child view's placeholder and rule title.
- **sxh extras, not counted (CMD-24, HUB-…)**: `/agents` as a dialog, and the hub.

### Scenario 12. Dialogs: `/model`, `/effort`, `/context`, `/usage`, `/status`, `/help`, todos, `/resume`, `/rewind`, `/compact`, `/clear`

- **CC evidence**:
  - `cap tui/23` (help), `tui/24` (model), `tui/25` (status), `tui/28` (context), `tui/29`, `tui/52` (resume picker), `tui/48` (rewind), `tui/49` (compact error).
  - EF §2–3 (effort).
- **sxh** (`12-dialogs-sxh.txt`, d405a57):
  - `/model`, `/context`, `/usage`, `/rewind`, `/compact` toast `/<cmd>: not yet in sxh-tui`. `/resume` toasts `coming soon`. `/effort` is unknown.
  - `/status` opens a single `Status` pane: versions, socket, client id, role, connection, session, model `gpt-6-luna · local`, mode, `Tokens: 82746 in · 1287 out · 26 calls`, turns, and the full feature list.
  - `/help` has tabs `General · Commands`.
  - `/todos` shows `3/3 tasks done`. Ctrl+T toggles (`Tasks hidden · ctrl+t to show`).
  - `/clear` opens a new session and reprints the header.
  - `sxh-tui -r` prints a numbered list on the plain terminal before the TUI starts: `Resume a session: 1. ws-1203-0711  ses_… · idle · 7:12 AM … Number (1-6, Enter for 1):`.

| # | Claude Code | sxh | Severity | Req | Suggested fix |
|---|---|---|---|---|---|
| 12.1 | `/resume` and `-r` open an in-TUI picker: search, rows of first prompt + `15 seconds ago · main · 23.1KB`, Space preview, Ctrl+A/Ctrl+B | `-r`: a stdin number prompt outside the TUI. It lists session names and ids, **includes subagent child sessions** (`Count calc tests`) and an empty `created` session; no search or age. `/resume`: `coming soon` | missing | SESS-03, CMD-04 | Build the picker on `session.list`; hide child sessions (show them under their parent) and never-used sessions |
| 12.2 | `/status` has tabs `Status · Config · Usage · Stats` and `←/→ to switch` | One pane; adds connection, role and the capability list | different | CMD-05 | Add the tab strip; move the capability list to a `Daemon` tab |
| 12.3 | `/help` tabs `General · Commands · Custom commands`; Commands shows each real description | `General · Commands`. For unavailable commands the Commands tab replaces the description with `not yet in sxh-tui` | cosmetic | CMD-01 | Show the description and the reason together; add `Custom commands` when any exist |
| 12.4 | `/model`, `/context`, `/usage`, `/compact`, `/rewind`, `/effort` | See 3.1–3.5 (not counted again) | — | — | — |

- **sxh choice, not counted (CMD-52 n.a.)**: closing a dialog leaves no `⎿ … dialog dismissed` line.

### Scenario 13. 80x24: truncation and wrapping

- **CC evidence**: `cap tui/40`, `tui/50`, `tui/43`, `tui/41`.
- **sxh** (`13-80x24-sxh.txt`, d405a57):
  - Resizing a 120x40 conversation to 80x24 re-wraps it and keeps the composer and footer. Long `●` notice rows are cut with `…`.
  - A fresh 80x24 launch shows the header, then the two-row warning (the second row cut with `…`).
  - The `?` panel is two columns. The `/` list rows are cut with `…`.
  - A long shell command: the tool header is cut to two lines with `…`; the prompt subject wraps with a `│` gutter.
  - Esc on the prompt: `Not run · rejected · cancelled by user` + `Interrupted · …`.

| # | Claude Code | sxh | Severity | Req | Suggested fix |
|---|---|---|---|---|---|
| 13.1 | — | No 80x24-specific difference beyond 1.3 (the two-row warning) | — | — | — |

- **Parity**: reflow, header truncation, the `│` gutter, and complete prompts at 80x24.

### Scenario 14. Errors: unknown command (plus exit)

- **CC evidence**: `cap tui/35` (end); CMD-49.
  - While typing: `No commands match "/nosuchcommand"`. On Enter: `● Unknown command: /nosuchcommand`, with no model call.
- **sxh** (`14-errors-sxh.txt`, d405a57):
  - While typing: the same `No commands match …` row.
  - On Enter: **nothing visible**. The text stays, and the menu row is still `No commands match …`.
  - Enter again: same. Esc then Enter: the menu reopens.
  - Exit: Ctrl+D Ctrl+D prints `Resume this session with: sxh-tui --resume ses_…`.

| # | Claude Code | sxh | Severity | Req | Suggested fix |
|---|---|---|---|---|---|
| 14.1 | `● Unknown command: /x` on submit | Silent: `submit()` (`internal/tui/app/keys.go:302`) shows a toast `Unknown command: /x · did you mean …` and puts the text back. The reopened suggestion row covers the footer, so the toast is never seen | bug | CMD-49 | Print a local notice row (or show the message in the suggestion row while the text is unchanged); a menu row must not hide a toast |

## 3. Bugs, with reproduction steps

Every bug was reproduced at least twice. Build, session and capture are named.

**Common setup.**
1. Start a private tmux server: `tmux -S /tmp/t.sock new-session -d -s s -x 120 -y 40 'sxh-tui --config <private config> --workspace <copy of sxh-test/workspace at tag sample>'`.
2. Use a config like `sxh-test/config.json`, with its own `data_dir`.

### B1 (P0). Keys typed for the composer decide a permission prompt (both builds)

1. In default mode, submit `run the shell command: echo approved-by-typeahead > typeahead.txt`.
2. When the `Bash command` prompt appears, type `after the interrupt, say hello` and press Enter, as a user would who started typing a follow-up. **Result**: `Sending decision…`; the command is **approved** and runs. The typed text is gone.
3. Repeat with `thanks, also say hi` + Enter. **Result**: `⎿  Not run · rejected`, and the turn ends (`k` moved the focus up to `No`, Enter chose it). Capture `05-permission-typeahead-sxh.txt` (580e7d4).

- **Cause**: `Permission.HandleKey` ignores text when no field is being edited, and the Select keymap binds `j`/`k` and Enter (`internal/tui/keymap/defaults.go:131–135`).
- **Expected**: no decision from keys that were typed before, or within a short grace after, the prompt was painted. CC has `armInputGrace` for its dialogs.

### B2 (P0). Unknown slash command gives no feedback (d405a57 run; the code is the same at 580e7d4)

1. Type `/nosuchcommand` and press Enter. **Result**: nothing visible changes.
2. Press Enter again. **Result**: the same.

- **Cause**: the toast set in `submit()` is hidden because the composer keeps `/nosuchcommand`, which reopens the suggestion row in the footer's place.
- Capture `14-errors-sxh.txt`.

### B3 (P0). Switching the viewed session drops the daemon connection (both builds)

1. In a session that has run two subagents, type `/agents` and press Enter, then Enter on a child row (the child view opens).
2. Press Esc. Sample the footer every 0.4 s.

- **Result**:
  - Entering the child view gives `custom commands unavailable: sxhd connection lost` / `⚠ sxhd connection lost · reconnecting…`, then `reconnected to sxhd`.
  - Leaving it does the same.
  - `/clear` gives `reconnected to sxhd` too.
- The daemon stays up (`kill -0` OK).
- **Likely cause**: in `internal/tui/daemonlink/stream.go`, `pump` returns `ErrDisconnected` when the old session's `stream.C` closes. `subscribeLoop` then calls `l.markDown(c)`, which closes the shared SDK client and every other stream with it. A deliberate unsubscribe should end the loop without marking the connection down.

### B4 (P0). Edit permission prompt shows added lines before removed lines

1. Ask `fix calc.py so the tests pass` in default mode.
2. In the `Edit file` prompt the diff reads `1 +    if not values:` … `3 +    return sum(values) / len(values)` and only then `1 -    return sum(values) // len(values)`.

- **Cause**: the tie-break in `paneLineDiff`.
- Capture `06-edit-diff-sxh.txt`.

### B5 (P1). Model-facing notification text shown as user input (d405a57; wake-up part also 580e7d4)

1. In bypass mode, submit `Launch two subagents in parallel: one counts the functions in calc.py, the other counts the test methods in test_calc.py. Then report both numbers.`
2. About 10 s in, the queue area under the activity line shows `<task_notification child_session="ses_…" status="completed" subagent_type="general-purpose" description="Count calc tests">`, `This is an automated notice from sxh, not a message from the user…`, and `[scheduled wake-up you set earlier] Check if both …` with `⎿  Queued · ctrl+x ctrl+s to send now`.

- Capture `11-subagents-raw-notification-sxh.txt`.

### B6 (P1). Double-press windows are shorter than 800 ms and the hints flash (both builds)

1. Type `draft`, wait 3 s, press Esc once, and sample the footer every 0.1 s. **Result**: `esc again to clear` is visible for 1–2 samples (about 0.1–0.3 s).
2. Press Esc, then Esc again after a gap of 0.15/0.3/0.45/0.6 s. **Result**: clears at ≤0.45 s; 0.6 s does not clear.
3. In an earlier session, a 0.3 s gap also failed, and so did Ctrl+D Ctrl+D 0.3 s apart.

- Code: `doublePress = 800 * time.Millisecond`, so both the visible hint and the accepted window are shorter than intended.

### B7 (P1). `Error: context canceled` on interrupt (d405a57)

1. Submit `run the shell command: sleep 30 && echo finished`.
2. Press Esc while it runs. **Result**: `⎿  Error: context canceled`, then `⎿  Interrupted · What should the agent do instead?`.

- Capture `09-interrupt-sxh.txt`.

### B8 (P2). Plan-approval tool result prose in the transcript (d405a57)

1. Put the session in plan mode, submit `add a power(a, b) function to calc.py with a test`, then choose 1 in the plan dialog.
2. PgUp. **Result**: `● Plan ⎿ The user approved the plan. Plan mode is off; the permission mode is now acceptEdits. You can start implementing. Approved plan:` above the plan box.

- Capture `07-modes-sxh.txt`.

### B9 (P2). `SQLITE_BUSY` outbox warnings during parallel subagents (d405a57 daemon)

- During B5's run the daemon log has four `"msg":"outbox claim failed","err":"database is locked (5) (SQLITE_BUSY)"` lines within 5 s.
- No visible failure followed, but delivery retries are a likely contributor to duplicated or late notices.
- **Fix**: a busy timeout on the outbox connection, or serialise claims.

### B10 (P1). Up-arrow history crosses workspaces (d405a57; same code at 580e7d4)

1. In a fresh workspace with one prompt, press Up repeatedly. **Result**: `History 15/15` …; entry 7 is `//diff`, from another workspace.
2. Ctrl+R in the same composer says `(this workspace)`.

- History lives in `~/.local/state/sxh/history.jsonl` regardless of `--config`.

## 4. Top 30 differences, prioritised

The table is ordered by priority. **Owner** is where the fix lives: TUI (`internal/tui`), daemon (`sxhd`, protocol, tools), or both.

| # | Pri | Difference (scenario row) | Severity | Req | Owner |
|---|---|---|---|---|---|
| 1 | P0 | Type-ahead decides permission prompts: approve or reject by accident, typed text lost (5.1, B1) | bug | PERM-01, new PERM-20 | TUI |
| 2 | P0 | Unknown slash command gives no visible feedback (14.1, B2) | bug | CMD-49 | TUI |
| 3 | P0 | Entering/leaving a child view or `/clear` drops and re-establishes the daemon connection (11.2, B3) | bug | ARCH-07, new ARCH-12 | TUI |
| 4 | P0 | Edit prompt diff puts added lines before removed ones (6.1, B4) | bug | REND-08 | TUI |
| 5 | P0 | `/model` unavailable in the TUI although the daemon supports it (3.1) | missing | CMD-06 | TUI |
| 6 | P0 | No in-TUI session picker; `-r` is a stdin list that includes child and empty sessions (12.1) | missing | SESS-03, CMD-04 | TUI |
| 7 | P0 | Up-arrow history walks every workspace (2.1, B10) | bug | COMP-05 | TUI |
| 8 | P1 | Raw `<task_notification>` / wake-up text shown as queued user input (11.1, B5) | bug | AGENT-05, new REND-24 | both |
| 9 | P1 | `Error: context canceled` printed on interrupt (9.1, B7) | bug | COMP-32, new REND-25 | both |
| 10 | P1 | Diffs number lines from the snippet and show no context (6.2) | missing | REND-08 | both |
| 11 | P1 | Double-press windows (Esc Esc, Ctrl+C, Ctrl+D) shorter than 800 ms; hints flash (2.2, B6) | bug | COMP-08, COMP-33 | TUI |
| 12 | P1 | No tool-call description: prompt, task title and completion notice lack the intent line (4.2, 10.2) | missing | PERM-01, BG-04, BG-05, new PERM-21 | both |
| 13 | P1 | Permission reason shows internal rule ids (`execute_shell`, `write-effect tools`) (5.2) | different | PERM-01, new REND-25 | daemon |
| 14 | P1 | Grant options use raw tool ids and differ from CC's set (5 options on edits) (5.3) | different | PERM-03, PERM-12 | daemon |
| 15 | P1 | `/effort` absent entirely, not even dimmed (3.2) | missing | CMD-07, CMD-55 | TUI |
| 16 | P1 | `/context` and `/usage` unavailable (3.3) | missing | CMD-13, CMD-14 | TUI |
| 17 | P1 | `/compact` unavailable (3.4) | missing | CMD-11, SESS-11 | TUI |
| 18 | P1 | `/rewind` unavailable, and Esc Esc on an empty composer does nothing (3.5, 2.4) | missing | CMD-15, SESS-07 | TUI |
| 19 | P1 | Running row lacks `timeout` and the Ctrl+B hint (4.1) | missing | REND-10 | TUI |
| 20 | P1 | Welcome header lacks the model and effort line (1.1) | missing | LAUNCH-17 | TUI |
| 21 | P1 | Queued messages sent as separate turns, not one prompt (8.1) | different | COMP-28, new COMP-36 | both |
| 22 | P1 | Parent polls children (wake-ups, messages to finished children): duplicate notices and extra turns; no `Waiting for N background agents` (11.3) | different | AGENT-02, AGENT-04, new AGENT-20 | daemon |
| 23 | P1 | Plan approval shows the model-facing tool-result prose (7.2, B8) | bug | PLAN-04, new REND-24 | both |
| 24 | P1 | `SQLITE_BUSY` outbox claim failures with two parallel children (11.5, B9) | bug | new | daemon |
| 25 | P2 | `?` panel omits `shift+tab to cycle modes` (1.2) | missing | COMP-22 | TUI |
| 26 | P2 | No syntax colours or word-level emphasis in diffs (6.3) | missing | REND-08, REND-04 | TUI |
| 27 | P2 | No `--allow-dangerously-skip-permissions` (7.1) | missing | new LAUNCH-20 | both |
| 28 | P2 | `/status` has no tabs (12.2) | different | CMD-05 | TUI |
| 29 | P2 | `/diff`, `/export`, `/branch`, `/copy`, `/config`, `/theme`, `/rename`, `/memory`, `/hooks`, `/mcp` unavailable; other built-ins not listed at all (3.6, 3.7) | missing | CMD-16…CMD-41 (3.6/3.7) | TUI |
| 30 | P3 | Raw tool ids and JSON arguments in tool rows (`schedule_wakeup({…})`) (4.4) | cosmetic | REND-06, REND-16 | both |

Below the top 30:
- 1.3 warning rows, 1.4 default-mode indicator, 2.3, 3.8, 4.3, 4.5.
- 5.4–5.6, 7.3–7.5, 10.1, 11.4, 12.3.

## 5. Proposed new requirement rows

These use `requirements.md`'s column format and the next free IDs (highest existing: ARCH-11, LAUNCH-19, COMP-35, PERM-19, REND-23, AGENT-19). `requirements.md` is not edited here.

| ID | Requirement | Evidence | Class | Applicability | Pri | Side |
|---|---|---|---|---|---|---|
| ARCH-12 | Changing the viewed session (child view, hub attach, `/clear`, `/resume`) moves the event subscription without tearing down the shared daemon connection. The status line shows `sxhd connection lost` / `reconnecting` only when the transport or heartbeat actually failed, never because a subscription was closed on purpose. | side-by-side 2026-12-03 §3 B3; ARCH-07 | sxh-design | applicable | P0* | TUI |
| LAUNCH-20 | `--allow-dangerously-skip-permissions` adds `bypassPermissions` to the Shift+Tab cycle without starting in it: the session starts in its configured or `--permission-mode` mode. The daemon still refuses bypass unless its config allows it, and the TUI names that reason. | CC 2.1.335 binary (`--allow-dangerously-skip-permissions` sets an allow flag separately from `--dangerously-skip-permissions`, which sets `bypassPermissions`); side-by-side 2026-12-03 §2 row 7.1 | binary | applicable | P2 | both |
| COMP-36 | Queued messages are delivered together: when the turn ends or is interrupted, every queued entry is sent as **one** user message (entries joined by newlines, in order), producing one turn. Entries that are system notifications are not part of the user message (REND-24). | cap tui/21, tui/22; UX §11.4; side-by-side 2026-12-03 §2 row 8.1 | observed | applicable | P1 | both |
| PERM-20 | Type-ahead protection. A permission, plan or question dialog that appears while the user may be typing ignores keys for a short grace period after it is first painted (CC: an input grace on dialogs). Printable keys never move the selection or decide: `j`/`k` navigation and Enter count only after an arrow key, a digit or the grace period. Text typed in the composer just before the dialog appeared stays in the draft. | CC 2.1.335 binary (`armInputGrace`, `shownAt` on dialog requests); side-by-side 2026-12-03 §3 B1 | binary | applicable | P0 | TUI |
| PERM-21 | The shell tool (and the monitor and task tools) carry a short `description` of intent, required in the model-facing schema and stored with the tool call. It is shown as the intent line of the prompt (PERM-01 item 2), as the title of the background task and its detail view (BG-03/BG-04), and in the completion notice (BG-05); the command is shown in full under it. | cap tui/15 (`Run project tests`), cap tui/30–31; side-by-side 2026-12-03 §2 rows 4.2, 10.2 | observed | applicable | P1 | both |
| REND-24 | Model-facing text never renders as user content. Task notifications, scheduled wake-up prompts, the "automated notice" envelope and plan-approval tool results are typed daemon items. The TUI renders them as notice rows (`● Agent "<description>" finished · <elapsed>`, `● Scheduled wake-up · <prompt>`, `⎿  User approved the plan`), never in the queued-input area, as a `❯` user row, or as raw tool-result prose. | AGENT-05; side-by-side 2026-12-03 §3 B5, B8 | inferred | applicable | P1 | both |
| REND-25 | User-facing text carries no internal identifiers or Go errors. Prompt reasons, grant labels, tool rows and errors never show raw rule ids (`execute_shell`), tool ids (`edit_file`), session ids outside detail views, or Go error strings (`context canceled`). The daemon sends a human label with every rule, grant scope and terminal tool status (`interrupted`, `rejected`, `timed out`); raw ids appear only in Ctrl+O and `/status`. | side-by-side 2026-12-03 §2 rows 5.2, 5.3, 9.1; UX §10.1 | inferred | applicable | P1 | both |
| AGENT-20 | Waiting for children. A parent turn that ends while its background children run ends with `✻ Waiting for N background agents to finish`. The model-facing tools steer the parent to wait for completion notifications instead of polling: no scheduled wake-up or message is needed to collect a child's result. A message to a finished child for the same task is refused with the stored result rather than resuming it. Each child completion produces exactly one notice and at most one parent turn. | cap tui/34; UX §9.4; side-by-side 2026-12-03 §2 row 11.3 | observed | applicable | P1* | daemon |

## 6. What only a live Claude Code run can settle

1. **Type-ahead into a prompt.** Does CC 2.1.335 ignore keys typed just before or after a permission prompt appears? How long is the `armInputGrace` window, and does it apply to ordinary tool prompts? Do `j`/`k` move the selection in a CC permission prompt? Does text typed in the composer survive the prompt?
2. **Default-mode footer without auto mode.** With auto mode off or unavailable, does CC show `⏸ manual mode on`, nothing, or `? for shortcuts` (row 1.4)? The bypass footer wording (`⏵⏵ bypass permissions on`, with or without `(shift+tab to cycle)`) and its colour.
3. **`/clear` and the permission mode.** Does the mode carry over to the new conversation (row 7.5)?
4. **Todo list lifetime.** When every item is complete, does CC hide the list at once, at the next turn, or keep it (row 7.4)?
5. **Plan mode.** How a write attempted while planning is shown (row 7.3), and how the transcript records an approved plan (row 7.2: CC's exact `ExitPlanMode` result line).
6. **Ctrl+S with an existing stash and a new draft.** Swap, overwrite or refuse? CC's toast text?
7. **Double-press windows.** CC's exact Esc/Ctrl+C/Ctrl+D windows (COMP-08 records 0.8 s; the captures do not time it), and how long `esc again to clear` stays.
8. **Queued delivery after an interrupt with several entries.** Confirm one merged message (row 8.1; `cap tui/22` shows two lines in one `❯` block).
9. **Subagent waiting.** Whether a CC parent ever polls its children, and whether a resumed finished child produces a second `Agent "…" finished` notice.
10. **Current `/` menu size and order in 2.1.335**, `/agents` behaviour in 2.1.335 (text notice versus dialog), and `/status` tabs in 2.1.335.
11. **The intermittent mode-footer lag** (§2 scenario 7). If it recurs in sxh, compare CC's Shift+Tab under the same load.

## 7. Counts

Counted rows are those with a severity in §2 tables; rows 12.4 and 13.1 are cross-references and are not counted.

| Severity | Count | Rows |
|---|---|---|
| bug | 10 | 2.1, 2.2, 5.1, 6.1, 7.2, 9.1, 11.1, 11.2, 11.5, 14.1 |
| missing | 17 | 1.1, 1.2, 2.4, 3.1, 3.2, 3.3, 3.4, 3.5, 3.6, 3.7, 4.1, 4.2, 6.2, 6.3, 7.1, 10.2, 12.1 |
| different | 10 | 1.4, 5.2, 5.3, 5.6, 7.3, 7.4, 7.5, 8.1, 11.3, 12.2 |
| cosmetic | 11 | 1.3, 2.3, 3.8, 4.3, 4.4, 4.5, 5.4, 5.5, 10.1, 11.4, 12.3 |
| **total** | **48** | |

§3 gives reproduction steps for all 10 `bug` rows:

| Bug | Row |
|---|---|
| B1 | 5.1 |
| B2 | 14.1 |
| B3 | 11.2 |
| B4 | 6.1 |
| B5 | 11.1 |
| B6 | 2.2 |
| B7 | 9.1 |
| B8 | 7.2 |
| B9 | 11.5 |
| B10 | 2.1 |
