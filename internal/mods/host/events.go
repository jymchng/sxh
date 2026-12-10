package host

import (
	"fmt"
	"github.com/sxh-io/sxh/internal/modjs"
	"sort"
	"strings"
	"sync"

	"github.com/sxh-io/sxh/internal/jsrt"
)

// The engine events of Claude Code 2.1.339 (EngineEventOf).
var engineEvents = []string{
	"tool.call", "tool.check", "tool.judge", "tool.run", "ui.render", "ui.resolve", "ui.press", "ui.input",
	"ui.select", "ui.message", "ui.fault", "ui.pointer", "ui.scroll", "ui.focus", "ui.key", "ui.tip", "ui.offer",
	"agent.offer", "agent.spawn", "agent.report", "prompt.submit", "prompt.fill", "prompt.suggest", "prompt.edit",
	"prompt.change", "prompt.autocomplete", "prompt.section", "prompt.context", "prompt.compose",
	"prompt.attachment", "prompt.mention", "tool.describe", "tool.offer", "command.run", "command.describe",
	"config.set", "config.describe", "telemetry.log", "telemetry.mark", "skill.prompt", "attribution.text",
	"vcs.detect", "vcs.diff", "vcs.isolate", "vcs.list", "vcs.status", "vcs.release", "session.start",
	"session.receive", "session.append", "session.send", "session.compact", "session.load", "session.attach",
	"session.detach", "session.measure", "session.stop", "session.state", "session.end", "plugin.register",
	"turn.start", "turn.step", "turn.complete", "engine.create",
}

// The op events (OpEventOf): a `$` call raised through the other mods'
// hooks.
var opEvents = []string{
	"model.complete", "model.classify", "model.fork", "audio.play", "audio.speak", "mcp.call", "mcp.connect",
	"session.cwd", "session.root", "session.model", "session.turns", "session.id", "session.messages",
	"session.repo", "session.surface", "session.surfaces", "session.authorize", "session.identity",
	"session.usage", "session.version", "session.info", "session.machine", "session.redact", "session.waitUntil",
	"turn.abort", "prompt.read", "prompt.paint", "tool.list", "tool.register", "command.list", "command.register",
	"config.list", "agent.list", "agent.limits", "agent.register", "agent.call", "ui.toast", "ui.status", "ui.log",
	"ui.notice", "ui.invalidate", "ui.open", "ui.close", "ui.panes", "ui.place", "theme.set", "theme.clear",
	"ui.selection", "ui.copy", "ui.view", "ui.notify", "ui.cancelNotify", "ui.blit", "fs.read", "fs.write",
	"fs.remove", "fs.rename", "fs.copy", "fs.list", "fs.exists", "fs.stat", "fs.ancestors", "store.get",
	"store.set", "store.delete", "store.keys", "state.get", "state.set", "clock.now", "clock.sleep",
	"clock.after", "clock.every", "http.fetch", "process.run", "process.spawn", "process.hookEnv",
	"process.open", "process.send", "process.end", "process.read", "process.signal", "process.close",
	"settings.read", "env.get", "env.set", "wasm.compile",
}

// The settings hook events, raised as classic.<Event>.
var classicEvents = []string{
	"ConfigChange", "CwdChanged", "DirectoryAdded", "Elicitation", "ElicitationResult", "FileChanged",
	"InstructionsLoaded", "Interrupt", "MessageDisplay", "Notification", "PermissionDenied",
	"PermissionRequest", "PostCompact", "PostModelSwitch", "PostToolBatch", "PostToolUse",
	"PostToolUseFailure", "PreCompact", "PreModelSwitch", "PreSkillShellCommand", "PreToolUse", "SessionEnd",
	"SessionStart", "Setup", "Stop", "StopFailure", "SubagentStart", "SubagentStop", "TaskCompleted",
	"TaskCreated", "TeammateIdle", "UserPromptExpansion", "UserPromptSubmit", "WorktreeCreate",
	"WorktreeRemove",
}

// ClassicEvents lists the settings hook event names (without the
// "classic." prefix).
func ClassicEvents() []string { return append([]string(nil), classicEvents...) }

var (
	specMu sync.RWMutex
	specs  = map[string]*EventSpec{}
)

func init() {
	for _, n := range engineEvents {
		registerDefault(EventSpec{Name: n, Kind: EngineEvent})
	}
	for _, n := range opEvents {
		registerDefault(EventSpec{Name: n, Kind: OpEvent})
	}
	for _, n := range classicEvents {
		registerDefault(EventSpec{Name: "classic." + n, Kind: ClassicEvent})
	}
}

