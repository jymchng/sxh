package transcript

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/handback"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// A web fetch through the built-in web-fetch agent (Agent with
// subagent_type "web-fetch", behind CLAUDE_CODE_WEB_FETCH_AGENT) is
// drawn as one tool call, not as a subagent (Claude Code 2.1.353,
// D353-103; live: docs/cc-parity/captures/cc-2.1.353/web-fetch-agent):
//
//	● Fetch(https://example.com/page)
//	  ⎿  Fetching…
//	     (ctrl+b to run in background)
//
// and when it is done one of
//
//	⎿  Received 31 bytes
//	⎿  1 of 2 pages not fetched
//	⎿  Not fetched
//
// The argument is the first address in the agent's prompt (the call's
// description when the prompt has none). `Received` gives the size of
// the agent's report, in bold; the two other rows are dim and say that
// some, or all, of the pages the agent asked for did not come. The
// detailed view (ctrl+o) keeps the agent's rows: its prompt, its calls
// and its report.
func init() { RegisterItemOverride(state.ItemToolCall, renderWebFetchAgent) }

// WebFetchAgentType is the built-in agent's type.
const WebFetchAgentType = "web-fetch"

type webFetchAgentArgs struct {
	Type        string `json:"subagent_type"`
	Prompt      string `json:"prompt"`
	Description string `json:"description"`
}

// isWebFetchAgentCall reports an Agent call that starts the web-fetch
// agent.
func isWebFetchAgentCall(it *state.Item) bool {
	if it == nil || it.Type != state.ItemToolCall {
		return false
	}
	_, name, args := toolCall(it)
	if name != "Agent" || !strings.Contains(string(args), WebFetchAgentType) {
		return false
	}
	var a webFetchAgentArgs
	return json.Unmarshal(args, &a) == nil && a.Type == WebFetchAgentType
}

var promptURLRe = regexp.MustCompile(`https?://[^\s<>"'` + "`" + `]+`)

// webFetchAgentArg is the header's argument: the first address of the
// prompt, without the punctuation that ends its sentence.
func webFetchAgentArg(a webFetchAgentArgs) string {
	if u := promptURLRe.FindString(a.Prompt); u != "" {
		return strings.TrimRight(u, ".,;:!?)]}")
	}
	return a.Description
}

// webFetchAgentData is what the daemon says about the pages of a
// finished web fetch (the tool_result's web_fetch): how many the agent
// asked for, how many did not come, and the size of its report.
type webFetchAgentData struct {
	Pages      int   `json:"pages"`
	NotFetched int   `json:"not_fetched"`
	Bytes      int64 `json:"bytes"`
}

func webFetchAgentDataOf(result *state.Item) (webFetchAgentData, bool) {
	var c struct {
		WebFetch *webFetchAgentData `json:"web_fetch"`
	}
	if result == nil || json.Unmarshal(result.Content, &c) != nil || c.WebFetch == nil {
		return webFetchAgentData{}, false
	}
	return *c.WebFetch, true
}

// agentReportBytes is the size of the report in an Agent result: the
// text under the hand-back frame (before the daemon's footer in a result
// written before 2026-12-22).
func agentReportBytes(out string) int64 {
	if p, ok := handback.Parse(out); ok {
		return int64(len(strings.TrimSpace(p.Report)))
	}
	if i := strings.LastIndex(out, "\n\n[subagent session "); i >= 0 {
		out = out[:i]
	}
	return int64(len(strings.TrimSpace(out)))
}

func renderWebFetchAgent(it *state.Item, c RenderCtx) ([]string, bool) {
	if c.O.Detailed || !isWebFetchAgentCall(it) {
		return nil, false
	}
	v := inspectTool(c.S, it)
	var a webFetchAgentArgs
	_ = json.Unmarshal(v.args, &a)
	out := fitLines(toolHeaderOf(v, "Fetch", webFetchAgentArg(a), c), c.W)
	sub := c.O.Theme.Spec(theme.Subtle)
	row := func(spans ...span) []string {
		return fitLines(resultBlock(wrapSpans(spans, c.W-ResultIndent, c.W-ResultIndent), c), c.W)
	}
	switch v.phase {
	case phasePending, phaseRunning, phaseApproval:
		out = append(out, row(span{text: "Fetching" + c.O.Glyphs.Ellipsis, sp: sub})...)
		if c.O.BackgroundHint != "" && c.O.Now.Sub(v.started()) >= BackgroundHintAfter {
			hint := wrapSpans([]span{{text: "(" + c.O.BackgroundHint + ")", sp: sub}}, c.W-ResultIndent, c.W-ResultIndent)
			ind := plainSpan(strings.Repeat(" ", ResultIndent))
			for i := range hint {
				hint[i] = hint[i].prefixed(ind)
			}
			out = append(out, fitLines(hint, c.W)...)
		}
		return out, true
	case phaseOK:
		d, known := webFetchAgentDataOf(v.result)
		switch {
		case known && d.Pages > 1 && d.NotFetched > 0 && d.NotFetched < d.Pages:
			return append(out, row(span{text: strconv.Itoa(d.NotFetched) + " of " + strconv.Itoa(d.Pages) + " pages not fetched", sp: sub})...), true
		case known && d.Pages > 0 && d.NotFetched >= d.Pages:
			return append(out, row(span{text: "Not fetched", sp: sub})...), true
		}
		n := d.Bytes
		if !known || n == 0 {
			n = agentReportBytes(v.output)
		}
		return append(out, row(plainSpan("Received "), span{text: webFileSize(n), sp: theme.Spec{Bold: true}})...), true
	case phaseError:
		if d, known := webFetchAgentDataOf(v.result); !known || d.Pages == 0 || d.NotFetched >= d.Pages {
			return append(out, row(span{text: "Not fetched", sp: sub})...), true
		}
	}
	// Interrupted, refused, cut: the rows every tool has.
	out = append(out, fitLines(toolRows(v, c), c.W)...)
	return out, true
}
