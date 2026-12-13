# Built-in command vs a skill of the same name (D346-16), Claude Code 2.1.346

Live probe, 2026-12-13, 120x40 tmux, throw-away config dir, recording stub
as the API. User skills `help`, `cost`, `clear` in `<config>/skills/<name>/SKILL.md`.

- The `/` menu lists **both** rows, the skill first: `/help  <skill description> (user)`
  then `/help  Show help and available commands` (`menu-hel.txt`, `menu-help.txt`,
  `menu-cle.txt`, `menu-clear.txt`). For an alias the built-in keeps its own row:
  `/cost  … (user)` then `/usage (cost)  Show session cost, …` (`menu-cos.txt`, `menu-cost.txt`).
- Down + Enter on the built-in row runs the built-in (Help dialog; no API request):
  `pick-builtin-row-enter.txt`. `/cos` Down Enter opens Settings on Usage:
  `pick-usage-cost-row-enter.txt`.
- Down + Tab on the built-in row completes `/help ` and Enter then runs the
  built-in (`pick-builtin-row-tab-enter.txt`): the pick is remembered.
- Enter on the skill row (the first row, also when `/help` is typed in full) runs the
  skill: the request carries `<command-message>help</command-message>
  <command-name>/help</command-name>` and `Base directory for this skill: …`
  (`pick-skill-row-enter.txt`, `typed-help-enter.txt`).
- `/help ` typed by hand with a trailing space (menu closed) + Enter runs the skill
  (`typed-help-space-enter.txt`): a typed name resolves to the skill.
