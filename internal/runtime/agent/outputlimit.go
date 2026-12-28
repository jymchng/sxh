package agent

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/providers"
)

// Output-limit recovery of Claude Code 2.1.337 (bundle: oS, NR, BR, li;
// the texts UYt, iEs, sIi; S1o for the error). A response that stops at
// the output limit is not the turn's answer: what it said is kept, the
// tool calls it held did not run and are dropped, and a continuation
// message asks the model to go on. After OutputLimitAttempts
// continuations in a row the turn ends with Claude Code's error.

// OutputLimitAttempts is Claude Code's li: continuations in a row before
// the turn gives up.
const OutputLimitAttempts = 3

// ContextSourceOutputLimit is the source of the context item carrying a
// continuation message: it joins the tool results or prompt before it.
const ContextSourceOutputLimit = "output_limit"

// Continuation messages (bundle UYt, iEs, sIi).
const (
	// OutputLimitResume is the continuation of the main conversation,
	// and of a subagent whose response was not cut in its text.
	OutputLimitResume = "Output token limit hit. Resume directly — no apology, no recap of what you were doing. " +
		"Pick up mid-thought if that is where the cut happened. Break remaining work into smaller pieces."
	// OutputLimitThinking is the continuation of a response cut while it
	// was still reasoning, before any text or tool call (bundle sEs):
	// sxh does not keep a cut response's reasoning, which is the case
	// this text describes.
	OutputLimitThinking = "Output token limit hit while you were still reasoning, before this response produced any text or tool call. That reasoning was not kept and is not part of this conversation, so there is nothing to resume. Continue from the conversation above: reason much more briefly and produce your answer or next tool call well within the output limit."
	// OutputLimitRestate is the continuation of a subagent cut in its
	// text: its caller only gets a whole answer.
	OutputLimitRestate = "Output token limit hit. Your caller does not receive an answer in pieces. " +
		"If you were giving your final answer, give the whole answer again, more briefly — no apology, no mention of the cut-off. " +
		"Otherwise continue the work in smaller pieces."
	// OutputLimitRestateShorter follows OutputLimitRestate when the
	// answer was cut again.
	OutputLimitRestateShorter = "Output token limit hit again. Your caller does not receive an answer in pieces. If you were giving your final answer, give the whole answer in at most half the length of your last attempt: keep every item and cut the detail. Do not shorten text that must stay exact, such as code, data or translations. If it cannot be made that short, say so in your first line, then give what fits. If you were not giving your final answer, continue the work in smaller pieces."
)

// OutputLimitReminder is a continuation message as it is sent: inside
// <system-reminder> tags (Claude Code 2.1.358, live, for
// OutputLimitResume in the main conversation and in a subagent:
// auto-maxtok-main, auto-agent-ends; before, the bare text).
func OutputLimitReminder(text string) string {
	return "<system-reminder>\n" + text + "\n</system-reminder>"
}

// OutputLimitError is Claude Code's message of a response cut at the
// output limit once the continuations are spent (S1o; "API Error" is gf).
func OutputLimitError(maxTokens int) string {
	return fmt.Sprintf("API Error: Claude's response exceeded the %d output token maximum. To configure this behavior, set the CLAUDE_CODE_MAX_OUTPUT_TOKENS environment variable.", maxTokens)
}

// outputLimitNudge picks the continuation message (Claude Code's NR
// for a CLI session): a response that only reasoned is told its
// reasoning was not kept (sEs, Claude Code's text when it discards the
// reasoning of a cut response); a subagent whose response was cut in non-empty
// text, before the last attempt, is asked to restate its answer (more
// shortly the second time); everything else resumes.
func outputLimitNudge(msg providers.Message, reasoning string, subagent bool, attempt int, last string) string {
	if len(msg.Blocks) == 0 && strings.TrimSpace(reasoning) != "" {
		return OutputLimitThinking
	}
	cutInText := false
	if n := len(msg.Blocks); n > 0 {
		if tb, ok := msg.Blocks[n-1].(providers.TextBlock); ok && trimmed(tb.Text) != "" {
			cutInText = true
		}
	}
	if cutInText && subagent && attempt < OutputLimitAttempts {
		if last == OutputLimitRestate {
			return OutputLimitRestateShorter
		}
		return OutputLimitRestate
	}
	return OutputLimitResume
}

func trimmed(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\n' || s[0] == '\t' || s[0] == '\r') {
		s = s[1:]
	}
	return s
}

// appendContinuation adds a continuation message: it joins the tool
// results or user message before it, else it is a user message of its
// own (HistoryToMessages builds the same from the context item).
func appendContinuation(msgs []providers.Message, text string) []providers.Message {
	if n := len(msgs) - 1; n >= 0 && (msgs[n].Role == providers.RoleUser || msgs[n].Role == providers.RoleTool) {
		out := append([]providers.Message(nil), msgs...)
		out[n].Blocks = append(append([]providers.ContentBlock(nil), out[n].Blocks...), providers.TextBlock{Text: text})
		return out
	}
	return append(msgs, providers.Message{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: text}}})
}

