// Package events refines the specs of the engine events the daemon
// raises into the mod host (internal/mods/host) and builds their inputs
// and reads their results: the shapes of claude-code.d.ts
// (docs/mods/event-shapes.md). Each area owns its files; this one, with
// session.go, prompt.go, agent.go and attribution.go, is area 3's
// (session, turn, prompt, agents).
package events

import (
	"fmt"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
)

func init() {
	host.RegisterEvent(host.EventSpec{Name: "turn.start", Pinned: []string{"turnId", "agentId"},
		Validate: ev3Strings("turnId")})
	host.RegisterEvent(host.EventSpec{Name: "turn.step", Streaming: true,
		Pinned:   []string{"turnId", "index", "messageCount", "agentId"},
		Validate: validateTurnStep})
	host.RegisterEvent(host.EventSpec{Name: "turn.complete",
		Pinned:   []string{"turnId", "agentId", "answer", "durationMs", "isAborted", "reason", "refusal", "usage"},
		Validate: ev3Strings("text")})
}

// ev3Strings checks that a result is an object whose keys are strings.
func ev3Strings(keys ...string) func(host.Value) error {
	return func(r host.Value) error {
		if _, ok := r.(*jsrt.Object); !ok {
			return fmt.Errorf("not an object")
		}
		for _, k := range keys {
			v, ok := jsrt.Field(r, k)
			if !ok {
				return fmt.Errorf("%s is missing", k)
			}
			if _, isStr := v.(string); !isStr {
				return fmt.Errorf("%s is not a string", k)
			}
		}
		return nil
	}
}

func validateTurnStep(r host.Value) error {
	if _, ok := r.(*jsrt.Object); !ok {
		return fmt.Errorf("not an object")
	}
	if v, ok := jsrt.Field(r, "answer"); ok {
		if _, isStr := v.(string); !isStr {
			return fmt.Errorf("answer is not a string")
		}
	}
	if v, ok := jsrt.Field(r, "toolUses"); ok {
		if _, isList := v.([]any); !isList {
			return fmt.Errorf("toolUses is not an array")
		}
	}
	return nil
}

// withAgent sets agentId on e when the event belongs to a child loop.
func withAgent(e *jsrt.Object, agentID string) *jsrt.Object {
	if agentID != "" {
		e.Set("agentId", agentID)
	}
	return e
}

// TurnStart is turn.start's e: {text, turnId, agentId?}.
func TurnStart(text, turnID, agentID string) *jsrt.Object {
	return withAgent(jsrt.NewObject("text", text, "turnId", turnID), agentID)
}

// TurnStartResult is core's answer: {turnId}.
func TurnStartResult(turnID string) *jsrt.Object { return jsrt.NewObject("turnId", turnID) }

// Usage is a turn's or a step's usage, as the d.ts TurnUsage reads it.
type Usage struct {
	Input, Output, CacheRead, CacheWrite int64
	Write5m, Write1h                     int64
	Model                                string
}

// Value renders the usage ({input_tokens, output_tokens,
// cache_read_input_tokens, cache_creation_input_tokens, model, and the
// ephemeral split when one was named}).
func (u Usage) Value() *jsrt.Object {
	o := jsrt.NewObject(
		"input_tokens", float64(u.Input), "output_tokens", float64(u.Output),
		"cache_read_input_tokens", float64(u.CacheRead), "cache_creation_input_tokens", float64(u.CacheWrite),
	)
	if u.Write1h > 0 || u.Write5m > 0 {
		o.Set("ephemeral_5m_input_tokens", float64(u.Write5m))
		o.Set("ephemeral_1h_input_tokens", float64(u.Write1h))
	}
	o.Set("model", u.Model)
	return o
}

// Add sums two usages; the model is the later one's.
func (u Usage) Add(o Usage) Usage {
	u.Input += o.Input
	u.Output += o.Output
	u.CacheRead += o.CacheRead
	u.CacheWrite += o.CacheWrite
	u.Write5m += o.Write5m
	u.Write1h += o.Write1h
	if o.Model != "" {
		u.Model = o.Model
	}
	return u
}

// IsZero reports a usage nothing counted.
func (u Usage) IsZero() bool {
	return u.Input == 0 && u.Output == 0 && u.CacheRead == 0 && u.CacheWrite == 0
}

// TurnStep is turn.step's e: {turnId, index, model, effort?,
// messageCount, agentId?}.
func TurnStep(turnID string, index int, model, effort string, messages int, agentID string) *jsrt.Object {
	e := jsrt.NewObject("turnId", turnID, "index", float64(index), "model", model)
	if effort != "" {
		e.Set("effort", effort)
	}
	e.Set("messageCount", float64(messages))
	return withAgent(e, agentID)
}

// StepToolUse is one tool call of a step's response.
type StepToolUse struct {
	ID    string
	Name  string
	Input any
}

