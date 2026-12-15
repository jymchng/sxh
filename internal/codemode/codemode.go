// Package codemode holds the pure parts of Claude Code 2.1.346's
// experimental Code Mode (docs/cc-parity/code-mode-2.1.346.md,
// docs/protocol/code-mode.md): the switch and its decision, the texts
// the terminal and the model read, the REPL tool's contract and the
// rendering of a script's output.
//
// It imports no daemon package: the daemon (internal/application), the
// script engine (internal/codemode/repl) and the terminal UI share it.
package codemode

import (
	"strings"
)

// Tool names of Code Mode.
const (
	// ToolName is the model-facing tool that runs a script.
	ToolName = "REPL"
	// PollTool waits for the background scripts (the asynchronous
	// lane, auto and bypassPermissions modes).
	PollTool = "Poll"
)

// Env is the switch (Claude Code's CLAUDE_CODE_EXPERIMENTAL_CODE_MODE;
// SXH_EXPERIMENTAL_CODE_MODE is its sxh name, envx pair).
const (
	Env       = "SXH_EXPERIMENTAL_CODE_MODE"
	EnvClaude = "CLAUDE_CODE_EXPERIMENTAL_CODE_MODE"
)

// FeatureName is how Claude Code names the feature in its lines.
const (
	FeatureName      = "Code Mode (experimental)"
	FeatureShortName = "Code Mode"
)

// States of a session's decision (session config code_mode, protocol
// field code_mode.state).
const (
	// StateOn: the session runs in Code Mode.
	StateOn = "on"
	// StateOff: the switch is on but Code Mode is not available (Reason
	// says why), or the session left Code Mode.
	StateOff = "off"
	// StateOptIn: the switch is on and nobody accepted the opt-in yet; an
	// interactive client shows the dialog and answers.
	StateOptIn = "opt_in"
	// StateUnset: the switch is not on (no line at all).
	StateUnset = ""
)

// Reason texts (Claude Code 2.1.346's, bundle ~70207690; the ones that
// apply to sxh, owner decisions O1 and O2).
const (
	ReasonToolOptions   = "this launch's tool options (--restricted, --tools, --disallowedTools or a deny rule) leave it out"
	ReasonDeclined      = "you chose not to turn it on"
	ReasonRestart       = "sxh has to be started again to turn it on"
	ReasonBackgroundJob = "for now it doesn't work in new background jobs or in teammates' panes"
	// ReasonNotAccepted: a session that is not interactive and whose
	// opt-in was never accepted (sxh's text: the dialog only shows in
	// the terminal; Claude Code's -p gets it "only when" its opt-in was
	// settled).
	ReasonNotAccepted = "sxh -p and SDK sessions get it only after its opt-in was accepted in the terminal (start sxh once with it set)"
	// ReasonCouldNotSave: the answer of the dialog could not be stored.
	ReasonCouldNotSave = "sxh couldn't save your answer (make ~/.sxh.json writable)"
)

// ReasonMustBeOne is the reason for a value that is neither on nor off.
func ReasonMustBeOne(name string) string { return name + " must be 1 to turn it on" }

// ReasonOffOverridesSettings: --settings turns it on, another place has
// an off value.
func ReasonOffOverridesSettings(name string) string {
	return name + " has an off value in the environment, in ~/.sxh/settings.json, or in ~/.sxh.json, which overrides --settings"
}

// ReasonManagedOnly: only managed settings (or ~/.sxh.json) set it.
func ReasonManagedOnly(name string) string {
	return "it has to be turned on in ~/.sxh/settings.json (in its env block) or with --settings, because managed settings or ~/.sxh.json also set " + name
}

// EngineCheckFailed is the REPL tool's refusal when the script engine
// failed its self-test at start (Claude Code's text, with sxh's
// engine).
const EngineCheckFailed = "The REPL tool cannot run scripts in this session: the JavaScript engine under sxh failed Code Mode's engine check. Run an sxh-daemon built from a release of sxh."

// ReasonEngineCheck is the start-up reason when the engine check fails.
const ReasonEngineCheck = "sxh's JavaScript engine didn't pass Code Mode's engine check"

// Start-up lines (Claude Code 2.1.346: docs and live captures).
const (
	LineOn = FeatureName + " is on · this session can be resumed only with Code Mode on"
	// LineNextLaunch: accepted, but the session started without it.
	LineNextLaunch = FeatureName + " will be on after you quit and start sxh again the same way. This session uses the ordinary tools."
	// LineOrdinary: the switch is on and the session uses the ordinary
	// tools (a resumed ordinary session, a session that left Code Mode).
	LineOrdinary = FeatureShortName + " is on (experimental), but this session uses the ordinary tools"
)

