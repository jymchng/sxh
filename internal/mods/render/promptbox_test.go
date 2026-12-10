package render_test

import (
	"context"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
)

// TestPromptBoxShownToReaders: Claude Code 2.1.341 shows the prompt box
// only to a plugin that called $.prompt.read (live): before that, fill
// answers text "" and the first paint is not painted; after it, the
// client's box comes back as it is (MOD-140).
func TestPromptBoxShownToReaders(t *testing.T) {
	src := `export const register = (on) => {
  on('command.run', async ($, e, next) => {
    const out = []
    out.push(await $.prompt.fill({ text: 'x', mode: 'append' }))
    out.push(await $.prompt.paint({ text: 'draft', decorations: [] }))
    out.push(await $.prompt.read())
    out.push(await $.prompt.fill({ text: 'x', mode: 'append' }))
    out.push(await $.prompt.paint({ text: 'draft', decorations: [] }))
    return { text: JSON.stringify(out) }
  })
}`
	s, h, em := open(t, writeMod(t, "box", src))
	ctx := context.Background()
	done := make(chan string, 1)
	go func() {
		v, _ := h.Dispatch(ctx, host.Event{Name: "command.run", Input: jsrt.NewObject("command", "box", "args", "")})
		done <- jsrt.StringField(v, "text")
	}()
	answers := map[string]host.Value{
		"prompt.fill":  jsrt.NewObject("isFilled", true, "text", "draftx", "cursor", float64(6)),
		"prompt.paint": jsrt.NewObject("isPainted", true),
		"prompt.read":  jsrt.NewObject("text", "draft", "cursor", float64(5)),
	}
	seen := 0
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		select {
		case got := <-done:
			want := `[{"isFilled":true,"text":"","cursor":6},{"isPainted":false,"text":"","cursor":0},{"text":"draft","cursor":5},{"isFilled":true,"text":"draftx","cursor":6},{"isPainted":true}]`
			if got != want {
				t.Fatalf("answers\n got %s\nwant %s", got, want)
			}
			if seen != 4 {
				t.Fatalf("client calls = %d, want 4 (the first paint never reaches the client)", seen)
			}
			return
		default:
		}
		calls := em.of("mods.client_call")
		for ; seen < len(calls); seen++ {
			p := calls[seen].payload
			s.Reply(p["call_id"].(string), answers[p["kind"].(string)], "")
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no answer")
}
