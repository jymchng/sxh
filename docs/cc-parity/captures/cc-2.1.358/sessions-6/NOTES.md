# Sessions, sixth round (OWN-122), Claude Code 2.1.358, 2026-12-29

All runs: a scratch HOME and CLAUDE_CONFIG_DIR, a dummy key, the local
stub as the model (tests/parity/cmd/parity-stub), tmux on a private
socket. The home path is replaced by `/home/user`, session ids by `<id>`.

- `exit-flags.txt`: for each launch line after `###`, Claude Code was
  started with those flags, `hi` was sent, then `/exit`; the lines under
  it are what followed `Resume this session with:`. No line means no
  resume line was printed (`--add-dir`: the cause was not found;
  `--disable-slash-commands`: `/exit` is not a command there) or the
  error shown.
- `resume-forks-cc.txt`, `resume-forks-sxh.txt`: `say hi`, `/branch`
  twice, then one more fork (`--resume <id> --fork-session`, a prompt),
  then `/resume`, at 120 columns. sxh's picture is after the change.
- `agents-header-cc.txt`: `claude agents` at 60 columns in a folder
  `ws/proj` under the scratch home.
