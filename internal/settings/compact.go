package settings

import (
	"encoding/json"
	"strconv"
	"strings"
)

// The compaction keys of a session's settings, read with Claude Code
// 2.1.337's rules (docs/protocol/history.md, "Automatic compaction").

// Compaction and token reminder keys (autoCompactEnabled,
// autoCompactWindow and idleCompaction are KeyAutoCompact,
// KeyAutoCompactWin and KeyIdleCompaction).
const (
	KeyPrecomputeCompaction = "precomputeCompactionEnabled"
	KeyTotalTokensReminder  = "totalTokensReminder"
	KeyTotalTokensBudget    = "totalTokensReminderBudget"
	KeyTotalTokensAfterUser = "totalTokensReminderAfterUserTurn"
)

// MinAutoCompactWindow is the smallest auto-compact window Claude Code
// accepts (100000 tokens).
const MinAutoCompactWindow = 100000

// scopesLowFirst lists the scopes from the lowest precedence to the
// highest: the daemon's own settings, then the files.
func scopesLowFirst() []Scope {
	out := []Scope{ScopeSystem}
	for i := len(Precedence) - 1; i >= 0; i-- {
		out = append(out, Precedence[i])
	}
	return out
}

// AutoCompactWindow is the auto-compact window the settings configure
// for model, in tokens: 0 when none is set or the applicable value is
// "auto" (the window tuned for the model). It follows Claude Code's
// merge: walking the files from the lowest precedence up, a file that
// sets the top-level autoCompactWindow replaces both the top-level
// value and every per-model value of the files below it with its own;
// a file that only sets modelSettings.<model>.autoCompactWindow adds
// to the per-model values. The per-model value of the model (its own
// canonical name; a dated, [1m] or provider spelling of it counts) wins
// over the top-level one.
func (s *Snapshot) AutoCompactWindow(model string) int64 {
	if s == nil {
		return 0
	}
	top := s.Entry(KeyAutoCompactWin)
	ms := s.Entry(KeyModelSettings)
	canon := canonicalModel(model)
	var def any
	byModel := map[string]any{}
	for _, sc := range scopesLowFirst() {
		own := map[string]any{}
		if ms != nil && ms.Set {
			for name, entry := range objectOf(ms.ByScope[sc]) {
				v, ok := objectOf(entry)[KeyAutoCompactWin]
				if !ok {
					continue
				}
				c := canonicalModel(name)
				if _, seen := own[c]; !seen || strings.EqualFold(name, c) {
					own[c] = v
				}
			}
		}
		if top != nil && top.Set {
			if v, ok := top.ByScope[sc]; ok {
				def, byModel = v, own
				continue
			}
		}
		for k, v := range own {
			byModel[k] = v
		}
	}
	v := def
	if mv, ok := byModel[canon]; ok && canon != "" {
		v = mv
	}
	return windowValue(v)
}

// windowValue reads one autoCompactWindow value: an integer of at least
// MinAutoCompactWindow; anything else ("auto", an invalid value) is 0.
func windowValue(v any) int64 {
	var n int64
	switch t := v.(type) {
	case int64:
		n = t
	case int:
		n = int64(t)
	case float64:
		if t != float64(int64(t)) {
			return 0
		}
		n = int64(t)
	case json.Number:
		i, err := t.Int64()
		if err != nil {
			return 0
		}
		n = i
	case string:
		return 0 // "auto"
	}
	if n < MinAutoCompactWindow {
		return 0
	}
	return n
}

// objectOf returns a JSON object value as a map (nil otherwise).
func objectOf(v any) map[string]any {
	switch t := v.(type) {
	case map[string]any:
		return t
	case json.RawMessage:
		var m map[string]any
		dec := json.NewDecoder(strings.NewReader(string(t)))
		dec.UseNumber()
		if dec.Decode(&m) == nil {
			return m
		}
	}
	return nil
}

