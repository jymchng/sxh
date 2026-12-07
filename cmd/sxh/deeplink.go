package main

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/cli/cmdline"
)

// Claude Code's deep-link launch options, which its link trampoline
// passes: --deep-link-cwd-b64 (the working directory, base64url),
// --deep-link-origin (the session was opened by a link: the notice
// below is shown, and the prompt the link supplied, --prefill, is to be
// reviewed before Enter), --deep-link-repo and --deep-link-last-fetch
// (the repository the link named, resolved to a local clone, and the
// clone's last fetch in epoch milliseconds).

// deepLinkStale is how old a clone's last fetch may be before the
// notice says its instructions may be stale (Claude Code: a week).
const deepLinkStale = 7 * 24 * time.Hour

// longPrefill is the prompt length past which the notice asks to scroll.
const longPrefill = 1000

// deepLinkCwd decodes --deep-link-cwd-b64.
func deepLinkCwd(p *cmdline.Parsed) (string, error) {
	if !p.Has("deep-link-cwd-b64") {
		return "", nil
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(p.String("deep-link-cwd-b64"), "="))
	if err != nil {
		return "", usagef("Error: --deep-link-cwd-b64 is not base64url: %v", err)
	}
	return string(b), nil
}

// deepLinkNotice is Claude Code's notice for a session opened by a deep
// link ("" without --deep-link-origin).
func deepLinkNotice(p *cmdline.Parsed, cwd string, prefillLen int, now time.Time) string {
	if !p.Has("deep-link-origin") {
		return ""
	}
	lines := []string{"This session was opened by an external deep link in " + tildePath(cwd)}
	if repo := p.String("deep-link-repo"); repo != "" {
		var last time.Time
		if ms, err := strconv.ParseInt(p.String("deep-link-last-fetch"), 10, 64); err == nil && ms > 0 {
			last = time.UnixMilli(ms)
		}
		when, stale := "never", true
		if !last.IsZero() {
			when, stale = ago(now.Sub(last)), now.Sub(last) > deepLinkStale
		}
		line := fmt.Sprintf("Resolved %s from local clones · last fetched %s", repo, when)
		if stale {
			line += " — AGENTS.md and CLAUDE.md may be stale"
		}
		lines = append(lines, line)
	}
	if prefillLen > longPrefill {
		lines = append(lines, fmt.Sprintf("The prompt below (%s chars) was supplied by the link — scroll to review the entire prompt before pressing Enter.", thousands(prefillLen)))
	} else if prefillLen > 0 {
		lines = append(lines, "The prompt below was supplied by the link — review carefully before pressing Enter.")
	}
	return strings.Join(lines, "\n")
}

func tildePath(p string) string {
	home, _ := os.UserHomeDir()
	if home != "" {
		if rel, err := filepath.Rel(home, p); err == nil && !strings.HasPrefix(rel, "..") {
			if rel == "." {
				return "~"
			}
			return "~/" + rel
		}
	}
	return p
}

func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

func thousands(n int) string {
	s := strconv.Itoa(n)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// deepLinkWarning is the deep-link notice as a startup warning.
func deepLinkWarning(o *options) []string {
	if o.launchFlags.deepLink == "" {
		return nil
	}
	return []string{o.launchFlags.deepLink}
}
