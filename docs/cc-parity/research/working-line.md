# The working line and its animations in Claude Code 2.1.339

Study of what Claude Code 2.1.339 (the newest build on this machine) draws
while a turn works: the spinner row, the tool group row of a running call,
the command's hint rows, the `!` shell, thinking, streaming text and the
end-of-turn row. Owner request of 2026-12-09: "Claude Code no longer shows
`● Thinking for 15s, running 2 shell commands…`; while a tool runs it shows
the tool call's description."

## Method

- The live binary `~/.local/share/claude/versions/2.1.339`, isolated: its
  own `CLAUDE_CONFIG_DIR` and `HOME`, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`,
  `ANTHROPIC_BASE_URL` on a local stand-in of the Messages API
  (127.0.0.1), `HTTPS_PROXY` on a dead port. No login, nothing sent to
  Anthropic. The stand-in streams scripted answers: tool calls with and
  without a `description`, parallel calls, a subagent, thinking, long
  text.
- Each run in tmux (120×30, also 80×24 and 60×20), its output piped with
  a timestamp per read, then replayed through a terminal emulator
  (`x/vt`) and printed at every change: the frame sequences in
  [`../captures/working-line/`](../captures/working-line/) (`<scenario>.frames.txt`,
  conversation rows only, times in ms from the start of the recording).
- The JavaScript of 2.1.337 (`.cc-bundles/bundle-2.1.337.js`) for the
  rules behind what the frames show; 2.1.339 holds the same strings.

Scenarios: `one` (Bash, description "Verify live with no warning, then
clean up", `sleep 7`), `nodesc` (Bash `sleep 7`, no description), `par`
(Glob, two described Bash calls in parallel), `read` (Grep and Read),
`two` (two described Bash calls one after the other), `think` and
`thinkone` (thinking before the answer or the tool), `agent` (a
subagent), `stream` (long text, paragraphs and a list), `bang` (`! sleep 4`).

## 1. The spinner row

```
✶ Swirling…                                   until output is counted
✶ Swirling… (3s · ↓ 38 tokens)               once tokens arrived
✢ Composing… (1s · ↓ 3 tokens · thinking)    while the model reasons
✻ Manifesting… (0s · thinking)               reasoning, no tokens yet
```

- **Glyphs** `· ✢ * ✶ ✻ ✽` forward then back (`✽ ✻ ✶ * ✢ ·`), one frame
  about every 100 ms (the frame clock ticks at 50 ms while the request
  is being sent, 100 ms otherwise: `Hu(… "requesting" ? 50 : 100)`).
- **The parenthesis** (RDl): the elapsed time shows when there are
  tokens, a phrase (thinking, `thought for Ns`, recovery), compaction,
  or after 16 s (`lF=16000`); before that the row is the verb alone. The
  token count follows when it is above 0 and fits.
- **No tool phrase.** The row never names the running tool: the
  `running tool for Ns` / `ran tool for Ns` phrases exist only behind
  `showToolCallTimer`, off in the default build. What runs is told by
  the group row (§2).
- **Thinking phrases** by length of the current burst: `thinking`,
  `still thinking` (10 s), `thinking more` (20 s), `thinking some more`
  (30 s), `deep in thought` (45 s), then the effort suffix. After the
  burst, `thought for Ns` (at least 1 s, rounded) appears 2 s after the
  burst started (at its end when later) and stays 2 s (CDl).
- **Shimmer**: 200 ms a character right to left (50 ms left to right
  while requesting), 10 cells of run-out each side (`Ag=10`).
- `esc to interrupt` is in the footer, not on this row.

## 2. The group row of a running call

Frames of `one`:

```
10408  ● Starting.
         Verifying live with no warning, then clean up       ← bullet blinks
         ⎿  $ sleep 7
12490  ● Verifying live with no warning, then clean up · 2s
16014    ⎿  $ sleep 7 (3s)
            (ctrl+b to run in background)
