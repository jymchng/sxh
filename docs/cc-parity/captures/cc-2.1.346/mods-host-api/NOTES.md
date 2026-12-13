# `$.prompt.media`, `$.prompt.suggest`, `$.telemetry.*` live

Taken 2026-12-13 with Claude Code 2.1.346, a throw-away HOME, a dummy API
key and a local stub for the API. The mod (`register.ts`) was loaded with
`--plugin-dir` in a headless run (`-p --input-format stream-json`) whose
one user message carries a 75-byte PNG.

`cc-debug-lines.txt` holds the mod's `console.log` lines from the debug
log. The attachment id reads `media_<32 hex>` (the real one is 32
hexadecimal digits).

## Findings

- `prompt.submit`'s `e.attachments` lists the image as
  `{ type: "image", mediaType: "image/png", id: "media_<32 hex>" }`.
- `$.prompt.media({ id })` inside the `prompt.submit` hook answers
  `{ type, mediaType, base64, size }` (no `next` on the last slice).
- An unknown id, or a call after the submission settled, answers
  `{ deny: "no prompt.submit in flight carries an attachment under that id" }`.
- An offset past the end answers
  `{ deny: "offset 999999 is at or past the item's 75 bytes" }`.
- `$.prompt.suggest({ text })` answers `{ isShown: false }` in a headless
  session.
- `$.telemetry.mark({ feature, kind })` and `$.telemetry.mark({ feature })`
  resolve; `$.telemetry.log` resolves for a collector record and for an
  `anthropic` entry.
- A collector record with a bad event name rejects:
  `HooksError: media: telemetry.log: a collector record's event is at most 64 lowercase letters, digits and _, a letter first (host check)`.
- `$.telemetry.log('x')` rejects:
  `HooksError: media: $.telemetry.log takes an entry ({ to?, event, props? } or a collector record)`.

## Read from the bundle, not run

`$.wasm.compile` was not run live. Its texts come from the 2.1.346 bundle:

- `$.wasm.compile takes a literal path, or bytes as an ArrayBuffer or a view of one`
- `$.wasm.compile takes a string literal naming a .wasm file of the plugin's own, so the files a module compiles can be listed, or bytes`
- `$.wasm.compile's path "…" is not relative: spell it from this file ("./engine.wasm")`
- `… does not end in .wasm`; a 64 MiB limit
- `the module declares a shared memory, which no hooks module may hold`
- `<name> does not compile here: await $.wasm.compile(source) answers the module`
  for `new WebAssembly.Module`, `WebAssembly.compile` and
  `WebAssembly.instantiate over anything but a module`
- `WebAssembly.Memory is never shared in a hooks module`
- `WebAssembly does not run here: not on the hosted server, nor in a test file's own hooks`
