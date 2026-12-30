package history

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
)

// ItemCompaction is the conversation item type of a compaction record.
const ItemCompaction conversation.ItemType = "compaction"

// Compaction scopes.
const (
	ScopeAll  = "all"   // everything up to through_seq
	ScopeFrom = "from"  // from a turn to the end ("summarize from here")
	ScopeUpTo = "up_to" // everything before a turn ("summarize up to here")
)

// Compaction is the content of a compaction item. The summary stands in
// for the items with from_seq <= seq <= through_seq when the model context
// is built; the items themselves stay in storage.
type Compaction struct {
	Summary string `json:"summary"`
	// FromSeq is the first replaced sequence (0 or 1 = from the start).
	FromSeq    int64 `json:"from_seq,omitempty"`
	ThroughSeq int64 `json:"through_seq"`
	// TokensBefore/TokensAfter describe the model context before and
	// after the compaction. TokensEstimated tells whether they come from
	// the 4-bytes-per-token estimate (true) or TokensBefore is the
	// provider-reported input size of the last model call (false;
	// TokensAfter is always an estimate until the next model call).
	TokensBefore    int64  `json:"tokens_before"`
	TokensAfter     int64  `json:"tokens_after"`
	TokensEstimated bool   `json:"tokens_estimated"`
	Automatic       bool   `json:"automatic"`
	Scope           string `json:"scope,omitempty"`
	AnchorTurnID    string `json:"anchor_turn_id,omitempty"`
	Instructions    string `json:"instructions,omitempty"`
	Provider        string `json:"provider,omitempty"`
	Model           string `json:"model,omitempty"`
	// Precomputed: the summary was written in the background before it
	// was needed (precomputeCompactionEnabled).
	Precomputed bool `json:"precomputed,omitempty"`
	// Trigger is "idle" for a compaction the daemon ran while the
	// session was idle ("" otherwise), and Notice the line Claude Code
	// shows for it.
	Trigger string `json:"trigger,omitempty"`
	Notice  string `json:"notice,omitempty"`
	// ToolsUsed names the tools called in the compacted part, sorted
	// (Claude Code's tools-used-before-summary); Kept says messages from
	// before the compaction follow it, kept as they were.
	ToolsUsed []string `json:"tools_used,omitempty"`
	// MemoriesChanged lists the memory files the compacted part wrote
	// ("saved <path>" for Write, "updated <path>" for Edit), in order and
	// once each: the record says a durable note exists and where,
	// without copying it (MEM-16).
	MemoriesChanged []string `json:"memories_changed,omitempty"`
	Kept            bool     `json:"kept,omitempty"`
	// PreTokens and PostTokens are Claude Code's coarse counts of the
	// conversation before and after an automatic compaction made for a
	// model call (compact_boundary's pre_tokens and post_tokens): the
	// last response's usage plus a token for four bytes of what came
	// after it, and a token for four bytes of what is left.
	PreTokens  int64 `json:"pre_tokens,omitempty"`
	PostTokens int64 `json:"post_tokens,omitempty"`
	// NoResume: an automatic compaction that ran just before a new
	// prompt (the first model call of a turn): its summary does not
	// tell Claude to carry on without asking, as after a manual
	// /compact (Claude Code 2.1.347, D347-11).
	NoResume bool `json:"no_resume,omitempty"`
	// Refill: the context filled up again within 3 model calls of the
	// turn's previous compaction (Claude Code 2.1.347's rapid refill,
	// S347-02); the next call carries RefillNotice.
	Refill bool `json:"refill,omitempty"`
	// RestoreFiles are the files the session had read, the most recently
	// modified first: the next request attaches some of them again
	// (Claude Code's post-compact file restoration).
	RestoreFiles []string `json:"restore_files,omitempty"`
	// NoteFiles are the files the session had read or changed, the most
	// recent first: since Claude Code 2.1.358 the model is told of each
	// in a note beside the summary and their contents are not attached
	// again (FileNote). A compaction with NoteFiles has no RestoreFiles.
	NoteFiles []string `json:"note_files,omitempty"`
	// TranscriptPath is the session's transcript file when the
	// compaction was made (~/.sxh/projects/<project>/<session>.jsonl,
	// the home store's mirror): the summary message points to it, as
	// Claude Code's does.
	TranscriptPath string `json:"transcript_path,omitempty"`
	// Replaced: a session.compact hook handed up what the transcript
	// becomes (Claude Code's SessionCompacted.messages, D347-47);
	// Messages is that transcript in place of the compacted range: the
	// summary (where the hook kept it), items kept whole, and messages
	// the hook built. What it left out stays out, on resume too.
	Replaced bool                         `json:"replaced,omitempty"`
	Messages []application.CompactMessage `json:"messages,omitempty"`

	// Truncated: the summary request left the starting prompt out
	// (truncatedStart), so the summary does not cover it; the model is
	// told so (summaryTruncated).
	Truncated bool `json:"truncated,omitempty"`

	// first is what the first summary request reads when that is more
	// than what is replaced (compactPlan.first); not stored.
	first []conversation.Item
	// truncateStart leaves the starting prompt out of the summary
	// request (truncatedStart); not stored.
	truncateStart bool
}

