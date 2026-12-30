package providers

import (
	"context"
	"github.com/sxh-io/sxh/internal/claudemodel"
	"slices"
	"strings"
)

// Mid-conversation system messages: Claude Code 2.1.337 sends what it
// tells the model about the session as it goes (the environment, the
// model, the deferred tools, the skills, the date) as role "system"
// messages placed in the conversation where they arise, instead of in
// the system prompt, so the system prompt stays the same from session to
// session (docs/cc-parity/prompt-caching.md). sxh's agent loop puts them
// in Request.Messages as RoleSystem messages.
//
// A model that does not take them gets them as Claude Code gives them to
// such a model: as a <system-reminder> in the user message before
// (SystemAsReminders). Claude Code's test (bundle Rv): Claude models
// before claude-opus-4-8 do not take them, others do;
// CLAUDE_CODE_FORCE_MID_CONVERSATION_SYSTEM makes every model take them.

// olderThanOpus48 are the Claude models before claude-opus-4-8 in
// Claude Code 2.1.337's model order (bundle Tc); claude-3-* models are
// older too.
var olderThanOpus48 = map[string]bool{
	"claude-opus-4-0": true, "claude-sonnet-4-0": true, "claude-opus-4-1": true, "claude-sonnet-4-5": true,
	"claude-haiku-4-5": true, "claude-opus-4-5": true, "claude-opus-4-6": true, "claude-sonnet-4-6": true,
	"claude-opus-4-7": true,
}

// reminderSystemModels take a role "system" message, but Claude Code
// 2.1.351 treats them as older models in everything else (live,
// 2026-12-20, docs/cc-parity/captures/cc-2.1.351/close351/models/):
// claude-sonnet-5 gets the older system prompt and tool texts, each
// notice of its system message inside <system-reminder> tags, and
// neither the mid-conversation-tool-changes nor the per-turn-control
// beta.
var reminderSystemModels = map[string]bool{"claude-sonnet-5": true}

// ReminderSystemMessages reports whether model is one of those.
func ReminderSystemMessages(model string) bool { return reminderSystemModels[canonicalClaude(model)] }

// WrapSystemMessages puts each text of the RoleSystem messages of msgs
// inside <system-reminder> tags (ReminderSystemMessages). msgs is not
// modified.
func WrapSystemMessages(msgs []Message) []Message {
	msgs = sinkNested(hoistReminders(orderNotes(msgs))) // before the tags go on
	out := make([]Message, len(msgs))
	for i, m := range msgs {
		if m.Role == RoleSystem {
			blocks := make([]ContentBlock, len(m.Blocks))
			for j, b := range m.Blocks {
				if tb, ok := b.(TextBlock); ok && strings.TrimSpace(tb.Text) != "" && !strings.HasPrefix(tb.Text, "<system-reminder>") {
					tb.Text = SystemReminder(tb.Text)
					b = tb
				}
				blocks[j] = b
			}
			m.Blocks = blocks
		}
		out[i] = m
	}
	return out
}

// perTurnControl are the models whose calls Claude Code 2.1.354 sends
// with the per-turn-control beta (live, 2026-12-22): the effort is
// stated on the mid-conversation system message. Every other model,
// one it does not know (claude-haiku-5, claude-unknown-9) included,
// has it in the body's output_config only.
var perTurnControl = map[string]bool{
	"claude-opus-5-5": true, "claude-opus-5-6": true, "claude-sonnet-5-5": true, "claude-sonnet-5-6": true, "claude-haiku-5-5": true,
	"claude-fable-5-1": true, "claude-fable-5-2": true, "claude-mythos-5-2": true,
}

// PerTurnModel reports whether model is one of the per-turn-control
// models, whatever the environment says about system messages. Claude
// Code 2.1.358 sends the fallback-credit beta with a compaction's
// summary request for these models only (live: claude-opus-5-5,
// claude-opus-5-6 and claude-fable-5-2 with it; claude-sonnet-4-5,
// claude-sonnet-4-6, claude-haiku-4-5, claude-opus-4-6, claude-opus-4-8
// and claude-sonnet-5 without).
func PerTurnModel(model string) bool { return perTurnControl[canonicalClaude(model)] }

