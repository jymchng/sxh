# Switching Auto-memory in an open conversation (02:44)

A terminal session in auto mode (the parity home's default). `/memory`,
Up, Enter switches the first row, "Auto-memory on/off"; it writes
`autoMemoryEnabled` to the user settings.

- `1-first-message.json`: the first prompt. The system prompt holds the
  `# Memory` section.
- `2-after-off.json`: the next prompt after switching off. The system
  prompt still holds `# Memory` (it is not rebuilt), and a `system`
  message follows the user message: "Auto-memory was turned off, so the
  instructions in your system prompt to save memories no longer apply.
  Saved memories are kept: if the user asks, look them up, edit them or
  delete them."
- `3-after-on.json`: the next prompt after switching on again. The off
  message stays where it was; a new `system` message after the new user
  message says "Auto-memory was turned back on, so the instructions in
  your system prompt to save memories apply again to what comes from here
  on. Do not save what was said while it was off unless the user asks."
- `started-off-then-on.json`: a session started with
  `{"autoMemoryEnabled": false}` and switched on after its first prompt:
  no notice, and the system prompt has no `# Memory` section before or
  after.
- These requests also show the auto-mode `safeguards` field and the
  `afk-mode-2026-01-31` beta (OWN-030).
