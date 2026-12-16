package usage

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/providers"
)

// Prompt-cache state (SESS-20) follows Claude Code 2.1.337's prompt
// cache ledger (services/api/promptCacheLedger.ts, class kt): every
// conversation request is recorded with its uncached input, cache read
// and cache write; a request whose cache read falls below 95% of the
// prefix the previous request left (and re-processes at least 2,000
// tokens) is a miss, unless a compaction announced it (an expected
// rebuild). A miss carries the likely cause found by comparing the
// request with the previous one (Veo, s6s). The daemon keeps one ledger
// per session in memory, as Claude Code keeps one per process.

const (
	// cacheMissMinTokens is Claude Code's Bi: the least re-processed
	// prefix that counts as a miss.
	cacheMissMinTokens = 2000
	// cacheLedgerEntries bounds a ledger's entries (ji).
	cacheLedgerEntries = 200
	// cacheLedgers bounds the sessions followed at once.
	cacheLedgers = 256
)

// cacheTTL is the lifetime of a "5m" or "1h" write (cr).
func cacheTTL(ttl string) time.Duration {
	if ttl == providers.CacheTTL1h {
		return time.Hour
	}
	return 5 * time.Minute
}

// cacheRequest is what one request reported.
type cacheRequest struct {
	at                 time.Time
	ttl                string
	input, read, write int64
}

type cacheEntry struct {
	cacheRequest
	outcome string // hit, miss, expected, cold, uncached
}

// requestShape is what the cause diagnosis compares between two
// consecutive requests (Claude Code's pendingChanges).
type requestShape struct {
	systemHash      [32]byte
	systemLen       int
	tools           map[string]bool
	toolsHash       [32]byte
	model           string
	effort          string
	thinking        string
	thinkingDisplay string
	speed           string
	ttl             string
	betas           string
	autoMode        bool
	extraBody       string
	deferLoading    bool
	messages        [][32]byte
	at              time.Time

	// What the hashes were taken of (private copies), so that the next
	// request's shape reuses the hash of every part it repeats (the
	// system prompt, the tool list, the prefix of its messages) instead
	// of hashing the whole request again (PERF-DMN-10).
	system   string
	toolDefs []providers.ToolDef
	msgs     []providers.Message
}

// cacheLedger is one session's ledger (Claude Code's kt).
type cacheLedger struct {
	entries                                      []cacheEntry
	requests, hits, misses, expected, coldStarts int64
	cacheRead, cacheWrite, input, missRecache    int64
	lastMissAt                                   time.Time
	lastMissCause                                *dto.PromptCacheMissCause
	missCauses                                   map[string]int64
	dropExpectedAt                               *time.Time
	prev                                         *requestShape
	pendingCause                                 *dto.PromptCacheMissCause
	used                                         time.Time
}

// expectDrop announces that the next request rebuilds the prefix
// (compaction).
func (l *cacheLedger) expectDrop(at time.Time) { l.dropExpectedAt = &at }

// record adds one request (kt.record).
func (l *cacheLedger) record(e cacheRequest) cacheEntry {
	var last *cacheEntry
	if n := len(l.entries); n > 0 {
		last = &l.entries[n-1]
	}
	drop := l.dropExpectedAt
	l.dropExpectedAt = nil
	cause := l.pendingCause
	l.pendingCause = nil
	expected := drop != nil && last != nil && e.at.Sub(last.at) < cacheTTL(last.ttl)
	cachedSoFar := l.cacheRead+l.cacheWrite > 0 || e.read+e.write > 0
	var outcome string
	switch {
	case last == nil:
		outcome = "cold"
	case !cachedSoFar:
		outcome = "uncached"
	case last.read+last.write == 0 && e.read+e.write > 0:
		outcome = "cold"
	default:
		prevSize := last.input + last.read + last.write
		size := e.input + e.read + e.write
		m := min(prevSize, size)
		reprocessed := m - e.read
		if float64(e.read) < float64(m)*0.95 && reprocessed >= cacheMissMinTokens {
			outcome = "miss"
			if expected {
				outcome = "expected"
			}
		} else {
			outcome = "hit"
		}
	}
	if e.write == 0 && last != nil {
		e.ttl = last.ttl
	}
	entry := cacheEntry{cacheRequest: e, outcome: outcome}
	l.entries = append(l.entries, entry)
	if len(l.entries) > cacheLedgerEntries {
		l.entries = l.entries[1:]
	}
	l.requests++
	l.cacheRead += e.read
	l.cacheWrite += e.write
	l.input += e.input
	switch outcome {
	case "hit":
		l.hits++
	case "miss":
		l.misses++
		l.missRecache += e.write
		l.lastMissAt = e.at
		l.lastMissCause = cause
		if cause != nil {
			if l.missCauses == nil {
				l.missCauses = map[string]int64{}
			}
			for _, c := range cause.Causes {
				l.missCauses[c]++
			}
		}
	case "expected":
		l.expected++
	case "cold":
		l.coldStarts++
	}
	return entry
}

