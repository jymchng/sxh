package automodesetup

import (
	"context"
	_ "embed"
	"encoding/json"
	"strings"
)

// promptTemplate is Claude Code 2.1.339's system prompt of the proposal
// call, with sxh's names.
//
//go:embed prompt.txt
var promptTemplate string

const (
	proposeMaxTokens = 4096
	// thinkingHeadroom is added when the model's thinking cannot be
	// turned off for the call: it spends output tokens before the JSON.
	thinkingHeadroom = 28672

	repairPrompt = "Please fix up the formatting of this incorrect JSON: your previous reply could not be parsed as a proposal. Re-emit the same proposal as a single raw JSON object with exactly the six required keys (environment, allow, soft_deny, hard_deny, remove_from_permissions_allow, notes), each an array of strings — no surrounding prose, no code fence, no other keys."
)

// ProposalSchema is the JSON schema of the model's answer.
const ProposalSchema = `{"type":"object","properties":{"environment":{"type":"array","items":{"type":"string"}},"allow":{"type":"array","items":{"type":"string"}},"soft_deny":{"type":"array","items":{"type":"string"}},"hard_deny":{"type":"array","items":{"type":"string"}},"remove_from_permissions_allow":{"type":"array","items":{"type":"string"}},"notes":{"type":"array","items":{"type":"string"}}},"required":["environment","allow","soft_deny","hard_deny","remove_from_permissions_allow","notes"],"additionalProperties":false}`

// Proposal is what the model drafted, cleaned and checked.
type Proposal struct {
	Environment                []string `json:"environment"`
	Allow                      []string `json:"allow"`
	SoftDeny                   []string `json:"soft_deny"`
	HardDeny                   []string `json:"hard_deny"`
	RemoveFromPermissionsAllow []string `json:"remove_from_permissions_allow"`
	Notes                      []string `json:"notes"`
	Mode                       string   `json:"mode"`
	Scope                      string   `json:"scope,omitempty"`
}

// AutoMode is the block the proposal writes when accepted.
func (p Proposal) AutoMode() *AutoMode {
	a := &AutoMode{Environment: p.Environment}
	if len(p.Allow) > 0 {
		a.Allow = p.Allow
	}
	if len(p.SoftDeny) > 0 {
		a.SoftDeny = p.SoftDeny
	}
	if len(p.HardDeny) > 0 {
		a.HardDeny = p.HardDeny
	}
	return a
}

// Failure is a proposal that could not be made. Code is Claude Code's:
// recon_failed, aborted, no_model, truncated, refused, unexpected_stop,
// api_failed, parse_failed, invalid_proposal, unknown_removal.
type Failure struct {
	Code   string `json:"code"`
	Reason string `json:"reason"`
}

func (f *Failure) Error() string { return f.Reason }

// Message is one turn of the proposal call.
type Message struct {
	Role    string
	Content string
}

// ModelRequest is the proposal call.
type ModelRequest struct {
	System    string
	Messages  []Message
	MaxTokens int // without thinking headroom; see ThinkingHeadroom
	Schema    string
}

// ThinkingHeadroom is what a caller adds to MaxTokens when it cannot
// turn the model's thinking off.
const ThinkingHeadroom = thinkingHeadroom

// ModelReply is the model's answer. StopReason is "" or "end_turn" for
// a finished answer, "max_tokens" for a cut one, "refusal" for a
// refusal.
type ModelReply struct {
	Text       string
	StopReason string
}

// ModelFunc calls a model. attempt 0 is the model of auto mode's own
// checks; attempt 1, tried when that call fails, the session's model.
type ModelFunc func(ctx context.Context, attempt int, req ModelRequest) (ModelReply, error)

// ProposeOptions are the inputs of Propose.
type ProposeOptions struct {
	Answers Answers
	Dir     string
	Deps    Deps
	Call    ModelFunc
	// Attempts is 1, or 2 when a second model can take over.
	Attempts int
	// Gather replaces the scan (tests).
	Gather func(ctx context.Context, dir string, c Consent, d Deps) (string, error)
}