// PerTurnControl reports whether model's calls state the effort per
// turn (Claude Code's per-turn-control beta).
func PerTurnControl(model string, lookup func(string) (string, bool)) bool {
	return perTurnControl[canonicalClaude(model)] && AcceptsMidConversationSystem(model, lookup)
}

// canonicalClaude reduces a model id to Claude Code's canonical name:
// case, a [1m] tag, a provider prefix (anthropic., us.anthropic.), a
// Bedrock version and a date left out.
func canonicalClaude(model string) string { return claudemodel.Canonical(model) }

// AcceptsMidConversationSystem reports whether model takes role "system"
// messages inside the conversation. lookup reads the environment (nil:
// none).
func AcceptsMidConversationSystem(model string, lookup func(string) (string, bool)) bool {
	if EnvTruthy(lookup, "CLAUDE_CODE_FORCE_MID_CONVERSATION_SYSTEM") {
		return true
	}
	m := canonicalClaude(model)
	return !strings.Contains(m, "claude-3-") && !olderThanOpus48[m]
}

// LegacyClaude reports whether model is a Claude model that takes no
// mid-conversation system message: Claude Code 2.1.339 gives such a
// model its older system prompt and tool texts, and its notices as
// <system-reminder> blocks (LegacyReminders); or one of
// reminderSystemModels.
func LegacyClaude(model string, lookup func(string) (string, bool)) bool {
	m := canonicalClaude(model)
	return strings.HasPrefix(m, "claude-") && (!AcceptsMidConversationSystem(model, lookup) || reminderSystemModels[m])
}

// SystemSeparator joins the announcements (text blocks) of a
// mid-conversation system message into its text.
const SystemSeparator = "\n\n"

