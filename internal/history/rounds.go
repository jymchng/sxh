package history

import (
	"encoding/json"

	"github.com/sxh-io/sxh/internal/domain/conversation"
)

// Rounds of a conversation, as Claude Code 2.1.337 cuts it for a
// compaction (bundle zne, W4o): a new round starts at every model
// response (one assistant message: its text and its tool calls); the
// user messages, tool results and context that follow a response join
// its round, and what comes before the first response is round 0. A
// round therefore never separates a tool call from its result, nor a
// response from its reasoning.
//
// A compaction keeps the last round verbatim and summarizes the rounds
// before it; a reactive compaction (prompt too long) keeps as many of
// the newest rounds as the summary request needs to fit.

// Rounds splits view items into rounds.
func Rounds(view []conversation.Item) [][]conversation.Item {
	var (
		out     [][]conversation.Item
		cur     []conversation.Item
		resp    string // response id of the current round ("" = none yet)
		inReply bool   // the last item was a part of a response
	)
	for _, it := range view {
		id, isResp := responseOf(it)
		if !isResp {
			inReply = false
			cur = append(cur, it)
			continue
		}
		if !inReply || (id != resp && id != "" && resp != "") {
			// A new response: a new round (the first one closes round 0).
			if len(cur) > 0 {
				out = append(out, cur)
				cur = nil
			}
			resp = id
		} else if resp == "" {
			resp = id
		}
		cur = append(cur, it)
		inReply = true
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

// responseOf reports whether an item is a part of a model response, and
// the response's id: an assistant message is its own response, a tool
// call names its response ("" for older rows: the response it follows),
// reasoning belongs to the response it comes with.
func responseOf(it conversation.Item) (string, bool) {
	switch it.Type {
	case conversation.Reasoning:
		return "", true
	case conversation.AssistantMessage:
		return it.ID, true
	case conversation.ToolCall:
		var c struct {
			ResponseID string `json:"response_id"`
		}
		_ = json.Unmarshal(it.Content, &c)
		return c.ResponseID, true
	}
	return "", false
}

// lastSeq is the sequence of the last stored item of a round (0 when the
// round holds only compaction entries).
func lastSeq(round []conversation.Item) int64 {
	var s int64
	for _, it := range round {
		if it.Type == ItemCompaction {
			if c, err := DecodeCompaction(it); err == nil && c.ThroughSeq > s {
				s = c.ThroughSeq
			}
			continue
		}
		if it.Seq > s {
			s = it.Seq
		}
	}
	return s
}

// flatten joins rounds.
func flatten(rounds [][]conversation.Item) []conversation.Item {
	var out []conversation.Item
	for _, r := range rounds {
		out = append(out, r...)
	}
	return out
}

// keepFor is Claude Code's aNt: the number of rounds, counted back from
// round n-1, whose sizes add up to need. Keeping nearly all of them
// keeps half instead (at least one).
func keepFor(sizes []int64, n int, need int64) int {
	var sum int64
	k := 0
	for i := n - 1; i >= 0; i-- {
		sum += sizes[i]
		k++
		if sum >= need {
			break
		}
	}
	if k >= n-1 {
		if h := n / 2; h > 1 {
			return h
		}
		return 1
	}
	return k
}
