package runtime

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/actor/mailbox"
	"github.com/sxh-io/sxh/internal/actor/message"
)

type benchMsg struct{ N int }

func (benchMsg) Type() string { return "bench" }

type benchActor struct{ seq int }

func (b *benchActor) Receive(ctx context.Context, msg message.Message) error {
	if req, ok := msg.(*message.Request); ok {
		req.Respond(message.OK(b.seq))
	}
	return nil
}

func BenchmarkTellThroughput(b *testing.B) {
	e := NewEngine()
	defer e.Shutdown(context.Background())
	ref, _ := e.Spawn("bench", "k", func() (Actor, error) { return &benchActor{}, nil },
		WithMailbox(1<<20, 0))
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ref.Tell(ctx, benchMsg{N: i})
	}
}

func BenchmarkAskLatency(b *testing.B) {
	e := NewEngine()
	defer e.Shutdown(context.Background())
	ref, _ := e.Spawn("bench", "k", func() (Actor, error) { return &benchActor{}, nil })
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ref.Ask(ctx, benchMsg{N: i}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMailboxEnqueue(b *testing.B) {
	m := mailbox.New(1<<20, mailbox.PolicyBlock, nil)
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = m.Enqueue(ctx, benchMsg{N: i})
	}
}

func BenchmarkSpawnStop(b *testing.B) {
	e := NewEngine()
	defer e.Shutdown(context.Background())
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ref, err := e.Spawn(fmt.Sprintf("b-%d", i), "k", func() (Actor, error) { return &benchActor{}, nil })
		if err != nil {
			b.Fatal(err)
		}
		stopCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		_ = ref.Stop(stopCtx)
		cancel()
	}
}

func BenchmarkConcurrentTell(b *testing.B) {
	e := NewEngine()
	defer e.Shutdown(context.Background())
	ref, _ := e.Spawn("bench", "k", func() (Actor, error) { return &benchActor{}, nil },
		WithMailbox(1<<20, 0))
	b.RunParallel(func(pb *testing.PB) {
		ctx := context.Background()
		i := 0
		for pb.Next() {
			_ = ref.Tell(ctx, benchMsg{N: i})
			i++
		}
	})
}