// ParseAutoCompactWindow reads CLAUDE_CODE_AUTO_COMPACT_WINDOW as Claude
// Code does: a token count, optionally with a k or m suffix ("400k",
// "1m"); a value below MinAutoCompactWindow counts as the minimum; a
// value that is not a positive number is ignored (ok false).
func ParseAutoCompactWindow(v string) (tokens int64, ok bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	mult := 0.0
	switch strings.ToLower(v[len(v)-1:]) {
	case "k":
		mult = 1000
	case "m":
		mult = 1e6
	}
	var f float64
	var err error
	if mult > 0 {
		f, err = strconv.ParseFloat(strings.TrimSpace(v[:len(v)-1]), 64)
		f *= mult
	} else {
		f, err = strconv.ParseFloat(v, 64)
	}
	if err != nil || f < 1 || f > 1<<53 {
		return 0, false
	}
	n := int64(f + 0.5)
	if n < MinAutoCompactWindow {
		return MinAutoCompactWindow, true
	}
	return n, true
}

// Total tokens reminder modes (totalTokensReminder).
const (
	ReminderOff             = "off"
	ReminderInfinite        = "infinite"
	ReminderFixed           = "fixed"
	ReminderCountdown       = "countdown"
	ReminderPaddedCountdown = "padded-countdown"
)

// DefaultTotalTokensBudget is the starting budget of the padded
// countdown (totalTokensReminderBudget).
const DefaultTotalTokensBudget = 15000000

// TokensReminder is the total tokens reminder of a session's calls.
type TokensReminder struct {
	// Mode is one of the Reminder* modes.
	Mode string
	// Budget is the padded countdown's starting budget.
	Budget int64
	// AfterUserTurn: the reminder follows each regular user prompt too,
	// and the padded countdown starts again from Budget there.
	AfterUserTurn bool
}

func validReminderMode(v string) bool {
	switch v {
	case ReminderOff, ReminderInfinite, ReminderFixed, ReminderCountdown, ReminderPaddedCountdown:
		return true
	}
	return false
}

// TotalTokensReminder resolves the reminder of calls to model as Claude
// Code 2.1.337 does (bundle: Too, Tne, jMn, Eoo): each setting's
// environment variable (CLAUDE_CODE_TOTAL_TOKENS_REMINDER,
// _BUDGET, _AFTER_USER_TURN, read through lookup) wins over the setting
// (totalTokensReminder, totalTokensReminderBudget,
// totalTokensReminderAfterUserTurn); unset, the mode is padded-countdown
// for a model with the total_tokens_reminder capability
// (TokensReminderModel; the server-side default of the feature is
// padded-countdown) and off for any other, the budget is 15000000 and the
// reminder follows user prompts.
func (s *Snapshot) TotalTokensReminder(lookup func(string) (string, bool), model string) TokensReminder {
	get := func(name string) (string, bool) {
		if lookup == nil {
			return "", false
		}
		v, ok := lookup(name)
		return strings.TrimSpace(v), ok
	}
	r := TokensReminder{Mode: ReminderOff, Budget: DefaultTotalTokensBudget, AfterUserTurn: true}
	if v, _ := get("CLAUDE_CODE_TOTAL_TOKENS_REMINDER"); validReminderMode(v) {
		r.Mode = v
	} else if v, _ := s.String(KeyTotalTokensReminder); validReminderMode(v) {
		r.Mode = v
	} else if TokensReminderModel(model) {
		r.Mode = ReminderPaddedCountdown
	}
	envBudget := false
	if v, ok := get("CLAUDE_CODE_TOTAL_TOKENS_REMINDER_BUDGET"); ok {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			r.Budget, envBudget = n, true
		}
	}
	if e := s.Entry(KeyTotalTokensBudget); !envBudget && e != nil && e.Set {
		if n, ok := e.Value.(int64); ok && n > 0 {
			r.Budget = n
		}
	}
	if v, ok := get("CLAUDE_CODE_TOTAL_TOKENS_REMINDER_AFTER_USER_TURN"); ok {
		switch strings.ToLower(v) {
		case "1", "true", "yes", "on":
			r.AfterUserTurn = true
			return r
		case "0", "false", "no", "off":
			r.AfterUserTurn = false
			return r
		}
	}
	if v, set := s.Bool(KeyTotalTokensAfterUser); set {
		r.AfterUserTurn = v
	}
	return r
}

