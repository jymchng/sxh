package agent

// Benchmark of the per-turn history rebuild (OWN-070,
// docs/perf/research/daemon.md): every turn start maps the whole visible
// history onto provider messages. Runs only with -bench:
//
//	go test ./internal/runtime/agent -run '^$' -bench HistoryToMessages -benchmem

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/conversation"
)

// benchHistory builds rounds of user message, assistant text, three tool
// calls and their results (outBytes of output each): 8 items a round.
func benchHistory(b *testing.B, rounds, outBytes int) []conversation.Item {
	b.Helper()
	out := strings.Repeat("0123456789abcdef perf line\n", outBytes/27+1)[:outBytes]
	outJSON, _ := json.Marshal(out)
	var items []conversation.Item
	add := func(it *conversation.Item, err error) {
		if err != nil {
			b.Fatal(err)
		}
		items = append(items, *it)
	}
	for r := 0; r < rounds; r++ {
		add(conversation.NewUserMessage("ses", "trn", fmt.Sprintf("perf turn %d: please do the work", r)))
		add(conversation.NewAssistantMessage("ses", "trn", "I will read the file."))
		for c := 0; c < 3; c++ {
			id := fmt.Sprintf("call_%d_%d", r, c)
			add(conversation.NewToolCall("ses", "trn", id, "Read", json.RawMessage(`{"file_path":"/ws/big.txt"}`)))
		}
		for c := 0; c < 3; c++ {
			id := fmt.Sprintf("call_%d_%d", r, c)
			add(conversation.NewToolResult("ses", "trn", id, outJSON, false))
		}
	}
	return items
}

func BenchmarkHistoryToMessages(b *testing.B) {
	for _, rounds := range []int{100, 500, 2000} {
		items := benchHistory(b, rounds, 2000)
		b.Run(fmt.Sprintf("items=%d", len(items)), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if msgs := HistoryToMessages(items); len(msgs) == 0 {
					b.Fatal("no messages")
				}
			}
		})
	}
}
