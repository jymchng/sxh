# AskUserQuestion with two questions and its Submit tab: Claude Code 2.1.346 (knowledge 14, "AskUserQuestion screens")

Captured live on 2026-12-13 with Claude Code 2.1.346 (linux-x64 binary) in tmux
on a private socket (`tmux -S`), under `env -i` with HOME and
CLAUDE_CONFIG_DIR set to a copy of the onboarded parity home, the scratch
workspace `/tmp/gwp6a/ws` trusted, `ANTHROPIC_BASE_URL` pointing at a local
scripted stub of the Messages API and a dummy key. `*.txt` is
`capture-pane -p`, `*.ansi` is `capture-pane -e -p`. 2.1.346 starts in
fullscreen (alternate screen) by default; `CLAUDE_CODE_NO_FLICKER=0` gives
the classic renderer.

100x30, fullscreen. The stub calls AskUserQuestion with two questions
(headers Color and Fruits, three options each).

## Files

- `ask2-q1`, `ask2-q2`: the question tabs. `ask2-after-color`: after Enter on Red.
- `ask2-submit-none`, `ask2-submit-one`, `ask2-submit-both`: the Submit tab with
  no, one and both questions answered. `ask2-result`: the transcript after Submit.

## Facts

- Tab row: `  Ask  Color   Fruits   Submit`: `Ask` bold, the current tab bold
  inverse with a space each side (` Color `), an answered tab gets ` ✔`
  (`Color ✔`). No `←`/`→` arrows and no `☐` boxes.
- Question tab: blank, the question, options `❯ 1. Red` (pointer and label in
  153, number grey 246) each with its description indented 7 in grey 246, then
  a grey `4. Type something else`; no `Chat about this` row and no rule line.
  Footer `↑/↓ to navigate · ←/→ to switch · enter to select · esc to cancel`.
  Enter on an option moves to the next tab.
- Submit tab: one row per question, `Header:` bold, padded so the answers line
  up (`Color:   Red`, `Fruits:  Banana`), an unanswered one `Not answered` in
  grey 246; blank; `❯ 1. Submit answers` / `2. Cancel`; blank; the same footer.
  There is no `Review your answers` title and no `⚠ Some questions are
  unanswered` line, with none, one or both answered.
- Result: `● Answered Claude's questions:` / `⎿  · <question> → <answer>` rows.
- One question only (see ../ask-small): the header row is `Ask · Approach` and
  the footer `↑/↓ to navigate · enter to select · esc to cancel`.
