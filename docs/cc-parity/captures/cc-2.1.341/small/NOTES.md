# Small terminals: Claude Code 2.1.341 against sxh (TERM-11)

Captured live on 2026-12-11 with tmux (`tmux -S`), under `env -i` with
an isolated HOME and CLAUDE_CONFIG_DIR and the parity stub on 127.0.0.1.
The account was never logged in. Every file holds plain-text rows as
`NN|text`, one block per size (`=== <session> <W>x<H>`). The probe
resized one live session through the sizes in the order listed. Home
paths are scrubbed to `/home/sxh-user1`.

The owner decided on 2026-12-11 to follow Claude Code. sxh's "Terminal
too small" screen (40x12 minimum) is gone.

## Files

| File | What |
|---|---|
| cc-main.txt, cc-main2.txt | Main view after one or two turns, at 100 columns, heights 14 to 1. |
| cc-fresh.txt, cc-fresh2.txt | Fresh session (header, auto mode notice), heights 14 to 1. |
| cc-hdr.txt | Header between 60 and 43 columns (path elision). |
| cc-hub.txt | Agents view with two sessions, heights 11 to 1, then 60/40/30/20 columns. |
| cc-hub-one.txt | Agents view with one session (the explained sections), 100 and 80 columns. |
| cc-perm.txt, cc-perm2.txt, cc-perm40.txt | Bash permission prompt, heights 20 to 2 at 100 columns; 40 and 24 columns. |
| cc-model.txt | /model, heights 16 to 4, and 40 columns. |
| cc-export.txt | /export, heights 12 to 5, and 52/40/30 columns. |
| cc-trust.txt | The startup trust dialog (a folder with one allow rule), 60x12 down to 24x6. |
| sx-*.txt | sxh at the same sizes, after the change. The text differs only where sxh's wording or content differs. |

## What Claude Code does

**No minimum size.** Claude Code never shows a global "too small"
screen. Its bundle has only local size messages:

- the trust dialog at startup: "This terminal (W columns × H rows) is
  too small to show what trusting … turns on";
- "This terminal is too short. Make it taller to choose Yes, or choose
  No." (switch to bypass or auto mode);
- "too small to show the whole request" (computer use);
- "too narrow to show the cloud environment".

**Main view under 12 rows.** The composer block (rule, input, rule,
footer) gets `min(natural, max(H/2 − 1, 0))` rows. It is cut from its
end: first the footer, then the lower rule, the input, and the upper
rule. Nothing else sheds. The spinner and tip rows scroll with the
conversation.

| H | 11 | 10 | 9 | 8 | 7 | 6 | 5 | 4 | 3 | 2 | 1 |
|---|---|---|---|---|---|---|---|---|---|---|---|
| block | 4 | 4 | 3 | 3 | 2 | 2 | 1 | 1 | 0 | 0 | 0 |

**Top-row rule.** When the view follows the bottom and a message is cut
by the top edge down to its last line (its blank row above gone), that
row draws empty. This covers prompts, answers and the auto mode
notice's last line. The header logo has no gap above it, so the rule
does not apply to it. At 2 rows and fewer the result depends on the
resize history.

**Header.**

- There is always an empty row above the logo, and it scrolls with the
  header.
- Under 43 columns each part (version, model, billing, path) takes its
  own lines. They wrap at words, and a word too long fills the line
  ("Code v2" / ".1.341").
- The logo is centred on the text.
- The path is elided to 8 cells less than the text column, keeping
  three folders.
- Under 14 columns there is no header.
- In the wide header the path is elided 4 cells before the edge: it is
  whole at 56 columns and "/…/<user>/…" at 55.

**Footer.** The mode alone, cut at a word: "⏵⏵ auto" at 12 and 13
columns.

**Permission prompt on a short screen.**

- It takes every row.
- The options shrink to `H − 8` rows, one at least.
- "↓" marks the last option shown and "↑" marks the first, when options
  lie beyond them. The selected option keeps "❯".
- The rest (rule, title, command box, question) scrolls to its end,
  with " ↑ N more lines" for what the top edge hides, above the key row.
- At 2 rows: the key row, then " ↑ N more lines".
- Options wrap hard within the row less one cell, and a "· detail"
  wraps with them.
- The key row wraps at words.

**Pickers (/model, /export, /config).**

- They leave the conversation two rows. /resume leaves three, like
  the Ctrl+R picker.
- Their options shrink, with "↓ N more" for /model and /config, or
  arrow marks for /export.
- What still does not fit is cut at the bottom, the key row first.
- Key rows drop "↑/↓ to navigate · " when they do not fit within
  margins on both sides (/export: kept at 53 columns, gone at 52). The
  rest wraps within those margins.
- Text paragraphs wrap at spaces within both margins.
- A detail column wraps hard in its column, two cells short of the
  edge.
- Labels are cut at half the row ("Copy to clip…" at 30 columns).
- /model keeps its ✔ after a cut label.

**Trust dialog at startup.** It renders on the main screen. On a short
screen it shows its end:

- The empty rows between its blocks go ("Accessing workspace:", the
  path and "Quick safety check…" run together). The empty row above the
  options stays.
- The options shrink to `H − 8` (one at least).
- An empty row stays under the key row.
- No "too small" error was seen down to 24x6. The message in the bundle
  ("This terminal (W columns × H rows) is too small to show what
  trusting … turns on") did not appear.

**Agents view.**

- The screen's first row stays empty.
- Under 12 rows the bottom rows (input block, footer) are cut from
  their end.
- A list taller than the screen scrolls to the selected row and the row
  under it.
- With one session (the explained sections), the sections under it give
  way first ("Completed", then "Working"), then the header, down to the
  session row, its empty row and the paragraph. Shorter than that, the
  rows above the session go, then the sections, and the paragraph stays.
- Claude Code's own result here depends on the order of earlier
  resizes. A first shrink from 30 rows gives the rows above. Shrinking
  again after growing can keep the header longer or cut the list
  differently by a row.
- The moved notice wraps within both margins ("… to exit and" / "end
  it" at 100 columns).

## sxh after the change

sxh matches row for row at the sizes above, except where its own
wording differs ("sxh" for "Claude", its own logo and model list). It
also differs where Claude Code's result depends on the resize history:
the agents view with one session at 24 and 16 rows (one row), and any
screen of 2 rows or fewer. sxh's result there is deterministic.
