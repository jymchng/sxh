# "Notes on permission rules in this file" (D354-73, OWN-112, 2026-12-22)

Made as in [../sandbox-allow-deny](../sandbox-allow-deny/NOTES.md), in
bypassPermissions. Each call writes a settings file with one rule.

- `nt1`, `nt3` to `nt7`: which rules get a note. `nt2`: which files, and
  that only rules the write adds are named (deny, then ask, then allow).
  In nt3 the lines after `Write(*)` was denied show nothing; nt4 repeats them.
- `pf1`, `pf2`: `*` in the prefix of a `:*` rule is no wildcard.