// maxTokens is the max_tokens of a call: the turn's own, else the
// session's resolved output limit (ModelSettings.MaxTokens, else the
// model's default). A continuation of a cut response on a model whose
// limit is assumed is sent with the assumed upper limit (Claude Code's
// ceiling for a continued cut reply). A limit a provider stated when it
// refused a larger one caps it.
func (l *Loop) maxTokens(tr TurnRequest, s ModelSettings, continuing bool) int {
	if tr.MaxTokens > 0 {
		return tr.MaxTokens
	}
	n, assumed := s.MaxTokens, s.OutputLimitAssumed
	if n <= 0 {
		lim := providers.ModelOutputLimit(s.Model, 0)
		n, assumed = lim.Default, lim.Assumed
	}
	if continuing && assumed {
		n = max(n, providers.AssumedMaxOutputUpper)
	}
	if lw := providers.LoweredMaxTokens(s.Model); lw > 0 {
		n = min(n, lw)
	}
	return n
}

// lowerMaxTokens decides whether a call refused for its max_tokens is
// made again with a lower one (Claude Code's lowerAfter): the limit the
// error states when it is at least 4096, else Claude Code's assumed
// default for a model whose limit is assumed; never a limit that is
// not lower than the one sent.
func lowerMaxTokens(err error, s ModelSettings, sent int) (int, bool) {
	stated, ok := providers.RefusedMaxTokens(err)
	if !ok {
		return 0, false
	}
	limit := 0
	switch {
	case stated >= 4096:
		limit = stated
	case s.OutputLimitAssumed:
		limit = providers.AssumedMaxOutput
	default:
		return 0, false
	}
	if limit >= sent {
		return 0, false
	}
	return limit, true
}

// Texts of a request that stays too long for the model (Claude Code
// 2.1.346; capture docs/cc-parity/captures/cc-2.1.346/compacted-but).
// The whole text of the plain refusal is "Prompt is too long"
// (providers.TextPromptTooLong).
const (
	// TooLongSingleExchangeText: nothing to compact, and the refusal
	// named no sizes (TooLongSingleExchangeError).
	TooLongSingleExchangeText = providers.TextPromptTooLong + " \u00b7 this conversation is a single exchange and cannot be compacted \u2014 the request size comes mostly from system prompt, tool definitions, or attachments."
	// tooLongCompactedNoNumbers: the refusal named no sizes (bundle
	// fragment "not by enough").
	tooLongCompactedNoNumbers = providers.TextPromptTooLong + " \u00b7 compacted, but not by enough"
)

// TooLongSingleExchangeError is the error of a single exchange the
// provider refused as too long (Claude Code 2.1.353; capture
// cc-2.1.353/long-message): with the refusal's sizes it says whether
// the conversation's own content (conv, an estimate of the request's
// messages) is most of the request; without them it is
// TooLongSingleExchangeText.
func TooLongSingleExchangeError(tl providers.TooLong, conv int64) string {
	if tl.Actual <= 0 || tl.Limit <= 0 {
		return TooLongSingleExchangeText
	}
	if conv*2 >= tl.Actual {
		return fmt.Sprintf("%s \u00b7 the request is ~%d tokens (limit %d) and this conversation's own content is most of it. A single-exchange conversation cannot be compacted; start with less content (smaller files or pasted text).",
			providers.TextPromptTooLong, tl.Actual, tl.Limit)
	}
	return fmt.Sprintf("%s \u00b7 the request is ~%d tokens (limit %d) but this conversation is only ~%d tokens \u2014 the rest is system prompt, tool definitions, and attachment content. A single-exchange conversation cannot be compacted; reduce attached files/tools or start with less context.",
		providers.TextPromptTooLong, tl.Actual, tl.Limit, conv)
}

// TooLongAfterCompactionText is the error of a request the provider
// still refuses as too long after the conversation was compacted for it:
// "Prompt is too long · compacted, but the request is still about 250k
// tokens, over the 200k context limit".
func TooLongAfterCompactionText(tl providers.TooLong) string {
	if tl.Actual <= 0 || tl.Limit <= 0 {
		return tooLongCompactedNoNumbers
	}
	return fmt.Sprintf("%s \u00b7 compacted, but the request is still about %s tokens, over the %s context limit",
		providers.TextPromptTooLong, kTokens(tl.Actual), kTokens(tl.Limit))
}

// kTokens writes a token count in thousands ("250k"); counts under a
// thousand are written as they are.
func kTokens(n int64) string {
	if n < 1000 {
		return strconv.FormatInt(n, 10)
	}
	return strconv.FormatInt((n+500)/1000, 10) + "k"
}

// StageTurnLimit is the checkpoint stage of a turn that ended at its
// agent's maxTurns; its state is {"turns": N}.
const StageTurnLimit = "turn_limit"

// TurnLimitNote is Claude Code's note (2.1.346, reworded in 2.1.354) for the result of an agent
// that stopped at its turn limit (capture cc-2.1.346/maxturns); hasText
// says whether the agent had written anything.
func TurnLimitNote(turns uint64, hasText bool) string {
	head := fmt.Sprintf("NOTE: this agent stopped at its %d-turn limit before finishing. ", turns)
	if !hasText {
		return head + "It was still calling tools and had produced no report. Send the agent a message (SendMessage) to let it continue from where it stopped."
	}
	return head + "The text below is PARTIAL output; treat it as incomplete. Send the agent a message (SendMessage) to let it continue from where it stopped."
}
