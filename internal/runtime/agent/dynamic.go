package agent

import (
	"context"
	"strings"
	"sync"
)

// Dynamic sections (Claude Code's excludeDynamicSections): the parts of
// the system prompt that differ per user and per machine — the
// instruction files (AGENTS.md, CLAUDE.md and the user's own) and the
// auto-memory section with its directories and index — leave the
// system prompt when ModelSettings.ExcludeDynamic is
// set and open the first user message instead, in one
// <system-reminder> block, so the system prompt is a prefix that caches
// across users and folders. (The workspace root and the rest of the
// environment are never in the system prompt: they go in the
// environment notice.)

type dynamicKey struct{}

type dynamicCollector struct {
	mu    sync.Mutex
	parts []string
}

// DynamicSection marks a context builder's section as per-user: with
// ExcludeDynamic it moves to the first user message.
func DynamicSection(b ContextBuilder) ContextBuilder {
	return func(ctx context.Context, info TurnInfo) (string, error) {
		s, err := b(ctx, info)
		if err != nil || s == "" {
			return s, err
		}
		if c, _ := ctx.Value(dynamicKey{}).(*dynamicCollector); c != nil {
			c.mu.Lock()
			c.parts = append(c.parts, strings.TrimRight(s, "\n"))
			c.mu.Unlock()
			return "", nil
		}
		return s, nil
	}
}

func withDynamicCollector(ctx context.Context) (context.Context, *dynamicCollector) {
	c := &dynamicCollector{}
	return context.WithValue(ctx, dynamicKey{}, c), c
}

// reminder renders the moved sections (after the workspace root, when
// one is given).
func (c *dynamicCollector) reminder(workspace string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var b strings.Builder
	b.WriteString("<system-reminder>\n")
	if workspace != "" {
		b.WriteString("Workspace root: " + workspace + "\n")
	}
	for _, p := range c.parts {
		b.WriteString("\n" + p + "\n")
	}
	b.WriteString("</system-reminder>")
	return b.String()
}
