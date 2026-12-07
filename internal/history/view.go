package history

import (
	"encoding/json"
	"fmt"
	"strings"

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
	type entry struct {
		pos  int64
		item conversation.Item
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
		inserted := false
		for _, e := range entries {
			if e.pos >= from && e.pos <= c.ThroughSeq {
				continue
			}
			if !inserted && e.pos > c.ThroughSeq {
				kept = append(kept, entry{pos: from, item: it})
				inserted = true
			}
			kept = append(kept, e)
		}
		if !inserted {
			kept = append(kept, entry{pos: from, item: it})
		}
		entries = kept
	}
	out := make([]conversation.Item, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.item)
	}
	return out
}

// summaryPreamble introduces a compaction summary to the model.
const summaryPreamble = "This part of the conversation was compacted to save context. " +
	"Summary of what happened in it:\n\n"

// SummaryText is the model-visible text of a compaction.
func SummaryText(c Compaction) string {
	return summaryPreamble + strings.TrimSpace(c.Summary)
}

// MapCompaction converts a compaction item into the provider message that
// carries its summary (a user message). ok=false skips a malformed item.
// It has the shape of an agent ItemMapper.
func MapCompaction(it conversation.Item) ([]providers.Message, bool) {
	c, err := DecodeCompaction(it)
	if err != nil || strings.TrimSpace(c.Summary) == "" {
		return nil, false
	}
	return []providers.Message{{
		Role:   providers.RoleUser,
		Blocks: []providers.ContentBlock{providers.TextBlock{Text: SummaryText(c)}},
	}}, true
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
