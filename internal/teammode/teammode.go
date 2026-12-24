// Package teammode holds the rule of an agent-team teammate's
// permission mode (Claude Code 2.1.337, functions Jto, ZVs, Wy, Bzn and
// via of its bundle; docs/cc-parity/knowledge/06-agents-and-background.md
// "Agent teams"). A teammate follows its lead's later acceptEdits, auto
// or bypassPermissions mode unless it plans or a person picked a mode
// for it that the lead's mode covers.
//
// The package has no dependency: sxh-daemon applies the rule
// (internal/permissions, internal/application) and the terminal client
// reads the same keys to step Shift+Tab (internal/tui/app).
package teammode

// Session config keys of a teammate's session. sxh-daemon writes them;
// no client can set them (session.configure refuses them). The
// session's permission_mode is the mode in force, Effective of these.
const (
	// KeyOwn is the teammate's own mode: its spawn mode, the mode a plan
	// approval granted, or the one a person chose. Following the lead
	// never changes it.
	KeyOwn = "teammate_own_mode"
	// KeyPicked is "true" when a person chose the own mode.
	KeyPicked = "teammate_mode_picked"
	// KeyLead is the lead's mode in force, as last applied.
	KeyLead = "teammate_lead_mode"
)

// Modes, as the protocol names them.
const (
	Default     = "default"
	DontAsk     = "dontAsk"
	Plan        = "plan"
	AcceptEdits = "acceptEdits"
	Auto        = "auto"
	Bypass      = "bypassPermissions"
)

// rank orders the modes by what they let through (Claude Code's table).
var rank = map[string]int{Plan: 0, Default: 1, DontAsk: 1, AcceptEdits: 2, Auto: 3, Bypass: 4}

func norm(m string) string {
	if m == "" || m == "manual" {
		return Default
	}
	return m
}

// Within reports whether mode a lets through no more than mode b.
// acceptEdits is not within auto (auto does not accept every edit).
func Within(a, b string) bool {
	a, b = norm(a), norm(b)
	if b == Auto && a == AcceptEdits {
		return false
	}
	ra, ok := rank[a]
	rb, ok2 := rank[b]
	return ok && ok2 && ra <= rb
}

// followed reports whether teammates follow a lead in this mode.
func followed(lead string) bool {
	return lead == AcceptEdits || lead == Auto || lead == Bypass
}

// Effective is the mode in force of a teammate whose own mode is own,
// under a lead in mode lead; picked says a person chose own.
func Effective(own, lead string, picked bool) string {
	own, lead = norm(own), norm(lead)
	if !followed(lead) || own == Plan || (picked && Within(own, lead)) {
		return own
	}
	return lead
}

// Picked is the picked mark after a person chose a mode for a teammate
// under a lead in mode lead.
func Picked(chosen, lead string) bool {
	chosen = norm(chosen)
	return chosen == Plan || chosen != norm(lead)
}

// maxSteps bounds the steps Next tries.
const maxSteps = 8

// Next is the Shift+Tab step of a teammate from cur, its mode in force,
// under a lead in mode lead. next is the plain cycle. Steps that would
// not hold (the teammate would follow the lead instead) are skipped;
// when none holds, the step is the lead's mode.
func Next(cur, lead string, next func(string) string) string {
	cur, lead = norm(cur), norm(lead)
	step := norm(next(cur))
	for i := 0; step != cur && i < maxSteps; i++ {
		if step == lead || Effective(step, lead, true) == step {
			return step
		}
		step = norm(next(step))
	}
	return lead
}

// Approved is a teammate's own mode after its lead approved its plan
// and granted mode granted. A mode a person picked limits the grant.
func Approved(own, granted string, picked bool) string {
	own, granted = norm(own), norm(granted)
	switch {
	case !picked:
		return granted
	case own == Plan:
		if Within(granted, Default) {
			return granted
		}
		return Default
	case Within(own, granted):
		return own
	case Within(granted, own):
		return granted
	}
	return own
}

// Change applies a change of a teammate's permission mode to mode, made
// by a person or the teammate itself, to its config: mode becomes its
// own mode, and the mode in force is returned (it is the lead's when
// the chosen one does not hold). changed gains the keys that changed.
func Change(config map[string]string, mode string, changed map[string]any) string {
	mode = norm(mode)
	lead := norm(config[KeyLead])
	set(config, KeyOwn, mode, changed)
	picked := ""
	if Picked(mode, lead) {
		picked = "true"
	}
	set(config, KeyPicked, picked, changed)
	return Effective(mode, lead, picked != "")
}

// Held reports a teammate a person put in plan mode: its next plan is
// the lead's to review.
func Held(config map[string]string) bool {
	return config[KeyPicked] == "true" && norm(config[KeyOwn]) == Plan
}

func set(config map[string]string, key, value string, changed map[string]any) {
	if config[key] == value {
		return
	}
	if value == "" {
		delete(config, key)
	} else {
		config[key] = value
	}
	if changed != nil {
		changed[key] = value
	}
}
