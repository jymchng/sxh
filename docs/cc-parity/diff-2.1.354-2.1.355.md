# Claude Code 2.1.354 → 2.1.355

Study for OWN-109 (2026-12-22). **Nothing for sxh to change was found.**

- Changelog: one line, "Bug fixes and reliability improvements".
- The binaries have the same size (326,361,776 bytes); two thirds of
  their 4 KB blocks differ, as a rebuild gives.
- String tables (`scripts/parity/sentences.py`): 33,146 and 33,132
  sentences, 133 only in the old one, 119 only in the new one. The ones
  read are the same strings joined at other places (2.1.354 and later
  hold bytecode, whose neighbouring strings run together); no new or
  reworded message was recognized.
- `--help`: 58 pages identical.
- `claude -p "say hi"`, offline, for the default, `opus`, `sonnet`,
  `fable` and `haiku`: model, options, betas, tool names and prompts are
  the same but for `cc_version`.

Not visible this way: a change of behaviour without a change of text.
Terminal sessions, tool descriptions and skills were not compared again.
