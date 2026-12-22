# Damaged images in a Read, a prompt and an MCP result (D354-64)

2026-12-22, Claude Code 2.1.354, offline: `env -i`, a new `HOME` and
`CLAUDE_CONFIG_DIR`, a dummy API key, `ANTHROPIC_BASE_URL` on the parity
stub (`tests/parity/stub`), `HTTPS_PROXY` on a dead port, no login. The
home path is a same-length placeholder. In `requests.txt`, `---` starts a
request (number, HTTP status), `u`/`a`/`s` is the role, `T:` a text, `U:`
a tool call, `R:` a tool result (`R!:` an error).

`make-images.py` makes the test images; `requests.txt` holds the runs:
`r1`-`r3` and `v` the model reads them, `d1`-`d3` they come in the prompt
(`--input-format stream-json`), `t2` their paths are pasted in the
terminal, `u1`, `u2`, `w1` the API answers `Could not process image`.

What counts as damaged, for a PNG: the chunk walk. `IHDR`, `PLTE` and
`IDAT` must be whole with the right CRC, there must be an `IDAT`, and the
walk must reach a chunk of type `IEND` (its CRC is not looked at). Bad
zlib data, too few or too many pixels, an unknown critical chunk, a wrong
CRC of a text chunk and bytes after `IEND` all pass. A width or height of
0 is refused in PNG, JPEG, GIF and WebP. A cut JPEG, GIF or WebP is sent
as it is.

Texts of `Read` (an error result; no image is sent):

- damaged: `Unable to resize image — the file is incomplete, damaged or 0
  pixels wide or high. If it is still being written, read it again later.
  If not, get a new copy.`
- no readable header: `Unable to resize image — image processing is
  unavailable and dimensions could not be read from the file header.
  Please convert the image to PNG, JPEG, GIF, or WebP.`
- over 2000 pixels and undecodable: `Unable to resize image — its pixels
  could not be decoded (the file may be damaged, or use an encoding Claude
  Code cannot read), and at WxHpx it is over the 2000x2000px limit, so it
  cannot be sent. Re-save it as a PNG or JPEG and try again.` A large cut
  JPEG or GIF is decoded as far as it goes and sent smaller.

In a prompt the image is replaced by `[Image could not be processed:
<text>]`, followed by `[Image source: <path>]` (stream-json) or `[Image:
source: <path>]` (a pasted path); the good images beside it are sent. The
terminal shows a row `❯ [Image could not be processed: …]` and
`⎿ [Image #2]` for the good one. An `@` mention of a damaged image is left
out without a word. An MCP tool's image is sent as an image followed by
`[Image: source: <file under tool-results>]`, a damaged one as `[Image
could not be processed: …]` and `[Image source: …]`.

A refusal that does not say which image it is about removes every image;
one with a place (`messages.3.content.…`) that image only. In a later turn
Claude Code writes `(media removed — rejected by API)` for a tool's image,
at times for the wrong one, and leaves a prompt's image out; sxh keeps the
removal by the image's hash.
