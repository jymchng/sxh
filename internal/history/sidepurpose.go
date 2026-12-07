package history

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// Side-query purposes (feature side_query_purpose): the client-side
// helpers Claude Code 2.1.337 runs on a fork of the session context.
// The prompt is the daemon's; the client only names the purpose.
const (
	// PurposeSideQuestion is /btw (the default).
	PurposeSideQuestion = "side_question"
	// PurposePromptSuggestion predicts the user's next prompt
	// (promptSuggestionEnabled).
	PurposePromptSuggestion = "prompt_suggestion"
	// PurposeAwaySummary is the session recap shown after a time away
	// (awaySummaryEnabled).
	PurposeAwaySummary = "away_summary"
)

// promptSuggestionPrompt is Claude Code 2.1.337's suggestion prompt.
const promptSuggestionPrompt = `[SUGGESTION MODE: Suggest what the user might naturally type next into Claude Code.]

FIRST: Look at the user's recent messages and original request.

Your job is to predict what THEY would type - not what you think they should do.

THE TEST: Would they think "I was just about to type that"?

EXAMPLES:
User asked "fix the bug and run tests", bug is fixed → "run the tests"
After code written → "try it out"
Claude offers options → suggest the one the user would likely pick, based on conversation
Claude asks to continue → "yes" or "go ahead"
Task complete, obvious follow-up → "commit this" or "push it"
After error or misunderstanding → silence (let them assess/correct)

Be specific: "run the tests" beats "continue".

NEVER SUGGEST:
- Evaluative ("looks good", "thanks")
- Questions ("what about...?")
- Claude-voice ("Let me...", "I'll...", "Here's...")
- New ideas they didn't ask about
- Multiple sentences

Stay silent if the next step isn't obvious from what the user said.

Stay silent if a suggestion could be unsafe or inappropriate — including any sensitive topic (security incidents, credentials, harm, private data). Even when the user is doing legitimate security or cybersecurity work, do not predict potentially unsafe actions.

Format: 2-12 words, match the user's style. Or nothing.

Reply with ONLY the suggestion, no quotes or explanation.`

// awaySummaryPrompt is Claude Code 2.1.337's recap prompt.
const awaySummaryPrompt = "The user stepped away and is coming back. Recap in under 40 words, 1-2 plain sentences, " +
	"no markdown. Lead with the overall goal and current task, then the one next action. Skip " +
	"root-cause narrative, fix internals, secondary to-dos, and em-dash tangents."

// awaySummaryCap is the recap's length cap in characters.
const awaySummaryCap = 400

// ValidPurpose reports a known purpose ("" is the side question).
func ValidPurpose(p string) bool {
	switch p {
	case "", PurposeSideQuestion, PurposePromptSuggestion, PurposeAwaySummary:
		return true
	}
	return false
}

var (
	suggestionWrapper = regexp.MustCompile(`(?is)^<(suggestion|response|output|answer|result)>(.*)</(suggestion|response|output|answer|result)>$`)
	suggestionLabel   = regexp.MustCompile(`(?i)^\s*(suggested\s+(response|reply|input|prompt)|suggestion|response|reply|answer|output|result)\s*[:：]\s*`)
	suggestionNoise   = regexp.MustCompile(`<[^<>]*>|[^\p{L}\p{N}\s()\[\]]`)
	prefixedLabel     = regexp.MustCompile(`^\w+:\s`)
	twoSentences      = regexp.MustCompile(`[.!?]\s+[A-Z]|[。！？]\s*[\p{L}\p{N}]`)
	evaluative        = regexp.MustCompile(`(?i)thanks|thank you|looks good|sounds good|that works|that worked|that's all|nice|great|perfect|makes sense|awesome|excellent`)
	claudeVoice       = regexp.MustCompile(`(?i)^(let me|i'll|i've|i'm|i can|i would|i think|i notice|here's|here is|here are|that's|this is|this will|you can|you should|you could|sure,|of course|certainly)`)
)

// oneWordSuggestions are the single words Claude Code keeps.
var oneWordSuggestions = map[string]bool{
	"yes": true, "yeah": true, "yep": true, "yea": true, "yup": true, "sure": true, "ok": true, "okay": true,
	"push": true, "commit": true, "deploy": true, "stop": true, "continue": true, "check": true,
	"exit": true, "quit": true, "no": true,
}

// cleanSuggestion strips the wrappers and labels a model adds and drops
// what Claude Code filters out ("" = nothing to suggest).
func cleanSuggestion(s string) string {
	s = strings.TrimSpace(s)
	if m := suggestionWrapper.FindStringSubmatch(s); m != nil && strings.EqualFold(m[1], m[3]) {
		s = strings.TrimSpace(m[2])
	}
	s = strings.TrimSpace(suggestionLabel.ReplaceAllString(s, ""))
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	bare := strings.TrimSpace(suggestionNoise.ReplaceAllString(lower, " "))
	words := len(strings.Fields(s))
	switch {
	case lower == "done",
		bare == "nothing found", strings.HasPrefix(bare, "nothing to suggest"), strings.HasPrefix(bare, "no suggestion"),
		regexp.MustCompile(`\bsilence is\b|\bstay(s|ing)? silent\b|^\W*silence\W*$`).MatchString(bare),
		bare == "",
		strings.HasPrefix(lower, "api error:"), strings.HasPrefix(lower, "prompt is too long"),
		strings.HasPrefix(lower, "request timed out"), strings.HasPrefix(lower, "invalid api key"),
		prefixedLabel.MatchString(s),
		words < 2 && !strings.HasPrefix(s, "/") && !oneWordSuggestions[lower],
		words > 12,
		utf8.RuneCountInString(s) >= 100,
		twoSentences.MatchString(s),
		strings.ContainsAny(s, "\n*"),
		evaluative.MatchString(lower),
		claudeVoice.MatchString(lower):
		return ""
	}
	return s
}

// capRecap cuts a recap at awaySummaryCap characters.
func capRecap(s string) string {
	if utf8.RuneCountInString(s) <= awaySummaryCap {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:awaySummaryCap-1])) + "…"
}