// TurnStepResult is a step's result: {turnId, index, answer, toolUses,
// stopReason, usage}.
func TurnStepResult(turnID string, index int, answer string, uses []StepToolUse, stop string, usage *Usage) *jsrt.Object {
	list := make([]any, 0, len(uses))
	for _, u := range uses {
		list = append(list, jsrt.NewObject("name", u.Name, "input", u.Input))
	}
	var st any = stop
	if stop == "" {
		st = nil
	}
	var us any
	if usage != nil {
		us = usage.Value()
	}
	return jsrt.NewObject("turnId", turnID, "index", float64(index), "answer", answer, "toolUses", list,
		"stopReason", st, "usage", us)
}

// Chunks of a turn.step stream (TurnStepChunk).

// TextChunk is {kind: "text", index, text}.
func TextChunk(index int, text string) *jsrt.Object {
	return jsrt.NewObject("kind", "text", "index", float64(index), "text", text)
}

// ThinkingChunk is {kind: "thinking", index, text}.
func ThinkingChunk(index int, text string) *jsrt.Object {
	return jsrt.NewObject("kind", "thinking", "index", float64(index), "text", text)
}

// ToolChunk is {kind: "tool", index, id, name}.
func ToolChunk(index int, id, name string) *jsrt.Object {
	return jsrt.NewObject("kind", "tool", "index", float64(index), "id", id, "name", name)
}

// InputChunk is {kind: "input", index, json}.
func InputChunk(index int, json string) *jsrt.Object {
	return jsrt.NewObject("kind", "input", "index", float64(index), "json", json)
}

// StopChunk is {kind: "stop", stopReason, usage}.
func StopChunk(stop string, usage *Usage) *jsrt.Object {
	var st, us any = stop, nil
	if stop == "" {
		st = nil
	}
	if usage != nil {
		us = usage.Value()
	}
	return jsrt.NewObject("kind", "stop", "stopReason", st, "usage", us)
}

// EngineChunk is {kind: "engine", ref}.
func EngineChunk(ref int) *jsrt.Object {
	return jsrt.NewObject("kind", "engine", "ref", float64(ref))
}

// Chunk is a decoded stream chunk.
type Chunk struct {
	Kind  string // text, thinking, tool, input, stop, engine
	Index int
	Text  string // text, thinking
	ID    string // tool
	Name  string // tool
	JSON  string // input
	Stop  string // stop
	Usage *Usage // stop
	Ref   int    // engine
}

// ReadChunk decodes a chunk a hook yielded; ok is false for anything
// that is not one.
func ReadChunk(v host.Value) (Chunk, bool) {
	k := jsrt.StringField(v, "kind")
	c := Chunk{Kind: k, Index: ev3Int(v, "index")}
	switch k {
	case "text", "thinking":
		c.Text = jsrt.StringField(v, "text")
	case "tool":
		c.ID, c.Name = jsrt.StringField(v, "id"), jsrt.StringField(v, "name")
	case "input":
		c.JSON = jsrt.StringField(v, "json")
	case "stop":
		c.Stop = jsrt.StringField(v, "stopReason")
		if u, ok := jsrt.Field(v, "usage"); ok && u != nil {
			x := ReadUsage(u)
			c.Usage = &x
		}
	case "engine":
		c.Ref = ev3Int(v, "ref")
	default:
		return c, false
	}
	return c, true
}

// ReadUsage decodes a TurnUsage.
func ReadUsage(v host.Value) Usage {
	return Usage{
		Input: int64(ev3Int(v, "input_tokens")), Output: int64(ev3Int(v, "output_tokens")),
		CacheRead: int64(ev3Int(v, "cache_read_input_tokens")), CacheWrite: int64(ev3Int(v, "cache_creation_input_tokens")),
		Write5m: int64(ev3Int(v, "ephemeral_5m_input_tokens")), Write1h: int64(ev3Int(v, "ephemeral_1h_input_tokens")),
		Model: jsrt.StringField(v, "model"),
	}
}

func ev3Int(v host.Value, k string) int {
	x, _ := jsrt.Field(v, k)
	switch n := x.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	}
	return 0
}

// TurnComplete is turn.complete's e: {answer, durationMs, isAborted,
// turnId, agentId?, usage?, reason, refusal?}.
func TurnComplete(answer string, durationMS int64, reason, turnID, agentID string, usage *Usage) *jsrt.Object {
	e := jsrt.NewObject("answer", answer, "durationMs", float64(durationMS), "isAborted", reason == "aborted", "turnId", turnID)
	withAgent(e, agentID)
	if usage != nil && !usage.IsZero() {
		e.Set("usage", usage.Value())
	}
	e.Set("reason", reason)
	if reason == "refusal" {
		e.Set("refusal", jsrt.NewObject("category", nil, "explanation", nil))
	}
	return e
}

// TurnCompleteCore is core's answer: {text: answer, usage?}.
func TurnCompleteCore(e host.Value) host.Value {
	r := jsrt.NewObject("text", jsrt.StringField(e, "answer"))
	if u, ok := jsrt.Field(e, "usage"); ok {
		r.Set("usage", u)
	}
	return r
}
