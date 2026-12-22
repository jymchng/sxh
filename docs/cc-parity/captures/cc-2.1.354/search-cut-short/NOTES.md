# Grep and Glob cut by a message or the time limit (D354-85)

2026-12-22, Claude Code 2.1.354, offline: `env -i`, a new `HOME` and
`CLAUDE_CONFIG_DIR`, a dummy API key, `ANTHROPIC_BASE_URL` on the parity
stub (`tests/parity/stub`), `HTTPS_PROXY` on a dead port, no login. The
home path is a same-length placeholder. In `requests.txt`, `---` starts a
request (number, HTTP status), `u`/`a`/`s` is the role, `T:` a text, `U:`
a tool call, `R:` a tool result (`R!:` an error).

`fake-rg.sh` on `PATH` as `rg` (`USE_BUILTIN_RIPGREP=0`, `--tools
Grep,Glob,Bash,Read`) prints three matches and then waits. `g*`: a message
is typed and sent with ctrl+x ctrl+s while the search runs. `hg*`:
`CLAUDE_CODE_GLOB_TIMEOUT_SECONDS=3`; the limit is Glob's too.

- Sent now, with matches: `The search stopped before it finished, because a
  new message interrupted it. These results are incomplete: more matches may
  exist.`, a blank line, the matches. The turn goes on with the message; no
  `[Request interrupted …]` follows.
- Sent now, nothing found: an error, `[Request interrupted by user for tool
  use]`, a blank line, `The search stopped before it finished, because a new
  message interrupted it. It is incomplete: no results are shown, but
  matches may exist.`
- Time limit: `The search stopped before it finished, most likely at its
  time limit, so these results are incomplete: …`, a blank line, the
  matches; with none the error `Ripgrep search timed out after 3 seconds. …`.

A long command output whose folder under `projects/` cannot be made is not
lost in 2.1.354: the result names the file under `/tmp/claude-<uid>`. The
note for an output saved nowhere (`[The portion truncated above was not
kept: it could not be saved.]`, string table) was not provoked.
