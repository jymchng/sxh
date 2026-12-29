package claudemodel

import (
	"strings"
	"time"
)

// What Claude Code 2.1.358 knows of a Claude model id without asking
// anyone: whether it recognizes it, whether the model is retired, and
// whether it runs the latest Opus in its place. All of it was read from
// its stderr under -p, one run a model id, with the network dead
// (docs/cc-parity/captures/cc-2.1.358/model-notices).

// recognizedModels are the ids Claude Code recognizes, in Canonical
// form. The list is closed: `claude-opus-4-9`, `claude-opus-5-7`,
// `claude-haiku-5`, `claude-sonnet-6`, `claude-2.1` and
// `claude-instant-1.2` are answered "doesn't recognize the model".
var recognizedModels = map[string]bool{
	"claude-3-opus": true, "claude-3-sonnet": true, "claude-3-haiku": true,
	"claude-3-5-haiku": true, "claude-3-5-sonnet": true, "claude-3-7-sonnet": true,
	"claude-haiku-4-5": true, "claude-haiku-5-5": true,
	"claude-sonnet-4-0": true, "claude-sonnet-4-5": true, "claude-sonnet-4-6": true,
	"claude-sonnet-5": true, "claude-sonnet-5-5": true, "claude-sonnet-5-6": true,
	"claude-opus-4-0": true, "claude-opus-4-1": true, "claude-opus-4-5": true, "claude-opus-4-6": true,
	"claude-opus-4-7": true, "claude-opus-4-8": true,
	"claude-opus-5": true, "claude-opus-5-5": true, "claude-opus-5-6": true,
	"claude-fable-5": true, "claude-fable-5-1": true, "claude-fable-5-2": true,
	"claude-mythos-5": true, "claude-mythos-5-1": true, "claude-mythos-5-2": true,
}

// noticeID is model as the notices compare it: Canonical, without a
// Vertex "@version".
func noticeID(model string) string {
	m, _, _ := strings.Cut(strings.TrimSpace(model), "@")
	return Canonical(m)
}

// Recognized reports a model id Claude Code knows by itself, in any
// case, with a date, a cloud prefix or the [1m] marker, and its own
// aliases (opus, sonnet[1m], opusplan, …).
func Recognized(model string) bool {
	return recognizedModels[noticeID(model)] || IsAlias(model)
}

// retirements are the models Claude Code names as retired, or as soon
// to be: the name it prints and the day.
var retirements = map[string]struct {
	name string
	day  time.Time
}{
	"claude-3-opus":     {"Claude 3 Opus", day(2026, 1, 5)},
	"claude-3-5-sonnet": {"Claude 3.5 Sonnet", day(2025, 10, 28)},
	"claude-3-5-haiku":  {"Claude 3.5 Haiku", day(2026, 2, 19)},
	"claude-3-7-sonnet": {"Claude 3.7 Sonnet", day(2026, 2, 19)},
	"claude-sonnet-4-0": {"Claude Sonnet 4", day(2026, 6, 15)},
	"claude-opus-4-0":   {"Claude Opus 4", day(2026, 6, 15)},
	"claude-sonnet-4-5": {"Claude Sonnet 4.5", day(2026, 11, 30)},
	"claude-opus-4-5":   {"Claude Opus 4.5", day(2027, 1, 22)},
}

func day(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

// Retirement reports the name Claude Code gives a model it knows as
// retired or soon to be, and the day (ok false for any other model, and
// for one LegacyRemap replaces).
func Retirement(model string) (name string, on time.Time, ok bool) {
	if _, remapped := LegacyRemap(model); remapped {
		return "", time.Time{}, false
	}
	r, ok := retirements[noticeID(model)]
	return r.name, r.day, ok
}

// RetirementNotice is Claude Code's line for a model that is retired
// or will be ("" for any other): `⚠ Claude 3.5 Sonnet was retired on
// October 28, 2025. Consider switching to a newer model.`, and
// `… will be retired on January 22, 2027. …` before the day. A model
// that LegacyRemap replaces has the remap's line instead.
func RetirementNotice(model string, now time.Time) string {
	if _, remapped := LegacyRemap(model); remapped {
		return ""
	}
	r, ok := retirements[noticeID(model)]
	if !ok {
		return ""
	}
	verb := "was retired on"
	if now.Before(r.day) {
		verb = "will be retired on"
	}
	return "⚠ " + r.name + " " + verb + " " + r.day.Format("January 2, 2006") + ". Consider switching to a newer model."
}

// LegacyRemap reports a model id that Claude Code runs as the latest
// Opus instead: Opus 4 by its dated id or as claude-opus-4-0, and Opus
// 4.1 (`claude-opus-4` alone is not: it gets the retirement line).
// to is the alias of the model that runs.
func LegacyRemap(model string) (to string, ok bool) {
	m := strings.ToLower(strings.TrimSpace(model))
	if m == "claude-opus-4" || m == "claude-opus-4[1m]" {
		return "", false
	}
	switch noticeID(m) {
	case "claude-opus-4-0", "claude-opus-4-1":
		return "opus", true
	}
	return "", false
}