// LegacyReminders is SystemAsReminders in Claude Code 2.1.339's layout
// for the Claude models that take no mid-conversation system message
// (parity harness model/id, model/id-tools, 2026-12-10):
//
//   - each announcement of a system message is its own <system-reminder>
//     text block;
//   - after a user prompt they go at the start of the prompt's message:
//     the announcements, the reminders already there (the user context),
//     the date, then the prompt's own blocks; the last block before the
//     prompt's text ends with a newline (2.1.354, live, zhk and zhl);
//   - after tool results, they, and a <system-reminder> text that
//     follows the results (the total tokens reminder), are added to the
//     text of the last result, each after a blank line;
//   - elsewhere they make a user message;
//   - after a compaction the summary, the command's record and the
//     prompt are one message, so what is told again stands before the
//     summary, the date last; after an automatic compaction the date
//     comes first instead (it opens the summary's message when messages
//     were kept) and the tokens left before the listings (2.1.358, live,
//     claude-sonnet-4-6, probes ksw, ksk, ksr and ksc of 2026-12-30).
//
// msgs is not modified.
func LegacyReminders(msgs []Message) []Message {
	msgs = endSummaries(sinkNested(orderNotes(msgs)))
	out := make([]Message, 0, len(msgs))
	// lastResult returns the index in out of the message whose last
	// block is a plain tool result, or -1.
	lastResult := func() int {
		n := len(out) - 1
		if n < 0 || out[n].Role == RoleAssistant || len(out[n].Blocks) == 0 {
			return -1
		}
		if tr, ok := out[n].Blocks[len(out[n].Blocks)-1].(ToolResultBlock); ok && len(tr.Parts) == 0 {
			return n
		}
		return -1
	}
	var names map[string]string
	toResult := func(n int, reminders []string) {
		m := out[n]
		m.Blocks = append([]ContentBlock(nil), m.Blocks...)
		tr := m.Blocks[len(m.Blocks)-1].(ToolResultBlock)
		if strings.TrimSpace(tr.Content) == "" {
			// A result without output keeps its own text (2.1.354, live).
			if names == nil {
				names = ToolNames(msgs)
			}
			tr.Content = tr.ModelText(names[tr.CallID])
		}
		tr.Content = strings.TrimRight(tr.Content, " \t\r\n") // Read's empty last line loses its tab
		for _, r := range reminders {
			r = strings.TrimSuffix(r, "\n")
			tr.Content += "\n\n" + r
			tr.Notes = append(tr.Notes[:len(tr.Notes):len(tr.Notes)], r)
		}
		m.Blocks[len(m.Blocks)-1] = tr
		out[n] = m
	}
	// dated: the date stands alone behind the summary of an automatic
	// compaction, and what else it tells again has not come yet.
	dated := false
	for _, m := range msgs {
		if m.Role == RoleUser && allReminders(m.Blocks) {
			if n := lastResult(); n >= 0 {
				var texts []string
				for _, b := range m.Blocks {
					texts = append(texts, b.(TextBlock).Text)
				}
				toResult(n, texts)
				continue
			}
		}
		if m.Role != RoleSystem {
			out = append(out, m)
			continue
		}
		var reminders []string
		for _, b := range m.Blocks {
			if tb, ok := b.(TextBlock); ok && strings.TrimSpace(tb.Text) != "" {
				reminders = append(reminders, SystemReminder(tb.Text))
			}
		}
		if len(reminders) == 0 {
			continue
		}
		if n := lastResult(); n >= 0 {
			toResult(n, reminders)
			continue
		}
		blocks := make([]ContentBlock, 0, len(reminders))
		for _, r := range reminders {
			blocks = append(blocks, TextBlock{Text: r})
		}
		if n := len(out) - 1; n >= 0 && out[n].Role == RoleUser {
			var first []ContentBlock // the date of an automatic compaction
			if out = joinSummary(out); dated {
				blocks, first = tokensFirst(blocks), nil
				n = len(out) - 1
				if b := out[n].Blocks; startsSummary(b) && isDate(b[0]) {
					first, out[n].Blocks = b[:1:1], b[1:]
				}
				dated = false
			} else if n = len(out) - 1; startsSummary(out[n].Blocks) && len(blocks) == 1 && isDate(blocks[0]) {
				dated = true
			}
			prev := out[n]
			at := 0
			for at < len(prev.Blocks) && isReminder(prev.Blocks[at]) {
				at++
			}
			// The user context goes between the notices and the date.
			date := len(blocks)
			if isDate(blocks[date-1]) {
				date--
			}
			nb := make([]ContentBlock, 0, len(first)+len(prev.Blocks)+len(blocks))
			for _, b := range first {
				tb := b.(TextBlock)
				tb.Text = strings.TrimSuffix(tb.Text, "\n")
				nb = append(nb, tb)
			}
			nb = append(nb, blocks[:date]...)
			for _, b := range prev.Blocks[:at] {
				tb := b.(TextBlock)
				tb.Text = strings.TrimSuffix(tb.Text, "\n")
				nb = append(nb, tb)
			}
			nb = append(nb, blocks[date:]...)
			if at < len(prev.Blocks) {
				tb := nb[len(nb)-1].(TextBlock)
				tb.Text += "\n" // before the prompt's own text
				nb[len(nb)-1] = tb
			}
			prev.Blocks = append(nb, prev.Blocks[at:]...)
			out[n] = prev
			continue
		}
		out = append(out, Message{Role: RoleUser, Blocks: blocks})
	}
	return out
}

// summaryHead opens the summary of a compaction (internal/history).
const summaryHead = "This session is being continued from a previous conversation that ran out of context."

// startsSummary reports whether the first text of blocks that is no
// reminder is a compaction's summary.
func startsSummary(blocks []ContentBlock) bool {
	for _, b := range blocks {
		if !isReminder(b) {
			tb, ok := b.(TextBlock)
			return ok && strings.HasPrefix(tb.Text, summaryHead)
		}
	}
	return false
}

// joinSummary joins the user messages at the end of msgs into one when
// the first of them holds a compaction's summary.
func joinSummary(msgs []Message) []Message {
	i := len(msgs)
	for i > 0 && msgs[i-1].Role == RoleUser {
		i--
	}
	if i >= len(msgs)-1 || !startsSummary(msgs[i].Blocks) {
		return msgs
	}
	m := msgs[i]
	m.Blocks = nil
	for _, u := range msgs[i:] {
		m.Blocks = append(m.Blocks, u.Blocks...)
	}
	return append(msgs[:i], m)
}

