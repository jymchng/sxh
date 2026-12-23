# Image thumbnails (2.1.354)

Made 2026-12-22 and 23 for OWN-112, offline: `env -i`, a new `HOME` and
`CLAUDE_CONFIG_DIR`, a dummy key, `ANTHROPIC_BASE_URL` on the parity stub
(`tests/parity/stub`), `HTTPS_PROXY` on a dead port, no login. The user
name is replaced by one of the same length.

The runs used a private terminal (a pty that answers XTVERSION, the cell
size and the other queries as told) and `ANTHROPIC_BASE_URL`, which makes
it a third-party endpoint.

- **In iTerm2 no thumbnail was ever drawn.** With XTVERSION
  `iTerm2 3.7.9` the debug log says `itermImages=yes (probe: XTVERSION
  iTerm2 3.7.9)`, but no image is written, whatever environment was
  tried (`CLAUDE_CODE_IMAGE_THUMBNAILS=1`,
  `_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL=1`, the renderer switches).
- With a kitty XTVERSION and `CLAUDE_CODE_IMAGE_THUMBNAILS=1` they are
  drawn, also on this endpoint; without the variable not. All sizes and
  the layout below are from those runs.
- `sizes.txt`: width and height in pixels, whether the first-party
  assumption was set, and the cells the picture was given (first the box
  above the prompt while the image is attached, then the transcript).
  Cells of 8 by 16 (32 columns for 1600x800) or 8 by 17 (34), depending
  on whether the reply to `CSI 16 t` came before.
- `wide-picture.txt`: a 3000 by 300 picture (cells of the picture drawn
  as P) and the sizes over time: 37 by 2, after a click 116 by 5, after
  another 37 by 2.

The box is two columns in, in the subtle colour, under each
`[Image #N]` row, and under `Read 1 file` for an image a Read loaded. The
picture takes at most 8 rows and a third of the columns left of 8, never
more than its own size; large, the screen's rows less 12 and the columns
less 4.

The preview stands right after a paste, two columns from the right and a
blank row above the row over the prompt, at most (columns - 6)/3 wide; the
first text typed takes it away. Moving the caret back was not measured.

The iTerm2 sequence is read in the readable bundle of 2.1.337:
`ESC ] 1337 ; File = inline=1 ; size ; width ; height ;
preserveAspectRatio=1 ; doNotMoveCursor=1 : <base64 PNG> BEL`.
