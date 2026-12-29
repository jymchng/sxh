# Terminal, fifth round (OWN-122)

Claude Code 2.1.358, 2026-12-29, in tmux (private socket), dark theme,
`--permission-mode default --allowedTools TodoWrite`, an empty home
(its path is written `/HOME/…`), a dummy API key and a local stand-in for
the API (`tests/parity/cmd/parity-stub`) that answers each prompt with
scripted tool calls and texts. Nothing left the machine.

Files are `<screen>-<columns>.txt`, taken at 60x20, 80x24, 120x40 and
200x50 from one scripted session each:

| File | Screen |
|---|---|
| `perm-fetch-*` | the WebFetch permission prompt |
| `perm-edit-60.txt` | the Edit prompt on 20 rows (two empty rows above its rule) |
| `ctrl-o-*` | the detailed view after Bash, Read, Edit, Write, Grep (not offered), a refused fetch and a missing file |
| `ctrl-o-agent-*` | the detailed view after `/clear`, a task list and a background agent |
| `streaming-*` | four seconds into a streamed answer: the spinner row and its tip under the text |
| `stream-100-<n>s.txt` | the same at 100 columns, 1, 3, 16 and 23 seconds after the prompt |
| `queued-*` | two prompts queued behind a turn that waits for its first answer |
| `interrupted-*` | the same after Esc: the prompt stays, `Interrupted`, the queue runs |
| `interrupt-restored-queue-*` | Esc again: both queued prompts back in the composer |
| `ctrl-r-*` | Ctrl+R afterwards: a prompt Esc put back is not listed |
| `sandbox-dependencies.txt` | `/sandbox` without bubblewrap and socat (160x50) |

The request facts (the refusal text after Esc, the interrupted turn's
request) were read from the stand-in's request log, which is not kept.
