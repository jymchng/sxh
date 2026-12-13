package mcp

// MCP protocol revision 2026-07-28, as Claude Code 2.1.337/2.1.339 speaks
// it (built from a best guess: the bundle's MCP SDK; no server of this
// revision was available to check against).
//
// The revision has no initialize handshake. The client first sends
// server/discover; a server of the revision answers with the versions
// it supports, its capabilities, instructions and its serverInfo (in
// the result's _meta). Every later request carries a _meta envelope
// (protocolVersion, clientInfo, clientCapabilities) and every result a
// resultType: "complete", or "input_required" when the server needs
// the client's input (elicitation, roots) before it answers; the client
// then sends the same request again with inputResponses and the
// server's requestState. Change notifications are asked for with a
// long-lived subscriptions/listen request.
//
// A server of an earlier revision answers server/discover with an error
// (method not found, "not initialized") or not at all; the client then
// falls back to initialize, as Claude Code does. MCP_PROTOCOL_NEGOTIATION
// = "legacy" turns the probe off.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// ModernProtocolVersion is the revision negotiated with server/discover.
const ModernProtocolVersion = "2026-07-28"

// SkillsExtension is the server capability extension of MCP-served
// skills (skills/list, skills/get).
const SkillsExtension = "io.modelcontextprotocol/skills"

// The _meta keys of the 2026-07-28 envelope.
const (
	metaProtocolVersion    = "io.modelcontextprotocol/protocolVersion"
	metaClientInfo         = "io.modelcontextprotocol/clientInfo"
	metaClientCapabilities = "io.modelcontextprotocol/clientCapabilities"
	metaServerInfo         = "io.modelcontextprotocol/serverInfo"
)

// codeUnsupportedProtocolVersion is the JSON-RPC error of a request
// whose protocol version the server does not speak (data: {supported,
// requested}).
const codeUnsupportedProtocolVersion = -32022

// maxInputRounds bounds the input_required exchanges of one request.
const maxInputRounds = 8

// isModernVersion reports a revision of 2026-07-28 or later (the
// SDK's comparison: dates as strings).
func isModernVersion(v string) bool { return v >= ModernProtocolVersion }

// envelope returns params with the 2026-07-28 _meta envelope merged in.
func (c *Client) envelope(method string, params any) (map[string]any, error) {
	p := map[string]any{}
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return nil, fmt.Errorf("mcp: encode %s params: %w", method, err)
		}
		if string(b) != "null" {
			if err := json.Unmarshal(b, &p); err != nil {
				return nil, fmt.Errorf("mcp: %s params are not an object", method)
			}
		}
	}
	meta, _ := p["_meta"].(map[string]any)
	if meta == nil {
		meta = map[string]any{}
	}
	meta[metaProtocolVersion] = ModernProtocolVersion
	meta[metaClientInfo] = c.self
	events := strings.HasPrefix(method, "events/") || (method == "subscriptions/listen" && c.info.EventsListChanged)
	meta[metaClientCapabilities] = c.capabilitiesFor(method == "skills/list" || method == "skills/get", events)
	p["_meta"] = meta
	return p, nil
}

// modernCall runs one request of a 2026-07-28 connection: the envelope,
// the resultType, and the input_required rounds.
func (c *Client) modernCall(ctx context.Context, method string, params any, result any) error {
	p, err := c.envelope(method, params)
	if err != nil {
		return err
	}
	for round := 0; ; round++ {
		b, err := json.Marshal(p)
		if err != nil {
			return fmt.Errorf("mcp: encode %s params: %w", method, err)
		}
		raw, err := c.roundTrip(ctx, nil, method, b, true)
		if err != nil {
			return err
		}
		var head struct {
			ResultType    *string                    `json:"resultType"`
			InputRequests map[string]json.RawMessage `json:"inputRequests"`
			RequestState  *string                    `json:"requestState"`
		}
		if err := json.Unmarshal(raw, &head); err != nil {
			return fmt.Errorf("mcp: Invalid result for %s: not an object", method)
		}
		switch {
		case head.ResultType == nil:
			return fmt.Errorf("mcp: Invalid result for %s: missing required resultType — servers implementing protocol revision 2026-07-28 MUST include it (the absent-means-complete bridge applies only to earlier-revision servers)", method)
		case *head.ResultType == "complete":
			if result != nil {
				if err := json.Unmarshal(raw, result); err != nil {
					return fmt.Errorf("mcp: decode %s result: %w", method, err)
				}
			}
			return nil
		case *head.ResultType == "input_required":
			if len(head.InputRequests) == 0 && head.RequestState == nil {
				return fmt.Errorf("mcp: Invalid result for %s: input_required carries neither inputRequests nor requestState (every input_required result must include at least one of the two)", method)
			}
			if round+1 >= maxInputRounds {
				return fmt.Errorf("mcp: Multi-round-trip request '%s' still required input after %d rounds", method, maxInputRounds)
			}
			responses, err := c.fulfil(ctx, head.InputRequests)
			if err != nil {
				return err
			}
			delete(p, "inputResponses")
			delete(p, "requestState")
			if len(responses) > 0 {
				p["inputResponses"] = responses
			}
			if head.RequestState != nil {
				p["requestState"] = *head.RequestState
			}
		default:
			return fmt.Errorf("mcp: Unsupported result type '%s' for %s", *head.ResultType, method)
		}
	}
}

