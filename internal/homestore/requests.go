package homestore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"slices"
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

	// What the hashes were made of (PERF-DMN-14): the last request's
	// messages, and its system texts and tools with their shape hash. A
	// message equal to the one at the same place in the last request
	// has the same hash (the hash of a message depends only on it and
	// the tool calls before it), so only the messages after the shared
	// prefix are hashed.
	msgs      []providers.Message
	system    []string
	tools     []providers.ToolDef
	shapeHash string
	// snapTexts are the system texts rs.snapshot is the hash of.
	snapTexts []string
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
	m.withViews(func(v *view) {
		// The rows the request was built from go first.
		if err := m.syncPass(ctx, v, cs.SessionID, nil, true); err != nil {
			return
		}
		m.recordRequest(ctx, v, cs)
	})
}

// recordRequest writes the request records of a model call.
func (m *Module) recordRequest(ctx context.Context, v *view, cs *agent.CallState) {
	st, err := m.loadStateIn(ctx, v, cs.SessionID)
	if err != nil || !st.known {
		return
	}
	sess, err := m.app.SessionGet(ctx, cs.SessionID)
	if err != nil {
		return
	}
	rs := v.requests[cs.SessionID]
	if rs == nil {
		rs = &requestState{shapes: map[string]bool{}, blobs: map[string]bool{}}
		v.requests[cs.SessionID] = rs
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
		// The same texts as last time keep their hash (PERF-DMN-14).
		h := rs.snapshot
		if v.ref || h == "" || !slices.Equal(rs.snapTexts, texts) {
			h, rs.snapTexts = hashOf(texts), texts
		}
		if h != rs.snapshot {
			rs.snapshot = h
			w := &factWriter{m: m, ctx: ctx, sess: sess, st: &st, enc: enc, sub: sub,
				rc: rowContext{sessionID: rootID, cwd: sess.WorkspacePath, branch: m.gitBranch(sess.WorkspacePath), side: sub}}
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

	var shape map[string]any
	shapeHash := ""
	if !v.ref && rs.shapeHash != "" && slices.Equal(rs.system, texts) && sameTools(rs.tools, req.Tools) {
		shapeHash = rs.shapeHash // the same system prompt and tools
	} else {
		tools := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			schema := t.InputSchema
			if len(schema) == 0 || !json.Valid(schema) {
				schema = json.RawMessage("{}")
			}
			tools = append(tools, map[string]any{"name": t.Name, "description": t.Description, "input_schema": schema})
		}
		shape = map[string]any{"system": system, "tools": tools}
		shapeHash = hashOf(shape)
		rs.system, rs.tools, rs.shapeHash = texts, slices.Clone(req.Tools), shapeHash
	}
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
	// The messages the last request had at the same places keep their
	// hashes.
	same := 0
	if !v.ref {
		for same < len(req.Messages) && same < len(rs.msgs) && same < len(rs.last) && sameMessage(req.Messages[same], rs.msgs[same]) {
			same++
		}
	}
	for i, msg := range req.Messages {
		for _, b := range msg.Blocks {
			if u, ok := b.(providers.ToolUseBlock); ok {
				called[u.CallID] = u.Name
			}
		}
		if i < same {
			hashes = append(hashes, rs.last[i])
		} else {
			wm := wireMessage(msg, toolName)
			h := hashOf(wm)
			hashes = append(hashes, h)
			if !rs.blobs[h] {
				rs.blobs[h] = true
				record(map[string]any{"type": "api-request-blob", "hash": h, "message": wm})
			}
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
		"requestDigest": requestDigest(shapeHash, params, hashes, v.ref),
	}
	if cacheControl == nil {
		rec["cacheControl"] = []any{}
	}
	if keep > 0 && rs.lastID != "" {
		rec["base"] = rs.lastID
	}
	record(rec)
	rs.lastID, rs.last = id, hashes
	if !v.ref {
		// Copies: the messages the next request is compared with must
		// not change with the caller's.
		msgs := rs.msgs[:same] // ours: the rest is not needed any more
		for _, msg := range req.Messages[same:] {
			msg.Blocks = slices.Clone(msg.Blocks)
			for i, b := range msg.Blocks {
				if r, ok := b.(providers.ToolResultBlock); ok {
					r.Parts = slices.Clone(r.Parts)
					msg.Blocks[i] = r
				}
			}
			msgs = append(msgs, msg)
		}
		rs.msgs = msgs
	}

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
	if err := m.saveStateIn(ctx, v, cs.SessionID, st); err != nil {
		m.log.Warn("homestore: request records", "session", cs.SessionID, "err", err)
	}
}

// requestDigest is the requestDigest of an api-request: the hash of
// {shapeHash, params, messages}. It is written out as canonical would
// write it (keys in order, no spaces), without encoding and decoding
// the message hashes again; full: the reference computation.
func requestDigest(shapeHash string, params map[string]any, hashes []string, full bool) string {
	if full {
		return hashOf(map[string]any{"shapeHash": shapeHash, "params": params, "messages": hashes})
	}
	var b bytes.Buffer
	b.Grow(len(hashes)*67 + 160)
	b.WriteString(`{"messages":[`)
	for i, h := range hashes {
		if i > 0 {
			b.WriteByte(',')
		}
		// (A hash is hex: JSON quotes it as it is.)
		b.WriteByte('"')
		b.WriteString(h)
		b.WriteByte('"')
	}
	b.WriteString(`],"params":`)
	b.Write(canonical(params))
	b.WriteString(`,"shapeHash":`)
	sb, _ := marshalNoEscape(shapeHash)
	b.Write(sb)
	b.WriteByte('}')
	sum := sha256.Sum256(b.Bytes())
	return hex.EncodeToString(sum[:])
}

// sameMessage reports whether two messages go to the model the same way
// (wireMessage): same role and the same blocks.
func sameMessage(a, b providers.Message) bool {
	if a.Role != b.Role || len(a.Blocks) != len(b.Blocks) {
		return false
	}
	for i := range a.Blocks {
		switch x := a.Blocks[i].(type) {
		case providers.TextBlock:
			y, ok := b.Blocks[i].(providers.TextBlock)
			if !ok || x.Text != y.Text {
				return false
			}
		case providers.ImageBlock:
			y, ok := b.Blocks[i].(providers.ImageBlock)
			if !ok || x != y {
				return false
			}
		case providers.ToolUseBlock:
			y, ok := b.Blocks[i].(providers.ToolUseBlock)
			if !ok || x.CallID != y.CallID || x.Name != y.Name || !bytes.Equal(x.Input, y.Input) {
				return false
			}
		case providers.ToolResultBlock:
			y, ok := b.Blocks[i].(providers.ToolResultBlock)
			if !ok || x.CallID != y.CallID || x.Content != y.Content || x.IsError != y.IsError || !slices.Equal(x.Parts, y.Parts) {
				return false
			}
		default:
			// Not written (wireMessage leaves it out): only its kind
			// counts.
			if fmt.Sprintf("%T", a.Blocks[i]) != fmt.Sprintf("%T", b.Blocks[i]) {
				return false
			}
		}
	}
	return true
}

// sameTools reports whether two tool lists have the same shape (name,
// description, input schema).
func sameTools(a, b []providers.ToolDef) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Name != b[i].Name || a[i].Description != b[i].Description || !bytes.Equal(a[i].InputSchema, b[i].InputSchema) {
			return false
		}
	}
	return true
}
