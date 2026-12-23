package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers"
)

// HTTPClient sends the requests of http hooks: no redirects, and a
// dialer that refuses private and link-local addresses (loopback is
// allowed for local development).
var HTTPClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	Transport:     &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: guardedDial},
}

// guardedDial resolves the host and refuses an address an http hook may
// not reach (Claude Code's ERR_HTTP_HOOK_BLOCKED_ADDRESS).
func guardedDial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	for _, ip := range ips {
		if blockedAddress(ip.IP) {
			return nil, fmt.Errorf("HTTP hook blocked: %s resolves to %s (private/link-local address). Loopback (127.0.0.1, ::1) is allowed for local dev.", host, ip.IP)
		}
	}
	var d net.Dialer
	return d.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
}

// blockedAddress reports a private, link-local, metadata or reserved
// address (loopback passes).
func blockedAddress(ip net.IP) bool {
	if ip.IsLoopback() {
		return false
	}
	return ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() ||
		ip.IsMulticast() || ip.IsInterfaceLocalMulticast() || cgnat.Contains(ip)
}

var cgnat = func() *net.IPNet { _, n, _ := net.ParseCIDR("100.64.0.0/10"); return n }()

// headerVar is a $VAR or ${VAR} reference in a header value.
var headerVar = regexp.MustCompile(`\$\{([A-Z_][A-Z0-9_]*)\}|\$([A-Z_][A-Z0-9_]*)`)

// expandHeader replaces the variables of a header value: the names in
// allowed take their value from the environment, any other is empty;
// CR, LF and NUL are removed.
func expandHeader(v string, allowed []string) string {
	out := headerVar.ReplaceAllStringFunc(v, func(m string) string {
		name := strings.Trim(m, "${}")
		if !slices.Contains(allowed, name) || credentialVars[name] {
			return ""
		}
		return os.Getenv(name)
	})
	return strings.NewReplacer("\r", "", "\n", "", "\x00", "").Replace(out)
}

// MatchHookURL reports whether an allowedHttpHookUrls pattern admits a
// URL: "*" admits all; otherwise * is a wildcard, the scheme and port
// must match, the host is compared case-insensitively, and a pattern
// without a path admits any path.
func MatchHookURL(pattern, raw string) bool {
	if pattern == "*" {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	pscheme, rest, ok := strings.Cut(pattern, "://")
	if !ok {
		return false
	}
	if pscheme != "*" && !strings.EqualFold(pscheme, u.Scheme) {
		return false
	}
	hostport, path := rest, ""
	if i := strings.IndexAny(rest, "/?"); i >= 0 {
		hostport, path = rest[:i], rest[i:]
	}
	phost, pport := hostport, ""
	if i := strings.LastIndex(hostport, ":"); i >= 0 && !strings.Contains(hostport[i:], "]") {
		phost, pport = hostport[:i], hostport[i+1:]
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	if pport == "" {
		pport = map[string]string{"http": "80", "https": "443"}[strings.ToLower(pscheme)]
	}
	if pport != "*" && pport != "" && pport != port {
		return false
	}
	if !globMatch(strings.ToLower(strings.TrimSuffix(phost, ".")), strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))) {
		return false
	}
	if path == "" {
		return true
	}
	target := u.EscapedPath()
	if u.RawQuery != "" {
		target += "?" + u.RawQuery
	}
	return globMatch(path, target)
}

// globMatch matches s against a pattern whose only wildcard is *.
func globMatch(pattern, s string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == s
	}
	if !strings.HasPrefix(s, parts[0]) {
		return false
	}
	s = s[len(parts[0]):]
	for i, p := range parts[1:] {
		if i == len(parts)-2 {
			return strings.HasSuffix(s, p)
		}
		j := strings.Index(s, p)
		if j < 0 {
			return false
		}
		s = s[j+len(p):]
	}
	return true
}

