# Claude Code 2.1.351 and sxh: round-3 TUI rows (r3-tui)

Probe of 2026-12-17 (agent r3-tui). Claude Code 2.1.351 and sxh were run
offline in tmux (`tmux -S <private socket>`), each with a scratch HOME under
`/var/tmp/r3t/<run>/home`, a dummy API key, the parity stub
(tests/parity/cmd/parity-stub) as the API (`ANTHROPIC_BASE_URL`; for the
auto-mode probe the stub as an HTTPS proxy for api.anthropic.com),
`HTTPS_PROXY` to a dead local port and `NO_PROXY=127.0.0.1,localhost`.
Screens were captured with `capture-pane -e`. A fake `xclip` on `PATH` (with
`DISPLAY=:0`) served an 8x8 PNG as the clipboard image. Request files keep the
conversation only (system prompt, tools and attribution reminder text cut).
Paths under `/var/tmp/r3t` and `/tmp/claude-<uid>` are scratch paths; no
capture holds a home path, host name or key.

| File | What |
|---|---|
| 01-cc-screen-reader-yes-note.ansi | Screen-reader mode (`CLAUDE_AX_SCREEN_READER=1`): `you:` and `claude:` labels; a "Yes" with a note (1, Tab, note) reads `you: and be careful` |
| 02-cc-screen-reader-image.ansi | Screen-reader mode: a prompt with an image is followed by a line `[Image #1]` |
| 03-cc-image-rows.ansi | Fullscreen: `  ⎿  [Image #N]` under a prompt, one row per image (the connector dim, the chip an OSC 8 link to `file:///tmp/claude-<uid>/<project>/<session>/images/N.png`); the same in the detailed (ctrl+o) transcript |
| 04-sx-image-rows-after.ansi | sxh after: the same rows |
| 05-cc-yes-note-request.json, 06-sx-…-after.json, 07-sx-yes-note-after.ansi | A "Yes" with a note: the user message is `[tool_result, {"type":"text","text":"and be careful"}]`; the screen shows `❯ and be careful` after the call. sxh before dropped the note |
| 08-cc-refuse-note-request.json | A "No" with a note: only the tool_result "…To tell you how to proceed, the user said:\n<note>"; no other block (sxh already the same) |
| 09-cc-stop-while-writing.ansi, 10-cc-stops.ansi, 11-sx-stops-after.ansi | Esc while the reply streams: the text so far stays (`● Partial words flowing slowly across`, then `∷ Interrupted · What should Claude do instead?`); Esc while waiting after a tool result; Esc before any output (the prompt goes back into the input) |
| 12-cc-stop-requests.json, 13-sx-stop-requests-after.json | What the model sees next: `assistant [partial text]`, then `user ["[Request interrupted by user]\n", "next"]`; after a tool result the marker and the next prompt join the tool_result message; a prompt stopped before any output is not sent at all |
| 14-cc-stop-during-tool-request.json, 15-sx-…-after.json | Esc while a tool runs: `tool_result` "The user doesn't want to proceed with this tool use. … STOP what you are doing and wait for the user to tell you how to proceed." (is_error), `"[Request interrupted by user for tool use]\n"`, then the next prompt, one user message. sxh before: tool_result "context canceled" and no marker |
| 16-cc-history-label.ansi | ↑ in the prompt: `─── History 9/9 ───…` on the left of the rule; the session name (`myname`, shown right-aligned otherwise) is not drawn while browsing |
| 17-cc-split-at-escape-stops-turn.ansi, 18-sx-… | A mouse report cut right after its escape byte (`\e`, 0.2 s, `[<35;61;29M`) during a running turn: Claude Code takes the escape as Esc and stops the turn (the prompt goes back into the input); the rest is dropped. Same in sxh |
| 19-cc-plan-names.txt | Plan file names of the first plan-mode prompt, and the rule |
| 20-cc-goal-start.ansi, 20-sx-goal-start-after.ansi | `/goal <condition>` while idle: `❯ /goal …`, `⎿  Goal set: …`; the retry notice `∷ Goal still active …` above the summary row |
| 21-cc-goal-set-mid-turn.ansi, 21-sx-…-after.ansi | `/goal` typed while a Bash call runs: `❯ Goal set: …` where the running turn took it |
| 20-21-goal-requests.txt | What the model gets for both: the /goal command, its output and the Stop hook note as three blocks; mid-turn, "Goal set: <condition>" as a message sent while it worked |

Findings (Claude Code 2.1.351 unless said):

- "[Tool call refused by user]" (a string in the bundle since 2.1.346,
  next to "[Refused by the user; did not run]" and "[left out to save
  space]") was not seen in any request or transcript: "No" with a note
  (Tab) in the default, auto (stub as proxy, ask rule), screen-reader and
  fullscreen modes, for Bash and Write, one or two calls, in a subagent,
  after `--continue`, in `/compact`, `/export` and the title request. The
  neighbouring strings suggest a condensed transcript (the client-side auto
  mode classifier of 2.1.346), behind a server flag; not observable
  offline. What a note does in the requests: "No" + note gives the
  tool_result above; "Yes" + note adds the note as a text block after the
  tool_result (05), which sxh lacked and now does.
- Screen-reader labels are `you:` and `claude:`.
- Esc during the model's reply keeps the reply so far and adds "[Request
  interrupted by user]\n"; ↑ recalls the stopped prompt.
- A split mouse report at its escape stops the turn in Claude Code too
  (gaps 0.03 s to 0.4 s through tmux): Claude Code does not hold a lone
  escape while mouse tracking is on.
