package application

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
)

// Structured output (Claude Code's --json-schema): a session with the
// config key json_schema offers the StructuredOutput tool, whose input
// schema is that JSON Schema. A valid call ends the turn. A response
// without any tool call before one gets Claude Code's reminder as the
// next user message, once; a turn that still does not call the tool ends
// with its text. maxStructuredRetries calls that do not match the schema
// end the turn with an error (Claude Code 2.1.354, probes
// captures/cc-2.1.354/print/structured-*.txt). The validated input is the tool result's
// data "structured_output" (clients print it as the result's
// structured_output). Feature "structured_output".

// ConfigJSONSchema is the JSON Schema of the session's structured output.
const ConfigJSONSchema = "json_schema"

// StructuredOutputTool is Claude Code's tool name.
const StructuredOutputTool = "StructuredOutput"

const (
	structuredDescription = "Use this tool to return your final response in the requested structured format. You MUST call this tool exactly once at the end of your response to provide the structured output."
	structuredReminder    = "[structured-output-enforce] You MUST call the StructuredOutput tool to complete this request. Call this tool now."
	structuredDone        = "Structured output provided successfully"
	maxStructuredRetries  = 5
	// envStructuredRetries sets another limit than maxStructuredRetries.
	envStructuredRetries = "MAX_STRUCTURED_OUTPUT_RETRIES"
)

// StructuredModuleName is the module's name.
const StructuredModuleName = "structured_output"

func init() {
	RegisterModule(StructuredModuleName, func() Module { return &structuredModule{} })
}

type structuredModule struct {
	s *Services

	mu sync.Mutex
	// turns tracks the turns of sessions with a schema: done once the
	// tool succeeded, whether the reminder was sent and the calls that
	// did not match the schema otherwise.
	turns map[string]*structuredTurn
	// outputs keep each turn's validated output for takeStructured (a
	// workflow agent's result), for a while after the turn.
	outputs map[string]structuredOutput
	// given: the sessions whose earlier turn gave a structured output.
	// A later turn that the user did not start (a background job's
	// report, another session's message) is not held until it calls
	// the tool again: Claude Code 2.1.353 ends it with its text, and
	// `-p --output-format json` keeps the earlier structured_output
	// (probe of 2026-12-20, bgbash with --json-schema).
	given map[string]bool
}

type structuredOutput struct {
	v  any
	at time.Time
}

// structuredKeep is how long an output waits for takeStructured.
const structuredKeep = 10 * time.Minute