// SystemPrompt is the system prompt of the proposal call.
func SystemPrompt(a Answers, shipped RuleDefaults) string {
	scope := "all projects"
	if a.Scope == "project" {
		scope = "just this project"
	}
	var fallbacks []string
	for _, e := range shipped.Environment {
		// An entry that only says nothing is configured is no fallback.
		if i := strings.Index(e, "**: "); i >= 0 && strings.HasPrefix(e[i+4:], "none configured") {
			continue
		}
		fallbacks = append(fallbacks, "- "+e)
	}
	return strings.NewReplacer(
		"{{posture}}", a.Posture,
		"{{plan}}", "subscription plan unknown — no signal",
		"{{scope}}", scope,
		"{{depth}}", a.Depth,
		"{{fallbacks}}", strings.Join(fallbacks, "\n"),
	).Replace(promptTemplate)
}

// Propose scans and asks the model for a proposal. The error is a
// *Failure.
func Propose(ctx context.Context, o ProposeOptions) (*Proposal, error) {
	gather := o.Gather
	if gather == nil {
		gather = Gather
	}
	recon, err := gather(ctx, o.Dir, ConsentOf(o.Answers), o.Deps)
	if ctx.Err() != nil {
		return nil, &Failure{"aborted", "Cancelled."}
	}
	if err != nil {
		return nil, &Failure{"recon_failed", "Couldn’t scan the repo and recent sessions. Re-run to try again, and check --debug for details."}
	}
	if o.Call == nil || o.Attempts < 1 {
		return nil, &Failure{"no_model", "No model is available for the scan in this session’s auto-mode configuration. Check with whoever manages your organization’s models, or re-run after it changes."}
	}
	system := SystemPrompt(o.Answers, o.Deps.Shipped)
	attempt := 0
	ask := func(msgs []Message) (string, *Failure) {
		reply, err := o.Call(ctx, attempt, ModelRequest{System: system, Messages: msgs, MaxTokens: proposeMaxTokens, Schema: ProposalSchema})
		if err != nil {
			if ctx.Err() != nil {
				return "", &Failure{"aborted", "Cancelled."}
			}
			return "", &Failure{"api_failed", "The model call didn’t complete. This is usually temporary — re-run to try again."}
		}
		switch reply.StopReason {
		case "", "end_turn", "stop":
			return reply.Text, nil
		case "refusal":
			return "", &Failure{"refused", "The model declined to draft a proposal from what was gathered. Re-running with the same scope is unlikely to help — try a narrower scope."}
		case "max_tokens", "length", "model_context_window_exceeded":
			return "", &Failure{"truncated", "The proposal was cut off before it finished. Re-run to try again."}
		}
		return "", &Failure{"unexpected_stop", "The proposal was cut off before it finished. Re-run to try again."}
	}
	first := []Message{{"user", recon}}
	text, fail := ask(first)
	if fail != nil && fail.Code == "api_failed" && ctx.Err() == nil && o.Attempts > 1 {
		attempt = 1
		text, fail = ask(first)
	}
	if fail != nil {
		return nil, fail
	}
	p, _, fail := ParseProposal(text, o.Deps.Bypassing)
	if fail != nil && fail.Code == "parse_failed" && strings.TrimSpace(text) != "" {
		again, f2 := ask(append(first, Message{"assistant", text}, Message{"user", repairPrompt}))
		if f2 != nil {
			if f2.Code == "aborted" {
				return nil, f2
			}
		} else if p2, _, f3 := ParseProposal(again, o.Deps.Bypassing); f3 == nil {
			p, fail = p2, nil
		}
	}
	if fail != nil {
		return nil, fail
	}
	if f := checkRemovals(p.RemoveFromPermissionsAllow, recon); f != nil {
		return nil, f
	}
	p.Mode, p.Scope = "append", o.Answers.Scope
	return p, nil
}

// unfence drops a ```json fence around the model's answer.
func unfence(s string) string {
	t := strings.TrimSpace(s)
	if !strings.HasPrefix(t, "```") {
		return t
	}
	if i := strings.IndexByte(t, '\n'); i >= 0 {
		t = t[i+1:]
	} else {
		return t
	}
	if i := strings.LastIndex(t, "```"); i >= 0 {
		t = t[:i]
	}
	return strings.TrimSpace(t)
}