// summary is the ledger's report at now (kt.summary and
// estimateRecacheTokens).
func (l *cacheLedger) summary(now time.Time) *dto.PromptCacheState {
	if l == nil || l.requests == 0 || len(l.entries) == 0 {
		return nil
	}
	last := l.entries[len(l.entries)-1]
	ttl := cacheTTL(last.ttl)
	out := &dto.PromptCacheState{
		Requests: l.requests, Hits: l.hits, Misses: l.misses, ExpectedRebuilds: l.expected,
		ColdStarts: l.coldStarts, CacheWriteTokens: l.cacheWrite, MissRecacheTokens: l.missRecache,
		CachingObserved: l.cacheRead+l.cacheWrite > 0, TTL: last.ttl, LastMissCause: l.lastMissCause,
		MissCauses: map[string]int64{},
	}
	if out.TTL == "" {
		out.TTL = providers.CacheTTL5m
	}
	for k, v := range l.missCauses {
		out.MissCauses[k] = v
	}
	if all := l.cacheRead + l.cacheWrite + l.input; all > 0 {
		r := float64(l.cacheRead) / float64(all)
		out.HitRatio = &r
	}
	if !l.lastMissAt.IsZero() {
		t := l.lastMissAt.Unix()
		out.LastMissAt = &t
	}
	act := last.at.Unix()
	out.LastActivityAt = &act
	if last.read+last.write > 0 {
		exp := last.at.Add(ttl).Unix()
		out.ExpiresAt = &exp
		out.Warm = now.Sub(last.at) < ttl
	}
	if l.dropExpectedAt == nil {
		n := last.input + last.read + last.write
		out.RecacheTokensIfCold = &n
	}
	return out
}

// diagnose compares a request with the previous one and returns the
// likely cause of a miss on it (Veo, then the TTL fallback of Qeo).
func (l *cacheLedger) diagnose(cur *requestShape) *dto.PromptCacheMissCause {
	prev := l.prev
	l.prev = cur
	if prev == nil {
		return nil
	}
	var causes []string
	c := &dto.PromptCacheMissCause{}
	if prev.systemHash != cur.systemHash {
		causes = append(causes, "system_prompt_changed")
		d := int64(cur.systemLen - prev.systemLen)
		c.SystemCharDelta = &d
	}
	if prev.toolsHash != cur.toolsHash {
		causes = append(causes, "tools_changed")
		var added, removed int64
		for n := range cur.tools {
			if !prev.tools[n] {
				added++
			}
		}
		for n := range prev.tools {
			if !cur.tools[n] {
				removed++
			}
		}
		if added > 0 || removed > 0 {
			c.ToolsAdded, c.ToolsRemoved = &added, &removed
		}
	}
	if prev.model != cur.model {
		causes = append(causes, "model_changed")
	}
	if prev.speed != cur.speed {
		causes = append(causes, "fast_mode_changed")
	}
	if prev.ttl != cur.ttl {
		causes = append(causes, "cache_scope_or_ttl_changed")
	}
	if prev.betas != cur.betas {
		causes = append(causes, "betas_changed")
	}
	if prev.autoMode != cur.autoMode {
		causes = append(causes, "auto_mode_changed")
	}
	if prev.effort != cur.effort {
		causes = append(causes, "effort_changed")
	}
	if prev.thinking != cur.thinking {
		causes = append(causes, "thinking_mode_changed")
	}
	if prev.thinkingDisplay != cur.thinkingDisplay {
		causes = append(causes, "thinking_display_changed")
	}
	if prev.extraBody != cur.extraBody {
		causes = append(causes, "extra_body_changed")
	}
	if prev.deferLoading != cur.deferLoading {
		causes = append(causes, "defer_loading_changed")
	}
	if !prefixOf(prev.messages, cur.messages) {
		causes = append(causes, "messages_rewritten")
	}
	if len(causes) == 0 {
		idle := cur.at.Sub(prev.at)
		switch {
		case cur.ttl == providers.CacheTTL1h && idle > time.Hour:
			causes = append(causes, "ttl_expired_1h")
		case cur.ttl != providers.CacheTTL1h && idle > 5*time.Minute:
			causes = append(causes, "ttl_expired_5m")
		default:
			causes = append(causes, "likely_server_side")
		}
	}
	c.Causes = causes
	return c
}

