# Mods' floating boxes over queued messages (2.1.341 and 2.1.346)

Probed 2026-12-13 for diff row D346-32 (changelog 2.1.346: "Fixed mods'
floating boxes covering warnings and queued messages"). tmux 100 columns,
14 rows (toast) and 18 rows (float); a stub API keeps the turn running
while messages are queued. The scratch path reads `/tmp/xxxxxxxxxx`.

## The floating Box of a `BesidePrompt` cell (`float-*`)

Probe: `float-probe-register.tsx`, a cell `[fp]` with a Box
`position="absolute" anchor="above" bottom={0} right={0}` 34 columns by 5
rows. Props read `floatRows=6 floatColumns=40`.

- 2.1.341 (`float-queued-2.1.341.txt`, `float-queued2-2.1.341.txt`): the
  box paints over the queued message's text
  (`❯ queued message … box of the f│FLOAT rows=6 cols=40 │`).
- 2.1.346 (`float-queued-2.1.346.txt`): the box is cut at the rows of the
  queued message: its top border and first row are not drawn there, the
  message shows whole. The `⎿  Queued · ctrl+x ctrl+s to send now` row and
  the spinner row are still painted over.
- 2.1.346, message no longer queued (`float-sent-2.1.346.txt`): the box
  paints over transcript rows as before.
- The cell stands at the right end of the footer row; the prompt's two
  rules give up the cell's width plus one column (95 of 100).

No warning row was produced in this probe; the warnings half is from the
changelog only.

## The toast box (`toast-*`)

Probe: `toast-probe-register.ts`, a 60-word toast with `timeoutMs: 60000`.

- The same in both versions: the box is at the top right, at most 44
  columns wide (40 of text), three lines of text at most; the third line
  takes the rest with two blanks at the join and ends in `…`.
- The toast box covers a queued message that reaches the top rows in
  both versions (`…run under the bo│ word12 …`): the 2.1.346 fix is about
  the `BesidePrompt` float, not the toast.
