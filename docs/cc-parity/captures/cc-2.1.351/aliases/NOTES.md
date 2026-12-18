# Claude Code 2.1.351's model aliases (owner decision 2026-12-18)

Probed offline on 2026-12-18: Claude Code 2.1.351
(`~/.local/share/claude/versions/2.1.351`) and sxh of branch
`worktree-agent-aliases`, both against the parity stub
(tests/parity/cmd/parity-stub) as `ANTHROPIC_BASE_URL`, with a scratch
HOME and config folder, a dummy `ANTHROPIC_API_KEY`, `HTTPS_PROXY` on a
dead port and `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`. Interactive
runs in tmux (120x40), screens taken with `capture-pane` (`.txt`) and
`capture-pane -e` (`.ansi`). Nothing private in the captures (the
workspace is `~/ws`).

## Files

- `cc/probes.txt`: what each alias sends (`-p hi --model X`, with and
  without `ANTHROPIC_DEFAULT_<FAMILY>_MODEL` pins, in and out of plan
  mode), what `-p /model` prints, the typed `/model X` outcomes and the
  header line.
- `cc/picker-<case>.txt|.ansi` and `sxh/picker-<case>.txt|.ansi`: the
  `/model` picker of each case: `dflt` (`--model default`), `sonnet`,
  `best`, `s1m` (`sonnet[1m]`), `o1m` (`opus[1m]`), `haiku1m`,
  `opusplan`, `op1m` (`opusplan[1m]`), `s46` (`claude-sonnet-4-6`),
  `bogus`, `envm` (`ANTHROPIC_MODEL=sonnet`), `ovr` (opus and sonnet
  pinned to x-opus, x-sonnet), `ovrn` (opus pinned with `_NAME` and
  `_DESCRIPTION`, haiku pinned, `--model sonnet`), `ovr46` (sonnet
  pinned to claude-sonnet-4-6).
- `sxh/print-model.txt`: sxh's `-p /model` for the same cases as
  `cc/probes.txt` section 2.

## Findings

1. The table (also in internal/claudemodel/aliases.go): `sonnet`,
   `opus`, `haiku`, `fable` are `ANTHROPIC_DEFAULT_<FAMILY>_MODEL`, else
   claude-sonnet-5-5, claude-opus-5-5, claude-haiku-5-5,
   claude-fable-5-2; `best` is opus; `<family>[1m]` the family's model
   with the 1M tag; `default` opus[1m]; `opusplan` opus[1m] in plan
   mode, else sonnet; `opusplan[1m]` opus[1m] / sonnet[1m]; `haiku` is
   sonnet in plan mode (`haiku[1m]` is not). Case does not matter.
2. The `[1m]` tag is dropped from the request's model; the
   `context-1m-2025-08-07` beta follows `claude-code-20250219` unless the
   model's window is 1M already (the 5.5 models). So `default` on the
   Anthropic API sends claude-opus-5-5 alone, and x-opus with the beta
   when pinned.
3. `ANTHROPIC_SMALL_FAST_MODEL` does not move the `haiku` alias.
4. A model Claude Code does not know (x-opus) is called with
   `output_config.effort` "high" and adaptive thinking, without
   per-turn-control.
5. `/model` lists Default, Opus, Fable, Sonnet, Haiku ("Opus 5.5 · For
   complex work and everyday tasks · $4/$20 per Mtok"); the ✔ is on the
   row whose model is in use (best, opus[1m] and `--model default` tick
   Opus; haiku[1m] ticks Haiku); opusplan and opusplan[1m] add "Opus Plan
   Mode — Use Opus in plan mode, Sonnet otherwise"; an older Claude model
   "Sonnet 4.6 — Newer version available · select Sonnet for Sonnet
   5.5"; an unknown id "bogus — Custom model". A pinned family row is
   named by its model ("x-opus — Custom Opus model", "Sonnet 4.6 —
   Custom Sonnet model (claude-sonnet-4-6)"), or by `_NAME` and
   `_DESCRIPTION`. The Default row says "(currently x-opus[1m])" when
   opus is pinned. The label column is as wide as the widest label, the
   ✔ counted only on its row.
6. Picking a row saves the alias (`"model": "sonnet"`); typed names are
   saved as typed; `/model default` removes the key. Typed
   `/model haiku[1m]` is refused ("'haiku[1m]' isn't available: the
   haiku setting switches models in plan mode and has no 1M form. Run
   /model haiku, or /model sonnet[1m] for a 1M context window.");
   `--model haiku[1m]` is taken.
7. The header names opusplan "Opus Plan", `haiku[1m]` and
   `opusplan[1m]` as written, any other alias by its model.

## sxh after this branch

Requests (section 1 of `cc/probes.txt`, every case): the same model,
the same context-1m beta and, for x-opus, the same effort, thinking and
betas. `-p /model`: identical output in every case
(`sxh/print-model.txt`). Picker: the same rows, labels, descriptions,
ticks, effort rows and header in every case; left different: the
prices, because sxh has no price list of the Claude models (owner
decision, finding b-print-unpriced-cost), and sxh's own "r to refresh"
hint.