// ParseProposal reads and checks the model's JSON. bypassing reports a
// permission rule auto mode would not honor: such an entry is dropped
// from allow and counted in dropped.
func ParseProposal(text string, bypassing func(string) bool) (p *Proposal, dropped int, fail *Failure) {
	shape := &Failure{"parse_failed", "The model returned a proposal in an unexpected shape. Re-run to try again."}
	var raw struct {
		Environment                *[]string `json:"environment"`
		Allow                      *[]string `json:"allow"`
		SoftDeny                   *[]string `json:"soft_deny"`
		HardDeny                   *[]string `json:"hard_deny"`
		RemoveFromPermissionsAllow *[]string `json:"remove_from_permissions_allow"`
		Notes                      *[]string `json:"notes"`
		Mode                       *string   `json:"mode"`
		Scope                      *string   `json:"scope"`
	}
	if json.Unmarshal([]byte(unfence(text)), &raw) != nil {
		return nil, 0, shape
	}
	for _, l := range []*[]string{raw.Environment, raw.Allow, raw.SoftDeny, raw.HardDeny, raw.RemoveFromPermissionsAllow, raw.Notes} {
		if l == nil {
			return nil, 0, shape
		}
	}
	if len(*raw.Environment) == 0 || raw.Mode != nil && *raw.Mode != "append" && *raw.Mode != "replace" || raw.Scope != nil && !oneOf(*raw.Scope, Scopes) {
		return nil, 0, shape
	}
	clean := func(l []string) []string {
		out := []string{}
		for _, e := range l {
			if e = stripSelectors(e); strings.TrimSpace(e) != "" {
				out = append(out, e)
			}
		}
		return out
	}
	p = &Proposal{Environment: clean(*raw.Environment), Allow: clean(*raw.Allow), SoftDeny: clean(*raw.SoftDeny), HardDeny: clean(*raw.HardDeny),
		Notes: clean(*raw.Notes), RemoveFromPermissionsAllow: []string{}, Mode: "append"}
	if raw.Mode != nil {
		p.Mode = *raw.Mode
	}
	if raw.Scope != nil {
		p.Scope = *raw.Scope
	}
	seen := map[string]bool{}
	for _, r := range *raw.RemoveFromPermissionsAllow {
		if strings.TrimSpace(stripSelectors(r)) != "" && !seen[r] {
			seen[r] = true
			p.RemoveFromPermissionsAllow = append(p.RemoveFromPermissionsAllow, r)
		}
	}
	before := len(p.Allow)
	if before <= maxEntries && bypassing != nil {
		kept := []string{}
		for _, e := range p.Allow {
			if e == Defaults || jsLen(e) > maxEntryLen || !bypassing(e) {
				kept = append(kept, e)
			}
		}
		p.Allow = kept
	}
	dropped = before - len(p.Allow)
	if msg := Validate(WriteInput{AutoMode: p.AutoMode(), RemoveFromPermissionsAllow: p.RemoveFromPermissionsAllow}); msg != "" {
		return nil, dropped, &Failure{"invalid_proposal", msg}
	}
	if msg := checkEntries("notes", p.Notes); msg != "" {
		return nil, dropped, &Failure{"invalid_proposal", msg}
	}
	for _, l := range []*[]string{&p.Allow, &p.SoftDeny, &p.HardDeny} {
		only := len(*l) > 0
		for _, e := range *l {
			if e != Defaults {
				only = false
			}
		}
		if only {
			*l = []string{}
		}
	}
	if dropped > 0 && len(p.Notes) < maxEntries {
		p.Notes = append(p.Notes, "Dropped "+itoa(dropped)+" proposed allow "+plural(dropped, "entry", "entries")+" — too broad for auto mode to honor safely.")
	}
	return p, dropped, nil
}

// flaggedLists returns the two flagged lists of the recon block.
func flaggedLists(recon string) []string {
	var out []string
	for _, head := range []string{headBypassing, headDestructive} {
		i := strings.Index(recon, "\n"+head+"\n")
		if i == -1 {
			continue
		}
		rest := recon[i+len(head)+1:]
		end := len(rest)
		for _, mark := range []string{"\n### ", "\n#### "} {
			if j := strings.Index(rest, mark); j != -1 && j < end {
				end = j
			}
		}
		out = append(out, rest[:end])
	}
	return out
}

// checkRemovals refuses a removal of a rule the scan did not flag.
func checkRemovals(removals []string, recon string) *Failure {
	if len(removals) == 0 {
		return nil
	}
	lists := flaggedLists(recon)
next:
	for _, r := range removals {
		for _, l := range lists {
			if strings.Contains(l, "\n- `"+r+"`") {
				continue next
			}
		}
		return &Failure{"unknown_removal", "The proposal offered to remove a permissions.allow rule the scan of your settings didn’t flag, so it wasn’t kept. Re-run to try again, or try a narrower scope if it keeps happening."}
	}
	return nil
}