// endSummaries ends a compaction's summary with a newline where the
// next prompt's text follows it, in the same message or in the next user
// message (they are sent as one): Claude Code 2.1.358, live, probes kor,
// kow and parity run autocompact/refused (the summary that ends with the
// note on the messages kept). msgs is not modified.
func endSummaries(msgs []Message) []Message {
	var out []Message
	for i, m := range msgs {
		if m.Role != RoleUser {
			continue
		}
		for j, b := range m.Blocks {
			tb, ok := b.(TextBlock)
			if !ok || !strings.HasPrefix(tb.Text, summaryHead) {
				continue
			}
			next := m.Blocks[j+1:]
			for k := i + 1; len(next) == 0 && k < len(msgs) && (msgs[k].Role == RoleUser || msgs[k].Role == RoleSystem); k++ {
				if msgs[k].Role == RoleUser {
					next = msgs[k].Blocks
				}
			}
			if len(next) == 0 || strings.HasSuffix(tb.Text, "\n") {
				break
			}
			if _, text := next[0].(TextBlock); !text {
				break
			}
			if out == nil {
				out = append([]Message(nil), msgs...)
			}
			tb.Text += "\n"
			m.Blocks = append([]ContentBlock(nil), m.Blocks...)
			m.Blocks[j] = tb
			out[i] = m
			break
		}
	}
	if out == nil {
		return msgs
	}
	return out
}

// tokensFirst puts the tokens left before the other notices.
func tokensFirst(blocks []ContentBlock) []ContentBlock {
	var tokens, rest []ContentBlock
	for _, b := range blocks {
		if noteRank(b) == 2 {
			tokens = append(tokens, b)
		} else {
			rest = append(rest, b)
		}
	}
	return append(tokens, rest...)
}

func isDate(b ContentBlock) bool {
	tb, ok := b.(TextBlock)
	return ok && strings.HasPrefix(tb.Text, reminderHead+"Today's date is ")
}

// isReminder reports whether b is a <system-reminder> text block.
func isReminder(b ContentBlock) bool {
	tb, ok := b.(TextBlock)
	return ok && strings.HasPrefix(tb.Text, "<system-reminder>")
}

// allReminders reports whether every block is a <system-reminder> text.
func allReminders(blocks []ContentBlock) bool {
	for _, b := range blocks {
		if !isReminder(b) {
			return false
		}
	}
	return len(blocks) > 0
}

// SystemReminder wraps text as Claude Code's system reminder.
func SystemReminder(text string) string {
	return "<system-reminder>\n" + text + "\n</system-reminder>"
}

// SystemAsReminders turns the RoleSystem messages of msgs into system
// reminders: a text block added to the user message before, or a user
// message of its own when the message before is not a user message.
// msgs is not modified.
func SystemAsReminders(msgs []Message) []Message {
	has := false
	for _, m := range msgs {
		if m.Role == RoleSystem {
			has = true
			break
		}
	}
	if !has {
		return msgs
	}
	out := make([]Message, 0, len(msgs))
	for _, m := range msgs {
		if m.Role != RoleSystem {
			out = append(out, m)
			continue
		}
		text := m.Text()
		if strings.TrimSpace(text) == "" {
			continue
		}
		block := TextBlock{Text: SystemReminder(text)}
		if n := len(out) - 1; n >= 0 && out[n].Role == RoleUser {
			prev := out[n]
			prev.Blocks = append(append([]ContentBlock(nil), prev.Blocks...), block)
			out[n] = prev
			continue
		}
		out = append(out, Message{Role: RoleUser, Blocks: []ContentBlock{block}})
	}
	return out
}

// EnvTruthy reads a boolean variable as Claude Code parses its boolean
// environment variables.
func EnvTruthy(lookup func(string) (string, bool), name string) bool {
	if lookup == nil {
		return false
	}
	v, ok := lookup(name)
	if !ok {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "0", "false", "no", "off":
		return false
	}
	return true
}

// SystemTurner is implemented by a provider that can send
// mid-conversation system messages to some models.
type SystemTurner interface {
	// SystemTurns reports whether model gets the notices as system
	// messages (false: as <system-reminder> tags in user content).
	SystemTurns(ctx context.Context, model string) bool
}

// DescribesSystemTurns reports whether the system prompt should tell the
// model about mid-conversation system turns (Claude Code's
// explainsSystemTurns): true when the provider sends model the notices
// as system messages, false when they reach it as <system-reminder>
// tags (every provider but Anthropic's, and Anthropic's older models).
func DescribesSystemTurns(ctx context.Context, p Provider, model string) bool {
	if w, ok := p.(*WithFallback); ok {
		p = w.Primary
	}
	st, ok := p.(SystemTurner)
	return ok && st.SystemTurns(ctx, model)
}

