package config

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// A provider's apiKeyHelper: a shell command that prints the API key,
// as Claude Code's apiKeyHelper setting. The key is kept in memory for
// apiKeyHelperTtl (5 minutes when not set; Claude Code's
// CLAUDE_CODE_API_KEY_HELPER_TTL_MS) and asked again when the endpoint
// answers 401. It is never written to disk or to the log.

const (
	defaultKeyHelperTTL = 5 * time.Minute
	keyHelperTimeout    = 30 * time.Second
)

type helperKey struct {
	mu  sync.Mutex
	key string
	at  time.Time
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
			return "", fmt.Errorf("the command did not finish in %s", keyHelperTimeout)
		}
		// The command's output may hold a credential: only its first
		// line of standard error is reported.
		msg, _, _ := strings.Cut(strings.TrimSpace(errb.String()), "\n")
		if len(msg) > 200 {
			msg = msg[:200]
		}
		if msg != "" {
			return "", fmt.Errorf("the command failed (%v): %s", err, msg)
		}
		return "", fmt.Errorf("the command failed (%v)", err)
	}
	key := strings.TrimSpace(out.String())
	if key == "" {
		return "", errors.New("the command printed no key")
	}
	if strings.ContainsAny(key, "\r\n") {
		return "", errors.New("the command printed more than one line")
	}
	return key, nil
}

// HelperKey returns the key printed by the provider's apiKeyHelper ("",
// nil without one). refresh runs the command again whatever the age of
// the key in memory.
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
	ttl := p.APIKeyHelperTTL.D()
	if ttl <= 0 {
		ttl = defaultKeyHelperTTL
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	now := helperClock()
	if !refresh && h.key != "" && now.Sub(h.at) < ttl {
		return h.key, nil
	}
	key, err := helperRun(ctx, p.APIKeyHelper)
	if err != nil {
		return "", err
	}
	h.key, h.at = key, now
	return key, nil
}
