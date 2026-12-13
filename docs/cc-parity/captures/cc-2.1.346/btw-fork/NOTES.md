# `/btw` fork with `f` (D346-26), Claude Code 2.1.346

Live probe, 2026-12-13. Turn "cap-quick go please" → "Quick answer.", then
`/btw btwq what is the answer`, answer shown (`btw-answered.txt`), `f`.

- Screen (`after-f.txt`): `❯ /btw btwq what is the answer` / `⎿  ⑂ forked btwq-what-is (xxxx)`,
  later `● Agent "btwq what is the answer" finished · 2s`.
- The fork's first request (`fork-first-request-tail.json`, the messages after the
  parent's history) has the question **once**:
  1. user: `<fork-boilerplate>…</fork-boilerplate>\n\nYour directive: btwq what is the answer`
  2. assistant: the side answer
  3. user: `<system-reminder>\nPick up from the /btw answer above rather than answering again. Finish it if it was cut off, and check or do what it couldn't. If nothing is left, say so. The main session hasn't seen that answer, so include its gist.\n</system-reminder>`
- 2.1.337 code passed `extraMessages: [user(question), assistant(answer)]` and the
  question again as the directive (asked twice). The "Pick up from the /btw answer"
  string is new in 2.1.346 (absent from 2.1.337–2.1.341 extracts).
- The side-question request itself is unchanged (`btw-request-tail.json`).
- The main session then sees the local-command record and the task notification
  (`main-after-fork-tail.json`).
