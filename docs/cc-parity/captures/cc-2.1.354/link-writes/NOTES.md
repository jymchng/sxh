# Writes through a link that leads out, with `Bash` allowed (OWN-112, 2026-12-22)

Made as in [../sandbox-allow-deny](../sandbox-allow-deny/NOTES.md); `-p`
without a permission prompt tool.

- `ln1` to `ln3`: with the sandbox, with `sandbox.filesystem.ask` on the
  target, and without a sandbox. Reads through the link (`cat lnk/x`,
  `ls lnk`, `cat < lnk/x`) run; writes are refused, compounds that hold one
  too. (The earlier note in ../sandbox-ask/p5.txt had read this as a refusal
  of the read.)
- `lk1`, `lk2`: which words beside the write change that. Refused beside
  `$HOME`, `$((1+1))`, an assignment, `&`, in `if`, `for` and `while`. It
  runs where the path itself holds a variable the command sets or `$PWD`,
  beside `$(…)`, backquotes, `${…}` and `$?`, in `( )` and `{ }`, in
  `bash -c`, a brace expansion or a here-document, and after `cd`. In lk1
  the lines from the first `cd sub` on run in another folder and show
  nothing; lk2 repeats them.
