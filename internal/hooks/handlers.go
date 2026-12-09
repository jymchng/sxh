package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/sxh-io/sxh/internal/config"
)

// HTTPClient sends the requests of http hooks.
var HTTPClient = &http.Client{}

// headerVar is a $VAR or ${VAR} reference in a header value.
var headerVar = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}|\$([A-Za-z_][A-Za-z0-9_]*)`)

// expandHeader replaces the variables of a header value: the names in
// allowed take their value from the environment, any other is empty.
func expandHeader(v string, allowed []string) string {
	return headerVar.ReplaceAllStringFunc(v, func(m string) string {
		name := strings.Trim(m, "${}")
		if !slices.Contains(allowed, name) {
			return ""
		}
		return os.Getenv(name)
	})
}

// runHTTP POSTs the hook input as JSON; the response body is read like a
// command's stdout. A status other than 2xx is a non-blocking error.
func (r *Runner) runHTTP(ctx context.Context, h Hook, p Payload, input []byte) raw {
	allowed := h.AllowedEnvVars
	if r != nil && r.HTTPAllowed != nil {
		refusal, vars := r.HTTPAllowed(p.SessionID, h)
		if refusal != "" {
			return raw{exitCode: -1, failure: refusal}
		}
		if vars != nil {
			var both []string
			for _, v := range allowed {
				if slices.Contains(vars, v) {
					both = append(both, v)
				}
			}
			allowed = both
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.URL, bytes.NewReader(input))
	if err != nil {
		return raw{exitCode: -1, failure: "HTTP hook: " + err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range h.Headers {
		switch strings.ToLower(k) {
		case "content-length", "transfer-encoding":
			continue // the length comes from the body
		}
		req.Header.Set(k, expandHeader(v, allowed))
	}
	resp, err := HTTPClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return raw{exitCode: -1}
		}
		return raw{exitCode: -1, failure: "HTTP hook request failed: " + err.Error()}
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxOutput))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return raw{exitCode: 1, stderr: fmt.Sprintf("HTTP %d from %s", resp.StatusCode, h.URL)}
	}
	return raw{exitCode: 0, stdout: string(body)}
}

// ArgumentsPlaceholder is replaced by the hook input JSON in the prompt
// of prompt and agent hooks (appended when absent).
const ArgumentsPlaceholder = "$ARGUMENTS"

// PromptWithArguments puts the input JSON in a hook prompt.
func PromptWithArguments(prompt string, input []byte) string {
	if strings.Contains(prompt, ArgumentsPlaceholder) {
		return strings.ReplaceAll(prompt, ArgumentsPlaceholder, string(input))
	}
	return prompt + "\n\n" + string(input)
}

// runModel runs a prompt or agent hook: the model answers {ok, reason};
// ok false is a block (with continueOnBlock, a block that lets the turn
// go on where the event allows it).
func (r *Runner) runModel(ctx context.Context, h Hook, p Payload, input []byte, dir string) raw {
	prompt := PromptWithArguments(h.Prompt, input)
	var (
		ok     bool
		reason string
		err    error
	)
	switch {
	case h.TypeOf() == config.HookPrompt && r != nil && r.Prompt != nil:
		ok, reason, err = r.Prompt(ctx, h, p, prompt)
	case h.TypeOf() == config.HookAgent && r != nil && r.Agent != nil:
		ok, reason, err = r.Agent(ctx, h, p, prompt, dir)
	default:
		return raw{exitCode: -1, failure: h.TypeOf() + " hooks are not available"}
	}
	if err != nil {
		if ctx.Err() != nil {
			return raw{exitCode: -1}
		}
		label := "Prompt"
		if h.TypeOf() == config.HookAgent {
			label = "Agent"
		}
		return raw{exitCode: 1, stderr: label + " hook error: " + err.Error()}
	}
	if ok {
		return raw{exitCode: 0, stdout: "{}", plainIsJSON: true}
	}
	doc := map[string]any{"decision": "block", "reason": reason}
	if !h.ContinueOnBlock {
		doc["continue"] = false
		doc["stopReason"] = reason
	}
	if h.Event == PreToolUse {
		doc = map[string]any{"hookSpecificOutput": map[string]any{
			"hookEventName": PreToolUse, "permissionDecision": "deny", "permissionDecisionReason": reason,
		}}
	}
	b, _ := json.Marshal(doc)
	return raw{exitCode: 0, stdout: string(b), plainIsJSON: true}
}

// templatePath matches ${path} in an mcp_tool hook's input.
var templatePath = regexp.MustCompile(`\$\{([^}]+)\}`)

// TemplateInput fills the ${path} references of an mcp_tool hook's input
// from the hook input JSON (a dotted path; a missing value is empty).
// A string that is exactly one reference takes the value as it is
// (a number, an object, …).
func TemplateInput(tmpl json.RawMessage, input []byte) (json.RawMessage, error) {
	if len(tmpl) == 0 {
		return json.RawMessage(`{}`), nil
	}
	var doc any
	if err := json.Unmarshal(input, &doc); err != nil {
		return nil, err
	}
	var t any
	if err := json.Unmarshal(tmpl, &t); err != nil {
		return nil, err
	}
	var walk func(v any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case string:
			if m := templatePath.FindStringSubmatch(x); m != nil && m[0] == x {
				if val, ok := lookupPath(doc, m[1]); ok {
					return val
				}
				return ""
			}
			return templatePath.ReplaceAllStringFunc(x, func(ref string) string {
				val, ok := lookupPath(doc, strings.TrimSuffix(strings.TrimPrefix(ref, "${"), "}"))
				if !ok || val == nil {
					return ""
				}
				if s, ok := val.(string); ok {
					return s
				}
				b, _ := json.Marshal(val)
				return string(b)
			})
		case map[string]any:
			for k, e := range x {
				x[k] = walk(e)
			}
			return x
		case []any:
			for i, e := range x {
				x[i] = walk(e)
			}
			return x
		}
		return v
	}
	return json.Marshal(walk(t))
}

func lookupPath(doc any, path string) (any, bool) {
	cur := doc
	for _, part := range strings.Split(strings.TrimSpace(path), ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		if cur, ok = m[part]; !ok {
			return nil, false
		}
	}
	return cur, true
}

// runMCPTool calls the hook's MCP tool; its text answer is read like a
// command's stdout, an error result is a non-blocking error.
func (r *Runner) runMCPTool(ctx context.Context, h Hook, p Payload, input []byte) raw {
	if r == nil || r.MCPTool == nil {
		return raw{exitCode: -1, failure: "mcp_tool hooks are not available"}
	}
	args, err := TemplateInput(h.Input, input)
	if err != nil {
		return raw{exitCode: -1, failure: "mcp_tool hook input: " + err.Error()}
	}
	text, isErr, err := r.MCPTool(ctx, h, p, args)
	if err != nil {
		if ctx.Err() != nil {
			return raw{exitCode: -1}
		}
		return raw{exitCode: -1, failure: err.Error()}
	}
	if isErr {
		return raw{exitCode: 1, stderr: text}
	}
	if failBlocks(h) && h.Event != PreCompact && h.Event != WorktreeCreate {
		// With onFailure "block" the tool must answer with a hook's JSON
		// output, {} or nothing.
		t := strings.TrimSpace(text)
		if t != "" && !validHookJSON(t) {
			return raw{exitCode: -1, failure: "mcp_tool hook answer is not a hook's JSON output"}
		}
	}
	return raw{exitCode: 0, stdout: text}
}

// validHookJSON reports whether s is a hook JSON output: an object that
// is empty or holds one of the output fields other than reason alone.
func validHookJSON(s string) bool {
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(s), &m) != nil {
		return false
	}
	if len(m) == 0 {
		return true
	}
	for _, k := range []string{"continue", "stopReason", "suppressOutput", "systemMessage", "decision", "hookSpecificOutput", "terminalSequence", "additionalContext"} {
		if _, ok := m[k]; ok {
			return true
		}
	}
	return false
}
