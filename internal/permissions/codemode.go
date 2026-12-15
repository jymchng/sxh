package permissions

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/codemode"
	"github.com/sxh-io/sxh/internal/tools"
)

// Code Mode (docs/protocol/code-mode.md): the REPL call itself needs no
// permission unless a rule names REPL; in auto mode the classifier reads
// the script once, and the inner calls it covers run without another
// review.

// ReplTool is Code Mode's tool.
const ReplTool = codemode.ToolName

// ReplAllowReason is the reason of a REPL call allowed without a prompt.
const ReplAllowReason = "REPL: no permission required"

// CoveredReason is the reason of an inner call auto mode's review of its
// script covers.
const CoveredReason = "covered by auto mode's review of the script"

// evaluateRepl decides a REPL call: an ask rule asks, auto mode has the
// classifier review the code, any other mode runs it.
func evaluateRepl(q Query, rs RuleSet, set func(Effect, Source, string, string) Verdict, finish func(Effect, Source, string, string) Verdict) Verdict {
	if r := firstMatch(rs.Settings, q, Ask); r != nil {
		v := finish(Ask, r.Source, r.ID, askRuleReason(r, q.Mode))
		v.UserAsk = v.Effect == Ask
		return v
	}
	if q.Mode == ModeAuto {
		v := finish(Ask, SourceDefault, "", codemode.AutoReviewReason)
		v.Classify = true
		return v
	}
	return set(Allow, SourceDefault, "", ReplAllowReason)
}

// scriptReview applies the review of the REPL script an inner call runs
// in (auto mode): a call the classifier would review runs when the
// values of its input are written out in the reviewed code, is refused
// otherwise (or asked when the person approved the code), and is refused
// when a PreToolUse hook changed it.
func scriptReview(ctx context.Context, req tools.CheckRequest, v Verdict) (Verdict, string, bool) {
	rv := tools.ScriptReviewFrom(ctx)
	if rv == nil || req.Tool == ReplTool || v.Effect != Ask || !v.Classify {
		return v, "", false
	}
	if tools.HookChanged(ctx) {
		v.Effect, v.Classify, v.Reason = Deny, false, codemode.HookChangedInner
		return v, tools.Bare(codemode.HookChangedInner), true
	}
	if WrittenOut(rv.Code, req.Input) {
		v.Effect, v.Classify, v.Source, v.RuleID, v.Reason = Allow, false, SourceClassifier, "", CoveredReason
		return v, "", true
	}
	if rv.ByPerson {
		// The person approved the code: what it does beyond what they
		// read is put to them.
		v.Classify = false
		return v, "", false
	}
	v.Effect, v.Classify, v.Reason = Deny, false, codemode.NotWrittenOut
	return v, tools.Bare(codemode.NotWrittenOut), true
}

// WrittenOut reports whether every value of a call's input is written
// out in code: each string (as it is or as a JSON string's text) and each
// number appears in it, and the code has no \u escape.
func WrittenOut(code string, input json.RawMessage) bool {
	if strings.Contains(code, `\u`) {
		return false
	}
	var v any
	if json.Unmarshal(input, &v) != nil {
		return false
	}
	var ok func(x any) bool
	ok = func(x any) bool {
		switch t := x.(type) {
		case string:
			if t == "" || strings.Contains(code, t) {
				return true
			}
			b, _ := json.Marshal(t)
			return strings.Contains(code, string(b[1:len(b)-1]))
		case float64:
			return strings.Contains(code, strconv.FormatFloat(t, 'f', -1, 64))
		case []any:
			for _, e := range t {
				if !ok(e) {
					return false
				}
			}
		case map[string]any:
			for _, e := range t {
				if !ok(e) {
					return false
				}
			}
		}
		return true
	}
	return ok(v)
}
