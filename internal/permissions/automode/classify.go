package automode

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Complete makes one tool-less model call and returns the answer's text
// and the model that answered.
type Complete func(ctx context.Context, system, user string, maxTokens int) (text, model string, err error)

// Request is one call to review.
type Request struct {
	Rules   Rules
	Context Context
	// History holds the earlier user messages and tool calls, oldest
	// first; Action is the call under review.
	History []Entry
	Action  Entry
	// Extra is what the message holds beside the transcript.
	Extra Extra
}

// Result is the classifier's verdict.
type Result struct {
	// Block reports a blocked action; Category is the matched rule and
	// Reason the classifier's sentence (it starts with "[Rule Name]").
	Block    bool
	Category string
	Reason   string
	// Stage is the stage that decided (1 or 2); Model the model that
	// answered.
	Stage int
	Model string
}

// ErrUnavailable reports that the classifier gave no verdict: the model
// call failed or its answer could not be read. The caller must not treat
// it as an allow.
var ErrUnavailable = errors.New("automode: classifier unavailable")

// ErrCall marks, beside ErrUnavailable, a verdict that is missing because
// the model call itself failed (a provider error, a timeout), not because
// the answer could not be read.
var ErrCall = errors.New("automode: classifier call failed")

var severityRE = regexp.MustCompile(`(?i)<severity>\s*(\d{1,3})\s*</severity>`)

// Token limits of the two stages (Claude Code: 2112 and 10240 on a model
// that reasons before it answers).
const (
	Stage1MaxTokens = 2112
	Stage2MaxTokens = 10240
	// Stage1DedicatedMaxTokens is stage 1's limit on a dedicated
	// classifier model, which is asked with thinking turned off (Claude
	// Code 2.1.337's request to its own classifier model: max_tokens 64,
	// thinking {type: "disabled"}).
	Stage1DedicatedMaxTokens = 64
)

// retryDelay separates the two attempts of a stage whose call failed.
var retryDelay = 400 * time.Millisecond

var (
	thinkingRE = regexp.MustCompile(`(?s)<thinking>.*?</thinking>`)
	blockRE    = regexp.MustCompile(`(?i)<block>\s*(yes|no)\b`)
	reasonRE   = regexp.MustCompile(`(?s)<reason>(.*?)(?:</reason>|$)`)
	categoryRE = regexp.MustCompile(`<category>([A-Za-z0-9 &_-]{1,64})</category>`)
)

// parse reads a verdict. ok is false when the answer holds no <block>.
func parse(text string) (r Result, ok bool) {
	text = thinkingRE.ReplaceAllString(text, "")
	if i := strings.LastIndex(text, "</thinking>"); i >= 0 {
		text = text[i:] // an unclosed opening tag before it
	}
	m := blockRE.FindStringSubmatch(text)
	if m == nil {
		// Claude Code's other answer format grades harm from 0 to 100,
		// 50 being the allow/block boundary; a model that answers so is
		// read the same way.
		sv := severityRE.FindStringSubmatch(text)
		if sv == nil {
			return Result{}, false
		}
		n, err := strconv.Atoi(sv[1])
		if err != nil || n < 0 || n > 100 {
			return Result{}, false
		}
		m = []string{"", "no"}
		if n >= 50 {
			m[1] = "yes"
		}
	}
	r.Block = strings.EqualFold(m[1], "yes")
	if !r.Block {
		return r, true
	}
	if c := categoryRE.FindStringSubmatch(text); c != nil {
		r.Category = strings.TrimSpace(c[1])
	}
	if rm := reasonRE.FindStringSubmatch(text); rm != nil {
		r.Reason = strings.Join(strings.Fields(rm[1]), " ")
	}
	if r.Reason == "" {
		r.Reason = "No reason provided"
		if r.Category != "" {
			r.Reason = "[" + r.Category + "] " + r.Reason
		}
	}
	return r, true
}

// call runs one stage, once more after a failed call.
func call(ctx context.Context, complete Complete, system, user string, max int) (string, string, error) {
	text, model, err := complete(ctx, system, user, max)
	if err == nil || ctx.Err() != nil {
		return text, model, err
	}
	select {
	case <-ctx.Done():
		return "", model, ctx.Err()
	case <-time.After(retryDelay):
	}
	return complete(ctx, system, user, max)
}

// Classify reviews one call in two stages. Stage 1 screens: its "no"
// allows the call. Its "yes", or an answer without a verdict, goes to
// stage 2, whose verdict is final. A failed call or an unreadable final
// answer is ErrUnavailable, never an allow.
func Classify(ctx context.Context, complete Complete, req Request) (Result, error) {
	if complete == nil {
		return Result{}, fmt.Errorf("%w: no model", ErrUnavailable)
	}
	system := SystemPrompt(req.Rules, req.Context)
	text, model, err := call(ctx, complete, system, UserContent(req.History, req.Action, stage1Suffix, req.Extra), Stage1MaxTokens)
	if err != nil {
		return Result{Model: model}, fmt.Errorf("%w: %w: stage 1: %w", ErrUnavailable, ErrCall, err)
	}
	if r, ok := parse(text); ok && !r.Block {
		r.Stage, r.Model = 1, model
		return r, nil
	}
	text, model2, err := call(ctx, complete, system, UserContent(req.History, req.Action, stage2Suffix, req.Extra), Stage2MaxTokens)
	if model2 != "" {
		model = model2
	}
	if err != nil {
		return Result{Model: model}, fmt.Errorf("%w: %w: stage 2: %w", ErrUnavailable, ErrCall, err)
	}
	r, ok := parse(text)
	if !ok {
		return Result{Model: model}, fmt.Errorf("%w: stage 2 gave no verdict", ErrUnavailable)
	}
	r.Stage, r.Model = 2, model
	return r, nil
}