// DecodeCompaction reads a compaction item.
func DecodeCompaction(it conversation.Item) (Compaction, error) {
	var c Compaction
	if it.Type != ItemCompaction {
		return c, fmt.Errorf("history: item %s is %s, not a compaction", it.ID, it.Type)
	}
	if err := json.Unmarshal(it.Content, &c); err != nil {
		return c, fmt.Errorf("history: decode compaction %s: %w", it.ID, err)
	}
	return c, nil
}

// NewCompactionItem builds the conversation item for c.
func NewCompactionItem(sessionID, turnID string, c Compaction) (*conversation.Item, error) {
	raw, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	return conversation.New(sessionID, turnID, ItemCompaction, raw)
}

// View applies the compaction records to a session's visible items (in
// sequence order) and returns what the model context is built from: every
// item replaced by a compaction is dropped and the compaction item takes
// the place of the first item it replaced. A later compaction that covers
// an earlier summary replaces that summary too. Items are never modified.
func View(items []conversation.Item) []conversation.Item {
	if !slices.ContainsFunc(items, func(it conversation.Item) bool { return it.Type == ItemCompaction }) {
		// Nothing replaced: the items as they are, in a slice of
		// their own (every model call and preview views the history).
		return append(make([]conversation.Item, 0, len(items)), items...)
	}
	entries := make([]entry, 0, len(items))
	for _, it := range items {
		if it.Type != ItemCompaction {
			entries = append(entries, entry{pos: it.Seq, item: it})
			continue
		}
		c, err := DecodeCompaction(it)
		if err != nil {
			continue
		}
		from := c.FromSeq
		if from <= 0 {
			from = 1
		}
		kept := make([]entry, 0, len(entries)+1)
		var removed map[string]conversation.Item
		if c.Replaced {
			removed = map[string]conversation.Item{}
		}
		inserted := false
		var group []entry
		insert := func() {
			if group == nil {
				group = replacement(it, c, from, removed)
			}
			kept = append(kept, group...)
			inserted = true
		}
		for _, e := range entries {
			if e.pos >= from && e.pos <= c.ThroughSeq {
				if removed != nil {
					removed[e.item.ID] = e.item
				}
				continue
			}
			if !inserted && e.pos > c.ThroughSeq {
				insert()
			}
			kept = append(kept, e)
		}
		if !inserted {
			insert()
		}
		entries = kept
	}
	out := make([]conversation.Item, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.item)
	}
	return out
}

// entry is an item of View at the sequence position it takes.
type entry struct {
	pos  int64
	item conversation.Item
}

// replacement is what a compaction puts in place of its range: the
// compaction item (its summary), or, for a compaction a session.compact
// hook answered (Replaced), the hook's transcript: the summary where it
// kept it, the removed items it kept whole (removed holds them by id),
// and the messages it built, as items of their own.
func replacement(it conversation.Item, c Compaction, from int64, removed map[string]conversation.Item) []entry {
	if !c.Replaced {
		return []entry{{pos: from, item: it}}
	}
	var out []entry
	summary := false
	for i, m := range c.Messages {
		switch {
		case m.Summary:
			summary = true
			out = append(out, entry{pos: from, item: it})
		case len(m.Items) > 0:
			for _, id := range m.Items {
				if k, ok := removed[id]; ok {
					out = append(out, entry{pos: from, item: k})
				}
			}
		default:
			for _, b := range application.CompactMessageItems(it.SessionID, it.TurnID, fmt.Sprintf("%s/%d", it.ID, i), m) {
				b.Seq, b.CreatedAt = it.Seq, it.CreatedAt
				out = append(out, entry{pos: from, item: b})
			}
		}
	}
	if !summary {
		// The compaction item still marks where the compaction is; with
		// no summary it gives the model nothing (MapCompaction).
		out = append([]entry{{pos: from, item: it}}, out...)
	}
	return out
}

