# The skill_listing attachment row of a transcript (2.1.346)

Probe 2026-12-13, Claude Code 2.1.346. `row.json` is the row of the
session's JSONL file for the first skill listing (the listing text is cut
in the middle for the capture; ids are zeroed).

- Row: `type: "attachment"`, `rendered: [{content: "<system-reminder>\n
  The following skills are available for use with the Skill tool:\n\n…\n
  </system-reminder>"}]`, `renderedRole: "system"`, and the usual row
  fields.
- `attachment`: `{type: "skill_listing", content, skillCount, isInitial,
  names, digests}`. `content` is the listing lines without the heading;
  `names` and `digests` have one entry per skill, in listing order.
- A digest is the first 16 hex digits of SHA-256 over
  `JSON.stringify([name, description])` (2.1.337 `OFt`; a digit after
  twelve digits in a row becomes `g`): `["plain","A plain skill."]` gives
  `67572e5102b16c2b`, as in the row.

sxh: `internal/homestore/transcript.go` skillListingRow and
SkillListingDigest; test `TestSkillListingRowAsClaudeCode`.
