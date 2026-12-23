package agent

import (
	"context"
	"strings"
	"sync"
)

// Dynamic sections (Claude Code's excludeDynamicSections): the parts of
// the system prompt that differ per user and per machine — the
// auto-memory section with its directories and index — leave the
// system prompt when ModelSettings.ExcludeDynamic is set and go after
// the user context at the start of the first user message instead, each
// in a <system-reminder> block, so the system prompt is a prefix that
// caches across users and folders. The bullets on slash commands and
// fast mode are left out (ccprompt.Main.NoDynamic). Print mode only: an
// interactive session ignores it (2.1.354, live, zsys and zdis). (The
// workspace root and the rest of the environment are never in the system
// prompt: they go in the environment notice.)

type dynamicKey struct{}

type dynamicCollector struct {
	mu    sync.Mutex
	parts []string
}

// dynamicNote ends a section that was moved out of the system prompt.
const dynamicNote = "\n\nThis is ambient context — do not narrate it to the user unless they ask or it is directly relevant to their request."

// MoveDynamic moves text to the first user message and reports true when
// ctx builds a prompt without its dynamic sections.
func MoveDynamic(ctx context.Context, text string) bool {
	c, _ := ctx.Value(dynamicKey{}).(*dynamicCollector)
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.parts = append(c.parts, "<system-reminder>\n"+strings.Trim(text, "\n")+dynamicNote+"\n</system-reminder>")
	return true
}

func withDynamicCollector(ctx context.Context) (context.Context, *dynamicCollector) {
	c := &dynamicCollector{}
	return context.WithValue(ctx, dynamicKey{}, c), c
}

// reminders are the moved sections.
func (c *dynamicCollector) reminders() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.parts
}