// fulfil answers the input requests of an input_required result: an
// elicitation goes to the request handler (it waits for a person),
// roots/list is answered from the roots.
func (c *Client) fulfil(ctx context.Context, requests map[string]json.RawMessage) (map[string]any, error) {
	out := map[string]any{}
	keys := make([]string, 0, len(requests))
	for k := range requests {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		var req struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(requests[k], &req); err != nil {
			return nil, fmt.Errorf("mcp: input request %q is not an object", k)
		}
		switch {
		case req.Method == MethodElicit && c.onRequest != nil:
			res, err := c.onRequest(ctx, req.Method, req.Params)
			if err != nil {
				return nil, err
			}
			out[k] = res
		case req.Method == "roots/list" && c.roots != nil:
			list := []map[string]string{}
			for _, r := range c.roots() {
				list = append(list, map[string]string{"uri": RootURI(r)})
			}
			out[k] = map[string]any{"roots": list}
		default:
			return nil, fmt.Errorf("mcp: the server asked for input sxh does not provide (%s)", req.Method)
		}
	}
	return out, nil
}

// discoverResult is the result of server/discover.
type discoverResult struct {
	SupportedVersions *[]string                  `json:"supportedVersions"`
	Capabilities      *serverCapabilities        `json:"capabilities"`
	Instructions      string                     `json:"instructions"`
	Meta              map[string]json.RawMessage `json:"_meta"`
}

// serverCapabilities is a server's capabilities object.
type serverCapabilities struct {
	Tools        json.RawMessage            `json:"tools"`
	Prompts      json.RawMessage            `json:"prompts"`
	Resources    json.RawMessage            `json:"resources"`
	Experimental map[string]json.RawMessage `json:"experimental"`
	Extensions   map[string]json.RawMessage `json:"extensions"`
}

func listChanged(raw json.RawMessage) bool {
	var v struct {
		ListChanged bool `json:"listChanged"`
	}
	return len(raw) > 0 && json.Unmarshal(raw, &v) == nil && v.ListChanged
}

// verdict is the outcome of the version probe.
type verdict int

const (
	verdictModern verdict = iota
	verdictLegacy
	// verdictLegacyRestart: a stdio server closed during the probe; it
	// is started again for initialize.
	verdictLegacyRestart
	verdictError
)

// probeID is the request id of the version probe (Claude Code's).
const probeID = `"server-discover-probe-1"`

// probe sends server/discover and classifies the answer as Claude
// Code's SDK does. stdio servers that close or stay silent are taken
// for servers of an earlier revision; a remote server that cannot be
// reached fails the connection.
func (c *Client) probe(ctx context.Context, stdio bool, timeout time.Duration) (verdict, *discoverResult, error) {
	params := map[string]any{"_meta": map[string]any{
		metaProtocolVersion:    ModernProtocolVersion,
		metaClientInfo:         c.self,
		metaClientCapabilities: c.capabilities(false),
	}}
	b, _ := json.Marshal(params)
	for attempt := 0; ; attempt++ {
		pctx, cancel := context.WithTimeout(ctx, timeout)
		raw, err := c.roundTrip(pctx, json.RawMessage(probeID), "server/discover", b, false)
		timedOut := err != nil && pctx.Err() != nil && ctx.Err() == nil
		cancel()
		if err == nil {
			var res discoverResult
			if json.Unmarshal(raw, &res) != nil || res.SupportedVersions == nil || res.Capabilities == nil {
				return verdictLegacy, nil, nil
			}
			if slices.Contains(*res.SupportedVersions, ModernProtocolVersion) {
				return verdictModern, &res, nil
			}
			return verdictLegacy, nil, nil
		}
		if ctx.Err() != nil {
			return verdictError, nil, ctx.Err()
		}
		var rpcErr *RPCError
		var httpErr *httpStatusError
		var authErr *AuthRequiredError
		switch {
		case timedOut:
			if stdio {
				return verdictLegacy, nil, nil
			}
			return verdictError, nil, fmt.Errorf("Version negotiation probe timed out after %dms", timeout.Milliseconds())
		case errors.Is(err, ErrClosed):
			if stdio {
				return verdictLegacyRestart, nil, nil
			}
			return verdictError, nil, errors.New("Version negotiation probe failed: Connection closed during the version negotiation probe")
		case errors.As(err, &authErr):
			return verdictError, nil, err
		case errors.As(err, &rpcErr):
		case errors.As(err, &httpErr):
			rpcErr = httpErr.rpcError()
			if rpcErr == nil {
				return verdictLegacy, nil, nil
			}
		default:
			return verdictError, nil, fmt.Errorf("Version negotiation probe failed: %v", err)
		}
		if rpcErr.Code != codeUnsupportedProtocolVersion {
			return verdictLegacy, nil, nil
		}
		var data struct {
			Supported []string `json:"supported"`
		}
		if json.Unmarshal(rpcErr.Data, &data) != nil || len(data.Supported) == 0 {
			return verdictLegacy, nil, nil
		}
		if slices.Contains(data.Supported, ModernProtocolVersion) && attempt == 0 {
			continue // corrective: once more with the version it named
		}
		if slices.ContainsFunc(data.Supported, isModernVersion) {
			return verdictError, nil, fmt.Errorf("Unsupported protocol version: %s", ModernProtocolVersion)
		}
		return verdictLegacy, nil, nil
	}
}

