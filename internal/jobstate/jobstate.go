// Package jobstate decides the state of a session for its
// jobs/<short>/state.json file the way Claude Code decides the state of
// a background session (2.1.337 bundle: the "agent_classifier" side
// query and its heuristics, functions cQr, sMa, gwd, _wd, uQr; the
// strings are unchanged in 2.1.346).
//
// When a turn ends, the tail of what the session said is classified:
//
//  1. Preclassify looks for explicit markers and closing shapes
//     ("result: …", "blocked: …", a closing question, "waiting on CI").
//     A hit is the verdict; no model is asked.
//  2. Otherwise the small, fast model is asked with SystemPrompt and
//     UserPrompt, and its JSON answer is read with Parse.
//  3. Merge fills what the answer left out from the previous state, and
//     Heuristic is the fallback when the model gave no usable answer.
//
// The package has no dependencies on the daemon: the caller makes the
// model request.
package jobstate

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

// States of a session (state.json "state").
const (
	Working = "working"
	Blocked = "blocked"
	Done    = "done"
	Failed  = "failed"
	Stopped = "stopped"
)

// Tempos (state.json "tempo"): active = computing, idle = waiting on
// something external, blocked = waiting on the user.
const (
	TempoActive  = "active"
	TempoIdle    = "idle"
	TempoBlocked = "blocked"
)

const (
	// TextMax bounds detail, needs and output.result (Claude Code's Sk).
	TextMax = 800
	// TailMax is how much of the session's last words the model reads
	// (Claude Code's pwd).
	TailMax = 2000
	// MaxTokens is the answer's token limit, thinking off; a reserve is
	// added for a model that may think first (3072 in all; application
	// jobHelperTokens).
	MaxTokens = 1024
	// Attempts is how many times the model is asked for valid JSON.
	Attempts = 2
	// AskMax bounds "User's most recent ask" in the prompt.
	AskMax = 300
)

// RetrySuffix follows the prompt when the first answer was not JSON.
const RetrySuffix = "\n\nPrevious response was not valid JSON. Respond with ONLY the JSON object, nothing else."

//go:embed classifier_system.txt
var classifierSystem string

//go:embed classifier_handoff.txt
var classifierHandOff string

// SystemPrompt returns the system blocks of the classifier request:
// Claude Code's CLASSIFIER_SYSTEM_PROMPT and, for a full classification
// (not a mid-turn detail), its CLASSIFIER_HAND_OFF_ADDENDUM. The
// leading-ask addendum is behind a flag that is off by default
// (tengu_shimmering_firefly) and the chat-relay and other-thread addenda
// belong to Anthropic's hosted surfaces.
func SystemPrompt(detailOnly bool) []string {
	if detailOnly {
		return []string{classifierSystem}
	}
	return []string{classifierSystem, classifierHandOff}
}

// Verdict is a classification.
type Verdict struct {
	State  string
	Detail string
	Tempo  string
	Needs  string
	// Result is output.result: the finished deliverable in a sentence.
	Result string
	// Branch names the heuristic that decided ("" for the model).
	Branch string
	// Source is "preclassify", "llm" or "heuristic".
	Source string
}

// PromptInput is what the model is told besides the tail.
type PromptInput struct {
	Tail        string // what the session said (the last TailMax characters are sent)
	Prev        string // the previous state ("" = working)
	LatestAsk   string // the user's most recent message
	ToolSummary string // see ToolSummary
	MinsInState int
}

