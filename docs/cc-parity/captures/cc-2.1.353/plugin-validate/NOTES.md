# claude plugin validate (D353-50)

How made: Claude Code 2.1.353 (linux-x64 native build), offline and never
signed in: `env -i` with a fresh HOME and CLAUDE_CONFIG_DIR under the
scratch folder /var/tmp/cc353/c2, a dummy ANTHROPIC_API_KEY,
ANTHROPIC_BASE_URL and HTTPS_PROXY on a closed local port,
CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1. Date: 2026-12-21. Paths in the
files are the scratch folders; no home path, host name, key or e-mail
address.

Each `<name>.txt` is `claude plugin validate <name>` for the folder whose
`.claude-plugin/plugin.json` is `<name>.plugin.json`, with the exit status
on the last line:

- pv: listed files that never load (`commands`, `outputStyles`, `workflows`
  with another extension) and no author. `strict_pv.txt`,
  `profile_directory_pv.txt`: the same folder with `--strict` and with
  `--profile directory`. `pv.json`: `--json`.
- o1: a listed path that is missing, a string (not list) entry, unknown
  fields in the file's order, a listed folder (no warning); files
  `x/cmd.txt`, `x/style.txt`, `x/wf.txt` and folder `d` exist.
- d1: README.md of two words, `license` set, `assets/icon.png` that is not
  a picture. d2: a README of 45 words, LICENSE.md, no icon
  (`profile_directory_d2.txt`, `profile_directory_strict_d2.txt`,
  `profile_nope_d2.txt`).
- k1: which top-level fields are known, belong in marketplace.json, or are
  experimental.
- r1: hooks, an MCP server, a skill with inline shell and a file in bin/:
  the order of "Provides", "Runs", the hosts lines and the directory checks.
- full: a mix of entries (`c/a.md`, `c/b.MD`, a missing file, a folder),
  component files with problems, and a hooks.json that is not JSON.
- marketplace-mk2.txt: a marketplace whose entry's plugin.json has a listed
  `.txt` command: the entry's warnings come as `plugins[0] plugin.json → …`.

For pv, 2.1.351 prints only the author warning (2.1.352 too, by the
triage capture); with `--strict` 2.1.351 already ends with
`✘ Validation failed (--strict treats warnings as errors)` and exit 1.
