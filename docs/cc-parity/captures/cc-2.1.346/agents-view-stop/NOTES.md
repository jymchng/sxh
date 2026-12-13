# `/stop` in the agents view (D345-17), Claude Code 2.1.346

Live probe, 2026-12-13, `claude agents`, 120x40.

- Typing `/sto`, `/stop` shows no slash menu (`typed-sto-menu.txt`, `typed-stop-menu.txt`).
- Enter: no session starts; the draft `/stop` stays in the input and the footer row
  under the input reads, in grey 246 (`38;5;246`), until the next key (still there after 10 s):
  `/stop isn't available in agent view. Open a session and run it there`
  (`stop-enter.txt`, `stop-enter.ansi`).
- `/compact` is listed in the menu (`command · Free up context …`) and Enter gives the
  same sentence with its name (`other-compact.txt`). `/model` opens its dialog
  (`other-model.txt`). An unknown `/bogusxyz` starts a session with that text
  (`other-bogusxyz.txt`).