func prefixOf(prev, cur [][32]byte) bool {
	if len(prev) > len(cur) {
		return false
	}
	for i := range prev {
		if prev[i] != cur[i] {
			return false
		}
	}
	return true
}

// shapeOf fingerprints a request for the cause diagnosis. extraBody is
// the session's CLAUDE_CODE_EXTRA_BODY (Claude Code's extraBodyHash);
// deferLoading says whether a tool goes out with defer_loading
// (anyDeferLoading: a deferred tool that ToolSearch loaded).
func shapeOf(req *providers.Request, extraBody string, at time.Time) *requestShape {
	return shapeAfter(nil, req, extraBody, at)
}

// shapeAfter is shapeOf reusing the hashes of prev (the session's
// previous request) for the parts the request repeats: the values are
// those shapeOf computes (sameMessage compares exactly what
// messageHash reads).
func shapeAfter(prev *requestShape, req *providers.Request, extraBody string, at time.Time) *requestShape {
	s := &requestShape{
		systemLen: len(req.System),
		model:     req.Model, effort: req.Effort, thinking: req.Thinking, thinkingDisplay: req.ThinkingDisplay,
		speed: req.Speed, ttl: req.Cache.TTL, betas: strings.Join(req.Betas, ","), at: at,
		tools:    make(map[string]bool, len(req.Tools)),
		autoMode: req.AutoMode, extraBody: extraBody,
		system: req.System,
	}
	if prev != nil && prev.system == req.System {
		s.systemHash = prev.systemHash
	} else {
		s.systemHash = sha256.Sum256([]byte(req.System))
	}
	if s.ttl == "" {
		s.ttl = providers.CacheTTL5m
	}
	for _, t := range req.Tools {
		s.tools[t.Name] = true
		s.deferLoading = s.deferLoading || t.Deferred
	}
	s.toolDefs = slices.Clone(req.Tools)
	if prev != nil && sameToolDefs(prev.toolDefs, req.Tools) {
		s.toolsHash = prev.toolsHash
	} else {
		s.toolsHash = toolsHash(req.Tools)
	}
	s.messages = make([][32]byte, len(req.Messages))
	s.msgs = make([]providers.Message, len(req.Messages))
	for i, m := range req.Messages {
		s.msgs[i] = providers.Message{Role: m.Role, Blocks: slices.Clone(m.Blocks)}
		if prev != nil && i < len(prev.msgs) && sameMessage(prev.msgs[i], m) {
			s.messages[i] = prev.messages[i]
			continue
		}
		s.messages[i] = messageHash(m)
	}
	return s
}