// Claude Code 2.1.337's texts around a compaction summary (bundle IGe,
// AZr, qT).
const (
	summaryPreamble   = "This session is being continued from a previous conversation that ran out of context. The summary below covers the earlier portion of the conversation."
	summaryResume     = "Continue the conversation from where it left off without asking the user any further questions. Resume directly \u2014 do not acknowledge the summary, do not recap what was happening, do not preface with \"I'll continue\" or similar. Pick up the last task as if the break never happened."
	summaryTranscript = "\n\nIf you need specific details from before compaction (like exact code snippets, error messages, or content you generated), read the full transcript at: "
	// A summary that does not cover the starting prompt says so; the
	// words in parentheses only with a transcript file (Claude Code
	// 2.1.358, live, probes x1t and kor, parity run autocompact/refused;
	// without them: bundle string).
	summaryTruncated     = "\n\nNote: part of the earlier conversation was too large to include and is NOT covered by this summary"
	summaryTruncatedFull = " (the full transcript mentioned above still has it)"
	summaryTruncatedTail = ". If the task turns out to depend on something from that part, say so plainly rather than guessing at it."
	summaryKept          = "The messages after this summary are the most recent messages from before compaction, kept verbatim. The summary was written without seeing them, so something it says has not happened yet may already have happened in them."
)

// Resumes reports a compaction whose summary tells Claude to pick up
// the last task without asking: since Claude Code 2.1.347 (D347-11;
// live 2.1.351) only an automatic compaction in the middle of a turn,
// not a manual /compact, nor one that runs just before a new prompt
// (the first model call of a turn, or while the session was idle).
func (c Compaction) Resumes() bool {
	return c.Automatic && !c.NoResume && c.Trigger != TriggerIdle
}

// SummaryText is the model-visible text of a compaction, as Claude Code
// words it: the preamble, the tools used before the summary, the summary
// (its <analysis> block dropped, its <summary> tags turned into
// "Summary:"), the transcript file to read for details, the instruction
// to resume, and, when messages from before the compaction follow, the
// note that they do.
func SummaryText(c Compaction) string {
	tools := strings.Join(c.ToolsUsed, ", ")
	t := summaryPreamble + "\n\n<system-reminder>\n<tools-used-before-summary>" + tools + "</tools-used-before-summary>\n</system-reminder>\n" +
		FormatSummary(c.Summary)
	if c.TranscriptPath != "" {
		t += summaryTranscript + c.TranscriptPath
	}
	if c.Truncated {
		t += summaryTruncated
		if c.TranscriptPath != "" {
			t += summaryTruncatedFull
		}
		t += summaryTruncatedTail
	}
	t += "\n"
	if c.Resumes() {
		t += summaryResume
	}
	if c.Kept {
		// A blank line before it: after a /compact, which has no resume
		// sentence, the line end above is half of it (Claude Code
		// 2.1.358, live: auto-compact-kept once).
		if !c.Resumes() {
			t += "\n" + summaryKept
		} else {
			t += "\n\n" + summaryKept
		}
	}
	return t
}