...    (done)  Ran 1 shell command
```

- **Text**: the activity of the newest running call (q1r): its
  `description` in the running form when it starts with a verb Claude
  Code knows (`Verify` → `Verifying`; `Build and test` → `Building and
  testing`; zqs/Kqs, verb list and irregular forms in the bundle), else
  the description as written; with no description the tool's activity:
  `Running <command>`, `Reading <file>`, `Finding <pattern>` (Glob),
  `Searching for <pattern>` (Grep), `Fetching <url>`.
- **No `…` and no `(ctrl+o to expand)`** after it. The counting form
  (`● Running 1 shell command…`, `● Searching for 1 pattern, running 2
  shell commands…`) shows only for the instant before a call starts.
  The `(ctrl+o to expand)` hint is never drawn in the fullscreen
  renderer (`vg()` returns null inside the virtual message list), on
  running or done rows.
- **Elapsed** ` · Ns` from 2 s, of the newest running call; a new call
  restarts it (`two`: `Checking the first thing · 5s`, then `Checking
  the second thing`).
- **Parallel calls** (`par`): the row follows the newest running call
  (`Finding **/*.nothing`, then `Building the release binary`); the
  hint row is that call's.
- **Bullet**: blinks about 600 ms on and off while the group runs.
- **Done**: `  Ran 1 shell command`, `  Searched for 1 pattern, ran 2
  shell commands` (dim, no bullet, no hint).

## 3. A running command's rows

- `⎿  $ sleep 7`, then ` (3s)` and `(ctrl+b to run in background)` on
  its own row together, about 3 s in (the command row's own clock). In
  tmux the chord is `ctrl+b ctrl+b (twice)`.
- `! sleep 4` (`bang`): `⎿  Running…`, `Running… (1s)`, `Running… (2s)`
  with the hint from 2 s, then `⎿  (Bash completed with no output)`.

## 4. Streaming text

`stream`: the answer appears a whole line at a time, with no caret:
`● First line of the answer.` at once, the 15-word paragraph only when
its line ended, then each list item.

### 4.1 Precise capture (tui7, 2026-12-10)

Claude Code 2.1.339 in an isolated tmux (own `CLAUDE_CONFIG_DIR` and
`HOME`, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`, a slow local
Messages stub sending one chunk every 0.6–1 s, the frames merged with
the stub's chunk times):

- When the text block starts, the `●` bullet stands alone on its row.
- A line shows when its `\n` arrives, never before; the half-written
  line stays hidden.
- A long line that wraps shows each finished screen row; the last,
  unfinished row is held back.
- A list item's tail shows `-` alone until the item's text completes
  (a minor quirk of its Markdown pass); a `# Heading` waits for its
  newline.
- In a code block, line N shows once its `\n` arrives. The closing
  `\n```` without its own newline holds back the last code line until
  the fence's newline arrives.
- The last, partial line shows when the text block ends (a tool call,
  thinking or the end of the stream).
- The spinner row disappears while streamed text is on screen and comes
  back when a tool runs or thinking starts.

sxh now does the same (REND-05, owner decision 2026-12-10):
transcript/stream.go `renderStream` holds the unfinished row back and
draws the bullet alone, app/view.go `textStreaming` drops the spinner
row; tests `TestStreamWholeRows`, `TestFlowSubmitStreamToolApprove`.

## 5. Subagents

`agent`: `● Agent(Survey the test layout)` then `⎿  Backgrounded agent
(↓ to manage · ctrl+o to expand)`; the agents panel row ticks `0s`, `1s`
… with `↓ 1.5k tokens`; the turn ends with `✻ Waiting for 1 background
agent to finish`, then `● Agent "Survey the test layout" finished · 8s`.
The Agent tool runs in the background by default in this build.

## 6. End of turn

`✻ Baked for 15s · done 7:39 PM` (verb in the past tense, the turn's
duration, the local time).

## What sxh changed (this study)

| Claude Code 2.1.339 | sxh before | sxh now |
|---|---|---|
| Group row: the running call's description, running form | `Running 1 shell command · 2s…` | `Verifying live with no warning, then clean up · 2s` (transcript/verbs.go, group.go `activityText`) |
| No `(ctrl+o to expand)` on group rows | shown on running and done rows | gone |
| No `running <Tool>` phrase on the spinner row | `(0s · ↓ 340 tokens · running Bash)` | gone |
| Parenthesis from tokens, a phrase or 16 s | `(0s)` from the start | as Claude Code (statusline `TimerAfter`) |
| `thought for Ns` for 2 s after a burst | absent | shown (app/spinner.go `thoughtFor`) |
| Background hint at about 3 s | 15 s | 3 s (`BackgroundHintAfter`) |
| Streamed text a whole row at a time, no caret, no spinner row while it shows (§4.1) | word by word with a `▍` caret | as Claude Code |
| Context limit row adds ` · auto-compact is off · /config to turn it on` when the user turned it off | absent | shown |

Turn clock paused while a prompt waits (`_setPaused`, `totalPausedMs`):
`✻ Baked for 2s` after a 30 s permission wait; sxh said 32 s and now
leaves the wait out (state `PausedBetween`, spinner and summary row).

The e2e pty harness "not redrawing while a command runs" (tui7, item 6)
was not a harness bug: the probe sampled the pty screen every 100 ms and
saw every frame the TUI wrote. The scenarios run with motion "off",
where by design nothing repaints on the clock, and a running group also
held back its background hint until something else repainted. The hint
is information, not animation: the TUI now asks for its frame
(transcript `HintDeadline`), and the working-line scenario runs with
reduced motion to check the elapsed time again.

Unchanged because they already matched: the glyph cycle and its 100 ms
frame, the shimmer steps (200 ms, 50 ms while requesting), the thinking
phrases and their thresholds, the blink period (600 ms), the elapsed format, the end-of-turn
row, the shell hint row and the `!` rows.

## Questions for the owner

- Streaming text: answered 2026-12-10, whole lines as Claude Code
  (§4.1).
- Subagents: Claude Code 2.1.339 runs the Agent tool in the background
  by default (`Backgrounded agent`, `Waiting for 1 background agent to
  finish`); sxh runs it in the foreground (`⎿  Working…`). This is the
  daemon's default, not a rendering choice.
