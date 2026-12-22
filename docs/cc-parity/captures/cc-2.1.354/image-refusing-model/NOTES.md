# A model that takes no images (D354-63)

2026-12-22, Claude Code 2.1.354, offline: `env -i`, a new `HOME` and
`CLAUDE_CONFIG_DIR`, a dummy API key, `ANTHROPIC_BASE_URL` on the parity
stub (`tests/parity/stub`), `HTTPS_PROXY` on a dead port, no login. The
home path is a same-length placeholder. In `requests.txt`, `---` starts a
request (number, HTTP status), `u`/`a`/`s` is the role, `T:` a text, `U:`
a tool call, `R:` a tool result (`R!:` an error).

The stub answers a request with an image with HTTP 400 `claude-opus-5-5
does not support image input.`

- Only a message that is exactly `<model> does not support image input.` or
  `<model> does not support images.` (the model may be quoted) counts;
  other wordings end the turn as any 400 does (`m*`).
- The request is made again without images. A tool's image becomes `[Image
  removed: this model does not accept images, so reading it again, or any
  other image or screenshot, shows this same note. Tell the user that you
  cannot see it. …]`, a prompt's the same text in a `<system-reminder>`.
- One notice a turn: `API Error: This model can’t read images. Switch
  models to use them.` (stream-json: `error` `invalid_request`,
  `api_error` `media_removed`, `api_error_params` `{media: image,
  media_reason: unsupported_by_model}`, and `images_left_out_for` on it and
  on the replies).
- Later turns and images leave them out at once. So does `/compact`, also
  when the compaction's own request is the refused one (`n4`; no notice).
  After the compaction it is forgotten.
- On another model a prompt's images are sent again; a tool's image no
  model saw becomes `[Image removed: the model in use at the time did not
  accept images. To see it, call the tool again, or ask the user to send it
  again.]`.
