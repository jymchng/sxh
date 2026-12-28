package config

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/envx"
)

// A provider's apiKeyHelper: a shell command that prints the API key,
// as Claude Code's apiKeyHelper setting (2.1.337). The key is kept in
// memory for apiKeyHelperTtl, else CLAUDE_CODE_API_KEY_HELPER_TTL_MS
// (SXH_API_KEY_HELPER_TTL_MS), else 5 minutes. After that time the kept
// key is still returned while one run of the command replaces it in the
// background; a run that fails keeps the old key for another period. A
// 401 from the endpoint runs the command at once. The key is never
// written to disk or to the log.

const (
	defaultKeyHelperTTL = 5 * time.Minute
	// keyHelperTimeout is Claude Code's limit for one run.
	keyHelperTimeout = 10 * time.Minute
	// EnvKeyHelperTTL is the time to live in milliseconds, Claude Code's
	// variable (also read under its SXH_ name).
	EnvKeyHelperTTL = "CLAUDE_CODE_API_KEY_HELPER_TTL_MS"
)

type helperKey struct {
	mu         sync.Mutex
	key        string
	at         time.Time
	refreshing bool
	// epoch counts ResetHelperCaches: a background run started before a
	// reset does not store its key.
	epoch uint64
}

var (
	helperMu   sync.Mutex
	helperKeys = map[string]*helperKey{}
	// helperClock and helperRun are replaced in tests.
	helperClock = time.Now
	helperRun   = runKeyHelper
)

func runKeyHelper(ctx context.Context, command string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, keyHelperTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", errors.New("timed out")
		}
		// Standard output may hold a credential: only standard error is
		// reported, cut as Claude Code cuts it.
		msg := strings.TrimSpace(errb.String())
		if len(msg) > 500 {
			msg = msg[:500]
		}
		code := -1
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		}
		if msg == "" {
			return "", fmt.Errorf("exited %d", code)
		}
		return "", fmt.Errorf("exited %d: %s", code, msg)
	}
	key := strings.TrimSpace(out.String())
	if key == "" {
		return "", errors.New("did not return a value")
	}
	if why := badKeyOutput(key); why != "" {
		return "", errors.New(why)
	}
	return key, nil
}

// badKeyOutput is Claude Code 2.1.358's refusal of a helper's output
// that is not one printable-ASCII word ("" when it is one): the first
// character that is not names what is wrong (live probes, 2026-12-28).
func badKeyOutput(key string) string {
	n, lines := 0, strings.Count(key, "\n")+1
	for range key {
		n++
	}
	i := 0
	for _, r := range key {
		i++
		if r >= 0x21 && r <= 0x7e {
			continue
		}
		what := "a control character"
		switch {
		case r == '\n' || r == '\r':
			what = "a line break"
		case r == ' ' || r == '\t':
			what = "whitespace"
		case r > 0x7e && r != 0x7f:
			what = "a non-ASCII character"
		}
		size := fmt.Sprintf("%d characters", n)
		if lines > 1 {
			size += fmt.Sprintf(" on %d lines", lines)
		}
		return fmt.Sprintf("returned output that cannot be used as an API key: it contains %s at character %d (%s). The script must print only the key to stdout.", what, i, size)
	}
	return ""
}

// keyHelperTTL is the time a helper's key is kept.
func (p ProviderConfig) keyHelperTTL() time.Duration {
	if d := p.APIKeyHelperTTL.D(); d > 0 {
		return d
	}
	if v := envx.Get(EnvKeyHelperTTL); v != "" {
		if ms, err := strconv.ParseFloat(v, 64); err == nil && ms >= 0 {
			return time.Duration(ms * float64(time.Millisecond))
		}
	}
	return defaultKeyHelperTTL
}

// HelperKey returns the key printed by the provider's apiKeyHelper ("",
// nil without one). refresh runs the command now and waits for it (the
// endpoint refused the key in memory).
func (p ProviderConfig) HelperKey(ctx context.Context, refresh bool) (string, error) {
	if p.APIKeyHelper == "" {
		return "", nil
	}
	helperMu.Lock()
	h := helperKeys[p.APIKeyHelper]
	if h == nil {
		h = &helperKey{}
		helperKeys[p.APIKeyHelper] = h
	}
	helperMu.Unlock()
	ttl := p.keyHelperTTL()
	h.mu.Lock()
	now := helperClock()
	if !refresh && h.key != "" {
		if now.Sub(h.at) >= ttl && !h.refreshing {
			// Stale: serve it and replace it in the background.
			h.refreshing = true
			command, epoch := p.APIKeyHelper, h.epoch
			go func() {
				key, err := helperRun(context.WithoutCancel(ctx), command)
				h.mu.Lock()
				if h.epoch == epoch {
					if err == nil {
						h.key = key
					}
					h.at, h.refreshing = helperClock(), false
				}
				h.mu.Unlock()
			}()
		}
		key := h.key
		h.mu.Unlock()
		return key, nil
	}
	defer h.mu.Unlock()
	key, err := helperRun(ctx, p.APIKeyHelper)
	if err != nil {
		return "", err
	}
	h.key, h.at = key, now
	return key, nil
}

// ResetHelperCaches drops the keys of every apiKeyHelper and the headers
// of every customHeadersHelper kept in memory, so the next request runs
// the command again. Claude Code clears its credential caches on every
// settings change (2.1.337 onChangeAppState: T5t, N8e, vgn, eVn; OWN-101
// row 5); sxh-daemon calls this when settings.changed is published.
func ResetHelperCaches() {
	helperMu.Lock()
	keys := make([]*helperKey, 0, len(helperKeys))
	for _, h := range helperKeys {
		keys = append(keys, h)
	}
	helperMu.Unlock()
	for _, h := range keys {
		h.mu.Lock()
		h.key, h.at, h.refreshing = "", time.Time{}, false
		h.epoch++
		h.mu.Unlock()
	}
	headersMu.Lock()
	hdrs := make([]*helperHeaders, 0, len(headersHelpers))
	for _, h := range headersHelpers {
		hdrs = append(hdrs, h)
	}
	headersMu.Unlock()
	for _, h := range hdrs {
		h.mu.Lock()
		h.header, h.ok, h.at, h.refreshing = nil, false, time.Time{}, false
		h.epoch++
		h.mu.Unlock()
	}
}