// CanonicalClaude reduces a model id to Claude Code's canonical name
// (claude-sonnet-4-5-20250929 -> claude-sonnet-4-5).
func CanonicalClaude(model string) string { return canonicalClaude(model) }

// dateToNotices moves the date that stands alone between a compaction's
// summary and the prompt after it to the head of the system message
// that follows the prompt: Claude Code 2.1.358 has "Today's date is …",
// then the listings, in one system message there (live, probes kow and
// kor of 2026-12-30). msgs is not modified.
func dateToNotices(msgs []Message) []Message {
	for i := 1; i < len(msgs)-1; i++ {
		if msgs[i].Role != RoleSystem || len(msgs[i].Blocks) != 1 || msgs[i-1].Role != RoleUser || !startsSummary(msgs[i-1].Blocks) || msgs[i+1].Role != RoleUser ||
			!strings.HasPrefix(strings.TrimPrefix(msgs[i].Text(), reminderHead), "Today's date is ") {
			continue
		}
		at := i + 1
		for at < len(msgs) && msgs[at].Role == RoleUser {
			at++
		}
		if at == len(msgs) || msgs[at].Role != RoleSystem {
			return msgs
		}
		out := append(make([]Message, 0, len(msgs)-1), msgs[:i]...)
		out = append(out, msgs[i+1:]...)
		m := out[at-1]
		m.Blocks = append(append([]ContentBlock(nil), msgs[i].Blocks...), m.Blocks...)
		out[at-1] = m
		return out
	}
	return msgs
}

// PlaceSystemMessages keeps a RoleSystem message only where the
// Anthropic API accepts it: right before an assistant message or at the
// end of the conversation ("role 'system' must precede an 'assistant'
// message or end the array"). Any other one, for example a notice after
// a turn that failed before the model answered, followed by the next
// user prompt, becomes a system reminder: appended to the user message
// before it, or else to the user message after it. msgs is not modified.
func PlaceSystemMessages(msgs []Message) []Message {
	msgs = endSummaries(sinkNested(hoistReminders(orderNotes(joinInterrupted(dateToNotices(msgs))))))
	misplaced := func(i int) bool {
		for j := i + 1; j < len(msgs); j++ {
			if msgs[j].Role != RoleSystem {
				return msgs[j].Role != RoleAssistant
			}
		}
		return false
	}
	var out []Message
	var carry []ContentBlock // reminders waiting for the next user message
	for i, m := range msgs {
		if m.Role == RoleUser {
			m = unwrapMidTurn(m)
		}
		if m.Role != RoleSystem || !misplaced(i) {
			if len(carry) > 0 && m.Role == RoleUser {
				m.Blocks = append(append([]ContentBlock(nil), m.Blocks...), carry...)
				carry = nil
			}
			out = append(out, m)
			continue
		}
		text := m.Text()
		if strings.TrimSpace(text) == "" {
			continue
		}
		block := TextBlock{Text: SystemReminder(text)}
		if strings.HasPrefix(text, "<system-reminder>\n") && strings.HasSuffix(text, "\n</system-reminder>") {
			block.Text = text // wrapped already (WrapSystemMessages)
		}
		if n := len(out) - 1; n >= 0 && out[n].Role == RoleUser {
			prev := out[n]
			prev.Blocks = append(append([]ContentBlock(nil), prev.Blocks...), block)
			out[n] = prev
			continue
		}
		carry = append(carry, block)
	}
	return out
}

const (
	reminderHead = "<system-reminder>\n"
	reminderTail = "\n</system-reminder>"
)

const nestedHead = "Contents of /"

// sinkNested moves the instruction files a tool call reached (the notice
// "Contents of <path>:") from the system message after the results into
// the results' message, a reminder block for each file: Claude Code
// 2.1.354 sends them so to every model (live, zinst). msgs is not
// modified.
func sinkNested(msgs []Message) []Message {
	var out []Message
	for i, m := range msgs {
		at := i - 1
		if m.Role != RoleSystem || at < 0 || msgs[at].Role != RoleTool || !slices.ContainsFunc(m.Blocks, isNested) {
			if out != nil {
				out = append(out, m)
			}
			continue
		}
		if out == nil {
			out = append(make([]Message, 0, len(msgs)), msgs[:i]...)
		}
		results := &out[len(out)-1]
		results.Blocks = results.Blocks[:len(results.Blocks):len(results.Blocks)]
		var rest []ContentBlock
		for _, b := range m.Blocks {
			if !isNested(b) {
				rest = append(rest, b)
				continue
			}
			for k, t := range strings.Split(b.(TextBlock).Text, "\n\n"+nestedHead) {
				if k > 0 {
					t = nestedHead + t
				}
				results.Blocks = append(results.Blocks, TextBlock{Text: SystemReminder(t)})
			}
		}
		if len(rest) > 0 {
			m.Blocks = rest
			out = append(out, m)
		}
	}
	if out == nil {
		return msgs
	}
	return out
}

