# Claude Code 2.1.351 and sxh: TUI rows of 2.1.346 → 2.1.351 (probe-tui)

Probe of 2026-12-17 (round 2, agent r2-probe-tui). Claude Code 2.1.351
and sxh were run offline in tmux (`tmux -S <private socket>`), each with
a scratch HOME under `/var/tmp/r2p/<run>/home` (not a real home), a
dummy API key, the parity stub (tests/parity/cmd/parity-stub) as the
API, `HTTPS_PROXY` to a dead local port and `NO_PROXY=127.0.0.1,localhost`.
Screens were captured with `capture-pane -e`. A fake `xclip` on `PATH`
(with `DISPLAY=:0`) logged what each program copied and served a PNG as
a clipboard image. Mouse input was sent as raw SGR reports with
`send-keys -l`. Paths under `/var/tmp/r2p` are scratch paths; no capture
holds a home path, host name or key.

| File | What |
|---|---|
| 01-cc-ratelimit-notices.ansi | D348-09: a 429 on two background-notice turns; Claude Code (API key) shows the error for each |
| 02-sx-ratelimit-notices-before.ansi, 03-…-after.ansi | sxh before: "Resend your message to try again" after a notice's turn failed; after: no such line (only after a user prompt) |
| 04-cc-retry-classic-renderer.ansi | D349-13: classic renderer (`CLAUDE_CODE_NO_FLICKER=0`) after a 529 retry, all 60 lines kept |
| 05-cc-plan-mode-reminder.txt, 06-sx-… | D347-59: the plan-mode reminder text (sentence "Ask the user with AskUserQuestion rather than assume what they want.") |
| 07-cc-model-50.ansi, 08-cc-model-40.ansi | D347-42: `/model` at 50 and 40 columns: "Default" / "(recommended)" wrapped in its column, ✔ at the column end |
| 09-sx-model-50-before.ansi, 10-sx-model-40-after.ansi | sxh before ("Default (recommend…") and after |
| 11-cc-memory-100.ansi, 12-…-40, 13-…-30 | D347-42: `/memory` at 100, 40, 30 columns: facts beside the names, then under them; the Learn more link wraps |
| 14-sx-memory-100.ansi, 15-…-40-before, 16-…-40-after | sxh before (names cut "Project instruct…") and after |
| 17-cc-websearch-110.ansi, 18-…-40, 19-…-30 | D347-42: WebSearch prompt: long option at 110; at 85 columns and below "Yes, and don't ask again for this tool in this project" and "│ This tool: Web Search" |
| 20-sx-websearch-110.ansi, 21-sx-websearch-40-after.ansi | sxh wide (unchanged) and narrow after |
| 22-cc-bash-120.ansi | the Bash prompt keeps its blank row before the question (the WebSearch prompt has none) |
| 23-cc-drag-into-slash-menu.ansi, 24-sx-… | D347-41: a drag from the transcript into the open `/` menu |
| 25-cc-scroll-speed.ansi, 26-sx-scroll-speed-after-click.ansi | D347-53: `/scroll-speed`; sxh after a click on the "6" label |
| 27-sx-split-mouse-report.ansi | D348-23: sxh after four split reports: the prompt holds only "ab" |
| 28-cc-mention-dotslash.ansi, 29-sx-… | D347-40: `@./al` before " tail", Tab: `@./alpha.txt  tail` in both |
| 30-cc-image-requests.json | D347-24: the last messages of Claude Code's requests with images (image data replaced by its length): `[Image: source: <tmp>/<project>/<session>/images/N.png]` after a prompt that starts a turn; mid-turn, the images then a system message 'The attached image is also saved at "…/tool-results/image-<sha256>.png". …' (plural: "The 2 attached images, in display order, are also saved at …"); the mid-turn text is wrapped in `<system-reminder>` for Sonnet 4.5 only |
| 31-sx-image-requests.json | sxh's requests (first live run: its idle path still lacked the project folder, added after; TestTurnImagesSavedToFiles checks the final form) |

Findings (Claude Code 2.1.351 unless said):

- D347-41 copy: the copy holds the screen's text from the drag start to
  the pointer, menu rows included as drawn ("  ❯ /add-dir …"), but no
  transcript line hidden behind the menu ("reply row 40" was not
  copied). A reply's "● " mark and two-cell indent are not copied ("❯ hi
  there" / "" / "OK."). The words under "Jump to bottom" are copied.
  sxh copies transcript text only: it stops at the last row the menu
  leaves visible (menu rows are not copied) and now leaves out the
  reply's gutter.
- D347-42 `/memory`: the name column is computed as before (at most 50,
  facts after a 3-cell gap, a right margin of 2), then a name wider than
  the column keeps its words and its facts go on the next line; the
  column shrinks to the widest name that fits, and the facts beside it
  take the freed room (45 columns: "User instructions   Saved in
  ~/.claude…" / "Project instructions" / "Saved in ./CLAUDE.md"; 41: all
  under). The link wraps at width − 4.
- D347-42 WebSearch: the long "Yes, and don't ask again for Web Search
  commands in <dir>" is kept while width ≥ its length + 14 (a 72-cell
  label: kept at 86, short at 85; 88 cells: kept at 102, short at 101).
  The Bash prompt has no such switch. The WebSearch prompt has no blank
  row before "Do you want to proceed?".
- D347-53 slider: folded form ("Speed: ‹ 9 lines per notch ›  (auto is
  1)", two spaces before the note): a click on an arrow or the cell
  either side moves one stop; full form: a click on the track or the
  labels selects the nearest stop. The /diff panel's ✕ takes a click on
  its cell and the cells either side (sxh already did). No scrollbar was
  drawn in the transcript.
- D348-23: Claude Code drops a split report whatever the gap (0.15 s to
  1.5 s), including one cut right after its escape; text typed as
  "1;29M" stays text; an unfinished "\e[<35;6" swallows the next final
  byte ("ab" + "cd" gave "abd"). sxh (Bubble Tea's 50 ms escape timeout)
  typed "29M" into the prompt before the fix.
- D349-11: an outside change between the `@f.txt#L5-6` prompt and an
  Edit of another line is kept by both programs (same prompt and next
  prompt). The resumed-session and formatter-hook variants were not
  reproduced offline.
- D349-16, D349-17: need an editor extension; not observed. sxh checked
  by test.