// runHTTP POSTs the hook input as JSON; the response body is read like a
// command's JSON stdout. A status other than 2xx, or a body that is not
// JSON, is a non-blocking error.
// CallbackFailureHeader marks an http hook's error response as an SDK
// host's failed hook callback (sxh -p in SDK mode serves the host's
// hooks over http): the hook failed, with the header's text, and its
// onFailure decides, as for Claude Code's callback hooks ("[callback]:
// failed; blocking because onFailure is \"block\"").
const CallbackFailureHeader = "X-Sxh-Hook-Callback-Failure"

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
		return raw{exitCode: 1, stderr: "HTTP hook error: " + err.Error()}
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
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return raw{exitCode: 1, stderr: err.Error()}
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxOutput))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		if f := resp.Header.Get(CallbackFailureHeader); f != "" {
			return raw{exitCode: -1, failure: f, label: "callback"}
		}
		return raw{exitCode: 1, stderr: fmt.Sprintf("HTTP %d from %s", resp.StatusCode, h.URL)}
	}
	text := strings.TrimSpace(string(body))
	switch {
	case text == "":
		text = "{}"
	case !strings.HasPrefix(text, "{"):
		preview := []rune(text)
		more := ""
		if len(preview) > 200 {
			preview, more = preview[:200], "…"
		}
		return raw{exitCode: 1, stderr: "HTTP hook must return JSON, but got non-JSON response body: " + string(preview) + more}
	default:
		var probe map[string]json.RawMessage
		if err := json.Unmarshal([]byte(text), &probe); err != nil {
			return raw{exitCode: 1, stderr: "HTTP hook must return valid JSON, but parsing failed: " + err.Error()}
		}
	}
	return raw{exitCode: 0, stdout: text}
}

// ArgumentsPlaceholder is replaced by the hook input JSON in the prompt
// of prompt and agent hooks (appended when absent).
const ArgumentsPlaceholder = "$ARGUMENTS"

// PromptWithArguments puts the input JSON in a hook prompt: $ARGUMENTS
// is replaced, else "ARGUMENTS: <json>" is appended (Claude Code's vQe).
//
// turn_id, which sxh adds to a hook's input, is left out: the text is the
// model's (2.1.354, live, xslash_goal_finish_it).
func PromptWithArguments(prompt string, input []byte) string {
	input = WithoutTurnID(input)
	if strings.Contains(prompt, ArgumentsPlaceholder) {
		return strings.ReplaceAll(prompt, ArgumentsPlaceholder, string(input))
	}
	return prompt + "\n\nARGUMENTS: " + string(input)
}

// WithoutTurnID is a hook input without its turn_id, else as it is.
func WithoutTurnID(input []byte) []byte {
	dec := json.NewDecoder(bytes.NewReader(input))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return input
	}
	for dec.More() {
		start := dec.InputOffset()
		k, err := dec.Token()
		var v json.RawMessage
		if err != nil || dec.Decode(&v) != nil {
			return input
		}
		if k != "turn_id" {
			continue
		}
		end := dec.InputOffset()
		if input[start] != ',' && end < int64(len(input)) && input[end] == ',' {
			end++ // the first key: its comma follows
		}
		return append(append([]byte(nil), input[:start]...), input[end:]...)
	}
	return input
}

// Verdict is a prompt or agent hook's answer ({"ok", "reason",
// "impossible"}).
type Verdict struct {
	OK         bool   `json:"ok"`
	Reason     string `json:"reason"`
	Impossible bool   `json:"impossible"`
}

// AgentPermissionRequestRefusal is Claude Code's refusal of an agent hook
// on PermissionRequest.
const AgentPermissionRequestRefusal = "agent-type hooks are not supported for PermissionRequest events (an agent hook answers ok or not ok, and cannot return the allow / deny decision a permission request needs). Use a command- or http-type hook instead."

// HookModelUnusable is Claude Code 2.1.348's refusal of a tool call a
// PreToolUse prompt or agent hook could not check because its model
// could not be used (S348-02).
const HookModelUnusable = "This was not run, because the hook could not use its model to check it."

// modelUnusable reports a model call refused for the model itself or
// for the credentials (not found, no access, 401, 403).
func modelUnusable(err error) bool {
	if providers.IsModelUnavailable(err) {
		return true
	}
	pe, ok := providers.AsError(err)
	// A 404 with a bare body is no model-not-found for the fallback
	// model since Claude Code 2.1.353 (it is retried as a last resort),
	// but the hook still could not use its model (S348-02).
	return ok && (pe.Kind == providers.ErrAuth || pe.StatusCode == http.StatusNotFound)
}

