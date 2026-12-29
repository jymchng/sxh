package history

import (
	"context"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// The room of a Read with allow_large (Claude Code 2.1.358, live,
// probes of 2026-12-29 against the recording stub: the banner of a read
// that did not fit says "allow_large had room for N tokens this turn").
//
// N is 70% of what is left before the conversation is compacted: the
// auto-compact threshold (the window, less the answer's room and the
// compaction buffer: 367000 for Opus 5.6, 167000 for Sonnet 4.6 and
// Haiku 4.5) less the context now. Claude Code measures the context
// when the calls of a response run as the usage of the response before
// it (prompt and output) plus its estimate of the messages since, the
// results of that response's calls, or as the usage of the response
// that makes the calls when that is more: with the stub's usage of 100
// and 10 tokens, the room after a command that printed one short line
// is 256818 = 0.7 × (367000 − 117), with a usage of 50000 it is 221888,
// and after a read of 30000 numbered lines (estimated 168870 tokens) it
// is 138614. internal/tools/builtin/read.go applies the room.

// readRoom is the agent.Hooks ReadRoom of the module: the tokens left
// before compaction as the calls of cs's response start.
func (m *Module) readRoom(ctx context.Context, cs *agent.CallState) (int64, bool) {
	if m.svc == nil || cs == nil || cs.Request == nil {
		return 0, false
	}
	sess, err := m.svc.SessionGet(ctx, cs.SessionID)
	if err != nil {
		return 0, false
	}
	pol := m.policyFor(ctx, sess, cs.ProviderName, cs.Request.Model)
	if pol.Threshold <= 0 {
		return 0, false
	}
	m.mu.Lock()
	a := m.anchors[cs.SessionID]
	m.mu.Unlock()
	return pol.Threshold - contextAtCalls(a, cs.Request), true
}

// contextAtCalls is the context when the calls of the response to req
// run, as Claude Code 2.1.358 measures it (live, probes u1 to u3 and
// q00 to q14 of 2026-12-29): the larger of the usage of that response
// (prompt and output) and of the usage of the response before it plus
// the estimate of the messages that followed it in req. With no
// response before (or a conversation rewritten since) all of req's
// messages are estimated.
func contextAtCalls(a anchorPair, req *providers.Request) int64 {
	t := &estimateNew
	if olderTokenizer(req.Model) {
		t = &estimateOld
	}
	msgs := req.Messages
	var used int64
	if a.hasPrev && a.prev.messages <= len(msgs) {
		used = a.prev.total
		msgs = msgs[a.prev.messages:]
		// The response's first block is in the anchor's output
		// tokens; Claude Code estimates the blocks after it, which it
		// keeps as messages of their own (live, probe s8: the second
		// of two calls of one response counts).
		first := true
		for len(msgs) > 0 && msgs[0].Role == providers.RoleAssistant {
			for _, b := range msgs[0].Blocks {
				if !first {
					used += estimateSince(t, providers.Message{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{b}})
				}
				first = false
			}
			msgs = msgs[1:]
		}
	}
	for _, msg := range msgs {
		used += estimateSince(t, msg)
	}
	if a.hasLast && a.last.total > used {
		used = a.last.total
	}
	return used
}

// estimateSince estimates a message that followed the anchor response:
// its texts and tool results, with nothing for the message itself; a
// system message (the banner of a cut read) counts in the
// <system-reminder> tags it may be sent in (live: a tool result of
// "hi" counts 1 token, the banner 18 more than its text).
func estimateSince(t *estimateTable, m providers.Message) int64 {
	var n int64
	for _, b := range m.Blocks {
		switch v := b.(type) {
		case providers.TextBlock:
			text := v.Text
			if m.Role == providers.RoleSystem {
				text = "<system-reminder>\n" + text + "\n</system-reminder>"
			}
			n += estimateWith(t, text)
		case providers.ToolUseBlock:
			n += estimateWith(t, v.Name) + estimateWith(t, string(v.Input))
		case providers.ToolResultBlock:
			n += estimateWith(t, v.Content)
			for _, p := range v.Parts {
				if p.Type == "image" {
					n += imageTokens
				}
			}
		}
	}
	return n
}
