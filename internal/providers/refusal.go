package providers

import (
	"encoding/json"
	"regexp"
	"strings"
)

// A response the model's safety classifiers stopped (stop reason
// "refusal"). Claude Code 2.1.354 asks once more with a note about it
// and, when that response is stopped too, ends the turn with an API
// error message. The texts were captured with every category and model
// family (docs/cc-parity/captures/cc-2.1.354/print/refusal-*.txt).

// StopDetails is the Messages API's stop_details of a refused response.
type StopDetails struct {
	Category    string `json:"category"`
	Explanation string `json:"explanation"`
}

// ParseStopDetails reads stop_details (the zero value for none).
func ParseStopDetails(raw json.RawMessage) StopDetails {
	var d StopDetails
	_ = json.Unmarshal(raw, &d)
	return d
}

// RefusalInfo marks an Error as a refused response.
type RefusalInfo struct {
	StopDetails
	// MessageID is the refused response's id.
	MessageID string
	// Structured: the refused response gave the run's structured output
	// (--json-schema), which ends the run without a second request.
	Structured bool
	// Replied: the turn had a response that was not refused before it.
	Replied bool
	// ModelName is the model as the user knows it ("" = its id).
	ModelName string
	// Interactive words the text for a session with a person at the
	// terminal, Feedback for one that has /feedback.
	Interactive, Feedback bool
}

// APIErrorRefusal is the APIErrorMessage.APIError of a refused response.
const APIErrorRefusal = "refusal"

// NewRefusalError is the failure of a turn whose response was refused.
func NewRefusalError(provider, model string, msg Message, info RefusalInfo) *Error {
	info.StopDetails = ParseStopDetails(msg.StopDetails)
	info.MessageID = msg.ID
	return &Error{Provider: provider, Kind: ErrBadRequest, Msg: "the response was stopped by the model's safeguards",
		RequestID: msg.RequestID, Model: model, Refusal: &info}
}

const (
	usagePolicyURL     = "https://www.anthropic.com/legal/aup"
	cyberSafeguardsURL = "https://support.claude.com/en/articles/14604842-real-time-cyber-safeguards-on-claude"
	reasoningDocsURL   = "https://code.claude.com/docs/en/errors#safeguards-flagged-a-request-for-claudes-reasoning"
	refusalBroad       = "Our intentionally broad safeguards allow us to deliver more capabilities faster, but can sometimes flag legitimate "
)

// legacyRefusalModel matches the models whose refusal Claude Code words
// as "<model> can't help with this".
var legacyRefusalModel = regexp.MustCompile(`haiku-[34]|claude-3|sonnet-4|sonnet-5(?:$|[^-\d]|-\d{8})|opus-4|mythos`)

func refusalFamily(model string) string {
	m := strings.ToLower(model)
	switch {
	case legacyRefusalModel.MatchString(m):
		return "legacy"
	case strings.Contains(m, "opus-5-5"):
		return "opus-5-5"
	case strings.Contains(m, "opus-5-6"):
		return "opus-5-6"
	case strings.Contains(m, "sonnet-5-5"):
		return "sonnet-5-5"
	case strings.Contains(m, "sonnet-5-6"):
		return "sonnet-5-6"
	case strings.Contains(m, "fable-5"):
		return "fable-5"
	case regexp.MustCompile(`opus-5(?:$|[^-\d]|-\d{8})`).MatchString(m):
		return "opus-5"
	}
	return ""
}

// refusalSession is the wording for the categories a model family is
// the first of its line to be stopped for: where ("" for none) and
// whether the family has the wording for the category.
func refusalSession(family, category string) (where string, ok bool) {
	switch family + "/" + category {
	case "opus-5-5/cyber", "opus-5-5/bio", "opus-5-5/frontier_llm":
		return "", true
	case "opus-5-6/frontier_llm":
		return " on an Opus model", true
	case "sonnet-5-5/cyber", "sonnet-5-6/bio":
		return " on a Sonnet model", true
	}
	return "", false
}

// RefusalText is Claude Code's API error text of a refused response;
// name is the model as the user knows it.
func RefusalText(model, name, requestID string, r RefusalInfo) string {
	learn := "Learn more: "
	if r.Interactive && r.Feedback {
		learn = "Send feedback with /feedback or learn more: "
	}
	you := learn
	if r.Interactive && !r.Feedback {
		you = "You can learn more: "
	}
	family := refusalFamily(model)
	steps := "- To hand off work, ask for a summary of what was done and what's left.\n" +
		"- If a new session is flagged too, check CLAUDE.md and skills for an instruction like this."
	if r.Interactive {
		steps = "- To save the conversation to a file, run /export.\n" + steps
	}
	const looked = "It looked like a request for Claude's internal reasoning. Asking for its thinking, a context dump or a session transcript can trigger this."
	flagged := name + "'s safeguards flagged this message (" + usagePolicyURL + ")."
	var b strings.Builder
	b.WriteString(APIErrorPrefix + ": ")
	switch {
	case family == "legacy" && r.Category == "cyber":
		b.WriteString(name + "'s safeguards flagged this message. " + refusalBroad + "cybersecurity work. " + learn + cyberSafeguardsURL)
	case family == "legacy" && r.Category == "reasoning_extraction":
		b.WriteString(name + " can't help with this. Start a new session to continue.\n\n" + looked + "\n" + steps +
			"\n\nHow to reword it: " + reasoningDocsURL + "\n\n" + learn + usagePolicyURL)
	case family == "legacy":
		b.WriteString(name + " can't help with this. Start a new session to continue.\n\n" + learn + usagePolicyURL)
	case r.Category == "reasoning_extraction":
		start := "Start a new session, or later messages can be flagged too. Then:"
		if r.Interactive {
			start = "Double press esc and rewind to before that request, or later messages can be flagged too. Then:"
		}
		b.WriteString(flagged + "\n\n" + looked + "\n\n" + start + "\n" + steps + "\n\n" + you + reasoningDocsURL)
	default:
		if where, ok := refusalSession(family, r.Category); ok {
			why := ""
			switch r.Category {
			case "cyber":
				why = ", which can sometimes flag non-cybersecurity work"
			case "bio":
				why = ", which can sometimes flag biology-research-adjacent work"
			}
			b.WriteString(name + "'s safeguards flagged this session (" + usagePolicyURL + "). You may be seeing this for the first time" + where + ": " +
				name + " is more capable and has stronger safeguards as a result" + why +
				". We're improving these safeguards to reduce the amount of incorrectly flagged messages. sxh can't respond to your last message with " + name + ".")
		} else {
			why := "This sometimes happens with safe, normal conversations."
			switch r.Category {
			case "cyber":
				why = refusalBroad + "coding and cybersecurity tasks."
			case "bio":
				why = refusalBroad + "biology tasks."
			}
			b.WriteString(flagged + " " + why + " sxh can't respond to this message with " + name + ".")
		}
		next := "Try rephrasing the request in a new session or change your model."
		if r.Interactive {
			next = "Double press esc to edit your last message, or try a different model with /model."
		}
		article := "8106465"
		switch family {
		case "opus-5":
			article = "16049681"
		case "fable-5":
			article = "15363606"
		}
		b.WriteString("\n\n" + next + "\n\n" + you + "https://support.claude.com/en/articles/" + article)
	}
	if r.Category != "" {
		b.WriteString("\n\nDetails: `[" + r.Category + "]`")
	}
	if requestID != "" {
		b.WriteString("\n\nRequest ID: " + requestID)
	}
	if r.MessageID != "" {
		b.WriteString("\n\nMessage ID: " + r.MessageID)
	}
	return b.String()
}
