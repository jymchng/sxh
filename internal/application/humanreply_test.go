package application

import (
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// Claude Code 2.1.358 (live, 2026-12-30): a prompt typed after a turn
// that was stopped before its answer joins that turn's prompt in one
// message with one note; the summary request of a compaction has none.
func TestHumanRepliesOfStoppedTurnsAndSummaries(t *testing.T) {
	user := func(texts ...string) providers.Message {
		m := providers.Message{Role: providers.RoleUser}
		for _, s := range texts {
			m.Blocks = append(m.Blocks, providers.TextBlock{Text: s})
		}
		return m
	}
	said := func(s string) providers.Message {
		return providers.Message{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{providers.TextBlock{Text: s}}}
	}
	msgs := []providers.Message{user("one"), said("Done one."), user("two"), said("Done two."), user("three")}
	alone := humanReplies(msgs, false)
	if len(alone) != 2 || alone[0].ID == alone[1].ID {
		t.Fatalf("three prompts: %+v", alone)
	}
	msgs[4] = user("three", "[Request interrupted by user]", "four")
	joined := humanReplies(msgs, false)
	if len(joined) != 2 || joined[0] != alone[0] || joined[1].ID == alone[1].ID {
		t.Fatalf("after a stopped turn: %+v, alone %+v", joined, alone)
	}
	msgs = append(msgs, said("Done four."), user("five"))
	if got := humanReplies(msgs, false); len(got) != 3 || got[1] != joined[1] {
		t.Fatalf("the prompt after: %+v", got)
	}
	// A turn stopped while it answered: the next prompt answers nothing.
	stopped := []providers.Message{user("one"), said("Done"), user("[Request interrupted by user]", "two")}
	if got := humanReplies(stopped, false); len(got) != 0 {
		t.Fatalf("after a stopped answer: %+v", got)
	}
	if got := humanReplies(msgs, true); got != nil {
		t.Fatalf("a summary request: %+v", got)
	}
}