func isNested(b ContentBlock) bool {
	tb, ok := b.(TextBlock)
	return ok && strings.HasPrefix(tb.Text, nestedHead)
}

// hoistReminders sends the reminders that follow tool results (what a
// PostToolUse hook said, the notification of a background task that
// ended while the model works) as Claude Code 2.1.354 does to a model
// that takes system messages: in a system message after the results,
// without the tags (live, yhook and yfiles/bash). The history keeps them
// as text blocks after the results or a user message of their own. The
// instruction files of a folder a tool reached stay there (zinst), and a
// message sent while the model works stays the user's (unwrapMidTurn),
// as does the ask for a visible answer (noVisibleOutputReminder).
// msgs is not modified.
// noVisibleOutputReminder starts the ask for a visible answer after an
// empty reply (agent.NoVisibleOutputText): Claude Code 2.1.358 sends it
// after tool results as a text block in its tags, to a model that takes
// system messages too (live, auto-empty-main after-tool and after-text).
const noVisibleOutputReminder = reminderHead + "[Your previous response had no visible output."

func hoistReminders(msgs []Message) []Message {
	var out []Message
	for i, m := range msgs {
		keep, notes := m.Blocks, []ContentBlock(nil)
		if m.Role == RoleTool || m.Role == RoleUser && afterResults(msgs, i) {
			n := len(m.Blocks)
			for n > 0 {
				tb, ok := m.Blocks[n-1].(TextBlock)
				if !ok || tb.Apart || !strings.HasPrefix(tb.Text, reminderHead) || !strings.HasSuffix(strings.TrimSuffix(tb.Text, "\n"), reminderTail) || strings.HasPrefix(tb.Text, midTurnReminder) || strings.HasPrefix(tb.Text, reminderHead+"Contents of ") || strings.HasPrefix(tb.Text, noVisibleOutputReminder) {
					break
				}
				n--
			}
			if m.Role == RoleTool || n == 0 {
				for _, b := range m.Blocks[n:] {
					text := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSuffix(b.(TextBlock).Text, "\n"), reminderHead), reminderTail)
					for _, t := range strings.Split(text, reminderTail+"\n"+reminderHead) {
						if n := len(notes) - 1; n >= 0 && isToolsNote(notes[n].(TextBlock).Text) {
							// The tools an agent used stand on the line above
							// what it says.
							notes[n] = TextBlock{Text: notes[n].(TextBlock).Text + "\n" + t}
							continue
						}
						notes = append(notes, TextBlock{Text: t})
					}
				}
				keep = m.Blocks[:n:n]
			}
		}
		if len(notes) == 0 {
			if out != nil {
				if n := len(out) - 1; m.Role == RoleSystem && n >= 0 && out[n].Role == RoleSystem {
					out[n].Blocks = append(out[n].Blocks[:len(out[n].Blocks):len(out[n].Blocks)], m.Blocks...)
					continue
				}
				out = append(out, m)
			}
			continue
		}
		if out == nil {
			out = append(make([]Message, 0, len(msgs)+1), msgs[:i]...)
		}
		if len(keep) > 0 {
			m.Blocks = keep
			out = append(out, m)
		}
		if n := len(out) - 1; n >= 0 && out[n].Role == RoleSystem {
			out[n].Blocks = append(out[n].Blocks[:len(out[n].Blocks):len(out[n].Blocks)], notes...)
			continue
		}
		out = append(out, Message{Role: RoleSystem, Blocks: notes})
	}
	if out == nil {
		return msgs
	}
	return out
}

// isToolsNote tells whether a note is just the line that names the tools
// an agent used (handback.ToolsNote).
func isToolsNote(s string) bool {
	return strings.HasPrefix(s, "<tools-used-before-summary>") && strings.HasSuffix(s, "</tools-used-before-summary>") && !strings.Contains(s, "\n")
}