// UserPrompt is the classifier's user message (Claude Code's gwd).
func UserPrompt(in PromptInput) string {
	tail := lastChars(in.Tail, TailMax)
	prev := in.Prev
	if prev == "" {
		prev = Working
	}
	tools := in.ToolSummary
	if tools == "" {
		tools = "none"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Current state: %s (for %dm)\nTool calls so far: %s", prev, in.MinsInState, tools)
	if in.LatestAsk != "" {
		fmt.Fprintf(&b, "\nUser's most recent ask: \"%s\"", in.LatestAsk)
	}
	fmt.Fprintf(&b, "\n\nAssistant message tail (last %d chars):\n%s", utf16Len(tail), tail)
	return b.String()
}

// LatestAsk prepares the user's message for the prompt: what follows the
// last system reminder, trimmed and cut to AskMax.
func LatestAsk(text string) string {
	if i := strings.LastIndex(text, "</system-reminder>"); i >= 0 {
		text = text[i+len("</system-reminder>"):]
	}
	text = strings.TrimSpace(text)
	return Clip(firstChars(text, 600), AskMax)
}

// ToolSummary is the "Tool calls so far" line: the five most used tools,
// most used first, as "Bash×3, Read". names lists one entry per call.
func ToolSummary(names []string) string {
	count := map[string]int{}
	var order []string
	for _, n := range names {
		if count[n] == 0 {
			order = append(order, n)
		}
		count[n]++
	}
	sort.SliceStable(order, func(i, j int) bool { return count[order[i]] > count[order[j]] })
	if len(order) > 5 {
		order = order[:5]
	}
	for i, n := range order {
		if count[n] > 1 {
			order[i] = fmt.Sprintf("%s×%d", n, count[n])
		}
	}
	return strings.Join(order, ", ")
}

// Answer is the model's JSON answer; a nil field was left out.
type Answer struct {
	State  *string         `json:"state"`
	Detail *string         `json:"detail"`
	Tempo  *string         `json:"tempo"`
	Needs  *string         `json:"needs"`
	Output json.RawMessage `json:"output"`
}

// Parse reads the model's answer: the JSON object between the first "{"
// and the last "}" (Claude Code's _wd). ok is false when there is none.
func Parse(text string) (Answer, bool) {
	i, j := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if i < 0 || j < i {
		return Answer{}, false
	}
	var a Answer
	if err := json.Unmarshal([]byte(text[i:j+1]), &a); err != nil {
		return Answer{}, false
	}
	if len(a.Output) > 0 && string(a.Output) != "null" {
		var m map[string]any
		if json.Unmarshal(a.Output, &m) != nil {
			return Answer{}, false
		}
	}
	return a, true
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// Merge makes the verdict from the model's answer, the previous state
// and the heuristic's verdict (Claude Code's uQr): an unknown state
// keeps pre's or the previous one, a finished state is idle, and only
// output.result is kept.
func Merge(a Answer, prev string, pre *Verdict) Verdict {
	if prev == "" {
		prev = Working
	}
	v := Verdict{}
	switch s := str(a.State); s {
	case Working, Blocked, Done, Failed:
		v.State = s
	default:
		if pre != nil && pre.State != "" {
			v.State = pre.State
		} else {
			v.State = prev
		}
	}
	switch t := str(a.Tempo); {
	case Terminal(v.State):
		v.Tempo = TempoIdle
	case t == TempoActive || t == TempoIdle || t == TempoBlocked:
		v.Tempo = t
	case pre != nil && pre.Tempo != "":
		v.Tempo = pre.Tempo
	default:
		v.Tempo = TempoActive
	}
	var out map[string]any
	if len(a.Output) > 0 && string(a.Output) != "null" {
		_ = json.Unmarshal(a.Output, &out)
		if r, _ := out["result"].(string); r != "" {
			v.Result = Clip(r, TextMax)
		}
	} else if pre != nil {
		v.Result = Clip(pre.Result, TextMax)
	}
	if n := str(a.Needs); n != "" {
		v.Needs = n
	} else if v.Tempo == TempoBlocked && pre != nil {
		v.Needs = pre.Needs
	}
	if d := str(a.Detail); d != "" {
		v.Detail = d
	} else if pre != nil {
		v.Detail = pre.Detail
	}
	if pre != nil {
		v.Branch = pre.Branch
	}
	return v
}

// Terminal reports a state after which the session does nothing more.
func Terminal(state string) bool {
	return state == Done || state == Failed || state == Stopped
}

// Heuristic is the verdict when no marker matched and no model
// answered (Claude Code's sMa): still working, waiting, with the last
// line said as the detail.
func Heuristic(text string) Verdict {
	detail := "—"
	lines := strings.Split(text, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			detail = Clip(l, TextMax)
			break
		}
	}
	return Verdict{Branch: "heuristic", State: Working, Tempo: TempoIdle, Detail: detail}
}

// Classify is the whole decision for a finished turn. ask, when not
// nil, makes one model request with the given user prompt and returns
// the answer text; a nil ask is Claude Code's "heuristic" engine.
func Classify(in PromptInput, ask func(prompt string) (string, error)) Verdict {
	if pre := Preclassify(in.Tail); pre != nil {
		v := Merge(Answer{}, in.Prev, pre)
		v.Source = "preclassify"
		return v
	}
	if ask != nil {
		prompt := UserPrompt(in)
		for i := 0; i < Attempts; i++ {
			p := prompt
			if i > 0 {
				p += RetrySuffix
			}
			text, err := ask(p)
			if err != nil {
				break
			}
			if strings.TrimSpace(text) == "" {
				continue
			}
			if a, ok := Parse(text); ok {
				v := Merge(a, in.Prev, nil)
				v.Source = "llm"
				return v
			}
		}
	}
	h := Heuristic(in.Tail)
	v := Merge(Answer{}, in.Prev, &h)
	v.Source = "heuristic"
	return v
}

// Clip cuts s to at most n characters, the last one an ellipsis
// (Claude Code's xg; it counts UTF-16 units, this counts the same way).
func Clip(s string, n int) string {
	if utf16Len(s) <= n {
		return s
	}
	return firstChars(s, n-1) + "…"
}

// utf16Len is the length of s in UTF-16 code units, JavaScript's length.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// firstChars returns the first n UTF-16 units of s, never half a pair.
func firstChars(s string, n int) string {
	units := 0
	for i, r := range s {
		w := 1
		if r >= 0x10000 {
			w = 2
		}
		if units+w > n {
			return s[:i]
		}
		units += w
	}
	return s
}

// lastChars returns the last n UTF-16 units of s, never half a pair.
func lastChars(s string, n int) string {
	units := 0
	for i := len(s); i > 0; {
		r, size := utf8.DecodeLastRuneInString(s[:i])
		w := 1
		if r >= 0x10000 {
			w = 2
		}
		if units+w > n {
			return s[i:]
		}
		units += w
		i -= size
	}
	return s
}

// APIErrorNeeds is what the user is told a turn that failed at the API
// needs (Claude Code's mwd): state is Blocked for what the user or time
// can fix, Failed otherwise. kind is the error's class; message its
// text.
func APIErrorNeeds(kind, message string) (state, needs string) {
	switch kind {
	case "authentication_failed":
		return Blocked, "login required — run /login"
	case "billing_error":
		return Blocked, "usage limit reached — check plan"
	case "rate_limit":
		return Blocked, "rate limited — wait and retry"
	case "overloaded":
		return Blocked, "API overloaded — wait and retry"
	case "server_error":
		return Blocked, "API unavailable — retry"
	case "invalid_request":
		if tooLargeRE.MatchString(message) {
			return Blocked, "request too large — /compact or trim"
		}
		return Blocked, "invalid API request — see detail"
	case "":
		return Blocked, "API error — see detail"
	}
	return Failed, "API error"
}
