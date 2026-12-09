# Claude Code 2.1.339 working-line captures

Frame sequences of Claude Code 2.1.339 recorded in tmux (120×30) against a
local stand-in of the Messages API (no network, no login), replayed
through a terminal emulator and printed at every change. Each
`=== <ms> ms` block is one frame: the conversation rows only (prompt,
`●` rows, group and hint rows, the spinner row), trailing blanks removed.
Times count from the start of the recording.

| File | Scenario |
|---|---|
| `one.frames.txt` | Bash with the description "Verify live with no warning, then clean up", `sleep 7` |
| `nodesc.frames.txt` | Bash `sleep 7` without a description |
| `par.frames.txt` | Glob and two described Bash calls in parallel |
| `read.frames.txt` | Grep and Read |
| `two.frames.txt` | two described Bash calls one after the other |
| `think.frames.txt`, `thinkone.frames.txt` | thinking, then text or a tool |
| `agent.frames.txt` | a subagent |
| `stream.frames.txt` | a long answer streamed word by word |
| `bang.frames.txt` | `! sleep 4` |

The study: [../../research/working-line.md](../../research/working-line.md).