// afterResults reports whether message i follows tool results, system
// messages and reminders aside.
func afterResults(msgs []Message, i int) bool {
	for i--; i >= 0; i-- {
		if msgs[i].Role == RoleSystem || msgs[i].Role == RoleUser && allReminders(msgs[i].Blocks) {
			continue
		}
		return msgs[i].Role == RoleTool
	}
	return false
}

// interruptedByUser is tools.InterruptedByUser, the record of a turn the
// user stopped.
const interruptedByUser = "[Request interrupted by user]\n"

// joinInterrupted gives a turn stopped before the model answered Claude
// Code 2.1.351's layout (parity scenario sdk/interrupt, 2026-12-18): the
// stopped prompt, "[Request interrupted by user]" and the next prompt
// are one user message, the prompt's text ending in a newline, and the
// system messages that came after the stopped prompt follow that
// message. sxh's history has them as the prompt's message, its system
// message, then the record and the next prompt's message. msgs is not
// modified.
func joinInterrupted(msgs []Message) []Message {
	var out []Message
	for i := 0; i < len(msgs); i++ {
		m := msgs[i]
		if m.Role != RoleUser || len(m.Blocks) == 0 {
			if out != nil {
				out = append(out, m)
			}
			continue
		}
		if tb, ok := m.Blocks[0].(TextBlock); !ok || tb.Text != interruptedByUser {
			// A record the history already joined to its prompt: the
			// prompt's text ends in a newline all the same.
			for b := 1; b < len(m.Blocks); b++ {
				tb, ok := m.Blocks[b].(TextBlock)
				pb, pok := m.Blocks[b-1].(TextBlock)
				if !ok || !pok || tb.Text != interruptedByUser || strings.HasSuffix(pb.Text, "\n") {
					continue
				}
				if out == nil {
					out = append(make([]Message, 0, len(msgs)), msgs[:i]...)
				}
				m.Blocks = append([]ContentBlock(nil), m.Blocks...)
				pb.Text += "\n"
				m.Blocks[b-1] = pb
			}
			if out != nil {
				out = append(out, m)
			}
			continue
		}
		if out == nil {
			out = append(make([]Message, 0, len(msgs)), msgs[:i]...)
		}
		// The user message before the record, past system messages.
		k := len(out) - 1
		for k >= 0 && out[k].Role == RoleSystem {
			k--
		}
		if k < 0 || out[k].Role != RoleUser {
			out = append(out, m)
			continue
		}
		prev := out[k]
		blocks := append([]ContentBlock(nil), prev.Blocks...)
		if n := len(blocks) - 1; n >= 0 {
			if tb, ok := blocks[n].(TextBlock); ok && !strings.HasSuffix(tb.Text, "\n") {
				tb.Text += "\n"
				blocks[n] = tb
			}
		}
		prev.Blocks = append(blocks, m.Blocks...)
		systems := append([]Message(nil), out[k+1:]...)
		out = append(append(out[:k], prev), systems...)
	}
	if out == nil {
		return msgs
	}
	return out
}

// midTurnReminder starts the text of a prompt the user sent while the
// model was working (agent.MidTurnText).
const midTurnReminder = "<system-reminder>\nThe user sent a new message while you were working:\n"

// unwrapMidTurn takes the <system-reminder> tags off the prompts the user
// sent mid-turn: Claude Code 2.1.351 gives such a prompt to a model that
// takes mid-conversation system messages as a plain text block (live
// capture, 2026-12-17), and in the tags only to the older models
// (LegacyReminders). m is not modified.
func unwrapMidTurn(m Message) Message {
	copied := false
	for i, b := range m.Blocks {
		tb, ok := b.(TextBlock)
		if !ok || !strings.HasPrefix(tb.Text, midTurnReminder) || !strings.HasSuffix(tb.Text, "\n</system-reminder>") {
			continue
		}
		if !copied {
			m.Blocks = append([]ContentBlock(nil), m.Blocks...)
			copied = true
		}
		tb.Text = strings.TrimSuffix(strings.TrimPrefix(tb.Text, "<system-reminder>\n"), "\n</system-reminder>")
		m.Blocks[i] = tb
	}
	return m
}