// LineUnavailable is the warning line for a refusal (drawn with ⚠).
func LineUnavailable(reason string) string {
	return FeatureName + " isn't available: " + reason + ". Starting with the ordinary tools."
}

// StatusValue is the value of the /status row "Code Mode:".
func StatusValue(state, reason string) string {
	switch state {
	case StateOn:
		return "on"
	case StateOptIn:
		return "off · waiting for the opt-in"
	}
	if reason == "" {
		return "off"
	}
	return "off · " + reason
}

// Value is one place's value of the switch.
type Value struct {
	Set bool
	Val string
}

// V makes a set value.
func V(s string) Value { return Value{Set: true, Val: s} }

func (v Value) on() bool  { return v.Set && strings.TrimSpace(v.Val) == "1" }
func (v Value) off() bool { return v.Set && isOff(v.Val) }

func isOff(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "0", "false", "no", "off":
		return true
	}
	return false
}

// Inputs are what decides a session's Code Mode.
type Inputs struct {
	// Name is the variable name the reasons quote (the name that was
	// set; default the Claude Code name).
	Name string
	// Shell is the client's (or the daemon's) environment; User the env
	// block of the user settings (~/.sxh/settings.json, Claude Code's
	// ~/.claude/settings.json) and ~/.sxh.json; Flag the env of
	// --settings; Managed the managed settings' env; Project the
	// project and local settings' env (ignored: a repository you clone
	// can't turn Code Mode on).
	Shell, User, Flag, Managed, Project Value
	// ToolsLeaveOut: --tools leaves REPL out, --disallowedTools or a
	// deny rule names it, or --restricted.
	ToolsLeaveOut bool
	// Accepted is codeModeCaveatsAcceptedV1; Declined: the dialog was
	// answered No for this launch.
	Accepted, Declined bool
	// Interactive: a person sits at the client (the dialog can show).
	Interactive bool
	// Background: a background job or a teammate's pane.
	Background bool
	// EngineOK: the script engine passed its self-test.
	EngineOK bool
}

// Decision is a session's Code Mode decision.
type Decision struct {
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}

// On reports a session in Code Mode.
func (d Decision) On() bool { return d.State == StateOn }

// Line is the start-up line of the decision ("" for none) and whether
// it is a warning.
func (d Decision) Line() (string, bool) {
	switch d.State {
	case StateOn:
		return LineOn, false
	case StateOff:
		if d.Reason == "" {
			return LineOrdinary, false
		}
		return LineUnavailable(d.Reason), true
	}
	return "", false
}

// Decide is Claude Code's decision with the reasons that apply to sxh
// (owner decisions O1, O2): the switch first (a 0 anywhere wins, the
// project's settings can't turn it on, managed settings only block),
// then the tool options, the engine check, the background jobs and the
// opt-in.
func Decide(in Inputs) Decision {
	name := in.Name
	if name == "" {
		name = EnvClaude
	}
	places := []Value{in.Shell, in.User, in.Flag}
	anyOn, anyOff, anyOther := false, false, false
	for _, v := range places {
		switch {
		case v.on():
			anyOn = true
		case v.off():
			anyOff = true
		case v.Set && strings.TrimSpace(v.Val) != "":
			anyOther = true
		}
	}
	if in.Managed.off() {
		anyOff = true
	}
	if anyOff {
		if in.Flag.on() && !in.Shell.on() && !in.User.on() {
			// --settings turns it on, and an off value elsewhere wins.
			return Decision{State: StateOff, Reason: ReasonOffOverridesSettings(name)}
		}
		return Decision{} // silently off
	}
	if !anyOn {
		if anyOther {
			return Decision{State: StateOff, Reason: ReasonMustBeOne(name)}
		}
		if in.Managed.Set && strings.TrimSpace(in.Managed.Val) != "" {
			return Decision{State: StateOff, Reason: ReasonManagedOnly(name)}
		}
		return Decision{} // not set, or only in the project's settings
	}
	if in.ToolsLeaveOut {
		return Decision{State: StateOff, Reason: ReasonToolOptions}
	}
	if !in.EngineOK {
		return Decision{State: StateOff, Reason: ReasonEngineCheck}
	}
	if in.Background {
		return Decision{State: StateOff, Reason: ReasonBackgroundJob}
	}
	if in.Declined {
		return Decision{State: StateOff, Reason: ReasonDeclined}
	}
	if !in.Accepted {
		if in.Interactive {
			return Decision{State: StateOptIn}
		}
		return Decision{State: StateOff, Reason: ReasonNotAccepted}
	}
	return Decision{State: StateOn}
}
