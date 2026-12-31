# The rows of 480 Markdown snippets (Claude Code 2.1.358, OWN-139)

Made 2026-12-31 with the parity harness (recording stub, no network, a new
home a run), in tmux at 100x70 without hyperlinks; the snippets `osc_*`
(`"links": true`) with `FORCE_HYPERLINK=1`.

The recording is the test fixture itself, so that it cannot go stale:
`internal/tui/transcript/testdata/md358.json`, one entry a snippet: `src`
(the answer's text) and `rows` (the screen's rows of that answer, colours
removed). `TestMarkdownRows358` renders each `src` and compares; the few
snippets it leaves out are named there with the reason.

To record again, or to add snippets (edit the generator):

    python3 scripts/parity/gen-oddmd.py <folder>            # the scenario
    parity-run -cc <claude 2.1.358> -sxh <sxh> -scenarios <folder> -out <runs> ...
    python3 scripts/parity/gen-oddmd.py x <runs>            # into the fixture

What was learned is in `docs/cc-parity/knowledge/14-tui.md`, "TUI:
Markdown rows (2.1.358, OWN-139)".