// adoptModern makes the client a 2026-07-28 connection from the
// server's discover result and opens the change subscription.
func (c *Client) adoptModern(res *discoverResult) {
	caps := res.Capabilities
	var si ClientInfo
	if raw := res.Meta[metaServerInfo]; len(raw) > 0 {
		_ = json.Unmarshal(raw, &si)
	}
	c.modern = true
	c.info = ServerInfo{
		Name:            si.Name,
		Version:         si.Version,
		ProtocolVersion: ModernProtocolVersion,
		Instructions:    res.Instructions,
		HasTools:        len(caps.Tools) > 0,
		HasPrompts:      len(caps.Prompts) > 0,
		HasResources:    len(caps.Resources) > 0,
		HasChannel:      len(caps.Experimental[ChannelCapability]) > 0,

		HasChannelPermission: len(caps.Experimental[ChannelPermissionCapability]) > 0,
		Modern:               true,
		HasSkills:            len(caps.Extensions[SkillsExtension]) > 0,
		HasEvents:            len(caps.Extensions[EventsExtension]) > 0,
		EventsListChanged:    listChanged(caps.Extensions[EventsExtension]),
	}
	c.t.setProtocolVersion(ModernProtocolVersion)
	subs := map[string]any{}
	if listChanged(caps.Tools) {
		subs["toolsListChanged"] = true
	}
	if listChanged(caps.Prompts) {
		subs["promptsListChanged"] = true
	}
	if listChanged(caps.Resources) {
		subs["resourcesListChanged"] = true
	}
	if c.info.EventsListChanged {
		subs["eventsListChanged"] = true
	}
	if len(subs) > 0 {
		go c.listen(subs)
	}
}

// listen keeps the subscriptions/listen request open for the life of
// the connection: the server sends its list_changed notifications on
// it (after notifications/subscriptions/acknowledged).
func (c *Client) listen(subs map[string]any) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-c.t.done():
			cancel()
		case <-ctx.Done():
		}
	}()
	_ = c.call(ctx, "subscriptions/listen", map[string]any{"notifications": subs}, nil)
}

// Negotiation is MCP_PROTOCOL_NEGOTIATION: "legacy" sends initialize
// right away, "auto" (and the default, as Claude Code's) probes stdio
// and streamable HTTP servers with server/discover first. Any other
// value is ignored with a warning.
func negotiationAuto() bool {
	if SDKGeneration() == "v1" {
		return false // the older handshake
	}
	switch v := strings.TrimSpace(os.Getenv("MCP_PROTOCOL_NEGOTIATION")); v {
	case "legacy":
		return false
	case "", "auto":
		return true
	default:
		warnNegotiation.Do(func() {
			fmt.Fprintf(os.Stderr, "MCP_PROTOCOL_NEGOTIATION=%s is invalid; expected 'legacy' or 'auto' — ignoring\n", v)
		})
		return true
	}
}

var warnNegotiation sync.Once

// legacyPeers remembers the servers whose probe showed an earlier
// revision, so a reconnect skips the probe (Claude Code: "remembered as
// a legacy peer from an earlier connect"). Keyed by what is started or
// contacted.
var legacyPeers sync.Map

// probeTimeout is the probe's bound: 3 s for a stdio server, 5 s for a
// remote one, and never more than a third of the time left to connect
// (Claude Code: a third of MCP_TIMEOUT).
func probeTimeout(ctx context.Context, stdio bool) time.Duration {
	d := 5 * time.Second
	if stdio {
		d = 3 * time.Second
	}
	if dl, ok := ctx.Deadline(); ok {
		if third := time.Until(dl) / 3; third < d {
			d = third
		}
	}
	return max(d, 50*time.Millisecond)
}
