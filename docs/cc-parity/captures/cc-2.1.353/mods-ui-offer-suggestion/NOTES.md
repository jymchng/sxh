# ui.offer of a prompt suggestion (2.1.353)

Made on 2026-12-21 with the parity runner (`parity-run -cc <2.1.353 binary>
-scenarios <dir> -run '^uo\.'`), offline against its scripted model, with
`scenario.json`: terminal mode, `CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION=1`
(without it no suggestion is asked for offline: the server flag
`tengu_chomp_inflection` is off under
`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`), four prompts typed one after
the other, and a `--plugin-dir` mod that hooks `ui.offer` and
`turn.complete` and writes each event to a file. The scripted model answers
the request whose last user message starts `[SUGGESTION MODE:` with
`run the tests`.

- `offer-log-2.1.353.jsonl`: what the mod heard, in order. The offer is
  `{"kind":"suggestion","place":"prompt","id":"prompt-suggestion"}`, and
  `next(e)` resolves to `{"isShown":true}`. None after the first turn (two
  assistant messages are needed); one after each of turns 2, 3 and 4, each
  raised before that turn's `turn.complete` hook ran and answered after it.
- `screen-after-turn-4-2.1.353.txt`: the suggestion `run the tests` as the
  empty prompt's placeholder (workspace path replaced by `<workspace>`).
- A first try whose module passed `$` to a `const log = ($, …) => …`
  declared inside `register` did not load: `∷ offer-log: hooks module did
  not load: <file>:5: $ is passed to "log", which is not a function
  declared at the top of this file (a function declaration, or a const
  bound to one), nor one imported from a file of the module's own; …`.
- sxh raises the same event (internal/tui/app/suggest.go `suggestOffer`).