// tokensReminderModels are the models of Claude Code 2.1.337's catalog
// with the total_tokens_reminder capability, by canonical id (and the
// dated first-party id's canonical form where it differs). The newest
// models of each family (claude-sonnet-5-5 and -5-6,
// claude-opus-5-5 and -5-6, claude-fable-5-2, claude-mythos-5-2) lack it, and so does any model the
// catalog does not know: Claude Code sends them no reminder by default.
var tokensReminderModels = map[string]bool{
	"claude-3-5-haiku": true, "claude-haiku-4-5": true, "claude-haiku-5-5": true,
	"claude-3-5-sonnet": true, "claude-3-7-sonnet": true,
	"claude-sonnet-4-0": true, "claude-sonnet-4": true, "claude-sonnet-4-5": true,
	"claude-sonnet-4-6": true, "claude-sonnet-5": true,
	"claude-opus-4-0": true, "claude-opus-4": true, "claude-opus-4-1": true,
	"claude-opus-4-5": true, "claude-opus-4-6": true, "claude-opus-4-7": true,
	"claude-opus-4-8": true, "claude-opus-5": true,
	"claude-fable-5": true, "claude-fable-5-1": true,
	"claude-mythos-5": true, "claude-mythos-5-1": true,
}

// TokensReminderModel reports whether model has Claude Code's
// total_tokens_reminder capability (bundle: Tne, Fv over the model
// catalog), which turns the reminder on by default.
func TokensReminderModel(model string) bool {
	return tokensReminderModels[canonicalModel(model)]
}

// ClaudeModel reports whether a model id names a Claude model (a
// provider prefix, date or [1m] suffix aside).
func ClaudeModel(model string) bool {
	return strings.HasPrefix(canonicalModel(model), "claude-")
}

// KeyAutoCompactRaisedForLoad is Claude Code's flag-only key that lets
// a conversation's auto-compact window be raised to fit what loads with
// every request (OWN-051).
const KeyAutoCompactRaisedForLoad = "autoCompactRaisedForLoad"

// AutoCompactRaisedForLoad reports autoCompactRaisedForLoad as Claude
// Code 2.1.337 reads it (`fgd`: fe("flagSettings")?.autoCompactRaisedForLoad
// === true): from the flag settings only, true and nothing else. sxh's
// flag settings are a session's --settings and profile and the
// daemon's own --settings; the highest that sets the key decides.
func (s *Snapshot) AutoCompactRaisedForLoad() bool {
	if s == nil {
		return false
	}
	e := s.Entry(KeyAutoCompactRaisedForLoad)
	if e == nil || !e.Set {
		return false
	}
	for _, sc := range []Scope{ScopeFlag, ScopeProfile, ScopeSystem} {
		if v, ok := e.ByScope[sc]; ok {
			b, isBool := v.(bool)
			return isBool && b
		}
	}
	return false
}

// AutoCompactWindowOrigin is Claude Code's `Rde`: the scope of the
// highest-precedence settings file that sets an auto-compact window for
// model (its own per-model value, else its top-level one), and that
// value as a window (0 for "auto" or an invalid value). ok is false
// when no file sets one.
func (s *Snapshot) AutoCompactWindowOrigin(model string) (scope Scope, window int64, ok bool) {
	if s == nil {
		return "", 0, false
	}
	top := s.Entry(KeyAutoCompactWin)
	ms := s.Entry(KeyModelSettings)
	canon := canonicalModel(model)
	for _, sc := range Precedence {
		if ms != nil && ms.Set && canon != "" {
			var found any
			hit := false
			for name, entry := range objectOf(ms.ByScope[sc]) {
				v, has := objectOf(entry)[KeyAutoCompactWin]
				if !has || canonicalModel(name) != canon {
					continue
				}
				if !hit || strings.EqualFold(name, canon) {
					found, hit = v, true
				}
			}
			if hit {
				return sc, windowValue(found), true
			}
		}
		if top != nil && top.Set {
			if v, has := top.ByScope[sc]; has {
				return sc, windowValue(v), true
			}
		}
	}
	return "", 0, false
}