// FormatSummary is Claude Code's YDa: the <analysis> block is dropped,
// the <summary> block becomes "Summary:\n<content>", runs of blank lines
// become one, and the text is trimmed.
func FormatSummary(s string) string {
	s = strings.ReplaceAll(s, "<tools-used-before-summary", "&lt;tools-used-before-summary")
	if a, ok := tagSpan(s, "analysis"); ok {
		if !strings.Contains(s[:a[0]], "<summary>") {
			s = s[:a[0]] + s[a[1]:]
		}
	} else if t := strings.TrimSpace(s); strings.HasPrefix(t, "<analysis>") && strings.HasSuffix(t, "</summary>") {
		if i := strings.Index(s, "<summary>"); i >= 0 {
			s = s[i:]
		}
	}
	if sp, ok := tagSpan(s, "summary"); ok {
		content := s[sp[0]+len("<summary>") : sp[1]-len("</summary>")]
		s = s[:sp[0]] + "Summary:\n" + strings.TrimSpace(content) + s[sp[1]:]
	}
	for strings.Contains(s, "\n\n\n") {
		s = strings.ReplaceAll(s, "\n\n\n", "\n\n")
	}
	return strings.TrimSpace(s)
}

// tagSpan finds the first <tag>...</tag>: its start and end offsets.
func tagSpan(s, tag string) ([2]int, bool) {
	i := strings.Index(s, "<"+tag+">")
	if i < 0 {
		return [2]int{}, false
	}
	j := strings.Index(s[i+len(tag)+2:], "</"+tag+">")
	if j < 0 {
		return [2]int{}, false
	}
	end := i + len(tag) + 2 + j + len(tag) + 3
	return [2]int{i, end}, true
}

// MapCompaction converts a compaction item into the provider message that
// carries its summary (a user message). ok=false skips a malformed item.
// It has the shape of an agent ItemMapper.
func MapCompaction(it conversation.Item) ([]providers.Message, bool) {
	c, err := DecodeCompaction(it)
	if err != nil || strings.TrimSpace(c.Summary) == "" {
		return nil, false
	}
	blocks := []providers.ContentBlock{providers.TextBlock{Text: SummaryText(c)}}
	var notes []providers.ContentBlock
	for _, f := range c.NoteFiles {
		notes = append(notes, providers.TextBlock{Text: "<system-reminder>\n" + FileNote(f) + "\n</system-reminder>"})
	}
	if c.Resumes() {
		// A compaction in the middle of a turn: the notes, then the
		// summary (live, auto-compact-auto).
		blocks = append(notes, blocks...)
	} else {
		// A /compact, or one that runs before a prompt: Claude Code has
		// the notes after the messages it kept. Here they follow the
		// summary, and the request moves them there
		// (internal/runtime/agent afterCompaction).
		blocks = append(blocks, notes...)
	}
	return []providers.Message{{Role: providers.RoleUser, Blocks: blocks}}, true
}

// FileNote is what Claude Code 2.1.358 says, after a compaction, of a
// file the session had read or changed (live, captures/cc-2.1.358/
// automation: a file read, one edited and one written, each of a few
// bytes, get this note and none of them its contents).
func FileNote(path string) string {
	return `Note: the file "` + path + `" was read or changed before this conversation was summarized. Its contents are not included here; use the Read tool if you need them.`
}

// SummaryTokens estimates the tokens the compaction summaries occupy in a
// view.
func SummaryTokens(view []conversation.Item) int64 {
	var n int64
	for _, it := range view {
		if it.Type != ItemCompaction {
			continue
		}
		if c, err := DecodeCompaction(it); err == nil {
			n += EstimateText(SummaryText(c)) + perMessageOverhead
		}
	}
	return n
}

// LatestCompaction returns the newest compaction in items.
func LatestCompaction(items []conversation.Item) (Compaction, conversation.Item, bool) {
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Type == ItemCompaction {
			if c, err := DecodeCompaction(items[i]); err == nil {
				return c, items[i], true
			}
		}
	}
	return Compaction{}, conversation.Item{}, false
}

// Range selects the items a compaction with the given bounds replaces out
// of a view (compaction entries inside the range are included, so their
// summaries are folded into the new one).
func Range(view []conversation.Item, fromSeq, throughSeq int64) []conversation.Item {
	if fromSeq <= 0 {
		fromSeq = 1
	}
	var out []conversation.Item
	for _, it := range view {
		pos := it.Seq
		if it.Type == ItemCompaction {
			if c, err := DecodeCompaction(it); err == nil {
				pos = c.FromSeq
				if pos <= 0 {
					pos = 1
				}
			}
		}
		if pos >= fromSeq && pos <= throughSeq {
			out = append(out, it)
		}
	}
	return out
}
