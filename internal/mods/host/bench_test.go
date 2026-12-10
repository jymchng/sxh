package host

import (
	"context"
	"testing"

	"github.com/sxh-io/sxh/internal/jsrt"
)

// Startup: build (cached after the first), runtime, register, admit.
func BenchmarkLoadToolCallExample(b *testing.B) {
	t := &testing.T{}
	src := skillExample(t, "tool-call.ts")
	dir := b.TempDir()
	for i := 0; i < b.N; i++ {
		h := New(Config{Session: SessionInfo{ID: "s", ConfigDir: dir}, Sink: &sink{}})
		sp := writeModB(b, dir, "guard", src)
		if fails := h.Load(context.Background(), []ModSpec{sp}); len(fails) > 0 {
			b.Fatal(fails[0])
		}
		h.Close()
	}
}

func writeModB(b *testing.B, dir, name, src string) ModSpec {
	return writeModTB(b, dir, name, "register.ts", src)
}

// Per dispatch: one hook that calls next, core in Go.
func BenchmarkDispatchOneHook(b *testing.B) {
	dir := b.TempDir()
	h := New(Config{Session: SessionInfo{ID: "s", ConfigDir: dir}, Sink: &sink{}})
	defer h.Close()
	sp := writeModTB(b, dir, "guard", "register.ts", skillExample(&testing.T{}, "tool-call.ts"))
	if fails := h.Load(context.Background(), []ModSpec{sp}); len(fails) > 0 {
		b.Fatal(fails[0])
	}
	core := func(_ context.Context, e Value) (Value, error) { return jsrt.NewObject("result", "ran"), nil }
	in := map[string]any{"tool": "Bash", "command": "ls"}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := h.Dispatch(context.Background(), Event{Name: "tool.call", Input: in, Core: core}); err != nil {
			b.Fatal(err)
		}
	}
}

// An event no hook selects.
func BenchmarkDispatchUnhooked(b *testing.B) {
	h := New(Config{Session: SessionInfo{ID: "s"}, Sink: &sink{}})
	defer h.Close()
	for i := 0; i < b.N; i++ {
		_ = h.Hooked("tool.call")
	}
}

func benchHooks(b *testing.B, src string) {
	dir := b.TempDir()
	h := New(Config{Session: SessionInfo{ID: "s", ConfigDir: dir}, Sink: &sink{}})
	defer h.Close()
	if fails := h.Load(context.Background(), []ModSpec{writeModTB(b, dir, "m", "register.ts", src)}); len(fails) > 0 {
		b.Fatal(fails[0])
	}
	core := func(_ context.Context, e Value) (Value, error) { return jsrt.NewObject("result", "ran"), nil }
	in := map[string]any{"tool": "Bash", "command": "ls"}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := h.Dispatch(context.Background(), Event{Name: "tool.call", Input: in, Core: core}); err != nil {
			b.Fatal(err)
		}
	}
}

// A sync hook that passes e on.
func BenchmarkDispatchPassThrough(b *testing.B) {
	benchHooks(b, `export function register(on) { on('tool.call', ($, e, next) => next(e)) }`)
}

// A hook that answers without next.
func BenchmarkDispatchAnswer(b *testing.B) {
	benchHooks(b, `export function register(on) { on('tool.call', ($, e, next) => ({ deny: 'no' })) }`)
}

// Ten mods' hooks in a row.
func BenchmarkDispatchTenHooks(b *testing.B) {
	benchHooks(b, `export function register(on) { for (let i = 0; i < 10; i++) on('tool.call', { tool: ['Bash', 'x' + i] }, async ($, e, next) => next(e)) }`)
}
