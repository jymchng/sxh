package providers

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// Output limits of Claude Code 2.1.337 (bundle: kv, KNe, tfr, Hvo; the
// baked model catalog's max_output_tokens). Every model call sends an
// explicit max_tokens: the model's default output limit, which
// CLAUDE_CODE_MAX_OUTPUT_TOKENS (SXH_MAX_OUTPUT_TOKENS) replaces, capped
// at the model's upper limit.

// claudeOutputLimits is Claude Code's table: catalog id, default and
// upper limit.
var claudeOutputLimits = []struct {
	id         string
	def, upper int
}{
	{"claude-3-5-haiku", 8192, 8192},
	{"claude-haiku-4-5", 32000, 64000},
	{"claude-haiku-5-5", 128000, 128000},
	{"claude-3-5-sonnet", 8192, 8192},
	{"claude-3-7-sonnet", 32000, 64000},
	{"claude-sonnet-4-0", 32000, 64000},
	{"claude-sonnet-4-5", 32000, 64000},
	{"claude-sonnet-4-6", 32000, 128000},
	{"claude-sonnet-5", 64000, 128000},
	{"claude-sonnet-5-5", 128000, 128000},
	{"claude-sonnet-5-6", 128000, 128000},
	{"claude-opus-4-0", 32000, 32000},
	{"claude-opus-4-1", 32000, 32000},
	{"claude-opus-4-5", 32000, 64000},
	{"claude-opus-4-6", 64000, 128000},
	{"claude-opus-4-7", 64000, 128000},
	{"claude-opus-4-8", 64000, 128000},
	{"claude-opus-5", 64000, 128000},
	{"claude-opus-5-5", 128000, 128000},
	{"claude-opus-5-6", 128000, 128000},
	{"claude-fable-5", 64000, 128000},
	{"claude-fable-5-1", 64000, 128000},
	{"claude-fable-5-2", 128000, 128000},
	{"claude-mythos-5", 64000, 128000},
	{"claude-mythos-5-1", 64000, 128000},
	{"claude-mythos-5-2", 128000, 128000},
	// Ids Claude Code also accepts for the 4.0 models.
	{"claude-sonnet-4", 32000, 64000},
	{"claude-opus-4", 32000, 32000},
}

// Claude Code's limits of a model it does not know (rxi, oxi): the
// default is 32000, the upper limit 128000.
const (
	AssumedMaxOutput      = 32000
	AssumedMaxOutputUpper = 128000
	// minServedMaxOutput: a served (discovered or configured) limit
	// below it is ignored, as Claude Code ignores a model capability's
	// max_tokens under 4096.
	minServedMaxOutput = 4096
)

// OutputLimit is a model's output limit.
type OutputLimit struct {
	// Default is the max_tokens sent; Upper the most the model accepts.
	Default, Upper int
	// Assumed: neither Claude Code's table nor the provider knows the
	// model; the limits are Claude Code's assumed ones.
	Assumed bool
}

// ClaudeModelID returns the Claude Code catalog id of a model name
// (gateway prefixes, Bedrock and Vertex spellings, dates and the [1m]
// suffix removed), or "" when the name is no model of the table.
func ClaudeModelID(model string) string {
	l := strings.ToLower(strings.TrimSpace(model))
	l = strings.TrimSuffix(l, "[1m]")
	i := strings.Index(l, "claude-")
	if i < 0 {
		return ""
	}
	l = l[i:]
	best := ""
	for _, e := range claudeOutputLimits {
		if strings.HasPrefix(l, e.id+"-") && otherVersion(l[len(e.id)+1:]) {
			// "claude-opus-5-7" is not claude-opus-5 with a date: a
			// version the table does not have is a model Claude Code
			// does not know (2.1.358, live, parity run
			// oddcli2/model-unknown-claude: max_tokens 32000).
			continue
		}
		if (l == e.id || strings.HasPrefix(l, e.id+"-") || strings.HasPrefix(l, e.id+"@") || strings.HasPrefix(l, e.id+":")) && len(e.id) > len(best) {
			// "claude-sonnet-5-5" must not match "claude-sonnet-5" plus a
			// date: the longest id wins.
			best = e.id
		}
	}
	return best
}

