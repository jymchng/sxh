package homestore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"strings"

	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/version"
)

// Request records: Claude Code 2.1.339 writes every model request of a
// session into its transcript, so the exact context of a call can be
// rebuilt from the file:
//
//	api-request-route  {provider, credential}: where requests go
//	api-request-shape  {shapeHash, shape: {system, tools}}: once per shape
//	api-request-blob   {hash, message}: one message, once per content
//	api-request        {id, shapeHash, params, base, keep, tail, cacheControl, requestDigest}
//
// A request's messages are the first `keep` messages of request `base`
// followed by the blobs named in `tail`. Hashes are SHA-256 of the JSON
// with sorted keys. An assistant row names its request in requestRef. A
// subagent's requests go to its own file with its agentId.
//
// The records are written as the calls are made (an AfterModelCall hook,
// which runs before the response is stored, so a request precedes its
// assistant rows as in Claude Code). They are not in the database: a
// file written again from the start has the conversation rows without
// them, and a daemon that restarted writes a session's next request in
// full (keep 0).
//
// With the system prompt snapshot on, the recorded prompt is also
// written as Claude Code's prompt_snapshot attachment {systemPrompt:
// [blocks], reminderFold, echoWireToolInputs, contextRendering} when it
// is new.

// requestState is what was written about a session's requests by this
// daemon.
type requestState struct {
	route    string          // the api-request-route written last
	shapes   map[string]bool // shape hashes written
	blobs    map[string]bool // message hashes written
	lastID   string          // id of the last api-request
	last     []string        // its message hashes
	snapshot string          // hash of the last prompt_snapshot attachment
}

// canonical is v as JSON with sorted keys, the text the hashes are made
// of.
func canonical(v any) []byte {
	b, err := marshalNoEscape(v)
	if err != nil {
		return nil
	}
	var any any
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if dec.Decode(&any) != nil {
		return b
	}
	out, err := marshalNoEscape(any) // maps are written with sorted keys
	if err != nil {
		return b
	}
	return out
}

func hashOf(v any) string {
	sum := sha256.Sum256(canonical(v))
	return hex.EncodeToString(sum[:])
}

// wireMessage is a message of a request in the shape of Anthropic's
// Messages API, which Claude Code's blobs have.
func wireMessage(msg providers.Message, toolName func(callID string) string) map[string]any {
	content := make([]map[string]any, 0, len(msg.Blocks))
	for _, b := range msg.Blocks {
		switch b := b.(type) {
		case providers.TextBlock:
			content = append(content, map[string]any{"type": "text", "text": b.Text})
		case providers.ImageBlock:
			content = append(content, map[string]any{"type": "image",
				"source": map[string]any{"type": "base64", "media_type": b.MediaType, "data": b.Data}})
		case providers.ToolUseBlock:
			input := b.Input
			if len(input) == 0 || !json.Valid(input) {
				input = json.RawMessage("{}")
			}
			content = append(content, map[string]any{"type": "tool_use", "id": b.CallID, "name": b.Name, "input": input})
		case providers.ToolResultBlock:
			// The text as the adapters send it: a result without text
			// reads "(<tool> completed with no output)".
			block := map[string]any{"type": "tool_result", "tool_use_id": b.CallID, "content": b.ModelText(toolName(b.CallID))}
			if len(b.Parts) > 0 {
				parts := make([]map[string]any, 0, len(b.Parts))
				for _, p := range b.Parts {
					if p.Type == "text" {
						parts = append(parts, map[string]any{"type": "text", "text": p.Text})
						continue
					}
					parts = append(parts, map[string]any{"type": p.Type,
						"source": map[string]any{"type": "base64", "media_type": p.MediaType, "data": p.Data}})
				}
				block["content"] = parts
			}
			if b.IsError {
				block["is_error"] = true
			}
			content = append(content, block)
		}
	}
	role := string(msg.Role)
	if msg.Role == providers.RoleTool {
		// A tool result is a user message on the wire.
		role = string(providers.RoleUser)
	}
	return map[string]any{"role": role, "content": content}
}

// cacheValue is the cache_control of a breakpoint.
func cacheValue(ttl string) map[string]any {
	v := map[string]any{"type": "ephemeral"}
	if ttl == "1h" {
		v["ttl"] = "1h"
	}
	return v
}

// routeOf is Claude Code's route of a provider: "firstParty" for
// Anthropic's own API, "customEndpoint" for any other address;
// credential "key" (sxh has no Anthropic sign-in).
func (m *Module) routeOf(providerName string) map[string]any {
	route := "customEndpoint"
	if pc, ok := m.app.Config().Providers.Registry[providerName]; ok && pc.Type == "anthropic" {
		base := pc.BaseURLFrom(os.LookupEnv)
		if u, err := url.Parse(base); base == "" || (err == nil && u.Hostname() == "api.anthropic.com") {
			route = "firstParty"
		}
	}
	return map[string]any{"type": "api-request-route", "provider": route, "credential": "key"}
}

