package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// proactivityLevels are Claude Code's levels, in its order.
var proactivityLevels = []string{"ask", "default", "proactive"}

// levelMode is Claude Code 2.1.337's `Pot`: the permission mode a
// proactivity level asks for. auto and bypass say whether those modes
// may be chosen; baseline is the mode the default level falls back to.
func levelMode(level string, auto, bypass bool, baseline string) string {
	switch level {
	case "ask":
		if auto {
			return "auto"
		}
		return "default"
	case "proactive":
		switch {
		case bypass:
			return "bypassPermissions"
		case auto:
			return "auto"
		}
		return "acceptEdits"
	}
	if auto {
		return "auto"
	}
	if baseline == "" || baseline == "auto" || (baseline == "bypassPermissions" && !bypass) {
		return "default"
	}
	return baseline
}

// applyLevel sets a session's proactivity level and moves its permission
// mode with it, as Claude Code's `A7i`: auto mode is asked for where the
// level wants it, and the level's other mode is taken when the daemon
// refuses auto mode. It returns the mode the session is in.
func applyLevel(ctx context.Context, link daemonlink.Link, sid, level string, bypass bool, baseline string) (string, error) {
	mode := levelMode(level, true, bypass, baseline)
	_, err := link.Configure(ctx, sid, map[string]any{"proactivity_level": level, "permission_mode": mode})
	var rpcErr *daemonlink.RPCError
	if err != nil && mode == "auto" && errors.As(err, &rpcErr) && rpcErr.Code == daemonlink.CodeDenied {
		mode = levelMode(level, false, bypass, baseline)
		_, err = link.Configure(ctx, sid, map[string]any{"proactivity_level": level, "permission_mode": mode})
	}
	return mode, err
}

// setProactivityLevel is Claude Code 2.1.337's control request
// set_proactivity_level ({level, offer_bypass?}; `cBl` near byte
// 183431719): the level changes and the permission mode with it; the
// answer is {level, permissionMode}. Levels must be on for the session:
// started with --proactivity, or the host's initialize said
// proactivity: true.
func (c *sdkCtl) setProactivityLevel(ctx context.Context, id string, req map[string]any) {
	c.mu.Lock()
	on, bare := c.levels, c.bare
	c.mu.Unlock()
	if bare || envx.Get("CLAUDE_CODE_DISABLE_ATTACHMENTS") != "" {
		c.fail(id, "Cannot set proactivity: levels are not enabled for this session \u2014 the session is excluded (bare, or attachments disabled)", "")
		return
	}
	level, isString := req["level"].(string)
	if !isString || !containsString(proactivityLevels, level) {
		shown, _ := json.Marshal(req["level"])
		if isString {
			shown = []byte(level)
		}
		c.fail(id, "Cannot set proactivity: unrecognized level "+cutRunes(string(shown), 64)+" (expected one of "+strings.Join(proactivityLevels, ", ")+")", "")
		return
	}
	offer := true
	if v, present := req["offer_bypass"]; present && v != nil {
		b, ok := v.(bool)
		if !ok {
			shown, _ := json.Marshal(v)
			c.fail(id, "Cannot set proactivity: offer_bypass must be a boolean when present (got "+cutRunes(string(shown), 64)+")", "")
			return
		}
		offer = b
	}
	if !on || modeEnvOn("CLAUDE_CODE_DISABLE_PROACTIVITY") {
		c.fail(id, "Cannot set proactivity: levels are not enabled for this session (the host must send proactivity: true on initialize, with no kill switch set)", "")
		return
	}
	if err := c.attach(ctx); err != nil {
		c.fail(id, err.Error(), "")
		return
	}
	mode, err := applyLevel(ctx, c.link, c.sid, level, offer && c.bypassLaunched, "")
	if err != nil {
		c.fail(id, err.Error(), "")
		return
	}
	c.success(id, map[string]any{"level": level, "permissionMode": mode})
	c.system("status", map[string]any{"status": nil, "permissionMode": mode})
}

// cutRunes cuts s to n characters (Claude Code's `Di`, 64).
func cutRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "\u2026"
	}
	return s
}
