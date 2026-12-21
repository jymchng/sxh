# The 2.1.353 token estimate, recovered (D353-92)

Date: 2026-12-21. Claude Code 2.1.353 and 2.1.352 (linux-x64 native builds), offline and never signed in: `env -i`-style environment, a fresh HOME and CLAUDE_CONFIG_DIR per run under /var/tmp/cc353/f1/est/runs, a dummy ANTHROPIC_API_KEY, ANTHROPIC_BASE_URL set to the parity stub (tests/parity/cmd/parity-stub), CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1, a dead HTTPS_PROXY with NO_PROXY=127.0.0.1,localhost. The home path in the scripts is replaced by /home/XXXXXXXXX. No key, host name or e-mail address is in these files.

## How each number was measured

`probe.py VER NAME TEXTFILE INPUT_TOKENS`: one `-p` run with CLAUDE_CODE_AUTO_COMPACT_WINDOW=100000 (auto-compact at 67000). The stub answers the first request with a Bash `true` call, the second with usage `input_tokens=INPUT_TOKENS` and a Bash `cat big.txt` call (big.txt holds the text under test), and the compaction request (`CRITICAL: Respond with TEXT ONLY…`) with a summary. The run reports whether compaction started after the `cat` result.

`measure.py VER TEXTS.json`: for each text, a search over INPUT_TOKENS for the smallest value I* at which compaction starts. `M = 67000 - I*` is what Claude Code adds to the reported usage: 10 (the stub's reported output tokens; the same in 2.1.352) plus the estimate of the tool result. So `estimate = M - 10`, to the token.

`measurements.jsonl`: one line per text: `id` (unit*count for repeated units), `result_text` (the tool result as Claude Code sent it: Bash drops trailing blanks and line ends), `M` and `estimate`. Lines with `model` were run with `--model`; the older models append the token budget reminder to the result as a block of its own (`<system-reminder>\n<total_tokens>N tokens left</total_tokens>\n</system-reminder>`), so their M is 10 + estimate(text) + estimate(reminder block). `M: 0` means the search found no threshold (those models do not compact at this window in this setup); nothing is concluded from them.

2.1.352 calibration: `a`*n gives M = 10 + round(n/3): 3 characters per token for any text.

## The weight table (from the binary)

`constscan.py` finds the doubles 0.2, 0.46, 0.71 side by side in the 2.1.353 binary; `tabledump.py BINARY` decodes the serialized array around them: 15 entries, each a list of code point ranges and one or two weight lists.

| ranges (UTF-16 code units) | weights | second set |
|---|---|---|
| U+0080–U+FFFF (default) | 0.92, 0, 0.92, 0.6 | |
| U+0000–U+007F (default) | 0.4, 0.88, 0.95, 0.1 | 0.36, 0.74, 0.78, 0.1 |
| a–z | 0.2, 0.46, 0.71 | 0.06, 0.68, 0.6 |
| A–Z | 0.74, 0.64, 0.92 | 0.35, 0.28, 0.65 |
| 0–9 | 0.15, 1.47, 0.33 | |
| space, tab | 0.05, 0 | |
| \n, \r | 0, 1.25 | |
| U+00C0–U+036F, U+1E00–U+1EFF | 1.6, 0 | |
| U+0370–U+03FF | 0.74, 0 | |
| U+0400–U+052F | 0.42, 0 | |
| U+0530–U+08FF | 0.72, 0 | |
| U+0900–U+1DFF | 0.9, 0 | |
| U+3040–U+30FF | 0.77, 0 | |
| U+3400–U+9FFF | 1.07, 0 | |
| U+AC00–U+D7AF | 1.31, 0 | |

A later entry wins over the two default ones.

## The rule (from the measurements; `model.py` is the reference)

- The text is read as UTF-16 code units. A run is a stretch of units of one class (one table entry).
- Weights are `[per unit, per run]`, `[per unit, per run, long]` or `[per unit, per run, long, repeat]`.
- A run of n units costs `per run + per unit * min(n, 16) + long * (n - 16)`; in the two default classes a unit after the 16th that equals the unit before it costs `repeat` instead of `long`. Two-weight classes cost `per unit` for every unit.
- The sum over the runs is rounded to the nearest whole number, halves up (`a`*20 = 6.5 → 7; the markdown sample = 106.5 in exact arithmetic, 106.49999… in doubles when each run's cost is formed first and then added → 106, as measured).
- The second set of weights is used for the older Claude models: measured for claude-opus-4-5, claude-opus-4-6, claude-sonnet-4-5, claude-sonnet-4-6, claude-haiku-4-5 (also dated), claude-sonnet-4-0, claude-sonnet-4-20250514, claude-3-7-sonnet-20250219, a Bedrock id and a proxy name holding one of these. The first set (default) was measured for claude-opus-4-7, claude-opus-5-5, claude-fable-5-2, claude-haiku-5, claude-sonnet-4-7, claude-mythos-1, gpt-6-luna, the aliases opus and sonnet, and also claude-opus-4-0, claude-opus-4-1, claude-opus-4-20250514 and claude-sonnet-3-7.

Fit: all 133 texts measured with the default model on 2.1.353 are matched exactly (0 tokens of error), among them Go code, pretty JSON, a log, paths, markdown, and English, Spanish, Russian, Japanese, Chinese and Korean prose. The model rows match exactly as well.

Not measured: the estimate of text that is not a tool result (the same function is assumed), and whether the sum is rounded per block or per message.
