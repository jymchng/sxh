package history

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/providers"
)

// SummarySystem is the system prompt of a compaction model call.
const SummarySystem = "You compact conversations between a user and a coding agent. " +
	"You never call tools and you never continue the conversation: you only write the summary."

// SummaryMarker opens the user message of a compaction model call. Fake
// provider scripts and tests key on it.
const SummaryMarker = "Summarize the conversation transcript below."

const summaryGuide = `Write a summary that lets the agent continue the work without the original messages. Cover, in this order:
1. The user's requests and intent, including the most recent request quoted exactly.
2. Decisions made and constraints or preferences the user stated.
3. Files read, created or changed, with the important details of each change.
4. Commands run and their relevant results, including errors and how they were resolved.
5. The current state of the work and the next step, if one was already agreed.
Be specific: keep names, paths, identifiers and numbers. Leave out pleasantries.`

const (
	// defaultTranscriptChars bounds the transcript handed to the
	// summariser when the caller gives no budget.
	defaultTranscriptChars = 400_000
	maxToolInputChars      = 2_000
	maxToolResultChars     = 4_000
)

// SummaryRequest describes one compaction model call.
type SummaryRequest struct {
	Provider providers.Provider
	Model    string
	// Messages is the part of the conversation being replaced.
	Messages []providers.Message
	// Instructions are optional user directions ("focus on the API").
	Instructions string
	MaxTokens    int
	// MaxInputChars bounds the rendered transcript (0 = 400000). When the
	// transcript is longer its oldest part is dropped and marked.
	MaxInputChars int
	// OnDelta, when set, receives the summary text as it streams.
	OnDelta func(delta string)
	// Request, when set, is sent instead of BuildSummaryRequest's
	// (BuildForkSummaryRequest).
	Request *providers.Request
}

// BuildSummaryRequest renders the provider request of a compaction call.
// The conversation travels as one plain-text transcript, so the request
// carries no tool definitions and no tool blocks and is valid for every
// provider.
func BuildSummaryRequest(req SummaryRequest) providers.Request {
	var b strings.Builder
	b.WriteString(SummaryMarker)
	b.WriteString("\n\n")
	b.WriteString(summaryGuide)
	if ins := strings.TrimSpace(req.Instructions); ins != "" {
		b.WriteString("\n\nAdditional instructions from the user for this summary:\n")
		b.WriteString(ins)
	}
	b.WriteString("\n\n<transcript>\n")
	b.WriteString(RenderTranscript(req.Messages, req.MaxInputChars))
	b.WriteString("</transcript>")
	return providers.Request{
		Model:     req.Model,
		System:    SummarySystem,
		Messages:  []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: b.String()}}}},
		MaxTokens: req.MaxTokens,
	}
}

// ForkSummaryMarker opens the compaction prompt of a request that forks
// the conversation (BuildForkSummaryRequest).
const ForkSummaryMarker = "CRITICAL: Respond with TEXT ONLY. Do NOT call any tools.\n\nSummarize the conversation above."

// BuildForkSummaryRequest renders a compaction call the way Claude Code
// 2.1.337 sends /compact: the conversation's own system prompt, tools
// and messages (p, whose Messages start with req.Messages), then the
// compaction prompt as a last user message. The request shares the
// conversation's cached prefix and, a fork nobody continues from, writes
// nothing to the cache (docs/cc-parity/prompt-caching.md).
func BuildForkSummaryRequest(req SummaryRequest, system string, blocks []providers.SystemBlock, tools []providers.ToolDef, effort string, cache providers.PromptCache) providers.Request {
	var b strings.Builder
	b.WriteString(ForkSummaryMarker)
	b.WriteString("\n\n")
	b.WriteString(summaryGuide)
	if ins := strings.TrimSpace(req.Instructions); ins != "" {
		b.WriteString("\n\nAdditional instructions from the user for this summary:\n")
		b.WriteString(ins)
	}
	msgs := closedToolRounds(req.Messages)
	msgs = append(msgs, providers.Message{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: b.String()}}})
	cache.SkipWrite = true
	return providers.Request{
		Model: req.Model, System: system, SystemBlocks: blocks, Tools: tools, Effort: effort,
		Messages: msgs, MaxTokens: req.MaxTokens, Cache: cache,
	}
}

// ErrEmptySummary is returned when the model produced no summary text.
var ErrEmptySummary = errors.New("history: the model returned an empty summary")

// Summarize runs the compaction model call and returns the summary text
// and the usage the provider reported (nil when it reported none).
func Summarize(ctx context.Context, req SummaryRequest) (string, *providers.Usage, error) {
	if req.Provider == nil {
		return "", nil, errors.New("history: summarize requires a provider")
	}
	preq := req.Request
	if preq == nil {
		r := BuildSummaryRequest(req)
		preq = &r
	}
	text, usage, err := Complete(ctx, req.Provider, *preq, req.OnDelta)
	if err != nil {
		return "", usage, err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return "", usage, ErrEmptySummary
	}
	return text, usage, nil
}