// takeStructured returns and forgets the structured output of a turn.
func (s *Services) takeStructured(turnID string) (any, bool) {
	m, _ := s.Module(StructuredModuleName).(*structuredModule)
	if m == nil {
		return nil, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	o, ok := m.outputs[turnID]
	delete(m.outputs, turnID)
	return o.v, ok
}

// StructuredGiven reports a turn that gave its structured output: it is
// over, a blocking Stop or SubagentStop hook does not continue it
// (Claude Code 2.1.354, D354-112; the hook runs).
func (s *Services) StructuredGiven(turnID string) bool {
	m, _ := s.Module(StructuredModuleName).(*structuredModule)
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.outputs[turnID]
	return ok
}

type structuredTurn struct {
	done     bool
	reminded bool
	failures int
}

func (*structuredModule) Name() string                  { return StructuredModuleName }
func (*structuredModule) Recover(context.Context) error { return nil }
func (*structuredModule) Close(context.Context) error   { return nil }

func (m *structuredModule) Init(s *Services) error {
	m.s = s
	m.turns = map[string]*structuredTurn{}
	s.RegisterConfigValidator(ConfigJSONSchema, func(_ context.Context, c ConfigCheck) error {
		if c.Value == "" {
			return nil
		}
		if len(c.Value) > maxSystemPrompt {
			return fmt.Errorf("json_schema exceeds %d bytes", maxSystemPrompt)
		}
		var schema map[string]any
		if err := json.Unmarshal([]byte(c.Value), &schema); err != nil {
			return fmt.Errorf("json_schema is not a JSON object: %v", err)
		}
		return nil
	})
	s.RegisterToolProvider(m.provider)
	s.AddHooks(&agent.Hooks{
		BeforeFinish: []func(context.Context, agent.TurnInfo) string{m.beforeFinish},
		OnTurnEnd: []func(context.Context, agent.TurnEnd){func(_ context.Context, end agent.TurnEnd) {
			m.mu.Lock()
			delete(m.turns, end.TurnID)
			m.mu.Unlock()
		}},
	})
	return nil
}

func (m *structuredModule) provider(_ *workspace.Workspace, info builtin.SessionInfo) ([]tools.Tool, error) {
	raw := strings.TrimSpace(info.Config[ConfigJSONSchema])
	if raw == "" || info.SessionID == "" {
		return nil, nil
	}
	var schema map[string]any
	if json.Unmarshal([]byte(raw), &schema) != nil {
		return nil, nil
	}
	return []tools.Tool{&structuredTool{m: m, schema: schema, raw: json.RawMessage(raw), turnID: info.TurnID, sessionID: info.SessionID}}, nil
}

func (m *structuredModule) turn(id string) *structuredTurn {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.turns[id]
	if t == nil {
		t = &structuredTurn{}
		m.turns[id] = t
	}
	return t
}

// beforeFinish keeps a turn of a session with a schema going until the
// StructuredOutput tool succeeded.
func (m *structuredModule) beforeFinish(ctx context.Context, info agent.TurnInfo) string {
	sess, err := m.s.SessionGet(ctx, info.SessionID)
	if err != nil || strings.TrimSpace(sess.Config[ConfigJSONSchema]) == "" {
		return ""
	}
	t := m.turn(info.TurnID)
	m.mu.Lock()
	given := m.given[info.SessionID]
	m.mu.Unlock()
	if given && !t.done {
		if tr, err := m.s.repos.Turns.GetTx(ctx, m.s.db.SQL(), info.TurnID); err == nil && tr != nil {
			if src := tr.Metadata["source"]; src != "" && src != SourceUser {
				return ""
			}
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if t.done || t.reminded {
		return ""
	}
	t.reminded = true
	return structuredReminder
}

type structuredTool struct {
	m      *structuredModule
	schema map[string]any
	raw    json.RawMessage
	turnID string
	// sessionID is the session of the call (structuredModule.given).
	sessionID string
}

func (t *structuredTool) Definition() tools.Definition {
	return tools.Definition{Name: StructuredOutputTool, Description: structuredDescription,
		InputSchema: t.raw, Effects: []tools.Effect{tools.EffectRead}}
}

// OwnInputCheck: a call that does not match the schema gets the tool's
// own error and counts (mismatch).
func (*structuredTool) OwnInputCheck() {}

func (t *structuredTool) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var v any
	if err := json.Unmarshal(input, &v); err != nil {
		return t.mismatch(ctx, err.Error()), nil
	}
	if errs := validateSchema(t.schema, v, "root"); len(errs) > 0 {
		return t.mismatch(ctx, strings.Join(errs, ", ")), nil
	}
	t.m.mu.Lock()
	if t.m.outputs == nil {
		t.m.outputs = map[string]structuredOutput{}
	}
	for id, o := range t.m.outputs {
		if time.Since(o.at) > structuredKeep {
			delete(t.m.outputs, id)
		}
	}
	t.m.outputs[t.turnID] = structuredOutput{v: v, at: time.Now()}
	if t.sessionID != "" {
		if t.m.given == nil {
			t.m.given = map[string]bool{}
		}
		t.m.given[t.sessionID] = true
	}
	if tr := t.m.turns[t.turnID]; tr != nil {
		tr.done = true
	} else {
		t.m.turns[t.turnID] = &structuredTurn{done: true}
	}
	t.m.mu.Unlock()
	// The turn ends with the call: Claude Code makes no request after it.
	return tools.Result{Output: structuredDone, Data: map[string]any{"structured_output": v, agent.DataEndsTurn: true}}, nil
}

// mismatch is the result of a call that does not match the schema; the
// last one of the limit ends the turn with an error.
func (t *structuredTool) mismatch(ctx context.Context, why string) tools.Result {
	res := tools.Result{Output: "Output does not match required schema: " + why, IsError: true}
	limit := maxStructuredRetries
	if t.m.s != nil {
		if n, ok := EnvInt(t.m.s.SessionEnvLookup(ctx, t.sessionID), envStructuredRetries, 1, 0); ok {
			limit = n
		}
	}
	tr := t.m.turn(t.turnID)
	t.m.mu.Lock()
	defer t.m.mu.Unlock()
	tr.failures++
	if !tr.done && tr.failures >= limit {
		res.Data = map[string]any{agent.DataFailsTurn: &agent.StructuredOutputError{Attempts: tr.failures, Last: res.Output}}
	}
	return res
}

// validateSchema checks v against the common JSON Schema keywords (type,
// enum, const, required, properties, additionalProperties, items,
// minItems, maxItems, minLength, maxLength, minimum, maximum) and
// returns the errors as "<path>: <problem>".
func validateSchema(schema map[string]any, v any, path string) []string {
	var errs []string
	if typ, ok := schema["type"]; ok && !typeMatches(typ, v) {
		return []string{fmt.Sprintf("%s: must be %v", path, typ)}
	}
	if enum, ok := schema["enum"].([]any); ok {
		found := false
		for _, e := range enum {
			if jsonEqual(e, v) {
				found = true
				break
			}
		}
		if !found {
			errs = append(errs, fmt.Sprintf("%s: must be one of %v", path, enum))
		}
	}
	if c, ok := schema["const"]; ok && !jsonEqual(c, v) {
		errs = append(errs, fmt.Sprintf("%s: must be %v", path, c))
	}
	switch x := v.(type) {
	case map[string]any:
		if req, ok := schema["required"].([]any); ok {
			for _, r := range req {
				if name, _ := r.(string); name != "" {
					if _, ok := x[name]; !ok {
						errs = append(errs, fmt.Sprintf("%s: must have required property '%s'", path, name))
					}
				}
			}
		}
		props, _ := schema["properties"].(map[string]any)
		for k, val := range x {
			if ps, ok := props[k].(map[string]any); ok {
				errs = append(errs, validateSchema(ps, val, schemaPath(path, k))...)
			} else if ap, ok := schema["additionalProperties"].(bool); ok && !ap {
				errs = append(errs, fmt.Sprintf("%s: must NOT have additional property '%s'", path, k))
			} else if aps, ok := schema["additionalProperties"].(map[string]any); ok {
				errs = append(errs, validateSchema(aps, val, schemaPath(path, k))...)
			}
		}
	case []any:
		if items, ok := schema["items"].(map[string]any); ok {
			for i, it := range x {
				errs = append(errs, validateSchema(items, it, schemaPath(path, strconv.Itoa(i)))...)
			}
		}
		if n, ok := schema["minItems"].(float64); ok && float64(len(x)) < n {
			errs = append(errs, fmt.Sprintf("%s: must NOT have fewer than %v items", path, n))
		}
		if n, ok := schema["maxItems"].(float64); ok && float64(len(x)) > n {
			errs = append(errs, fmt.Sprintf("%s: must NOT have more than %v items", path, n))
		}
	case string:
		if n, ok := schema["minLength"].(float64); ok && float64(len([]rune(x))) < n {
			errs = append(errs, fmt.Sprintf("%s: must NOT have fewer than %v characters", path, n))
		}
		if n, ok := schema["maxLength"].(float64); ok && float64(len([]rune(x))) > n {
			errs = append(errs, fmt.Sprintf("%s: must NOT have more than %v characters", path, n))
		}
	case float64:
		if n, ok := schema["minimum"].(float64); ok && x < n {
			errs = append(errs, fmt.Sprintf("%s: must be >= %v", path, n))
		}
		if n, ok := schema["maximum"].(float64); ok && x > n {
			errs = append(errs, fmt.Sprintf("%s: must be <= %v", path, n))
		}
	}
	return errs
}

func typeMatches(typ any, v any) bool {
	switch t := typ.(type) {
	case string:
		return typeIs(t, v)
	case []any:
		for _, x := range t {
			if s, _ := x.(string); typeIs(s, v) {
				return true
			}
		}
		return false
	}
	return true
}

func typeIs(t string, v any) bool {
	switch t {
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "string":
		_, ok := v.(string)
		return ok
	case "number":
		_, ok := v.(float64)
		return ok
	case "integer":
		f, ok := v.(float64)
		return ok && f == math.Trunc(f)
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "null":
		return v == nil
	}
	return true
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// schemaPath names a value under path the way Claude Code 2.1.358's
// validator does: "root" for the whole output, "/n" and "/list/0" below
// it (live, tests/parity/told/auto-workflow-runs: "root: must have
// required property 's', /n: must be number").
func schemaPath(path, key string) string {
	if path == "root" {
		path = ""
	}
	return path + "/" + key
}
