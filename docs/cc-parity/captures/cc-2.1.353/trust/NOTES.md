# Folder trust dialog at launch (D353-99)

How made: Claude Code 2.1.352 and 2.1.353 (linux-x64 native builds), offline and never signed in: `env -i`, a fresh HOME and CLAUDE_CONFIG_DIR under /var/tmp/cc353/t353b, a dummy ANTHROPIC_API_KEY, ANTHROPIC_BASE_URL set to the parity stub (tests/parity/cmd/parity-stub) with the scripted replies in stub-script.json where present, CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1, a dead HTTPS_PROXY with NO_PROXY=127.0.0.1,localhost. Interactive captures: tmux on a private socket (`tmux -S`), 120x45 unless the file name gives a width, `capture-pane -e -p` (.ansi keeps the colours and OSC 8 links). Date: 2026-12-20/21. Paths in the files are the scratch folders; no home path, host name, key or e-mail address.

Folder not in `projects` of .claude.json, so the dialog shows at launch. plain: empty folder. hooks: `.claude/settings.json` with a hook and allow rules. git: a git repository root. githooks: both. 353 only: githooks-64 and plain-50 (terminal width), home (cwd = HOME), homeroot (HOME is a git repository root), repohome (the repository holds HOME, cwd below it), sub (a subfolder of a repository), wt (a linked worktree), cont (folder trusted, repository with skills higher up not trusted), inh (folder trusted through its parent, own settings grant rules).

## More probes (implementer d1, 2026-12-20/21): `d1-*.ansi`

Made the same way (offline, `env -i`, scratch HOME and `CLAUDE_CONFIG_DIR`,
dummy API key, local stand-in for the API, dead proxy, tmux), each file the
first screen of 2.1.353 in a scratch folder.

- `d1-gw<N>`, `d1-lw<N>`, `d1-ow<N>`: a plain folder at N columns. The
  sentence and `Learn more: <link>` share a row when both fit in N-2
  columns; the link's long form (with the address) from 64 columns, on its
  own row up to 96; under 64 the short `Learn more` (one row from 52).
  Sentences wrap at spaces at N-2.
- `d1-long50`, `d1-sub64`, `d1-wt50`, `d1-wt64`: a path, or an `Opened
  from` row, wider than N-4 puts the block behind a dim `│` bar; the path
  is cut hard at N-4, `Opened from` wraps at spaces.
- `d1-homebelow`: the start folder is the home folder, below a repository
  top: `Trust this folder?` with the home sentence. `d1-homework`: a folder
  below home in a repository that holds home: `Trust this repository and
  your home folder?`, the repository's top and `Opened from`.
- `d1-sp60x<H>`, `d1-sm<W>x<H>`, `d1-sq<W>x<H>`, `d1-sr40x<H>`: short
  screens (W columns, H rows). The dialog loses its blank rows first; the
  options shrink to H-8 rows (one at least); when even that does not fit, a
  bold `Trusting: <path>` row is added and the last H-1 rows show. Long
  rows are cut in the middle (`… [+N chars] …`).
- `d1-ax`: the screen-reader form (started with the screen reader flag,
  from a folder of an added worktree): `Permission Required: Trust this
  repository?`, `> <repository>`, `> Opened from <folder>`, the sentence,
  `Learn more: <address>`, `y. Yes, I trust this repository`, `n. No,
  exit`, `Enter y/n:`.
- `d1-cd351`, `d1-cd353`: the `/cd` trust prompt in 2.1.351 and 2.1.353:
  unchanged but for the link (`Learn more: https://code.claude.com/docs/en/permissions`
  in place of `Security guide: …/security`).
