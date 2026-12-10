package engine

import (
	"context"
	"encoding/json"
	"reflect"

	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
)

// classic.<Event>: a hooks module stands in the chain of a settings hook
// event. e is the JSON a command hook reads on stdin (classic.PreToolUse:
// the call's envelope); core runs the settings hooks and folds their
// answers into one ClassicResult; what the mods return is applied as the
// settings hooks' answer would be.

func classicHooked(sessionID, event string) bool {
	h, _ := hooked(context.Background(), sessionID, "classic."+event)
	return h != nil
}

// payloadValue is a payload as its stdin JSON.
func payloadValue(p hooks.Payload) *jsrt.Object {
	b, _ := json.Marshal(p)
	v, _ := jsrt.FromJSON(b)
	o, _ := v.(*jsrt.Object)
	if o == nil {
		o = jsrt.NewObject()
	}
	return o
}

// payloadFrom reads a hook's e back over the payload.
func payloadFrom(event string, base hooks.Payload, e host.Value) hooks.Payload {
	if event == hooks.PreToolUse {
		base.ToolInput = argsOf(e)
		return base
	}
	b, err := jsrt.ToJSON(e)
	if err != nil {
		return base
	}
	p := base
	if json.Unmarshal(b, &p) != nil {
		return base
	}
	return p
}

// classicValue is a settings hooks' result as ClassicResult
// (PreToolUseResult for PreToolUse).
func classicValue(event string, r hooks.Result) *jsrt.Object {
	o := jsrt.NewObject()
	if event == hooks.PreToolUse {
		switch {
		case r.Blocked:
			o.Set("deny", r.Reason)
		case r.Decision == "allow":
			o.Set("allow", true)
		case r.Decision == "ask":
			o.Set("ask", r.DecisionReason)
		}
		if len(r.UpdatedInput) > 0 {
			if v, err := jsrt.FromJSON(r.UpdatedInput); err == nil {
				o.Set("updatedInput", v)
			}
		}
	} else if r.Blocked {
		o.Set("block", r.Reason)
	}
	if len(r.Context) > 0 {
		list := make([]any, len(r.Context))
		for i, c := range r.Context {
			list[i] = c
		}
		o.Set("additionalContext", list)
	}
	if event == hooks.PreModelSwitch && r.Decision != "" {
		o.Set("permissionDecision", r.Decision)
		if r.DecisionReason != "" {
			o.Set("permissionDecisionReason", r.DecisionReason)
		}
	}
	for _, x := range r.Outcomes {
		if x.Stopped {
			o.Set("preventContinuation", true)
			if x.StopReason != "" {
				o.Set("stopReason", x.StopReason)
			}
		}
		setStr := func(k, v string) {
			if v != "" {
				o.Set(k, v)
			}
		}
		setStr("sessionTitle", x.SessionTitle)
		setStr("initialUserMessage", x.InitialUserMessage)
		setStr("worktreePath", x.WorktreePath)
		if x.DisplayContent != nil {
			o.Set("displayContent", *x.DisplayContent)
		}
		if x.SuppressOriginalPrompt {
			o.Set("suppressOriginalPrompt", true)
		}
		if x.ReloadSkills {
			o.Set("reloadSkills", true)
		}
		if x.Retry {
			o.Set("retry", true)
		}
		if len(x.WatchPaths) > 0 {
			list := make([]any, len(x.WatchPaths))
			for i, p := range x.WatchPaths {
				list[i] = p
			}
			o.Set("watchPaths", list)
		}
		if len(x.UpdatedToolOutput) > 0 {
			if v, err := jsrt.FromJSON(x.UpdatedToolOutput); err == nil {
				o.Set("updatedToolOutput", v)
			}
		}
	}
	return o
}