// runModel runs a prompt or agent hook as Claude Code 2.1.337 does: ok
// lets the action go ahead; ok false is a blocking error
// "[<prompt>]: <reason>" (agent: "Agent hook condition was not met:
// <reason>") that also ends the turn, except on Stop and SubagentStop
// and with continueOnBlock; "impossible" on a stop condition passes.
func (r *Runner) runModel(ctx context.Context, h Hook, p Payload, input []byte, dir string) raw {
	agent := h.TypeOf() == config.HookAgent
	if agent && h.Event == PermissionRequest {
		return raw{exitCode: 1, stderr: AgentPermissionRequestRefusal}
	}
	prompt := PromptWithArguments(h.Prompt, input)
	var (
		v   Verdict
		err error
	)
	switch {
	case !agent && r != nil && r.Prompt != nil:
		v, err = r.Prompt(ctx, h, p, prompt)
	case agent && r != nil && r.Agent != nil:
		v, err = r.Agent(ctx, h, p, prompt, dir)
	default:
		return raw{exitCode: -1, failure: h.TypeOf() + " hooks are not available"}
	}
	if err != nil {
		if ctx.Err() != nil {
			return raw{exitCode: -1}
		}
		if h.Event == PreToolUse && modelUnusable(err) {
			// Claude Code 2.1.348 (S348-02): a check that could not
			// reach its model does not let the call through.
			return raw{exitCode: 2, stderr: HookModelUnusable}
		}
		if agent {
			return raw{exitCode: 1, stderr: "Error executing agent hook: " + err.Error()}
		}
		return raw{exitCode: 1, stderr: "Error executing prompt hook: " + err.Error()}
	}
	stop := h.Event == Stop || h.Event == SubagentStop
	if v.OK || v.Impossible && stop {
		return raw{exitCode: 0, stdout: "{}", plainIsJSON: true}
	}
	msg := "[" + h.Prompt + "]: " + v.Reason
	if agent {
		msg = "Agent hook condition was not met: " + v.Reason
	}
	doc := map[string]any{"decision": "block", "reason": msg}
	if !agent && !stop && !h.ContinueOnBlock {
		doc["continue"] = false
		doc["stopReason"] = v.Reason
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
		return raw{exitCode: -1, failure: err.Error(), mcpFailure: mcpFailCall}
	}
	if isErr {
		return raw{exitCode: 1, stderr: text, mcpFailure: mcpFailTool}
	}
	if failBlocks(h) && h.Event != PreCompact && h.Event != WorktreeCreate {
		// With onFailure "block" the tool must answer with a hook's JSON
		// output, {} or nothing.
		t := strings.TrimSpace(text)
		if t != "" && !validHookJSON(t) {
			class := mcpFailNoVerdict
			if strings.HasPrefix(t, "{") {
				class = mcpFailInvalid
			}
			return raw{exitCode: -1, failure: "mcp_tool hook answer is not a hook's JSON output", mcpFailure: class}
		}
	}
	return raw{exitCode: 0, stdout: text}
}

// Claude Code 2.1.337's classes of an mcp_tool hook that gave no usable
// answer (bundle Fct). A block made by onFailure names the class and
// leaves the details out, since the MCP server may have written them.
const (
	mcpFailCall      = "The call to the MCP server failed."
	mcpFailTool      = "The MCP tool returned an error."
	mcpFailInvalid   = "The MCP tool's answer looks like JSON, but is not a valid hook output."
	mcpFailNoVerdict = "The MCP tool's answer is not a hook's JSON output, {} or empty."
	mcpFailOther     = "The hook got no answer that sxh can use."

	mcpFailBlocking = `blocking because onFailure is "block" and the hook got no usable answer from its MCP server. The user needs to fix the cause (in a session, /mcp shows the server's state) or ask whoever manages the hook; sxh should not change the hook or work around it.`
	mcpFailDetails  = " Details are left out of this message, since the MCP server may have written them. To see them, start sxh with --debug and try again: they go to its debug log."
)

// mcpFailureDetail is what follows an mcp_tool hook's blocking text
// (bundle Kbn): nothing without a detail, "MCP server '<name>' not
// connected" as it is, otherwise the failure's class.
func mcpFailureDetail(h Hook, class, detail string) string {
	detail = strings.TrimSpace(detail)
	if detail == "" || detail == "MCP server '"+h.Server+"' not connected" {
		return detail
	}
	if class == "" {
		class = mcpFailOther
	}
	return class + mcpFailDetails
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
