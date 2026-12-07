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