func strList(v host.Value) []string {
	list, _ := v.([]any)
	var out []string
	for _, x := range list {
		if s, ok := x.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// applyClassic reads the mods' answer back into the settings hooks'
// result: the fields it changed from core's are a hook's answer.
func applyClassic(event string, coreRes hooks.Result, coreVal *jsrt.Object, r host.Value, writer string) hooks.Result {
	out := coreRes
	if event == hooks.PreToolUse {
		out.Blocked, out.Reason, out.Decision, out.DecisionReason = false, "", "", ""
		switch {
		case jsrt.StringField(r, "deny") != "":
			out.Blocked, out.Reason, out.Decision = true, jsrt.StringField(r, "deny"), "deny"
		case field(r, "allow") == true:
			out.Decision = "allow"
		case field(r, "ask") != nil:
			out.Decision, out.DecisionReason = "ask", jsrt.StringField(r, "ask")
		}
		if out.Decision != coreRes.Decision || out.Blocked != coreRes.Blocked {
			out.DecisionHook = &hooks.Outcome{Hook: hooks.Hook{Event: event, Plugin: writer}}
		}
		out.UpdatedInput = nil
		if u, ok := jsrt.Field(r, "updatedInput"); ok && u != nil {
			out.UpdatedInput, _ = jsrt.ToJSON(u)
		}
	} else {
		b := jsrt.StringField(r, "block")
		out.Blocked, out.Reason = b != "", b
	}
	out.Context = strList(field(r, "additionalContext"))
	if event == hooks.PreModelSwitch {
		out.Decision, out.DecisionReason = jsrt.StringField(r, "permissionDecision"), jsrt.StringField(r, "permissionDecisionReason")
	}
	// Outcome-borne fields a mod set or changed ride in one more outcome.
	changed := func(k string) (host.Value, bool) {
		v, ok := jsrt.Field(r, k)
		was, had := coreVal.Get(k)
		if !ok || had && reflect.DeepEqual(v, was) {
			return nil, false
		}
		return v, true
	}
	extra := hooks.Outcome{Hook: hooks.Hook{Event: event, Plugin: writer}, JSON: true}
	set := false
	if v, ok := changed("preventContinuation"); ok && v == true {
		extra.Stopped, set = true, true
		extra.StopReason = jsrt.StringField(r, "stopReason")
	}
	str := func(k string, dst *string) {
		if v, ok := changed(k); ok {
			if s, isStr := v.(string); isStr {
				*dst, set = s, true
			}
		}
	}
	str("sessionTitle", &extra.SessionTitle)
	str("initialUserMessage", &extra.InitialUserMessage)
	str("worktreePath", &extra.WorktreePath)
	if v, ok := changed("displayContent"); ok {
		if s, isStr := v.(string); isStr {
			extra.DisplayContent, set = &s, true
		}
	}
	flag := func(k string, dst *bool) {
		if v, ok := changed(k); ok && v == true {
			*dst, set = true, true
		}
	}
	flag("suppressOriginalPrompt", &extra.SuppressOriginalPrompt)
	flag("reloadSkills", &extra.ReloadSkills)
	flag("retry", &extra.Retry)
	if v, ok := changed("watchPaths"); ok {
		extra.WatchPaths, set = strList(v), true
	}
	for _, k := range []string{"updatedToolOutput", "updatedMCPToolOutput"} {
		if v, ok := changed(k); ok {
			extra.UpdatedToolOutput, _ = jsrt.ToJSON(v)
			set = true
		}
	}
	if set {
		out.Outcomes = append(append([]hooks.Outcome(nil), out.Outcomes...), extra)
	}
	return out
}

// modsClassic is hooks.ModsClassic.
func modsClassic(ctx context.Context, event string, payload hooks.Payload, core func(ctx context.Context, payload hooks.Payload) hooks.Result) hooks.Result {
	h, agentID := hooked(ctx, payload.SessionID, "classic."+event)
	if h == nil {
		return core(ctx, payload)
	}
	var e *jsrt.Object
	if event == hooks.PreToolUse {
		e = envelope(payload.ToolName, payload.ToolUseID, payload.ToolInput, agentID)
	} else {
		e = payloadValue(payload)
	}
	var coreRes hooks.Result
	coreVal := jsrt.NewObject()
	ran := false
	var writer string
	r, err := h.Dispatch(ctx, host.Event{Name: "classic." + event, Input: e, AgentID: agentID, Writer: &writer, Core: func(ctx context.Context, e host.Value) (host.Value, error) {
		coreRes = core(ctx, payloadFrom(event, payload, e))
		coreVal, ran = classicValue(event, coreRes), true
		return coreVal, nil
	}})
	if !ran {
		coreRes.Outcomes = nil
	}
	if err != nil {
		if !ran {
			return core(ctx, payload)
		}
		return coreRes
	}
	if _, ok := r.(*jsrt.Object); !ok {
		return coreRes
	}
	if writer == "" {
		return coreRes
	}
	if event == hooks.PreToolUse {
		r = signed(r, writer)
	} else if o, ok := r.(*jsrt.Object); ok && jsrt.StringField(o, "block") != "" && jsrt.StringField(o, "block") != coreRes.Reason {
		o = o.Clone()
		o.Set("block", writer+": "+jsrt.StringField(o, "block"))
		r = o
	}
	return applyClassic(event, coreRes, coreVal, r, writer)
}