// toolsHash fingerprints the tool list (by name).
func toolsHash(tools []providers.ToolDef) [32]byte {
	h := sha256.New()
	names := make([]string, 0, len(tools))
	for _, t := range tools {
		names = append(names, t.Name)
	}
	sort.Strings(names)
	byName := map[string]providers.ToolDef{}
	for _, t := range tools {
		byName[t.Name] = t
	}
	for _, n := range names {
		t := byName[n]
		h.Write([]byte(t.Name))
		h.Write([]byte{0})
		h.Write([]byte(t.Description))
		h.Write([]byte{0})
		h.Write(t.InputSchema)
		h.Write([]byte{1})
	}
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

// sameToolDefs reports two tool lists equal in what toolsHash reads.
func sameToolDefs(a, b []providers.ToolDef) bool {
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

// sameMessage reports two messages equal in what messageHash reads (a
// block of another type than text, tool use or tool result is never
// taken as equal: it is hashed again).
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
		case providers.ToolUseBlock:
			y, ok := b.Blocks[i].(providers.ToolUseBlock)
			if !ok || x.CallID != y.CallID || x.Name != y.Name || !bytes.Equal(x.Input, y.Input) {
				return false
			}
		case providers.ToolResultBlock:
			y, ok := b.Blocks[i].(providers.ToolResultBlock)
			if !ok || x.CallID != y.CallID || x.Content != y.Content || len(x.Parts) != len(y.Parts) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// messageHash fingerprints one message's content (cache breakpoint
// marks, which move between requests, are left out).
func messageHash(m providers.Message) [32]byte {
	h := sha256.New()
	h.Write([]byte(m.Role))
	var n [8]byte
	for _, b := range m.Blocks {
		h.Write([]byte{0})
		h.Write([]byte(b.BlockType()))
		switch v := b.(type) {
		case providers.TextBlock:
			h.Write([]byte(v.Text))
		case providers.ToolUseBlock:
			h.Write([]byte(v.CallID))
			h.Write([]byte(v.Name))
			h.Write(v.Input)
		case providers.ToolResultBlock:
			h.Write([]byte(v.CallID))
			h.Write([]byte(v.Content))
			binary.LittleEndian.PutUint64(n[:], uint64(len(v.Parts)))
			h.Write(n[:])
		default:
			if raw, err := json.Marshal(v); err == nil {
				h.Write(raw)
			}
		}
	}
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

// cacheLedgers keeps the ledgers of the sessions the daemon follows.
type cacheBook struct {
	mu  sync.Mutex
	by  map[string]*cacheLedger
	now func() time.Time
}

func newCacheBook(now func() time.Time) *cacheBook {
	return &cacheBook{by: map[string]*cacheLedger{}, now: now}
}

func (b *cacheBook) ledger(sessionID string, create bool) *cacheLedger {
	l := b.by[sessionID]
	if l == nil && create {
		if len(b.by) >= cacheLedgers {
			var oldest string
			var at time.Time
			for id, x := range b.by {
				if oldest == "" || x.used.Before(at) {
					oldest, at = id, x.used
				}
			}
			delete(b.by, oldest)
		}
		l = &cacheLedger{}
		b.by[sessionID] = l
	}
	if l != nil {
		l.used = b.now()
	}
	return l
}

// observe records one completed request of a session.
func (b *cacheBook) observe(sessionID string, req *providers.Request, extraBody string, u *providers.Usage, at time.Time) {
	if req == nil || u == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	l := b.ledger(sessionID, true)
	l.pendingCause = l.diagnose(shapeAfter(l.prev, req, extraBody, at))
	ttl := req.Cache.TTL
	if u.CacheWrite1hTokens > 0 {
		ttl = providers.CacheTTL1h
	}
	if ttl == "" {
		ttl = providers.CacheTTL5m
	}
	l.record(cacheRequest{at: at, ttl: ttl, input: u.InputTokens, read: u.CacheReadTokens, write: u.CacheWriteTokens})
}

// expectDrop announces a prefix rebuild for a session's next request.
func (b *cacheBook) expectDrop(sessionID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if l := b.ledger(sessionID, false); l != nil {
		l.expectDrop(b.now())
	}
}

// forget drops a session's ledger (its conversation was cleared).
func (b *cacheBook) forget(sessionID string) {
	b.mu.Lock()
	delete(b.by, sessionID)
	b.mu.Unlock()
}

// state is a session's report now (nil before its first request).
func (b *cacheBook) state(sessionID string) *dto.PromptCacheState {
	b.mu.Lock()
	defer b.mu.Unlock()
	l := b.by[sessionID]
	if l == nil {
		return nil
	}
	return l.summary(b.now())
}