// ModelOutputLimit resolves a model's output limit as Claude Code's kv:
// its table for Claude models, claude-3 opus and haiku 4096, claude-3
// sonnet 8192, else the assumed limits. served is the limit the
// provider states for the model (model catalog: configuration or
// discovery max_output_tokens / max_tokens; 0 = unknown): from 4096 up
// it becomes the upper limit, and the default is cut to it.
func ModelOutputLimit(model string, served int) OutputLimit {
	var lim OutputLimit
	id := ClaudeModelID(model)
	l := strings.ToLower(model)
	switch {
	case id != "":
		for _, e := range claudeOutputLimits {
			if e.id == id {
				lim = OutputLimit{Default: e.def, Upper: e.upper}
			}
		}
	case strings.Contains(l, "claude-3-opus"), strings.Contains(l, "claude-3-haiku"):
		lim = OutputLimit{Default: 4096, Upper: 4096}
	case strings.Contains(l, "claude-3-sonnet"):
		lim = OutputLimit{Default: 8192, Upper: 8192}
	default:
		lim = OutputLimit{Default: AssumedMaxOutput, Upper: AssumedMaxOutputUpper, Assumed: true}
	}
	if served >= minServedMaxOutput {
		def := lim.Default
		if lim.Assumed {
			def = AssumedMaxOutputUpper
		}
		lim = OutputLimit{Default: min(def, served), Upper: served}
	}
	if lowered := LoweredMaxTokens(model); lowered > 0 {
		lim.Upper = min(lim.Upper, lowered)
		lim.Default = min(lim.Default, lim.Upper)
	}
	return lim
}

// MaxTokens is the max_tokens of a model call (Claude Code's tfr and
// Hvo): the model's default, or the value of CLAUDE_CODE_MAX_OUTPUT_TOKENS
// (env; "" = unset) capped at the upper limit. An invalid or non-positive
// value keeps the default.
func (lim OutputLimit) MaxTokens(env string) int {
	env = strings.TrimSpace(env)
	if env == "" {
		return lim.Default
	}
	n, err := strconv.Atoi(leadingDigits(env))
	if err != nil || n <= 0 {
		return lim.Default
	}
	return min(n, lim.Upper)
}

// leadingDigits is the integer prefix of s (JavaScript's parseInt).
func leadingDigits(s string) string {
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	return s[:end]
}

// lowered records the limits providers stated when they refused a
// max_tokens (Claude Code's api_max_tokens_refusal: until the session
// changes provider; sxh keeps them for the daemon's life), by model.
var lowered sync.Map

// LoweredMaxTokens returns the limit a provider stated for model when
// it refused a larger max_tokens (0 = none).
func LoweredMaxTokens(model string) int {
	if v, ok := lowered.Load(strings.ToLower(model)); ok {
		return v.(int)
	}
	return 0
}

// RememberMaxTokens records the limit a provider stated for model.
func RememberMaxTokens(model string, limit int) {
	lowered.Store(strings.ToLower(model), limit)
}

// ForgetMaxTokens drops every recorded limit (tests).
func ForgetMaxTokens() { lowered.Clear() }

// Messages of a request refused for its max_tokens: Anthropic's (Claude
// Code's cHi) and the OpenAI-compatible ones.
var maxTokensRefusals = []*regexp.Regexp{
	regexp.MustCompile(`max_tokens: \d+ > (\d+), which is the maximum allowed number of output tokens`),
	regexp.MustCompile(`(?i)max_(?:completion_)?tokens.{0,80}?(?:supports at most|at most|maximum (?:value )?(?:for [^ ]+ )?is|must be (?:less than or equal to|<=)|<=)\s*(\d+)`),
	regexp.MustCompile(`(?i)(?:supports at most|maximum of|max(?:imum)? output tokens? (?:is|of))\s*(\d+)\s*(?:completion |output )?tokens`),
}

// RefusedMaxTokens returns the output limit stated by the error of a
// request refused for its max_tokens, and whether the error is one.
func RefusedMaxTokens(err error) (int, bool) {
	if err == nil {
		return 0, false
	}
	pe, ok := AsError(err)
	if !ok || pe.Kind != ErrBadRequest {
		return 0, false
	}
	msg := pe.Msg
	for _, re := range maxTokensRefusals {
		if m := re.FindStringSubmatch(msg); m != nil {
			if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
				return n, true
			}
		}
	}
	return 0, false
}

// unparsedKey marks the input of a tool call whose arguments were not
// valid JSON: the call is recorded with the raw text and never run
// (Claude Code answers it with an InputValidationError).
const unparsedKey = "__sxh_unparsed_input__"

// UnparsedInput is the recorded input of a tool call whose raw
// arguments are not a JSON value.
func UnparsedInput(raw string) json.RawMessage {
	b, _ := json.Marshal(map[string]string{unparsedKey: raw})
	return b
}

// Unparsed reports an input made by UnparsedInput, with its raw text.
func Unparsed(input json.RawMessage) (string, bool) {
	if !bytes.Contains(input, []byte(unparsedKey)) {
		return "", false
	}
	var m map[string]string
	if json.Unmarshal(input, &m) != nil || len(m) != 1 {
		return "", false
	}
	raw, ok := m[unparsedKey]
	return raw, ok
}

// otherVersion reports that rest, what follows a table id and "-" in a
// model name, starts with a version number (one or two digits) and not
// with a date.
func otherVersion(rest string) bool {
	n := 0
	for n < len(rest) && rest[n] >= '0' && rest[n] <= '9' {
		n++
	}
	return n == 1 || n == 2
}