// afterModel writes the records of a model call that succeeded.
func (m *Module) afterModel(ctx context.Context, cs *agent.CallState, _ *agent.ModelResult) {
	if cs == nil || cs.Request == nil || !m.layout.Valid() || m.ctx.Err() != nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	// The rows the request was built from go first.
	if err := m.syncLocked(ctx, cs.SessionID, nil); err != nil {
		return
	}
	st, err := m.loadState(ctx, cs.SessionID)
	if err != nil || !st.known {
		return
	}
	sess, err := m.app.SessionGet(ctx, cs.SessionID)
	if err != nil {
		return
	}
	rs := m.requests[cs.SessionID]
	if rs == nil {
		rs = &requestState{shapes: map[string]bool{}, blobs: map[string]bool{}}
		m.requests[cs.SessionID] = rs
	}
	req := cs.Request
	sub := sess.Kind == session.KindSubagent
	rootID := sess.ID
	if sub {
		rootID = m.rootOf(ctx, sess).ID
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	record := func(v map[string]any) {
		v["sessionId"] = rootID
		if sub {
			v["agentId"] = sess.ID
		}
		_ = enc.Encode(orderedFact(v))
	}
	now := m.now().UTC().Format(timeLayout)

	blocks := req.SystemBlocks
	if providers.JoinSystem(blocks) != req.System {
		blocks = providers.IdentityBlocks(req.System)
	}
	system := make([]map[string]any, 0, len(blocks))
	texts := make([]string, 0, len(blocks))
	var cacheControl []map[string]any
	for i, b := range blocks {
		system = append(system, map[string]any{"type": "text", "text": b.Text})
		texts = append(texts, b.Text)
		if b.Cache && req.Cache.On {
			cacheControl = append(cacheControl, map[string]any{"path": []any{"system", i}, "value": cacheValue(req.Cache.TTL)})
		}
	}

	// The recorded system prompt, when it is new.
	if m.app.SystemPromptSnapshotOn(ctx, sess) {
		if h := hashOf(texts); h != rs.snapshot {
			rs.snapshot = h
			w := &factWriter{m: m, ctx: ctx, sess: sess, st: &st, enc: enc, sub: sub,
				rc: rowContext{sessionID: rootID, cwd: sess.WorkspacePath, branch: gitBranch(sess.WorkspacePath), side: sub}}
			if sub {
				w.rc.agentID = sess.ID
			}
			w.chainRow(Row{Type: "attachment", Attachment: map[string]any{"type": "prompt_snapshot", "systemPrompt": texts,
				"reminderFold": false, "echoWireToolInputs": false, "contextRendering": "announced"}}, m.now())
		}
	}

	if route := m.routeOf(cs.ProviderName); !sub && hashOf(route) != rs.route {
		rs.route = hashOf(route)
		record(route)
	}

	tools := make([]map[string]any, 0, len(req.Tools))
	for _, t := range req.Tools {
		schema := t.InputSchema
		if len(schema) == 0 || !json.Valid(schema) {
			schema = json.RawMessage("{}")
		}
		tools = append(tools, map[string]any{"name": t.Name, "description": t.Description, "input_schema": schema})
	}
	shape := map[string]any{"system": system, "tools": tools}
	shapeHash := hashOf(shape)
	if !rs.shapes[shapeHash] {
		rs.shapes[shapeHash] = true
		record(map[string]any{"type": "api-request-shape", "shapeHash": shapeHash, "timestamp": now, "version": version.String(), "shape": shape})
	}

	hashes := make([]string, 0, len(req.Messages))
	ttl := req.Cache.MessagesTTL
	if ttl == "" {
		ttl = req.Cache.TTL
	}
	called := map[string]string{}
	toolName := func(callID string) string { return called[callID] }
	for i, msg := range req.Messages {
		for _, b := range msg.Blocks {
			if u, ok := b.(providers.ToolUseBlock); ok {
				called[u.CallID] = u.Name
			}
		}
		wm := wireMessage(msg, toolName)
		h := hashOf(wm)
		hashes = append(hashes, h)
		if !rs.blobs[h] {
			rs.blobs[h] = true
			record(map[string]any{"type": "api-request-blob", "hash": h, "message": wm})
		}
		for j, b := range msg.Blocks {
			if t, ok := b.(providers.TextBlock); ok && t.CacheBreakpoint && req.Cache.On {
				cacheControl = append(cacheControl, map[string]any{"path": []any{"messages", i, "content", j}, "value": cacheValue(ttl)})
			}
		}
	}
	keep := 0
	for keep < len(hashes) && keep < len(rs.last) && hashes[keep] == rs.last[keep] {
		keep++
	}

	params := map[string]any{"model": req.Model, "max_tokens": req.MaxTokens}
	if req.Temperature != 0 {
		params["temperature"] = req.Temperature
	}
	if len(req.Betas) > 0 {
		params["betas"] = req.Betas
	}
	if req.Effort != "" {
		params["output_config"] = map[string]any{"effort": req.Effort}
	}
	if req.Speed != "" {
		params["speed"] = req.Speed
	}
	source := "repl_main_thread"
	switch {
	case sub:
		source = "agent:" + strings.TrimSpace(sess.Config["agent"])
	case !req.Interactive:
		source = "sdk"
	}
	id := domain.NewID("req")
	rec := map[string]any{
		"type": "api-request", "id": id, "timestamp": now, "version": version.String(), "querySource": source,
		"shapeHash": shapeHash, "params": params, "thread": map[string]any{"type": "none"},
		"keep": keep, "tail": hashes[keep:], "cacheControl": cacheControl,
		"requestDigest": hashOf(map[string]any{"shapeHash": shapeHash, "params": params, "messages": hashes}),
	}
	if cacheControl == nil {
		rec["cacheControl"] = []any{}
	}
	if keep > 0 && rs.lastID != "" {
		rec["base"] = rs.lastID
	}
	record(rec)
	rs.lastID, rs.last = id, hashes

	if buf.Len() == 0 {
		return
	}
	if err := appendExisting(st.path, buf.Bytes()); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			// (A file removed meanwhile is written again from the
			// database, without request records.)
			m.log.Warn("homestore: request records", "session", cs.SessionID, "err", err)
		}
		return
	}
	if err := m.saveState(ctx, cs.SessionID, st); err != nil {
		m.log.Warn("homestore: request records", "session", cs.SessionID, "err", err)
	}
}
