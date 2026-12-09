package agent

import (
	"context"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/envx"
)

// Tool calls of one turn that run at the same time are limited as in
// Claude Code 2.1.337 (`callSlots: Math.min(
// CLAUDE_CODE_MAX_TOOL_USE_CONCURRENCY ?? 10, 10)`): at most ten, fewer
// when SXH_MAX_TOOL_USE_CONCURRENCY (CLAUDE_CODE_MAX_TOOL_USE_CONCURRENCY)
// says so. A call takes a slot for as long as it runs; calls that run
// one after the other never wait.

// defaultToolConcurrency is Claude Code's limit.
const defaultToolConcurrency = 10

// MaxToolConcurrency is how many tool calls of one turn run at the same
// time: the variable's value when it is a whole number from 1 to 10,
// else 10.
func MaxToolConcurrency() int { return toolConcurrency(envx.Get("SXH_MAX_TOOL_USE_CONCURRENCY")) }

func toolConcurrency(v string) int {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < 1 || n > defaultToolConcurrency {
		return defaultToolConcurrency
	}
	return n
}

type toolSlotsKey struct{}

// withToolSlots gives a turn its slots. A subagent's turn gets its own:
// its calls do not wait for the call of the parent that runs it.
func withToolSlots(ctx context.Context) context.Context {
	return context.WithValue(ctx, toolSlotsKey{}, make(chan struct{}, MaxToolConcurrency()))
}

// takeToolSlot waits for a free slot of the turn and returns its release
// (a no-op where the turn has no slots or ctx ended).
func takeToolSlot(ctx context.Context) func() {
	slots, _ := ctx.Value(toolSlotsKey{}).(chan struct{})
	if slots == nil {
		return func() {}
	}
	select {
	case slots <- struct{}{}:
		return func() { <-slots }
	case <-ctx.Done():
		return func() {}
	}
}
