package providers

import (
	"sort"
	"strings"
)

// orderNotes puts what follows tool results in the order Claude Code
// 2.1.354 has it (live, captures cc-2.1.354/told/agent-messages): the
// listing of agent types, a subagent's notice of the permission mode, then what came while the model worked (hook
// notes, messages of agents, task notifications), then the note that the
// user has not heard from the model, then the tokens left. The history
// keeps them in the order they were stored. msgs is not modified.
func orderNotes(msgs []Message) []Message {
	var out []Message
	for i := 0; i < len(msgs); i++ {
		if out != nil {
			out = append(out, msgs[i])
		}
		if msgs[i].Role != RoleTool {
			continue
		}
		j, ranks := i+1, []int(nil)
		// again: everything is told again here, the environment
		// included, which happens after a compaction in the middle of
		// a turn. The tokens left, told with the tool result before the
		// compaction, then stand first (Claude Code 2.1.358, live,
		// claude-sonnet-4-6, parity run autocompact/kept).
		again := false
		for k := j; k < len(msgs) && (msgs[k].Role == RoleSystem || msgs[k].Role == RoleUser && allReminders(msgs[k].Blocks)); k++ {
			for _, b := range msgs[k].Blocks {
				if tb, ok := b.(TextBlock); ok && strings.HasPrefix(strings.TrimPrefix(tb.Text, reminderHead), "# Environment\n") {
					again = true
				}
			}
		}
		noteRank := func(b ContentBlock) int {
			if r := noteRank(b); r != 2 || !again {
				return r
			}
			return -3
		}
		for ; j < len(msgs) && (msgs[j].Role == RoleSystem || msgs[j].Role == RoleUser && allReminders(msgs[j].Blocks)); j++ {
			for _, b := range msgs[j].Blocks {
				ranks = append(ranks, noteRank(b))
			}
		}
		if sort.IntsAreSorted(ranks) {
			continue
		}
		var notes []Message
		for _, m := range msgs[i+1 : j] {
			for _, b := range m.Blocks {
				n := m
				n.Blocks = []ContentBlock{b}
				notes = append(notes, n)
			}
		}
		sort.SliceStable(notes, func(a, b int) bool { return noteRank(notes[a].Blocks[0]) < noteRank(notes[b].Blocks[0]) })
		if out == nil {
			out = append(make([]Message, 0, len(msgs)+len(notes)), msgs[:i+1]...)
		}
		for k, n := range notes {
			if last := len(out) - 1; k > 0 && out[last].Role == n.Role {
				out[last].Blocks = append(out[last].Blocks, n.Blocks...)
				continue
			}
			out = append(out, n)
		}
		i = j - 1
	}
	if out == nil {
		return msgs
	}
	return out
}

func noteRank(b ContentBlock) int {
	tb, _ := b.(TextBlock)
	text := strings.TrimPrefix(tb.Text, reminderHead)
	switch {
	case tb.Apart:
		return 3 // sent with one request only, after everything else
	case strings.HasPrefix(text, "<total_tokens>"):
		return 2
	case strings.HasPrefix(text, "The user hasn't heard from you in a while."):
		return 1
	case strings.HasPrefix(text, "Available agent types for the Agent tool:"),
		// The listings announced again after a compaction in the middle
		// of a turn keep their order, the deferred tools before the
		// agent types (Claude Code 2.1.358, live: auto-compact-auto).
		strings.HasPrefix(text, "The following deferred tools are now available via ToolSearch."):
		return -2
	case strings.HasPrefix(text, "While auto mode is active:"), strings.HasPrefix(text, "While bypass permissions mode is active:"),
		strings.HasPrefix(text, "## Auto Mode Active"):
		return -1 // a subagent's, with its first tool results
	}
	return 0
}