func registerDefault(s EventSpec) {
	switch s.Name {
	case "tool.call", "tool.check", "tool.judge", "tool.run", "classic.PreToolUse":
		s.Budget = ToolBudget
	case "engine.create":
		s.Budget = -1
	case "session.end":
		s.WallClock = SessionEndBound
	case "ui.render", "tool.list":
		s.CallCap = RenderCallCap
	case "plugin.register":
		s.CallCap = RegisterCallCap
	case "turn.step", "process.spawn":
		s.Streaming = true
	}
	switch s.Name {
	case "tool.run", "ui.key":
		s.ByNameOnly = true
	case "telemetry.log", "telemetry.mark":
		s.Telemetry = true
	case "ui.press", "ui.input", "ui.select", "ui.focus", "ui.render":
		s.DefaultPlugin = true
	}
	if s.Kind == OpEvent {
		s.Validate = validateValueOrDeny
	}
	specs[s.Name] = &s
}

// RegisterEvent sets an event's spec (replacing the default one): the
// area that owns the event adds its result check, pinned fields and
// default. A spec's zero Kind keeps the registered kind.
func RegisterEvent(s EventSpec) {
	specMu.Lock()
	defer specMu.Unlock()
	if old, ok := specs[s.Name]; ok {
		if s.Kind == EngineEvent {
			s.Kind = old.Kind
		}
		if s.Validate == nil && old.Kind == OpEvent {
			s.Validate = validateValueOrDeny
		}
	}
	specs[s.Name] = &s
}

// Spec returns an event's spec.
func Spec(name string) (EventSpec, bool) {
	specMu.RLock()
	defer specMu.RUnlock()
	s, ok := specs[name]
	if !ok {
		return EventSpec{Name: name, Kind: NounEvent}, false
	}
	return *s, true
}

// EventNames lists every registered event name, sorted.
func EventNames() []string {
	specMu.RLock()
	defer specMu.RUnlock()
	out := make([]string, 0, len(specs))
	for n := range specs {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// KnownEvent reports whether name is an engine, op or classic event.
func KnownEvent(name string) bool {
	specMu.RLock()
	defer specMu.RUnlock()
	_, ok := specs[name]
	return ok
}

func validateValueOrDeny(r Value) error {
	if _, ok := jsrt.Field(r, "deny"); ok {
		return nil
	}
	if _, ok := jsrt.Field(r, "value"); ok {
		return nil
	}
	return fmt.Errorf("returned neither { value } nor { deny }")
}

// Pattern is a parsed `on` pattern: a name, `*`, `<prefix>.*`, each
// optionally negated once with `!`.
type Pattern struct {
	Raw    string
	Negate bool
	All    bool
	Prefix string // "classic." for classic.*
	Name   string
}

// ParsePattern reads an `on` pattern; nouns are the plugin noun events
// the session's mods add (engine.create), which are events too.
func ParsePattern(raw string, nouns []string) (Pattern, error) {
	known := func(n string) bool {
		if KnownEvent(n) {
			return true
		}
		for _, x := range nouns {
			if x == n {
				return true
			}
		}
		return false
	}
	p := Pattern{Raw: raw}
	s := raw
	if strings.HasPrefix(s, "!") {
		p.Negate = true
		s = s[1:]
		if strings.HasPrefix(s, "!") {
			return p, fmt.Errorf("%q: \"!\" negates once", raw)
		}
		if s == "*" {
			return p, fmt.Errorf("%q selects no event", raw)
		}
	}
	switch {
	case s == "*":
		p.All = true
	case strings.HasSuffix(s, ".*"):
		p.Prefix = strings.TrimSuffix(s, "*")
		any := false
		for _, n := range append(EventNames(), nouns...) {
			if strings.HasPrefix(n, p.Prefix) {
				any = true
				break
			}
		}
		if !any {
			return p, fmt.Errorf("%q selects no event", raw)
		}
	default:
		if !known(s) {
			return p, fmt.Errorf("%q is not an event of the engine's: the module loads only where a mod adds that method to $", s)
		}
		p.Name = s
	}
	return p, nil
}

// Selects reports whether the pattern selects the event, applying the
// glob rules: globs never select a by-name-only event, `*` (and a
// negation) no telemetry event.
func (p Pattern) Selects(name string) bool {
	spec, _ := Spec(name)
	var hit bool
	switch {
	case p.Name != "":
		hit = p.Name == name
		if !p.Negate {
			return hit
		}
	case p.All:
		hit = true
	default:
		hit = strings.HasPrefix(name, p.Prefix)
	}
	if p.Negate {
		hit = !hit
	}
	if !hit {
		return false
	}
	if spec.ByNameOnly {
		return false
	}
	if spec.Telemetry && (p.All || p.Negate) {
		return false
	}
	if name == "engine.create" && !p.Negate {
		// engine.create is hooked by name (or observed by a negation).
		return p.Name == name
	}
	return true
}

// IsGlob reports whether the pattern is a glob or a negation.
func (p Pattern) IsGlob() bool { return p.Name == "" || p.Negate }

func init() { modjs.KnownEvents = KnownEvent }
