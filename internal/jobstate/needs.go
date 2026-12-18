package jobstate

import (
	"encoding/json"
	"regexp"
	"strings"
)

// What a session waiting on its user needs, in Claude Code's words (the
// state file's "needs", the agents view's row text). Claude Code 2.1.337
// builds it in Qo (a permission prompt) and d7r (AskUserQuestion); the
// same texts are on the rows of Claude Code 2.1.351 (probe 2026-12-18,
// docs/cc-parity/captures/cc-2.1.351/hubstate): `approve Bash: touch
// perm.txt`, `answer: Which colour do you want? (Red · Blue)`.

// SandboxNetworkTool is the tool name of the sandbox's network prompt
// (permissions.SandboxNetworkTool).
const SandboxNetworkTool = "SandboxNetworkAccess"

// ApprovalNeeds is the needs of a pending permission prompt for tool
// with input: `approve <tool>: <command|file_path|url>`, `approve <tool>`
// when the input has none of them (or the name holds it), `approve plan`
// for ExitPlanMode, the question of an AskUserQuestion, and `allow
// network: <host>` for the sandbox's network prompt (Claude Code
// 2.1.337 wKe, worker status "sandbox request": `allow network:
// ${pendingSandboxRequest.host}`; the string is in 2.1.351).
func ApprovalNeeds(tool string, input json.RawMessage) string {
	switch tool {
	case "AskUserQuestion":
		return QuestionNeeds(input)
	case "ExitPlanMode":
		return "approve plan"
	case SandboxNetworkTool:
		var in struct {
			Host any `json:"host"`
		}
		_ = json.Unmarshal(input, &in)
		if h, ok := in.Host.(string); ok && strings.TrimSpace(h) != "" {
			return OneLine("allow network: " + h)
		}
		return "allow network"
	}
	var in struct {
		Command  any `json:"command"`
		FilePath any `json:"file_path"`
		URL      any `json:"url"`
	}
	_ = json.Unmarshal(input, &in)
	subject := ""
	for _, v := range []any{in.Command, in.FilePath, in.URL} {
		if s, ok := v.(string); ok {
			subject = s
			break
		}
	}
	if subject != "" && !strings.Contains(tool, subject) {
		return OneLine("approve " + tool + ": " + subject)
	}
	return "approve " + tool
}

// QuestionNeeds is the needs of an AskUserQuestion (Claude Code's d7r):
// `answer: <first question> (<its option labels joined by " · ">)`, or
// `answer question` without a question. payload holds "questions".
func QuestionNeeds(payload json.RawMessage) string {
	var p struct {
		Questions []struct {
			Question any `json:"question"`
			Options  []struct {
				Label any `json:"label"`
			} `json:"options"`
		} `json:"questions"`
	}
	_ = json.Unmarshal(payload, &p)
	first, labels := "", ""
	for _, q := range p.Questions {
		text, ok := q.Question.(string)
		if !ok {
			continue
		}
		if first == "" {
			first = text
		}
		var ls []string
		for _, o := range q.Options {
			if l, ok := o.Label.(string); ok {
				ls = append(ls, l)
			}
		}
		if len(ls) > 0 && labels == "" {
			labels = strings.Join(ls, " · ")
		}
		if labels != "" {
			break
		}
	}
	if first == "" {
		return "answer question"
	}
	if labels != "" {
		return OneLine("answer: " + first + " (" + labels + ")")
	}
	return OneLine("answer: " + first)
}

// ElicitationNeeds is the needs of an MCP server's elicitation: `MCP
// input: <server>` (Claude Code 2.1.337 wKe, worker status "input
// needed", and pKe: the server that asks; the string is in 2.1.351), or
// InputNeeds of its message when the server is not known.
func ElicitationNeeds(server, message string) string {
	if s := OneLine(server); s != "" {
		return OneLine("MCP input: " + s)
	}
	return InputNeeds(message)
}

// InputNeeds is the needs of a dialog other than a permission prompt:
// `awaiting input: <message>`, or `awaiting input` without one (Claude
// Code's text for a dialog of another kind).
func InputNeeds(message string) string {
	if m := OneLine(message); m != "" {
		return OneLine("awaiting input: " + m)
	}
	return "awaiting input"
}

// OneLine puts s on one line and cuts it to TextMax (Claude Code's ohe).
func OneLine(s string) string {
	return Clip(strings.Join(strings.Fields(s), " "), TextMax)
}

var (
	loginLead   = regexp.MustCompile(`^Please run /login · `)
	authLead    = regexp.MustCompile(`^Failed to authenticate\. `)
	loginInside = regexp.MustCompile(` · Please run /login( · |$)`)
)

// APIErrorDetail is the detail of a turn that failed at the API, from the
// error's message, as Claude Code's markApiFailure (Yr) writes it: the
// login hints taken out, on one line, cut to TextMax.
func APIErrorDetail(message string) string {
	g := loginLead.ReplaceAllString(message, "")
	g = authLead.ReplaceAllString(g, "")
	if m := loginInside.FindStringSubmatchIndex(g); m != nil {
		g = g[:m[0]] + g[m[2]:]
	}
	if g == "Not logged in" {
		g = ""
	}
	return OneLine(g)
}

// APIErrorState is the state of a turn that failed at the API (Claude
// Code's markApiFailure): Blocked with `<needs> · <detail>` as its needs
// (`API unavailable — retry · API Error: 529 Overloaded. …`), or Failed
// with no needs. detail is APIErrorDetail of the message.
func APIErrorState(kind, message string) (state, needs, detail string) {
	state, needs = APIErrorNeeds(kind, message)
	detail = APIErrorDetail(message)
	if state != Blocked {
		return state, "", detail
	}
	if detail != "" {
		needs += " · " + detail
	}
	return state, needs, detail
}
