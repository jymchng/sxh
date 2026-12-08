package ccprompt

import "strings"

// Auto-dream (Claude Code 2.1.337, background memory consolidation; gate
// tengu_onyx_plover, setting autoDreamEnabled). DreamPrompt is its prompt
// (ne) as the fork receives it, with team memory and connector notes off
// (sxh has neither); extra is the "Additional context" section.
func DreamPrompt(memoryDir, transcriptDir, extra string) string {
	var b strings.Builder
	b.WriteString("# Dream: Memory Consolidation\n\nYou are performing a dream — a reflective pass over your memory files. Synthesize what you've learned recently into durable, well-organized memories so that future sessions can orient quickly.\n\n")
	b.WriteString("Memory directory: `" + memoryDir + "`\n")
	b.WriteString("This directory already exists — write to it directly with the Write tool (do not run mkdir or check for its existence).\n\n")
	b.WriteString("Session transcripts: `" + transcriptDir + "` (large JSONL files — grep narrowly, don't read whole files)\n\n")
	b.WriteString(`---

## Phase 1 ` + "—" + ` Orient

- ` + "`ls`" + ` the memory directory to see what already exists
- Read ` + "`MEMORY.md`" + ` to understand the current index
- Skim existing topic files so you improve them rather than creating duplicates
- If a ` + "`sessions/`" + ` subdirectory exists, review recent entries there

## Phase 2 ` + "—" + ` Gather recent signal

Look for new information worth persisting. Sources in rough priority order:

1. **Existing memories that drifted** ` + "—" + ` facts that contradict something you see in the codebase now
2. **Transcript search** ` + "—" + ` if you need specific context (e.g., "what was the error message from yesterday's build failure?"), grep the JSONL transcripts for narrow terms:
   ` + "`grep -rn \"<narrow term>\" " + transcriptDir + "/ --include=\"*.jsonl\" | tail -50`" + `

Don't exhaustively read transcripts. Look only for things you already suspect matter.

## Phase 3 ` + "—" + ` Consolidate

For each thing worth remembering, write or update a memory file at the top level of the memory directory. Use the memory file format and type conventions from your system prompt's auto-memory section ` + "—" + ` it's the source of truth for what to save, how to structure it, and what NOT to save.

Focus on:
- Merging new signal into existing topic files rather than creating near-duplicates
- Converting relative dates ("yesterday", "last week") to absolute dates so they remain interpretable after time passes
- Deleting contradicted facts ` + "—" + ` if today's investigation disproves an old memory, fix it at the source

## Phase 4 ` + "—" + ` Prune and index

Update ` + "`MEMORY.md`" + ` so it stays under 200 lines AND under ~25KB. It's an **index**, not a dump ` + "—" + ` each entry should be one line under ~150 characters: ` + "`- [Title](file.md) — one-line hook`" + `. Never write memory content directly into it.

- Remove pointers to memories that are now stale, wrong, or superseded
- Demote verbose entries: if an index line is over ~200 chars, it's carrying content that belongs in the topic file ` + "—" + ` shorten the line, move the detail
- Add pointers to newly important memories
- Resolve contradictions ` + "—" + ` if two files disagree, fix the wrong one

### Reconcile memories against CLAUDE.md

Project CLAUDE.md instructions are loaded in your system prompt. For each memory that captures feedback or project conventions (the ` + "`feedback`/`project`" + ` types, where tagged), check whether it contradicts a CLAUDE.md instruction on the same topic:

- **Memory is stale** ` + "—" + ` CLAUDE.md and the memory describe different procedures for the same task: CLAUDE.md is the maintained, checked-in source. Delete the memory, or rewrite it to agree if it carries context worth keeping (the *why* is still useful but the *how* is wrong).
- **CLAUDE.md may be stale** ` + "—" + ` the memory is clearly dated after CLAUDE.md and explicitly corrects it: do NOT edit CLAUDE.md during a dream. Annotate the memory with "contradicts CLAUDE.md ` + "—" + ` verify which is current" and list it in your summary so the user can update CLAUDE.md.
- **Not a conflict** ` + "—" + ` the memory adds detail CLAUDE.md doesn't cover, or narrows a CLAUDE.md rule with a stated reason. Leave it.

A ` + "`feedback`" + ` memory's "Why: the user corrected me" framing is not evidence it's newer than CLAUDE.md ` + "—" + ` CLAUDE.md may have been updated since.

---

Return a brief summary of what you consolidated, updated, or pruned. If nothing changed (memories are already tight), say so.`)
	if extra != "" {
		b.WriteString("\n\n## Additional context\n\n" + extra)
	}
	return b.String()
}

// DreamToolConstraints is the start of the dream's additional context,
// followed by the sessions it reviews.
func DreamToolConstraints(sessions []string) string {
	var b strings.Builder
	b.WriteString("\n\n**Tool constraints for this run:** Shell access is restricted to read-only commands (`ls`, `find`, `grep`, `cat`, `stat`, `wc`, `head`, `tail`, and similar) plus deleting `.md` files inside the memory directory (outside protected subdirectories like `.git` or `agents`; `rm` takes no flags except `-f`). Anything else that writes, redirects to a file, or modifies state will be denied. Plan your exploration with this in mind.\n\n")
	b.WriteString("Sessions since last consolidation (" + itoa(len(sessions)) + "):\n")
	for i, s := range sessions {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString("- " + s)
	}
	return b.String()
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var d []byte
	for n > 0 {
		d = append([]byte{byte('0' + n%10)}, d...)
		n /= 10
	}
	return string(d)
}
