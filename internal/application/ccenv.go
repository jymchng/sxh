package application

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/netx"
)

// Claude Code's environment variables that tune tools (docs/cc-parity
// review C item 16). They are read from the session's environment: the
// "env" of its settings files over the daemon's own environment, the
// SXH_ name of a pair over the Claude Code name (internal/envx).
const (
	envBashDefaultTimeout = "BASH_DEFAULT_TIMEOUT_MS"
	envBashMaxTimeout     = "BASH_MAX_TIMEOUT_MS"
	envBashMaxOutput      = "BASH_MAX_OUTPUT_LENGTH"
	envBashMaintainCwd    = "CLAUDE_BASH_MAINTAIN_PROJECT_WORKING_DIR"
	// bashMaxOutputCap is the most BASH_MAX_OUTPUT_LENGTH gives (Claude
	// Code's documented upper bound).
	bashMaxOutputCap = 150000
)

// SessionEnvLookup reads variables of a session's environment (the
// daemon's own when the session or its settings are not available).
func (s *Services) SessionEnvLookup(ctx context.Context, sessionID string) netx.Lookup {
	if sessionID != "" {
		if sess, err := s.SessionGet(ctx, sessionID); err == nil {
			if e := s.SessionNetEnv(ctx, sess); e != nil && e.Lookup() != nil {
				return e.Lookup()
			}
		}
	}
	return netx.Aliased(os.LookupEnv)
}

// EnvInt reads an integer variable as Claude Code's int parser does:
// digits only, a value below min is ignored, a value above max (when max
// is above 0) becomes max.
func EnvInt(lookup netx.Lookup, name string, min, max int) (int, bool) {
	if lookup == nil {
		return 0, false
	}
	v, ok := lookup(name)
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < min {
		return 0, false
	}
	if max > 0 && n > max {
		n = max
	}
	return n, true
}

// EnvTruthy is Claude Code's truthy test of a switch variable (1, true,
// yes, on).
func EnvTruthy(lookup netx.Lookup, name string) bool {
	if lookup == nil {
		return false
	}
	v, _ := lookup(name)
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// bashTimeouts are the Bash timeouts of a session: BASH_DEFAULT_TIMEOUT_MS
// replaces the default (2 min) and BASH_MAX_TIMEOUT_MS the maximum
// (10 min); the maximum is never below the default (Claude Code). Zero
// values keep the daemon's configuration.
func bashTimeouts(lookup netx.Lookup) (def, max time.Duration) {
	if n, ok := EnvInt(lookup, envBashDefaultTimeout, 1, 0); ok {
		def = time.Duration(n) * time.Millisecond
	}
	if n, ok := EnvInt(lookup, envBashMaxTimeout, 1, 0); ok {
		max = time.Duration(n) * time.Millisecond
	}
	return def, max
}