// Complete runs one tool-less model call and returns the response text.
// Text deltas go to onDelta when it is set. Tool calls in the response are
// ignored.
func Complete(ctx context.Context, prov providers.Provider, req providers.Request, onDelta func(string)) (string, *providers.Usage, error) {
	stream, err := prov.CreateResponse(ctx, req)
	if err != nil {
		return "", nil, fmt.Errorf("history: provider %s: %w", prov.Name(), err)
	}
	defer stream.Close()
	var (
		streamed strings.Builder
		final    string
		gotFinal bool
		usage    *providers.Usage
	)
	for {
		ev, err := stream.Next(ctx)
		if err != nil {
			if errors.Is(err, providers.ErrStreamClosed) {
				break
			}
			return "", usage, fmt.Errorf("history: stream: %w", err)
		}
		switch ev.Kind {
		case providers.EventDelta:
			streamed.WriteString(ev.Delta)
			if onDelta != nil && ev.Delta != "" {
				onDelta(ev.Delta)
			}
		case providers.EventMessageComplete:
			if ev.Message != nil {
				final, gotFinal = ev.Message.Text(), true
			}
			if ev.Usage != nil {
				usage = ev.Usage
			}
		case providers.EventError:
			if ev.Err != nil {
				return "", usage, fmt.Errorf("history: stream: %w", ev.Err)
			}
			return "", usage, errors.New("history: stream failed")
		}
	}
	if gotFinal && final != "" {
		return final, usage, nil
	}
	return streamed.String(), usage, nil
}

// RenderTranscript renders provider messages as a plain-text transcript.
// Long tool inputs and results are shortened; when the whole transcript
// exceeds maxChars (0 = 400000) its oldest part is dropped.
func RenderTranscript(msgs []providers.Message, maxChars int) string {
	if maxChars <= 0 {
		maxChars = defaultTranscriptChars
	}
	parts := make([]string, 0, len(msgs))
	total := 0
	for _, m := range msgs {
		var b strings.Builder
		for _, blk := range m.Blocks {
			switch v := blk.(type) {
			case providers.TextBlock:
				if strings.TrimSpace(v.Text) == "" {
					continue
				}
				fmt.Fprintf(&b, "[%s]\n%s\n\n", roleLabel(m.Role), v.Text)
			case providers.ToolUseBlock:
				fmt.Fprintf(&b, "[assistant tool call %s]\n%s\n\n", v.Name, clip(string(v.Input), maxToolInputChars))
			case providers.ToolResultBlock:
				label := "tool result"
				if v.IsError {
					label = "tool error"
				}
				fmt.Fprintf(&b, "[%s]\n%s\n\n", label, clip(v.Content, maxToolResultChars))
			}
		}
		if b.Len() == 0 {
			continue
		}
		parts = append(parts, b.String())
		total += b.Len()
	}
	dropped := 0
	for total > maxChars && len(parts)-dropped > 1 {
		total -= len(parts[dropped])
		dropped++
	}
	var out strings.Builder
	if dropped > 0 {
		fmt.Fprintf(&out, "[%d earlier messages omitted: the transcript was too long]\n\n", dropped)
	}
	for _, p := range parts[dropped:] {
		out.WriteString(p)
	}
	s := out.String()
	if len(s) > maxChars+maxChars/10 {
		// A single oversized message: keep its tail.
		s = "[beginning omitted: the transcript was too long]\n" + tailValid(s, maxChars)
	}
	return s
}

func roleLabel(r providers.Role) string {
	switch r {
	case providers.RoleUser:
		return "user"
	case providers.RoleAssistant:
		return "assistant"
	case providers.RoleSystem:
		return "system"
	case providers.RoleTool:
		return "tool"
	}
	return string(r)
}

// clip shortens s to about max bytes, keeping the head and the tail.
func clip(s string, max int) string {
	if len(s) <= max {
		return s
	}
	head := headValid(s, max*2/3)
	tail := tailValid(s, max/3)
	return fmt.Sprintf("%s\n[... %d bytes omitted ...]\n%s", head, len(s)-len(head)-len(tail), tail)
}

// headValid returns at most n leading bytes of s without splitting a
// UTF-8 sequence.
func headValid(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8Start(s[n]) {
		n--
	}
	return s[:n]
}

// tailValid returns at most n trailing bytes of s without splitting a
// UTF-8 sequence.
func tailValid(s string, n int) string {
	if len(s) <= n {
		return s
	}
	i := len(s) - n
	for i < len(s) && !utf8Start(s[i]) {
		i++
	}
	return s[i:]
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }
