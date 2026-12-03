# Claude Code `/effort`: research for sxh parity

Date: 2026-12-03. Subject: Claude Code **2.1.335** (`claude --version`), the
build installed on the research machine. This note feeds the requirement rows
CMD-07, CMD-55, CMD-56, KEY-15, CFG-10, REND-23, SESS-22, HEAD-14, HEAD-21
and AGENT-19 in `docs/tui/research/requirements.md`.

## Sources and evidence tags

| Tag | Meaning |
|---|---|
| Observed | Seen in a live session. Sources: `claude-code-hands-on-journal.md` T-MISC-01 and T-LAUNCH-01, captures `tui/05`, `tui/08` and `tui/62`, and UX research §8. |
| Help | `claude --help` from 2.1.335. |
| Binary | A user-facing string, settings-schema description or default keymap entry inside the 2.1.335 executable. They were extracted with `strings -n 6`; the quotes are exact, and line numbers are not given because they depend on the dump. |
| Inferred | A conclusion drawn from the strings above, not observed directly. |

The web documentation (`code.claude.com`, `docs.anthropic.com`) could not be
fetched from the research sandbox. Where the behaviour is not observed, the
binary's built-in text is the source, and it describes this exact version.

## 1. Levels

- The levels are `low`, `medium`, `high`, `xhigh` and `max`, plus `auto`.
  Help: `--effort <level>  Effort level for the current session (low,
  medium, high, xhigh, max)`. Binary: `effortLevel must be one of …`.
- `auto` means "Use the default effort level for your model" (Binary).
- **Per model.** Each model has a list of supported levels ("Available effort
  levels for this model", Binary) and a default level ("The default effort
  for this model", "(the default)", Binary).
- **Silent downgrade.** A level the model does not support is downgraded
  silently. The status line's `effort.level` is "Active effort level for the
  current turn … after any silent downgrade for the selected model" (Binary).
- **Thinking disabled.** Some models reject higher effort when thinking is
  disabled, and Claude Code clamps the level ("… this model rejects higher
  effort when thinking is disabled", Binary).
- **Remote sessions.** `max` cannot be set on a remote session ("… can't be
  set on a remote session. Use low, medium, high, or xhigh instead.",
  Binary). This does not apply to sxh.

## 2. The `/effort` command

- **Description:** `Set the model's effort level` (capture `tui/05`, Binary).
- **Arguments:** `/effort [<levels the model supports>, auto, ultracode
  [on|off]]`. The `ultracode` part is listed only when the model supports
  it. A bad argument prints a help text:
  - `Usage: /effort [ … ]`
  - an `Effort levels:` list, one line per level: `- <level>: <description>`
  - when available, `Ultracode (any effort level, this session only):` and
    `- ultracode [on|off]: Dynamic workflows on every task, this session only`

  All Binary.
- **Messages** (Binary):
  - `Set effort level to <level>`, followed by one of:
    - ` (saved as your default for new sessions)`
    - ` (this session only)`
    - ` (saved, though your organization starts new sessions on <level> effort)`
  - `Effort level set to auto`
  - `Effort level: auto`, `Effort level: auto (currently <level>)`,
    `Current effort level: <level>`
  - `Couldn't set effort level: <reason>`
  - Environment overrides:
    - `Not applied: CLAUDE_CODE_EFFORT_LEVEL=<v> overrides effort this
      session`
    - `Cleared effort from settings, but CLAUDE_CODE_EFFORT_LEVEL=<v> still
      controls this session`
    - `Effort set to auto for this session, but …`
  - Organization cap: `Your organization limits effort for <model> to
    '<level>'. Your effort setting is unchanged.`
- **Immediate command.** `/effort` runs while a turn is in progress, like
  `/model`, `/status`, `/usage` and `/fast` (FI §2.3, Documented).

## 3. The effort slider (no argument)

- **Observed** (T-MISC-01): a slider from `low` to `max` with
  `Ultracode off, Tab to toggle`.
- **Binary text on the slider:**
  - `Higher effort means more thorough responses, but takes longer and uses
    your limits faster.`
  - `Higher effort levels are capped by your settings or organization.`
  - `(the default)` marks the model's default level.
  - `effort for this session only`
- **Keys** (Binary default keymap, context `EffortSlider`):
  - `left`: `effortSlider:decreaseEffort`
  - `right`: `effortSlider:increaseEffort`
  - `tab`: `effortSlider:toggleUltracode`
  - `s`: `effortSlider:thisSessionOnly`

  Enter saves the level as the default for new sessions (Inferred from the
  `asDefault` flag and the "(saved as your default for new sessions)"
  message).
- **Esc** closes with `Kept effort level as <level>` (Binary).
- **The `/model` picker** has the same bar, observed as `◉ xHigh effort ←/→ to
  adjust` with `s to use this session only · Enter to save` (T-MISC-01).
  Context `ModelPicker`: `left`/`right` adjust effort and `s` is session only
  (Binary).

## 4. Stepping effort from the composer

Binary default keymap, context `Chat`:

| Keys | Action |
|---|---|
| `shift+up`, `ctrl+x =`, `ctrl+x ctrl+=` | `chat:increaseEffort` |
| `shift+down`, `ctrl+x -`, `ctrl+x ctrl+-`, `ctrl+x ctrl+_` | `chat:decreaseEffort` |

Event names `effort_step_keybinding` and `effort-step-keys` (Binary) suggest
that the step is shown to the user (Inferred). The exact on-screen
confirmation was not captured.

## 5. Persistence, caps and precedence

**Settings keys** (Binary settings-schema descriptions):
- `effortLevel`: "Persisted effort level for supported models."
- `modelSettings.<model>.effortLevel`: "Persisted effort level for this
  model." Settings under `modelSettings` are "Per-model settings keyed by
  canonical model name".
- `maxEffortLevel`: "Maximum effort level. Anything above it (an /effort or
  /model pick, --effort, CLAUDE_CODE_EFFORT_LEVEL, a model default) is
  clamped to it, on every provider … Combines with an organization's
  per-model effort cap by taking the lower of the two".
- `modelSettings.<model>.maxEffortLevel`: "Within one settings file it
  replaces the top-level maxEffortLevel for the model ("max" exempts it);
  across settings files the lowest applicable value wins."
- `ultracode`: "Enable ultracode for the session … interactive toggles never
  persist it."

**Environment variables** (Binary):
- `CLAUDE_CODE_EFFORT_LEVEL` overrides the level for the session.
- `CLAUDE_CODE_SUBAGENT_EFFORT` sets the default effort of subagents.
- `CLAUDE_CODE_DISABLE_ULTRATHINK` turns off the keyword.
- `CLAUDE_CODE_ALWAYS_ENABLE_EFFORT` and `CLAUDE_CODE_MAX_EFFORT_REMINDER`
  exist; their meaning was not verified.
- `CLAUDE_EFFORT`: the active level "is also exposed to hook commands and
  Bash as the CLAUDE_EFFORT env var".

**Precedence** (Inferred from the descriptions and messages):
1. The `maxEffortLevel` cap and any organization cap clamp everything.
2. `CLAUDE_CODE_EFFORT_LEVEL` controls the session over `/effort`.
3. `--effort` and session-only picks (`s`) are not saved.
4. Saved defaults apply next: per model first, then global.
5. The model's default comes last.

## 6. The `ultrathink` keyword

- Binary: "True when typing `ultrathink` runs the turn at xhigh effort on this
  frame's `model`, and when the session is already at xhigh or max, where the
  turn stays as it is. The terminal colors the word by this rule."
- The word must be a whole word (regex `\bultrathink\b`, Binary). The rainbow
  colouring is shown only when the keyword applies.
- It can be turned off with `CLAUDE_CODE_DISABLE_ULTRATHINK`.
- **sxh difference.** TUI-4's branch maps the keyword to `max`; it must map to
  `xhigh` and do nothing at `xhigh` or `max` (HEAD-14).

## 7. Display

| Where | What | Evidence |
|---|---|---|
| Welcome header | `<model> with xhigh effort · API Usage Billing` | Observed (T-LAUNCH-01, UX §6) |
| Spinner statistics | `(27s · ↓ 172 tokens · thinking with xhigh effort)` | Observed (capture `tui/08`) |
| Narrow footer (40 columns) | `◉ xhigh · /effort` on the second row | Observed (UX §8 table) |
| Agent view defaults | `New sessions: <model> · xhigh effort · <dir>` | Observed (capture `tui/62`) |
| Status line JSON | `effort.level`, the level applied after downgrade | Binary, Observed (CFG-08) |

## 8. Cache and output-limit interactions

- **Changing effort on a warm cache.** When the prompt cache is warm,
  changing effort can ask first (Binary):
  - title `Change effort level?` (or `Switch model?` for a model change);
  - `This conversation is cached for the current <…>. Switching to <…> means
    the full history gets re-read.`;
  - `Your next response will be slower and use more tokens`.

  A `PreModelSwitch` hook can also ask for this confirmation (`A
  PreModelSwitch hook asked you to confirm`).
- **Output limit.** When thinking used up the output limit, the error
  suggests ` Lower the effort level to leave room for a reply.`, or the same
  advice naming the key or command (Binary, output-limit recovery).
- **Nudges.** `effortAutoNudgeDialog` and `effort_medium_nudge` exist; what
  they say was not found or verified.

## 9. Subagents, skills and workflows

- **Agent definitions** (`.claude/agents/*.md`) carry `effort` in their
  frontmatter.
- **The Agent tool** takes `effort`, "Either a named level or an integer"
  (Binary).
- **A fork** "runs at your own effort" (Binary).
- **Default for subagents:** `CLAUDE_CODE_SUBAGENT_EFFORT`.
- **Skills:** the `effort` frontmatter applies while the skill runs (FI §2.17;
  sxh row EXT-04).
- **Ultracode** is "standing dynamic-workflow orchestration at any effort
  level". It needs dynamic workflows enabled and a model that supports it
  (`Ultracode needs dynamic workflows turned on (see /config)`, `Ultracode
  isn't available on <model>`). sxh has no dynamic-workflow tool, so this is
  CMD-56, n.a. for now.

## 10. Mapping to sxh

| Claude Code behaviour | sxh row | sxh today |
|---|---|---|
| `/effort [level\|auto]`, its messages and usage text | CMD-07 (refined) | The daemon has session and per-turn effort. TUI-4's branch has the command and a slider, without the usage text, the save/session split, the default marker or the cap note. |
| Slider layout and keys; Esc keeps the level | CMD-55 (new) | partial in TUI-4's branch |
| Ultracode | CMD-56 (new, n.a.) | no workflow tool |
| Composer effort stepping keys | KEY-15 (new) | not started |
| `effortLevel`, `maxEffortLevel`, per model; environment override; precedence | CFG-10 (new) | not started; settings are CFG-1's stream |
| Downgrade per model, thinking-disabled clamp, `auto`, `ultrathink` = `xhigh` | HEAD-14 (refined) | the daemon has one daemon-wide level list; `ultrathink` maps to `max` (wrong) |
| Spinner, header, footer and picker display | REND-23 (new), LAUNCH-17, CMD-06 | the header shows no effort (TUI-6 note) |
| Warm-cache confirmation | SESS-22 (new) | not started |
| Output-limit hint | HEAD-21 (new) | not started |
| Subagent and skill effort; `CLAUDE_EFFORT` for hooks and the shell | AGENT-19 (new), EXT-04 | the task tool has no `effort`; skills ignore `effort` |
