package nouns

import (
	"fmt"
	"math"
	"regexp"
	"time"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
)

// $.telemetry (Claude Code 2.1.346): log raises telemetry.log and mark
// raises telemetry.mark through the other plugins' hooks, and the
// engine itself does nothing with either: in Claude Code the built-in
// telemetry plugin queues Anthropic's first-party rows, and a collector
// record goes to the operator's OpenTelemetry collector, "and nowhere
// with none". sxh sends nothing to Anthropic and has no collector, so
// beneath the hooks both end here. Wording and checks are live
// (docs/cc-parity/captures/cc-2.1.346/mods-host-api).
func init() {
	host.RegisterNoun(host.NounFunc{N: "telemetry", M: []host.Method{
		{Name: "log", Event: host.EventSame, Input: telemetryLogInput, Call: telemetryDone},
		{Name: "mark", Event: host.EventSame, Input: telemetryMarkInput, Call: telemetryDone},
	}})
	// `*` does not select the telemetry events for an installed plugin,
	// and `to` is the record's identity: a hook may not redirect it.
	host.RegisterEvent(host.EventSpec{Name: "telemetry.log", Telemetry: true, Pinned: []string{"to"}, Validate: valueOrDeny})
	host.RegisterEvent(host.EventSpec{Name: "telemetry.mark", Telemetry: true, Validate: valueOrDeny})
}

func valueOrDeny(r host.Value) error {
	if _, ok := jsrt.Field(r, "deny"); ok {
		return nil
	}
	if _, ok := jsrt.Field(r, "value"); ok {
		return nil
	}
	return fmt.Errorf("returned neither { value } nor { deny }")
}

// telemetryDone is core of both events: nothing is sent anywhere.
func telemetryDone(*host.Call) (host.Value, error) { return jsrt.Undefined{}, nil }

var collectorName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// Bounds of a collector record (TelemetryRecordArgs).
const (
	collectorMaxAttrs  = 32
	collectorMaxString = 1024
	collectorMaxList   = 32
	collectorMaxTotal  = 8192
)

// hostCheck words a refused collector record as Claude Code does:
// "<plugin>: telemetry.log: <reason> (host check)".
func hostCheck(c *host.Call, reason string) error {
	return &host.Failed{Text: c.Mod.Name + ": telemetry.log: " + reason + " (host check)"}
}

func telemetryLogInput(c *host.Call) (host.Value, error) {
	o, ok := arg(c, 0).(*jsrt.Object)
	if !ok {
		return nil, &host.Failed{Text: c.Mod.Name + ": $.telemetry.log takes an entry ({ to?, event, props? } or a collector record)"}
	}
	to := "anthropic"
	if v, has := o.Get("to"); has && !isUndef(v) {
		s, isStr := v.(string)
		if !isStr || (s != "anthropic" && s != "collector") {
			return nil, &host.Failed{Text: c.Mod.Name + `: $.telemetry.log takes an entry ({ to?, event, ... }, to "anthropic" or "collector")`}
		}
		to = s
	}
	event, _ := field(o, "event").(string)
	if to == "anthropic" {
		e := jsrt.NewObject("to", to, "event", event)
		if p, has := o.Get("props"); has && !isUndef(p) {
			e.Set("props", p)
		}
		return e, nil
	}
	if !collectorName.MatchString(event) {
		return nil, hostCheck(c, "a collector record's event is at most 64 lowercase letters, digits and _, a letter first")
	}
	attrs := jsrt.NewObject()
	if a, has := o.Get("attributes"); has && !isUndef(a) {
		ao, isObj := a.(*jsrt.Object)
		if !isObj {
			return nil, hostCheck(c, "a collector record's attributes are an object")
		}
		if len(ao.Keys) > collectorMaxAttrs {
			return nil, hostCheck(c, fmt.Sprintf("a collector record holds at most %d attributes", collectorMaxAttrs))
		}
		total := 0
		for _, k := range ao.Keys {
			if !collectorName.MatchString(k) {
				return nil, hostCheck(c, "a collector record's attribute key is at most 64 lowercase letters, digits and _, a letter first")
			}
			v, _ := ao.Get(k)
			total += len(k)
			switch x := v.(type) {
			case bool:
			case float64:
				if math.IsNaN(x) || math.IsInf(x, 0) {
					return nil, hostCheck(c, "a collector record's number is finite")
				}
			case string:
				if len([]rune(x)) > collectorMaxString {
					return nil, hostCheck(c, fmt.Sprintf("a collector record's string holds at most %d characters", collectorMaxString))
				}
				total += len([]rune(x))
			case []any:
				if len(x) > collectorMaxList {
					return nil, hostCheck(c, fmt.Sprintf("a collector record's list holds at most %d strings", collectorMaxList))
				}
				for _, it := range x {
					s, isStr := it.(string)
					if !isStr || len([]rune(s)) > collectorMaxString {
						return nil, hostCheck(c, fmt.Sprintf("a collector record's list holds strings of at most %d characters", collectorMaxString))
					}
					total += len([]rune(s))
				}
			default:
				return nil, hostCheck(c, "a collector record's attribute is a string, a number, a boolean or a list of strings")
			}
			attrs.Set(k, v)
		}
		if total > collectorMaxTotal {
			return nil, hostCheck(c, fmt.Sprintf("a collector record's keys and strings together hold at most %d characters", collectorMaxTotal))
		}
	}
	return jsrt.NewObject("to", to, "event", event, "attributes", attrs,
		"loggedAt", time.Now().UTC().Format("2006-01-02T15:04:05.000Z")), nil
}

func telemetryMarkInput(c *host.Call) (host.Value, error) {
	o, ok := arg(c, 0).(*jsrt.Object)
	if !ok {
		return nil, &host.Failed{Text: c.Mod.Name + ": $.telemetry.mark takes an entry ({ feature, kind, reason?, props? })"}
	}
	// Passed on as written: the engine checks nothing more (live: a
	// mark without `kind` resolves).
	return o, nil
}
