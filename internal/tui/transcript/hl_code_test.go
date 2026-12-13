package transcript

import (
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// REND-04: with the highlighting worker on (the running TUI), a code
// block of an assistant message is drawn plain first and in colour once
// the worker is done; the render path never runs the lexer.
func TestCodeBlocksHighlightOffTheRenderPath(t *testing.T) {
	ready := make(chan struct{}, 16)
	SetHighlightNotify(func() {
		select {
		case ready <- struct{}{}:
		default:
		}
	})
	defer SetHighlightNotify(nil)

	m := New()
	f := newFx(t).withModel(m)
	f.startTurn("T1", "show code")
	f.assistant("T1", "Here:\n\n```go\nfunc worker7341() string { return \"x\" }\n```\n")
	f.finish("T1", state.TurnCompleted, "")
	o := opts()
	coloured := func() bool {
		raw := strings.Join(m.View(f.s, 80, 20, o), "\n")
		i := strings.Index(raw, "func")
		if i < 0 {
			t.Fatalf("the code is not on screen:\n%q", raw)
		}
		// A highlighted keyword is followed by a style reset before the
		// function's name; plain text runs on.
		return !strings.Contains(raw, "func worker7341() string")
	}
	gen := HighlightGen()
	// (View can draw a block twice; when the worker finishes in between,
	// the generation has moved and the colours are already there.)
	if coloured() && HighlightGen() == gen {
		t.Fatal("the first frame highlighted the block on the render path")
	}
	deadline := time.After(60 * time.Second)
	for HighlightGen() == gen {
		select {
		case <-ready:
		case <-deadline:
			t.Fatal("the worker never reported the block")
		}
	}
	if !coloured() {
		t.Fatal("the block is still plain after the worker finished")
	}
	// The same text is now cached: a new model draws it in colour at once.
	m2 := New()
	f.m = m2
	if raw := strings.Join(m2.View(f.s, 80, 20, o), "\n"); strings.Contains(raw, "func worker7341() string") {
		t.Fatal("a cached block is drawn plain")
	}

	// The open end of a streaming message is not sent to the worker.
	m3 := New()
	f3 := newFx(t).withModel(m3)
	f3.startTurn("T2", "stream")
	f3.delta("T2", "```go\nfunc live9917() int { return 1 }\nvar x = 2\n")
	gen = HighlightGen()
	raw := strings.Join(m3.View(f3.s, 80, 20, o), "\n")
	if !strings.Contains(raw, "func live9917() int") {
		t.Fatalf("the live block is plain:\n%q", raw)
	}
	hl.mu.Lock()
	queued := len(hl.queued)
	hl.mu.Unlock()
	if queued != 0 || HighlightGen() != gen {
		t.Fatalf("a live block was queued (%d)", queued)
	}
	// An unknown language is plain and never queued.
	if rows, ok := codeBlockSpans("x", "go", o.Theme, true); ok || rows != nil {
		t.Fatal("a live block that is not cached reports ready")
	}
	if codeLexerKnown("no-such-language-zz") || !codeLexerKnown("Go {.numberLines}") {
		t.Fatal("codeLexerKnown")
	}
}
